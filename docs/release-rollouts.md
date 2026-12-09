# 分阶段自动放量

状态：已实现（2026-12-09）。迁移文件 `migrations/000016_release_rollouts.sql`。依赖发布健康判定，见 [release-health.md](release-health.md)。

## 1. 目标

比例灰度按计划逐步加大比例，例如 1% → 10% → 50%。每一步观察一段时间，健康判定确认健康后才进入下一步；出问题时由健康判定自动停用（策略开启 `auto_stop_gray` 时）。走完最后一步后停在最后的比例，由人确认后转全量。

## 2. 放量计划

创建比例灰度时可以附带放量计划：

- `steps`：每一步的比例，2 到 10 个，严格递增，取值 1 到 99。第一步就是灰度创建时的比例，请求里的 `grayPercentage` 必须等于 `steps[0]`。
- `intervalMinutes`：每一步至少观察多久，5 到 1440 分钟。

计划只能在创建灰度时附带，创建后不能修改步骤；要换计划就重新发布一次灰度。

## 3. 状态

| 状态 | 含义 |
| --- | --- |
| `running` | 在当前比例观察中，到 `nextStepAt` 后检查健康 |
| `waiting` | 观察时间已到，但还不能确认健康，停在当前比例，每分钟重新检查一次。`reason` 说明原因 |
| `paused` | 人工暂停，或有人手动改了灰度比例，不再自动推进 |
| `completed` | 已走到最后一步，停在最后的比例，等人工转全量 |
| `ended` | 灰度已不再生效（被停用、被新的全量发布结束、已转全量），计划结束 |

`waiting` 的原因：

| reason | 含义 |
| --- | --- |
| `policy_disabled` | 这个应用、环境没有开启发布健康策略，没有判定就不推进 |
| `no_reports` | 没有收到客户端上报 |
| `insufficient_data` | 上报的用户数没达到策略的最少用户数 |
| `unhealthy` | 判定为不健康，但策略没有开启自动停用（开启时灰度会被停用，计划随之结束） |

确认健康之前一律不推进，没接入上报的应用等于没有自动放量。可以手动「进入下一步」跳过检查。

## 4. 推进

API 进程里每分钟检查一次到期的计划（`running` 且到了 `nextStepAt`，或 `waiting`）。多实例时用 advisory lock 保证只有一个实例在检查。对每个计划：

1. 灰度已不是生效中的比例灰度：标为 `ended`。
2. 现场计算健康状态（与 `GET /releases/:id/health` 相同）。策略开启且状态为 `healthy` 时进入下一步；否则标为 `waiting` 并记下原因。
3. 进入下一步：在一个事务里把灰度比例改为下一步的值，写一条 `gray_percentage_updated` 操作记录（detail 带 `rollout: true`，操作人为系统），`currentStep` 加 1，`nextStepAt` 设为当前时间加 `intervalMinutes`。到达最后一步时标为 `completed`。

推进用 `currentStep` 做归属校验：同一时间有人手动推进或改了比例，这一次推进作废。

状态变为 `waiting`、`completed` 时各写一条操作记录（`rollout_waiting`、`rollout_completed`），同一原因不重复写。

## 5. 人工操作

需要 `release:create` 权限，与调整灰度比例相同。

- `POST /api/v1/releases/:id/rollout/pause`：暂停，`running`、`waiting` 可以暂停。
- `POST /api/v1/releases/:id/rollout/resume`：恢复为 `running`，`nextStepAt` 已过时下一分钟就检查。只有 `paused` 可以恢复。
- `POST /api/v1/releases/:id/rollout/advance`：立即进入下一步，不检查健康。`running`、`waiting`、`paused` 都可以，已在最后一步时返回 409。推进后状态为 `running`（或到达最后一步时为 `completed`），并重新计时。

手动调整灰度比例（`PATCH /releases/:id/gray-percentage`）时，进行中的计划自动暂停，原因记为 `manual`，避免和人抢着改比例；改成 100（转全量）时计划结束。

## 6. 接口

- 创建发布的请求增加可选的 `rollout: {steps, intervalMinutes}`，只能用于比例灰度。
- 发布列表和详情增加 `rollout`，没有计划时为 null：`steps`、`intervalMinutes`、`currentStep`（从 0 开始）、`status`、`reason`、`nextStepAt`、`updatedAt`。

## 7. 数据

`release_rollouts`：`release_id`（主键，随发布删除）、`steps`、`interval_minutes`、`current_step`、`status`、`reason`、`next_step_at`、`created_at`、`updated_at`。按 `next_step_at` 建部分索引，只包含 `running`、`waiting`。

迁移只加新表，旧版本进程不读写它，推送部署时新旧实例可以并存。旧实例在重叠期间改灰度比例不会暂停计划，影响只有几分钟。

## 8. 以后

- 定时发布：到指定时间再开始第一步。
- 放量计划的飞书通知（进入等待、走完计划）。
- 按渠道或运行时版本复用的计划模板。
