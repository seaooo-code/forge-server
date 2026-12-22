# 构建控制：取消、重试、按分支串行

状态：已实现（2026-12-09）。迁移文件 `migrations/000015_build_control.sql`。

## 1. 取消

- 接口：`POST /api/v1/builds/:id/cancel`，需要该模块的 `build:create` 权限。
- 只能取消 `pending`、`running` 的构建，已结束的返回 409 `build not cancelable`。
- 取消立即生效：构建状态改为 `canceled`，记下完成时间，`error_message` 写成「已由 <操作人> 取消」。界面马上看到已取消。
- 正在执行的构建由 worker 停下来。worker 每 10 秒续一次租约（租约时长的 1/3 更短时按 1/3），续租时发现构建已取消，就取消构建上下文：
  - `gitlab_ci` 构建：取消远端 pipeline，构建日志里记一行「构建已取消，已取消 pipeline #N」。
  - Dockerfile、适配器构建：结束 docker 进程。
  - 取消后 worker 不再写回任何结果。执行恰好在取消前结束、写回成功时，以先写入的为准。
- 取消时 worker 已经挂掉的构建：状态照样改为已取消，没人再领取它。远端 pipeline 不会被取消，会自己跑完，结果没人取回。

## 2. 重试

- 接口：`POST /api/v1/builds/:id/retry`，需要该模块的 `build:create` 权限，返回新构建（201）。
- 只能重试 `failed`、`canceled` 的构建，其他返回 409 `build not retryable`。
- 重试新建一条构建：同模块、同环境、同分支，取分支当前最新提交，触发方式为手动，创建人为操作人。GitLab 只能按分支触发 pipeline，所以不固定原构建的提交。
- 新构建记录 `retry_of_build_id`，接口返回 `retryOfBuildId` 和 `retryOfBuildNumber`，界面显示「重试自 #N」。
- 新构建按环境当前绑定的存储配置、模块当前的配置执行，依赖构建也重新解析。环境换了存储、依赖重新发布后，重试就能用上新的。

## 3. 同模块、同环境、同分支串行

同一模块在同一环境、同一分支上的构建一次只执行一个，后来的排队，按排队顺序执行。不同分支之间、不同环境之间互不影响。全局并发仍由 worker 的 `FORGE_WORKER_CONCURRENCY` 和实例数控制。

worker 领取构建时多一个条件：同一模块、环境、分支下没有租约有效的执行中构建，也没有排在它前面、还没结束的构建（`pending`，或租约已过期等待接管的 `running`）。按 `(queued_at, created_at, id)` 比较先后。

多个 worker 同时领取时不会并发执行同一分支：worker A 锁住并领取第一个构建，还没提交时，worker B 看到第一个构建仍是 `pending`、排在前面，跳过第二个；A 提交后，B 看到它在执行，同样跳过。

排在同分支前一个构建后面的构建不计入 `forge_build_queue_waiting` 和 `forge_build_queue_oldest_wait_seconds`，这两个指标只统计 worker 现在就能领取的构建，避免按排队时长扩容时多扩出领不到构建的 worker。


### 3.1 跳过被取代的推送（2026-12-22）

同分支连续推送时，排队中、还没开始执行的旧 webhook 构建会被更新的推送取代：worker 每次领取构建前，把这些构建标为「已取消」，说明是「同分支有更新的推送，已跳过这次构建，改为构建最新提交」。

- 只处理 webhook 触发的构建；手动构建是用户明确要求的，照常排队执行。
- 已经在执行的构建不受影响，跑完为止。
- 实现见 `internal/infra/postgres/build_repository.go` 的 `cancelSupersededWebhookBuilds`。

## 4. 依赖产物不存在时的报错

Feature 模块构建依赖的 Common 构建产物不在存储里时（产物被清理，或环境换了存储配置），报错改为「依赖构建 #N：产物已不在存储里……请重新构建并发布所属 Common 模块」，不再提示存储没有公开访问地址。

## 5. 数据

- `build_records.status` 增加 `canceled`。
- `build_records.retry_of_build_id`：重试来源构建，来源被删除时置空。
- 索引 `idx_build_records_active_branch`：`(module_id, environment_id, branch, queued_at)`，只包含 `pending`、`running` 的构建，供领取时的串行判断使用。

迁移只加约束取值、加列和加索引，旧版本进程不受影响，推送部署时新旧实例可以并存。
