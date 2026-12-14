# 客户端需求：测试包接入 Forge 包源

## 背景

Forge 是 RN Bundle 构建与交付平台，部署在公司内网，第一阶段只服务测试环境。它和晴空塔的主要区别有三点：

- push 代码后自动构建；
- 一个需求一张「提测单」：研发选好要测的模块分支，测试同学把自己的测试账号加进去，App 用这个账号请求时就拿到提测单里的包，研发修复后自动换成新构建；
- 不需要人工打包、发版。

线上包继续走晴空塔，本需求**只改测试包**（debug / 测试构建变体），release 构建中不能出现 Forge 相关的入口和令牌。

接入约定见 [小米 RN 接入指南](xiaomi-rn-integration.md)。协议以 [客户端协议 v1](client-protocol.md) 为准，本文是小米 RN 客户端的落地要求。协议一次定全，包括生效方式、差分补丁和启动上报，客户端按本文一次实现，之后服务端加能力不需要客户端再改。

## 需求

### R1 包源切换（新功能，必做）

- 在测试包的调试菜单里新增一个「RN 包源」选项，可选：内置包、晴空塔（现有逻辑）、Forge。
- 选择 Forge 后，Forge 地址、应用 slug 和环境编码从测试构建的配置读取，不需要测试同学填写（staging 联调用的值见对接方案第 6 节）。不需要填分支或通道：要测哪个需求的包，由测试同学在 Forge 控制台把自己的测试账号加入对应的提测单。
- 调试菜单里显示当前登录账号的 ID（即请求里的 `userId`），并提供复制按钮，方便测试同学把账号登记到 Forge 的「我的测试账号」。
- 切换后的设置需要持久化，重启 App 后依然生效。调试菜单里要能一键恢复成默认包源。

### R2 拉包协议（必做）

- 接口：`GET /api/v1/artifacts/applications/{appSlug}/environments/{env}/manifest?platform=&runtimeVersion=&userId=&deviceId=&appVersion=&osVersion=`
- 请求头：`Authorization: Bearer {访问令牌}`。令牌由 Forge 生成，只内置在测试构建中。
- 参数：
  - `platform`：`android` 或 `ios`。鸿蒙传 `harmonyos`，鸿蒙包的构建待确认（见对接方案第 5 节问题 1）。
  - `runtimeVersion`：按 `{SDKVersion}-n{maxNativeApiLevel}-m{moduleIdMapVersion}` 拼接，例如 `725-n1-m24`。三个值分别取自客户端的 RN 引擎版本、`nativeApiLevel`，以及当前 common 包配置里的 `moduleIdMapVersion`。
  - `userId`：当前登录账号的 ID，未登录时不传。Forge 按它匹配提测单成员和比例灰度分桶。
  - `deviceId`：首次启动时生成一个 UUID 并持久化，不要用 IMEI、广告 ID 等设备标识。没有 `userId` 时 Forge 用它做比例灰度分桶，未登录用户也能进灰度。
  - `appVersion`、`osVersion`：原生 App 版本和系统版本，预留给以后按版本定向，现在一起传上来，以后加定向规则时客户端不用再改。
- 一次请求会返回该应用下所有模块的包，包括 common 包和业务包。不需要像晴空塔那样分两步请求。
- 响应里的 `protocolVersion` 当前为 1。客户端必须忽略不认识的字段；`protocolVersion` 高于客户端支持的版本时，整组回退到内置包，见协议第 1 节。

### R3 下载与校验（必做，改造现有逻辑）

- 每个模块对应一组文件（`files[]`），每个文件有 `path`、`url`、`sha256`、`sizeBytes`。按 `path` 把文件还原到模块目录下，目录结构和现在晴空塔包 tar 解开后一致，加载器的读取路径不变。
- 校验：每个文件下载后核对 `sizeBytes` 和 sha256，不一致则判定该模块下载失败。Forge 包**不会**再套 zip 或 tar。config 里的 `YRN_BUNDLE_MD5` / `YRN_BUNDLE_HBC_MD5` 是 yrn-cli 构建时写入的，Forge 不保证一定存在，所以在 Forge 包源下加载器不能依赖这两个字段，完整性统一以 sha256 为准。
- 复用：本地按 sha256 缓存文件。新清单里 sha256 没变的文件直接复用，不重复下载，例如没改过的图片资源。
- 原子性：先下载到临时目录，所有模块都校验通过后再整体切换。任何一个模块失败，就保持当前在用的包不变，并提示失败原因。
- 签名校验（必做）：客户端内置 Forge 的签名公钥，按 [包签名](artifact-signing.md) 第 5.1 节校验每个模块的 `signature`，并提供强制校验开关（测试包可关，正式环境必须开）。
- 差分补丁（建议做）：文件项的 `patches[]` 里有和本地同路径文件 sha256 匹配的补丁时，下载补丁并用标准 `bspatch` 合成，合成结果 sha256 不对就退回下载完整文件，见协议第 6 节。不做不影响使用，只是多下载一些流量。

### R4 版本判断与生效（必做）

