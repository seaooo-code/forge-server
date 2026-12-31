# 客户端协议 v1

公开的 Android/iOS 参考实现位于 [`forge-example-rn-client`](https://github.com/seaooo-code/forge-example-rn-client)。完整的平台配置、Common/Feature 示例和验收流程见 [`forge-console/docs/public-rn-example.md`](https://github.com/seaooo-code/forge-console/blob/main/docs/public-rn-example.md)。协议文档定义服务端契约，参考客户端用于持续验证实现，不替代本文的兼容性约束。

状态：已实现（2026-12-14）。迁移文件 `migrations/000018_client_protocol.sql`、`migrations/000019_artifact_patches.sql`。

这份文档是客户端接入 Forge 的完整协议，客户端按它一次性实现。以后服务端再加能力，只要不改变这里约定的行为，客户端就不用再改。各项能力的服务端细节见文末链接。

## 1. 版本与兼容规则

- manifest 响应带 `protocolVersion`，当前为 `1`。
- **客户端必须忽略不认识的字段**，包括响应里新增的字段和新增的枚举值以外的字段。服务端以后新增字段不加版本号。
- 只有出现客户端必须理解才能正确使用的变化时，`protocolVersion` 才加一。客户端遇到比自己支持的更高的版本时，整组回退到内置包，并在调试菜单提示升级 App。
- 枚举字段出现不认识的值时，按每个字段说明的默认行为处理（第 4 节）。

## 2. 接口一览

都使用访问令牌鉴权：`Authorization: Bearer <令牌>`。令牌只内置在需要接入的构建里。

| 用途 | 接口 |
| --- | --- |
| 拉清单 | `GET /api/v1/artifacts/applications/{slug}/environments/{env}/manifest` |
| 下载文件和补丁 | 清单里每个文件和补丁的 `url`，不要自己拼 |
| 启动上报 | `POST /api/v1/artifacts/applications/{slug}/environments/{env}/launch-reports` |

## 3. 客户端上下文

拉清单和启动上报都带同一组客户端信息。拉清单放在查询参数里，启动上报放在请求体里。

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `platform` | 是 | `android`、`ios`、`harmonyos` |
| `runtimeVersion` | 是 | 原生能力版本，只做精确匹配。小米 RN 的拼法见 [客户端需求](xiaomi-rn-client-requirements.md) R2 |
| `channel` | 否 | 打进 App 的渠道编码，例如 `beta`；未注册的渠道按默认渠道 |
| `userId` | 否 | 登录账号，未登录不传。匹配提测单成员；比例灰度优先按它分桶 |
| `deviceId` | 建议 | 安装时生成并持久化的随机 ID（例如 UUID），卸载重装后变化即可，不要用 IMEI、广告 ID 等设备标识。没有 `userId` 时用它做比例灰度分桶和健康统计去重 |
| `appVersion` | 建议 | 原生 App 版本，例如 `5.10.0`。预留给以后按版本定向，现在只校验格式 |
| `osVersion` | 建议 | 系统版本，例如 `Android 14`。预留给以后按系统定向，现在只校验格式 |

长度上限：`userId`、`deviceId` 128 个字符，`appVersion`、`osVersion` 64 个字符，不能有控制字符。超长或格式不对时返回 400。

**分桶规则**：比例灰度按 `userId` 分桶；没有 `userId` 时按 `deviceId` 分桶；两者都没有时只拿全量。同一个用户（或设备）对同一条灰度的分桶结果固定，灰度比例调大时已经命中的用户保持命中。用户登录前后标识会从 `deviceId` 换成 `userId`，分桶结果可能变化，这是预期行为。

**提测单只认 `userId`**：测试同学把自己的账号加入提测单，`deviceId` 不会命中提测单。

## 4. 清单响应

```json
{
  "protocolVersion": 1,
  "application": { "id": "app-1", "name": "小米汽车", "slug": "micar" },
  "environment": { "id": "test", "name": "测试" },
  "platform": "android",
  "runtimeVersion": "725-n1-m24",
  "userId": "10001",
  "channel": "",
  "modules": [
    {
      "id": "claw",
      "name": "claw",
      "kind": "Feature",
      "source": "percentage",
      "updateMode": "next_launch",
      "releaseId": "28e76366-7b15-43e6-b00d-f9882fea10d0",
      "buildRecordId": "c4938f50-7fc8-4187-a322-412211b4f905",
      "signature": { "algorithm": "ed25519", "keyId": "3fa1c2d4e5b60718", "payload": "…", "signature": "…" },
      "files": [
        {
          "path": "index.android.bundle",
          "url": "https://…",
          "sizeBytes": 4194304,
          "sha256": "…",
          "digests": { "sha256": "…" },
          "patches": [
            { "baseSha256": "…", "url": "https://…", "sizeBytes": 81920, "sha256": "…", "algorithm": "bsdiff" }
          ]
        }
      ]
    }
  ],
  "missingModules": [{ "id": "home", "name": "home", "kind": "Feature", "reason": "no_release_for_runtime" }]
}
```

字段的完整定义以 `docs/openapi.json` 为准。客户端要用到的：

| 字段 | 客户端怎么用 |
| --- | --- |
| `modules[].buildRecordId` | 判断是否有新版本：和本地在用的不同就是新版本 |
| `modules[].updateMode` | 生效方式，见下表 |
| `modules[].signature` | 签名校验，见第 5 节 |
| `modules[].files[]` | 按 `path` 还原到模块目录；`sha256` 是完整性的唯一依据 |
| `modules[].files[].patches[]` | 差分补丁，见第 6 节；空数组表示没有补丁 |
| `modules[].releaseId` | 启动上报时原样带回；命中提测单时为空 |
| `modules[].source`、`testPlan`、`branch`、`commitSha` | 调试菜单展示 |
| `missingModules[]` | 没有可用包的模块，回退到内置包，调试菜单展示原因 |

**`updateMode`**

| 值 | 客户端行为 |
| --- | --- |
| `next_launch` | 后台下载、校验，下次冷启动生效，当前会话不受影响 |
| `immediate` | 下载、校验完成后立即重新加载 RN。用于提测和紧急修复 |
| 其他值 | 按 `next_launch` 处理 |

服务端规则：命中提测单的模块固定 `immediate`；发布在创建时选择，不选时取环境的默认生效方式（控制台「环境」里配置，新环境默认 `next_launch`）；回滚固定 `immediate`。

同一次清单里，Common 和 Feature 模块要一起生效：只要有一个模块是 `immediate`，这一组都立即生效；否则都等下次冷启动。不能出现 Common 已换新、Feature 还是旧的情况。

**条件请求**：响应带 `ETag`，客户端下次请求带上 `If-None-Match`，内容没变时返回 304，没有响应体。

**拉清单时机**：冷启动、回到前台、调试菜单「检查更新」。

## 5. 下载与校验（必做）

1. 文件按 `sha256` 做本地缓存。新清单里 `sha256` 没变的文件直接复用，不重复下载。
2. 需要下载的文件先看有没有可用补丁（第 6 节），没有就下载完整文件。
   - 下载接口支持单个 bytes 区间的 `Range` 请求（例如 `bytes=1048576-`），返回 206 和 `Content-Range`，下载中断时可以从断点继续。多区间请求按整文件返回。
   - 下载响应带 `Cache-Control: private, max-age=31536000, immutable`：地址里带构建 ID，内容不会变。
3. 每个文件写完后核对 `sha256`，不一致就判定这个模块失败。
4. **签名校验**：`signature` 不为 `null` 时，按 [包签名](artifact-signing.md) 第 5.1 节校验。客户端内置公钥，支持强制校验开关：打开时 `signature` 为 `null` 的模块同样当作校验失败。正式环境要打开强制校验。
5. 全部模块下载、校验通过后，整体切换（原子性）。任何一个模块失败，当前在用的包保持不变，并上报 `verify_failed` 或 `download_failed`（第 7 节）。

## 6. 差分补丁（建议做）

补丁只是省流量的手段：任何一步失败都退回下载完整文件，所以不做也完全不影响使用。

**服务端什么时候生成**：创建发布时，worker 为新构建生成相对同一模块、环境、运行时版本下最近 3 次发布用过的其他构建的补丁。只为 128 KiB 到 16 MiB 之间、内容有变化的文件生成；补丁超过目标文件一半大小的不下发。生成是异步的，发布后通常几十秒到几分钟内出现在清单里，期间客户端下载完整文件。提测单的构建不生成补丁。

**客户端怎么用**：对每个需要下载的文件：

1. 在本地找同一模块、同一 `path` 的当前文件，算出（或从缓存记录里取）它的 sha256。
2. 在 `patches[]` 里找 `baseSha256` 等于这个值的补丁。找不到就下载完整文件。
3. 下载补丁，核对补丁本身的 `sha256`。
4. `algorithm` 为 `bsdiff` 时，补丁是标准 BSDIFF40 格式（bzip2 压缩），直接用 bsdiff 4.x 的参考实现 `bspatch` 合成：`bspatch(本地文件, 补丁) → 新文件`。Android 和鸿蒙可以用 NDK 编译 C 版 bspatch，iOS 直接用 C 版。`algorithm` 不认识时下载完整文件。
5. 核对合成结果的 `sha256` 等于文件项的 `sha256`。不一致就丢弃，下载完整文件。

补丁的完整性由合成后的 `sha256` 保证，而文件的 `sha256` 在签名范围内，所以补丁本身不需要签名。

## 7. 启动上报（必做）

启动上报是发布健康判定、分阶段放量、异常灰度自动停用的数据来源。客户端不报，这些功能对线上用户都不生效。规则见 [发布健康](release-health.md) 第 3 节和第 8 节，这里列出必须做的部分：

1. 每个模块定义就绪点（建议：模块首屏组件挂载完成），到达后上报 `launched`。
2. 加载新包前写「待确认」标记，到达就绪点后清除；下次启动发现标记还在，回退到上一个包或内置包，并上报 `launch_failed`。
3. 校验失败上报 `verify_failed`，下载失败上报 `download_failed`。
4. 同一用户（或设备）、同一构建、同一结果一天最多上报一次。
5. 事件先在本地排队，下次启动或切到后台时批量上报，每次最多 50 条；失败下次再发，本地最多保留 200 条。

请求体里的客户端上下文和拉清单时一致（第 3 节）。用户去重按 `userId`，没有 `userId` 时按 `deviceId`。

## 8. 服务端实现位置

| 能力 | 位置 |
| --- | --- |
| 客户端上下文、生效方式 | `internal/domain/client_protocol.go` |
| 清单解析、分桶 | `internal/infra/postgres/artifact_repository.go`、`internal/service/artifact.go` |
| 发布的生效方式 | `release_records.update_mode`，环境默认值 `environments.default_update_mode` |
| 补丁任务排队 | 创建发布的事务里，`internal/infra/postgres/artifact_patch_repository.go` 的 `enqueueArtifactPatchJobs` |
| 补丁生成 | worker 进程里的 `internal/service/artifact_patch.go`，一个进程一次处理一个任务，失败最多重试 3 次 |
| 补丁存储 | 目标构建的存储里，`{artifactKey}/_patches/{文件路径}/{基线 sha256}.bsdiff` |
| 启动上报 | `internal/service/release_health.go` |

相关文档：[包签名](artifact-signing.md)、[发布健康](release-health.md)、[分阶段放量](release-rollouts.md)、[提测单](test-plans.md)、[渠道](channels.md)。
