# 小米 RN 客户端对接方案

本文以客户端现有的热更新设计为基础，说明测试包接入 Forge 时，端侧每个组件要怎么改、Forge 要补哪些能力。客户端设计取自飞书文档《鸿蒙RN热更新技术方案》（王凯，2025-11-11，[链接](https://mi.feishu.cn/wiki/AXt7wBYYYijvbAktTrbcOZvonuf)），Android、iOS 与鸿蒙对齐。

本文和另外两份文档的分工：

- [小米 RN 接入指南](xiaomi-rn-integration.md)：部署、存储、runtimeVersion 规则、构建适配器；
- [客户端协议 v1](client-protocol.md)：客户端和 Forge 之间的完整协议，客户端按它一次实现；
- [客户端需求](xiaomi-rn-client-requirements.md)：客户端要实现的功能（R1–R8）和验收标准；
- 本文：把 R1–R8 对应到端侧现有的组件，并列出 Forge 侧的待办。

范围和需求文档保持一致：第一阶段只改测试包，线上包继续走晴空塔。协议一次定全（生效方式、签名、差分补丁、启动上报、定向维度参数），之后服务端加能力客户端不用再改协议部分。

可选能力：

- [发布渠道](channels.md)：内测等单独打包的 App 拉包时带 `channel`。

## 0. 改动范围概览

供客户端评估工作量。Forge 服务端这些能力都已上线 staging，客户端可以直接联调，不需要等服务端。

| 改动 | 涉及组件 | 必做 / 建议 | 需求 | 本文 |
| --- | --- | --- | --- | --- |
| 包源切换、Forge 配置、调试菜单入口 | `RNConfig`、调试菜单 | 必做 | R1 | 3.1 |
| 请求清单（含 ETag、deviceId 生成） | `CloudLoader` | 必做 | R2 | 3.2 |
| 注册信息改为按 `buildRecordId` 记录 | `BundleRegistry` | 必做 | R4 | 3.3 |
| 散文件下载、sha256 校验与复用、原子切换 | `UpgradeableProvider` 下载链路 | 必做 | R3 | 3.4 |
| 签名校验（内置公钥、强制校验开关） | 同上 | 必做 | R3 | 3.4 |
| 差分补丁（集成 C 版 bspatch） | 同上 | 建议 | R3 | 3.4 |
| 拉包时机调整 | 拉包触发逻辑 | 必做 | R4 | 3.5 |
| 按 `updateMode` 生效、整组生效 | 加载与重载逻辑 | 必做 | R4 | 3.6 |
| 缓存清理 | `FileCleaner` | 必做 | R3 | 3.7 |
| 缺包回退、错误码映射 | `RawLoader` 回退、错误上报 | 必做 | R5 | 3.8 |
| 调试菜单展示包信息、缺包原因 | 调试菜单 | 必做 | R5、R6 | — |
| 启动上报（就绪点、待确认标记与回退、本地队列） | 加载流程、新增上报模块 | 必做 | R8 | 3.9 |
| 测试构建 CI 的内置包改从 Forge 拉 | 编译期拉包脚本 | 建议（测试环境彻底脱离晴空塔时必做） | — | 4.4 |

三端（Android、iOS、鸿蒙）是否共用一份设计，见第 5 节问题 3。

## 1. 现状：晴空塔与客户端的交互

```text
React 代码 → bundle.js → 字节码（Android hbc / 鸿蒙 abc）→ 推送晴空塔（CDN + 版本信息入库）

App 编译时：拉包脚本带本地 bundle 版本号 → 版本更新服务 → 落后则下载 → 预置进安装包（内置包）
App 运行时：拉包时机触发 → 带本地版本号请求 → 版本号落后？
                                              ├─ 否：无更新（错误码 2 Bundle no change）
                                              └─ 是：下发新包 CDN 地址 → 下载 → zip md5 → 解压 → bundle md5
                                                     → 更新注册信息 → 按生效策略（重启生效 / 静默生效）加载
```

- **拉包时机**：应用冷启动、前后台切换、联网监听、定时拉包、RN 页面加载。
- **重试**：包损坏时重新拉取。
- **内置包与已下载包比较新旧**：依次比较 `maxNativeApiLevel`、`maxCommonJSApiLevel`、`maketime`。
- **端侧组件**：Bundle Manager 是唯一对接 Bundle Server 的组件，由 `RawLoader`（内置包）、`CloudLoader`（在线包，持有 `BundleRegistry`）和 `FileCleaner` 组成。按 Provider 分，`DefaultAssetsProvider` 提供内置包，`UpgradeableProvider` 提供可升级包。
- **错误码**：0–99 框架，100–199 Bundle，200–299 引擎，300–399 JS。

## 2. 两边的差异和结论

| 方面 | 晴空塔 | Forge | 结论 |
| --- | --- | --- | --- |
| 判断有没有更新 | 端上报本地版本，服务端比较 | 服务端返回当前生效的完整清单，端上比较每个模块的 `buildRecordId` | 沿用 Forge 的做法（R4）。服务端不需要知道端上有什么，提测单、灰度、全量都是同一套逻辑 |
| 产物形态 | 一个模块一个 zip，里面再套 tar | 散文件，每个文件带 sha256 | 沿用 Forge 的做法（R3）。没变的文件可以按 sha256 复用，不需要做 zip 适配器 |
| 完整性校验 | zip md5，加上 config 里的 `YRN_BUNDLE_*_MD5` | 每个文件的 sha256 | Forge 包源统一用 sha256 校验 |
| 兼容性 | 端上比较 apiLevel | 服务端按 `runtimeVersion` 精确匹配 | 测试包不需要跟内置包比新旧，见第 3.4 节 |
| 下载地址 | CDN | 第一阶段由 Forge 代理下载，`publicBaseUrl` 留空 | 测试流量小，代理下载够用；以后上线再配 CDN 地址，代码不用改 |
| 没有更新时 | 返回空，对应错误码 2 | manifest 带 `ETag`，客户端带 `If-None-Match` 请求时，内容没变就返回 304 且没有响应体。不带时每次返回完整清单，实测单个平台约 93 KB | 已支持，见第 4.1 节 |
| 拉包时机 | 五种 | 需求只要求冷启动、回到前台、手动刷新 | 联网监听、定时拉包、RN 页面加载在 Forge 包源下关闭，见第 3.5 节 |
| 生效策略 | `updateType`、`residentMemory` | 每个模块下发 `updateMode` | 按 `updateMode` 生效，见第 3.6 节 |
| 鸿蒙平台 | 已规划 | 平台枚举里已经有 `harmonyos`，但 YRN 适配器默认只构建 `android,ios` | **待确认**，见第 5 节 |

## 3. 端侧改造：组件对照

### 3.1 包源配置（`RNConfig` / Config.Environment）

- 在 Environment 里新增包源类型，可选内置包、晴空塔、Forge，对应 R1。
- Forge 包源需要的配置：`forgeBaseUrl`、`appSlug`、环境编码、访问令牌、签名公钥（一个或多个 `keyId` → 公钥），都只放在测试构建变体里。值见第 6 节「联调信息」。
- 首次启动生成一个 UUID 作为 `deviceId` 并持久化，卸载重装后变化即可，不要用 IMEI、广告 ID 等设备标识。
- release 构建里不能编译进 Forge 相关的 Loader 和令牌。

### 3.2 拉包（`CloudLoader`）

- 新增 Forge 的实现，放在晴空塔请求旁边，按包源选择用哪一个。不要在晴空塔请求里加判断分支。
- 请求 manifest 时带 `platform`、`runtimeVersion`、`userId`、`deviceId`、`appVersion`、`osVersion`，对应 R2，参数说明见 [客户端协议](client-protocol.md) 第 3 节。
  - `platform` 取值为 `android`、`ios`、`harmonyos`。
  - `runtimeVersion` 按接入指南第 4 节的规则拼接。
- 响应的 `protocolVersion` 高于客户端支持的版本时，整组回退到内置包；解析时忽略不认识的字段。
- 一次请求就拿到 common 包和所有业务包。原来"先加载 common、再加载业务包"的顺序（`loadCommonBundle` / `loadBusinessBundle`）放在加载阶段保持不变，拉包阶段不再分两次请求。
- 保存上一次响应的 `ETag`，下次请求时带上 `If-None-Match`。服务端返回 304 时，等同于错误码 2（Bundle no change），流程直接结束。ETag 只能和上次请求时相同的参数一起使用：换了账号、设备或 App 版本后，旧 ETag 不会再匹配，服务端会返回完整清单。

### 3.3 注册信息（`BundleRegistry`）

每个模块记录这些信息，供 R4 判断新版本、R6 展示包信息：

- `buildRecordId`、`releaseId`（启动上报时带回）、`source`、`testPlan.name`、`updateMode`；
- `branch`、`commitSha`、`runtimeVersion`；
- 文件列表，每个文件的 `path` 和 `sha256`。

判断规则：`buildRecordId` 没变就跳过这个模块；变了就按文件列表做增量下载。

### 3.4 下载与校验（`UpgradeableProvider` 的下载链路）

把原来的"下载 zip → zip md5 → 解压 → bundle md5"换成：

1. 校验模块的 `signature`：按 [包签名](artifact-signing.md) 第 5.1 节，用 `keyId` 找内置公钥做 Ed25519 校验，并核对 payload 里的应用、环境、模块、构建、运行时版本。打开强制校验时，`signature` 为 `null` 也算失败。
2. 对比新旧文件列表，sha256 已经在本地缓存里的文件直接复用；
3. 其余文件先看 `patches[]` 里有没有 `baseSha256` 等于本地同路径文件 sha256 的补丁：有就下载补丁、核对补丁 sha256、用 C 版 bspatch 合成；没有或任何一步失败就下载完整文件（[客户端协议](client-protocol.md) 第 6 节）；
4. 写到临时目录的每个文件核对 `sizeBytes` 和 `sha256`，并和签名 payload 里的文件列表比对；
5. 所有模块都校验通过后，整体切换，再更新 `BundleRegistry`；有任何一个模块失败，就保持当前在用的包不变（R3 的原子性要求），并按 3.9 上报 `verify_failed` 或 `download_failed`。

补丁是优化项，第一版可以先不做第 3 步的补丁部分，直接下载完整文件，之后单独加上，不影响其他逻辑。

内置包和下载包比新旧的逻辑（`versionGreaterThan`）在 Forge 包源下**不执行**。测试同学选 Forge 包源，就是要用 Forge 上的包；兼容性已经由服务端按 `runtimeVersion` 精确匹配保证，旧 App 只会拿到"无可用包"，不会拿到不兼容的包。只有 `missingModules` 列出的模块才回退到内置包（R5）。

### 3.5 拉包时机

| 时机 | Forge 包源 | 说明 |
| --- | --- | --- |
| 应用冷启动 | 开 | R4 |
| 前后台切换（回到前台） | 开 | R6：研发在提测单里换了构建后，测试同学能尽快拿到 |
| RN 页面加载 | 关 | 页面加载过程中换包会让同一次会话里新旧代码混用，冷启动和回到前台已经够及时 |
| 联网监听 | 关 | 测试设备只在内网使用 |
| 定时拉包 | 关 | 同上，提测场景不需要 |
| 调试菜单「检查更新」 | 开 | R4、R6 |

### 3.6 生效策略

按模块的 `updateMode`（R4）：`immediate` 下载完成后立即重新加载，`next_launch` 下次冷启动生效，不认识的值按 `next_launch`。不读晴空塔的 `updateType`、`residentMemory`，生效方式由 Forge 的发布决定，见 [客户端协议](client-protocol.md) 第 4 节。

同一次清单里的模块整组生效：只要有一个模块是 `immediate`，这一组都立即生效；否则都等下次冷启动。不能出现 common 已换新、业务包还是旧的情况。

### 3.7 文件清理（`FileCleaner`）

切换成功后，删除新文件列表里没有引用到的缓存文件，以及失败后残留的临时目录。sha256 缓存只保留当前在用的这一份包，不保留历史版本。

### 3.8 错误码对照

Forge 包源下沿用现有错误码，不新增号段：

| 场景 | 错误码 | 说明 |
| --- | --- | --- |
| 返回 304，或者所有模块的 `buildRecordId` 都没变 | 2 Bundle no change | |
| 文件的 sha256 或大小对不上 | 104 File md5 check error | 名字里写的是 md5，在 Forge 包源下表示 sha256 校验失败 |
| 网络失败、5xx | 106 Net error | |
| 401（令牌无效或过期） | 106 Net error | 调试菜单里单独提示"Forge 令牌无效"，方便排查 |
| 400（参数不合法） | 106 Net error | 一般是 `runtimeVersion` 拼错或平台取值不对，调试菜单里显示请求参数 |
| 模块出现在 `missingModules` 里 | 100 File not exist | 按 R5 回退到内置包，同时展示原因 |
| 原因是 `common_incompatible` | 100 File not exist | 业务包要求的 common API 版本高于这次拿到的 common 包，按 R5 回退该业务包 |
| 签名校验失败 | 104 File md5 check error | 调试菜单单独提示"签名校验失败"，并展示 `keyId`，方便排查公钥配置 |
| `protocolVersion` 高于客户端支持的版本 | 100 File not exist | 整组回退到内置包，调试菜单提示升级 App |
| 补丁下载或合成失败 | 不报错 | 退回下载完整文件，只记日志 |
| 103 File unzip error | 不会出现 | Forge 包源不需要解压 |

### 3.9 启动上报

对应 R8，规则见 [发布健康](release-health.md) 第 3、8 节和 [客户端协议](client-protocol.md) 第 7 节。

- **就绪点**：每个模块首屏组件挂载完成时，上报 `launched`。
- **待确认标记**：加载新下载的包之前，在本地记下「待确认：模块 + `buildRecordId`」，到达就绪点后清除。下次启动发现标记还在，说明上次没走到就绪点：回退到上一个包（没有就用内置包），上报 `launch_failed`，并且这个 `buildRecordId` 不再使用，直到清单里换成新构建。
- **校验和下载失败**：3.4 的失败分别上报 `verify_failed`、`download_failed`。
- **本地队列**：事件先入队，冷启动或切到后台时批量发送，每次最多 50 条；失败下次再发，最多保留 200 条。同一用户（或设备）、同一构建、同一结果一天只报一次。
- 请求体带和拉清单时相同的 `platform`、`runtimeVersion`、`channel`、`userId`、`deviceId`、`appVersion`、`osVersion`，每条事件带 `moduleId`、`buildRecordId`、`releaseId`（清单里的值，提测单时为空）、`outcome`、`reason`、`occurredAt`。

## 4. Forge 侧待办

### 4.1 manifest 支持条件请求（已实现，通用能力）

客户端在冷启动和每次回到前台都会请求 manifest。现在每次都返回完整清单，单个平台约 93 KB（198 个文件），绝大多数时候内容没变。

实现方式：

- manifest 响应带上 `ETag`，取值是响应体的哈希；同时设置 `Cache-Control: no-cache`，要求每次都向服务端确认。
- 请求带 `If-None-Match`，并且和当前 ETag 一致时，返回 304，响应体为空。按 HTTP 规范做弱比较，支持 `W/` 前缀、逗号分隔的多个值和 `*`。

这样客户端协议不用改，不带 `If-None-Match` 的老客户端也照常能用。这是通用的 HTTP 能力，任何接入方都用得上，放在主线实现，不做成适配器。比较是在服务端算出响应之后做的，所以数据库查询照常执行，省下的是传输量和客户端的解析。

代码位置：`internal/server/http/artifact.go` 的 `manifest` handler 和 `etagMatches`；接口定义在 `internal/server/http/openapi.go`，新增了 `If-None-Match` 请求头、`ETag` 响应头和 304 响应。

### 4.2 鸿蒙平台的构建（待确认后再做）

Forge 的平台枚举已经支持 `harmonyos`。YRN 适配器的 `YRN_PLATFORMS` 默认是 `android,ios`，要出鸿蒙包，需要确认第 5 节的问题 1。如果要做，改动只在适配器的参考脚本和模块构建变量里，Forge 主线不用改。

### 4.3 正式环境的下载地址（以后再做）

如果以后线上包也迁到 Forge，在存储配置里填好 `publicBaseUrl`（CDN 或对象存储的公开地址）。manifest 里的文件 `url` 会自动换成这个地址（`internal/service/artifact.go` 的 `artifactFileURL`），客户端不用改。第一阶段不需要。

### 4.4 编译期预置内置包（服务端已支持）

晴空塔在 App 编译时用拉包脚本把最新的包预置进安装包，作为内置包。Forge 服务端已经具备这个能力，不需要新增接口。要让测试环境彻底不依赖晴空塔，客户端把测试构建 CI 里的晴空塔拉包脚本换成下面的步骤：

1. 用访问令牌调 manifest 接口，带上正在打包的 App 的 `platform` 和 `runtimeVersion`，**不传** `userId`、`deviceId`。这样提测单和比例灰度都不会命中，拿到的是每个模块当前生效的全量发布。
2. 按每个文件的 `url` 下载（下载接口同样接受访问令牌），核对 `sha256`，按 `path` 写进内置包目录。目录结构和晴空塔包 tar 解开后一致。
3. 清单里出现 `missingModules` 时让构建失败，避免打出缺模块的安装包。

待客户端确认：加载器读内置包时是否要求 zip/tar 形态，以及比较内置包和下载包新旧时是否读取 config 里的 `buildnum`、`maketime`。如果要求，脚本在第 2 步之后打包或补写字段，见第 5 节问题 4。

## 5. 需要客户端确认的问题

在[客户端需求](xiaomi-rn-client-requirements.md)已列问题的基础上，补充：

1. **鸿蒙包怎么构建**：鸿蒙端用的 RN 引擎版本（`SDKVersion`）是不是也是 725？yrn-cli 能不能直接输出 `bundle.abc`？产物的目录结构和 config 字段跟 Android 一致吗？
2. **字段名**：技术方案代码里比较的是 `maxCommonJSApiLevel`，但实际 common 包的 `com.config.json` 里字段名是 `commonApiLevel`。端侧实际读取的是哪一个？
3. **三端代码是否共用**：Android、iOS 的 Bundle Manager 和鸿蒙的结构是否一致？如果一致，第 3 节的改造可以三端按同一份设计实现。
4. **内置包的形态**：`RawLoader` 读取内置包时要求 zip/tar 还是散文件？比较内置包和下载包新旧时读取 config 里的哪些字段（`buildnum`、`maketime` 等）？决定 4.4 的预置脚本是否要再打包或补写字段，和客户端需求里的问题 2 一起答复即可。

## 6. 落地顺序

Forge 服务端已经就绪，客户端可以直接开始。

1. 客户端：3.1、3.2、3.3、3.4（不含补丁），完成后可以在测试包里跑通拉包、签名校验和切换。
2. 客户端：3.5–3.9，以及需求文档里 R5、R6 的调试菜单展示。
3. 联调：按[客户端需求](xiaomi-rn-client-requirements.md)的验收项逐条验证。
4. 客户端：3.4 的差分补丁。
5. 客户端：按 4.4 把测试构建 CI 的拉包脚本换成从 Forge 拉，测试环境不再依赖晴空塔。
6. 鸿蒙：第 5 节问题 1 确认后，再推进 4.2。

### 联调信息

- `forgeBaseUrl`：staging 为 `https://forge.stag.be.xiaomiev.com`，只能在内网访问。
- 联调用的应用：`appSlug` 为 `test-app`，环境编码 `staging`，模块 `common`（公共模块）和 `feature-module-1`（业务模块），两个模块都已全量发布，runtimeVersion `725-n1-m1`，构建已签名。2026-12-14 核对过。正式接入时换成业务自己的应用。
- 访问令牌：找 Forge 负责人在「访问令牌」页面生成，只写进测试构建。
- 签名公钥：应用详情的「签名」页可以看到每个密钥的 `keyId` 和公钥（base64 的 32 字节 Ed25519 公钥），客户端按 `keyId` 内置。`test-app` 当前的密钥是 `keyId` `cf272b16f545f98e`，公钥 `F/l5OHlxwfAHeZA0WD4VGf+Nq6ygIerOxG6F1CY1gMU=`。
- 接口的完整字段定义见 `docs/openapi.json`。