- 用每个模块的 `buildRecordId` 判断是否有新版本，替代晴空塔的 `buildnum`/`maketime`。`buildRecordId` 变化即视为新版本。
- 生效方式按模块的 `updateMode`：`immediate` 下载校验完成后立即重新加载（相当于晴空塔的"即时生效"），`next_launch` 下次冷启动生效（相当于"静默生效"），不认识的值按 `next_launch`。同一次清单里只要有一个模块是 `immediate`，整组一起立即生效。命中提测单的模块固定是 `immediate`，测试同学能马上看到效果。不再读晴空塔的 `updateType`/`residentMemory`。
- 拉包时机：冷启动、回到前台各拉一次；调试菜单里提供「立即检查更新」按钮。联网监听、定时拉包、RN 页面加载时不拉，见对接方案第 3.5 节。

### R5 缺包处理（必做）

- 响应里的 `missingModules` 会列出没有可用包的模块，原因有四种：
  - `no_release_for_runtime`：这个 runtimeVersion 没有发布；
  - `platform_unavailable`：构建产物里没有这个平台；
  - `release not found`：这个 runtimeVersion 下有发布，但都没有命中本次请求（例如只有未分到的比例灰度）；
  - `common_incompatible`：业务包要求的 common API 版本高于这次返回的 common 包（常见于提测单里只换了其中一方）。
  - 另外还可能出现 `build not found`、`build artifact not available`（构建记录或产物异常）。客户端不需要区分原因，所有原因都按下面的规则回退，只在调试菜单里原样展示。
  - common 包缺失：整组回退到内置包，并提示"Forge 上没有与当前 App 兼容的 common 包"。
  - 只有业务包缺失：这些模块回退到内置包，其余模块照常使用 Forge 包。
- 调试菜单里要展示缺失的模块和原因。

### R6 包信息展示（必做）

在调试菜单里展示当前每个模块的来源，以及 `branch`、`commitSha`（短 SHA）、`buildRecordId`、`runtimeVersion`，方便提 bug 时附上。最好提供"一键复制"。

模块的来源取响应里的 `source`：`testPlan`（命中提测单，`testPlan.name` 是提测单名称，要一起展示）、`percentage`（比例灰度）、`full`（全量）。

调试菜单提供「刷新」按钮重新请求 manifest；如果客户端缓存了 manifest，App 回到前台时也要重新请求，否则研发在提测单里换了构建，测试要等缓存过期才能拿到。

### R7 网络（约束）

Forge 和对象存储都只能在内网访问，测试设备需要连公司 Wi-Fi 或 VPN。连不上时按 R3 的失败逻辑处理，保持当前包不变。

### R8 启动上报（必做）

按 [客户端协议](client-protocol.md) 第 7 节上报每个模块的启动结果：到达就绪点报 `launched`；新包没走到就绪点就崩溃，下次启动回退并报 `launch_failed`；校验、下载失败分别报 `verify_failed`、`download_failed`。上报是发布健康判定、分阶段放量和异常灰度自动停用的数据来源，不报这些功能都不生效。

## 需要客户端确认的问题

1. **各平台实际加载哪些资源目录**：样本包里 Android 同时有 `res/` 和 `drawable-mdpi/`，iOS 同时有 `res/` 和 `assets/res/`，图片重复了一份，比如 `light.png` 有 851 KB。如果加载器只用其中一个目录，构建适配器就只输出那个目录，可以减少包体积和下载量。
2. **加载器对 config 的依赖**：除了 `YRN_BUNDLE_*_MD5`，加载器在运行时还会读取 `buz.config.json` / `com.config.json` 里的哪些字段？比如 `buildnum`、`pack_version` 是否参与逻辑？如果参与，Forge 需要在构建时提供等价的值，由构建适配器写入。
3. **排期与负责人**：R1 到 R8 由谁负责，大致什么时候能完成？

## 验收

- 测试包切到 Forge，测试账号加入提测单后，冷启动能加载到提测单里的构建，调试菜单显示来源为提测单及其名称，展示的 commit 与 GitLab 一致。
- 提测单里跟随分支的条目在分支推送新提交并构建完成后，点「刷新」能加载到新包，只重新下载有变化的文件。
- 账号退出提测单（或提测单关闭、过期）后刷新，回到全量版本。
- 篡改任意一个文件，导致 sha256 不一致时，不会切换，当前包保持可用。
- 换用 `runtimeVersion` 不匹配的 App，或者模块没有可用发布时，按 R5 正确回退并提示。
- release 构建中没有 Forge 入口，也没有内置令牌。
- 发布选择「下次启动生效」时，更新完成后当前会话不变，冷启动后加载新包；选择「立即生效」或命中提测单时，更新完成后立即重新加载。
- 发布新构建几分钟后刷新，`index.*.bundle` 走补丁下载（调试菜单或日志里能看到补丁大小），合成后的包能正常启动；篡改补丁时退回完整下载。
- 打开新包后到达首屏，控制台发布详情的「健康」卡片能看到 `launched` 计数；让新包在首屏前抛异常，下次启动回退，并能看到 `launch_failed`。
