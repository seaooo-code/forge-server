# 通知：飞书群机器人告警（第一期）

状态：第一期已实现（2026-12-07）。第二期的内容见第 8 节。

## 1. 目标

发布健康判定出现问题时，把消息发到团队的飞书群，让负责人及时知道。第一期只做两类事件：

- `release.health_unhealthy`：健康判定从其他状态变为 `unhealthy`（见 [release-health.md](release-health.md)）。
- `release.auto_deactivated`：比例灰度因不健康被自动停用。
- `role_request.created`（2026-12-22 新增）：有人申请这个应用的应用级角色。消息写明申请人、角色、期限和理由，@ 应用负责人，附「去审批」链接（`/access-requests`）。租户级角色的申请没有所属应用，不发。规则见 [permissions.md](permissions.md) 第 5 节。

第一期只支持飞书群自定义机器人（Webhook）。选型依据是：告警的接收人是团队，发到群里就够；群机器人不需要申请应用权限，也不需要维护访问令牌。应用机器人能私聊，但每个租户都要配应用权限，留到需要私聊时再加。

## 2. 配置

通知通道按应用配置，归属应用所在的租户，和其他配置一样完全隔离。

- 字段：名称、类型（第一期只有 `feishu_bot`）、Webhook 地址、可选的签名密钥、订阅的事件、启用状态。
- Webhook 地址只允许 `https://open.feishu.cn/open-apis/bot/v2/hook/<token>`。地址本身就是凭证，和签名密钥一样用 secretbox 加密存库，接口只返回末 6 位的预览。
- 查看通道和投递记录与查看应用详情一样，当前租户里登录的人都可以看。新建、修改、删除和测试发送需要 `application:update` 权限，即应用 Owner、TenantAdmin 或 SuperAdmin。
- 控制台提供「测试发送」，同步发送一条示例消息，返回飞书的错误信息，方便排查地址和签名。测试消息会 @ 发起测试的人，用来确认 @ 能生效；链接指向当前应用。操作人在该租户的飞书应用下没有身份时（例如 SuperAdmin 进入其他租户）不带 @，界面会提示。

## 3. 投递流程

投递记录在发布事件所在事务的 savepoint 里写入，进程中途挂掉不会丢通知。

**通知不能拖垮自动停用。** 写投递记录失败时只回滚到 savepoint，事件和停用照常提交，调用方记一条错误日志后继续。原因是健康判定会先保存 `unhealthy` 状态，再写事件、停用灰度：如果因为通知失败让停用回滚，下一次判定看到状态已经是 `unhealthy`，就不会再尝试停用，这条有问题的灰度会一直生效。代价是极少数情况下事件有了但没有通知，日志里有记录。

1. 健康判定写 `health_unhealthy` 事件，或者自动停用写 `deactivated` 事件（`auto: true`）时，按应用找到订阅了该事件且启用中的通道，为每个通道插入一条 `notification_deliveries`（`pending`）。同一个事件对同一个通道只插入一次（唯一约束）。
2. 后台 dispatcher 每 10 秒领取最多 5 条到期的投递（`for update skip locked`，多个 API 实例不会重复领取）。领取时标为 `sending`，`attempts` 加 1，并设置 2 分钟的租约。单条发送超时 10 秒，一批最坏 50 秒，远小于租约。
3. 发送前检查剩余租约，不够一次发送超时就不发，等租约过期后重新领取，避免发出去之后租约已被别的实例接管。
4. 写回结果（成功、重试、失败）都带上领取时的 `attempts` 和 `status = 'sending'` 做归属校验。租约过期被别的实例重新领取后，`attempts` 已经变了，旧实例的写回作废，以新的那次为准。
5. 发送成功标为 `sent`。失败时按退避时间重新排期：1 分钟、5 分钟、15 分钟、1 小时、3 小时，共 6 次，超过后标为 `failed`，并保留 `last_error`。
6. 进程在发送后、写回前挂掉时，租约到期后其他实例会重新发送。所以仍是至少一次投递，群里可能偶尔收到重复消息。

投递记录里保存的是事件的快照（应用、模块、环境、运行时版本、失败率、阈值、基线等），消息内容在发送时渲染。@ 负责人在发送时查询，这样负责人的身份变化不影响历史记录。

## 4. 消息内容

使用富文本（`post`）消息，每条包含：

- 标题：`发布健康告警` 或 `灰度已自动停用`。
- 应用、模块、环境、运行时版本、构建号。
- 启动失败率、失败用户数和上报用户数、阈值、基线。
- 处理说明，按事件和发布类型区分，不让用户去手动停用一条马上会被自动停掉的灰度：
  - 比例灰度、会被自动停用：说明系统会自动停用，停用后另发一条。
  - 比例灰度、没开自动停用：建议查看发布详情，必要时手动停用。
  - 全量：只标记不自动处理，建议必要时回滚到上一个全量版本。
  - 已自动停用：命中灰度的用户回到全量版本，修复后重新发布。
  是否会自动停用由健康判定写进事件详情的 `autoStop`。
- 控制台链接（需要配置 `FORGE_CONSOLE_URL`，没配置时不显示链接）。
- @ 模块负责人。负责人的 open_id 取自他在该租户飞书应用下的身份（`user_identities` 中 `issuer` 是租户的 App ID）。找不到时不 @。

@ 的写法是 `{"tag":"at","user_id":"<open_id>"}`，只有群里的成员才会真正被 @。

飞书文档没说明群机器人的 Open ID 要取自哪个应用（open_id 按应用隔离）。2026-12-07 实测：在同一飞书企业的群里，用租户登录应用下的 open_id 能正常 @ 到人。群建在其他飞书企业时 @ 不生效，因为那里的用户在我们的登录应用下没有身份。

## 5. 数据

- `notification_channels`：id、tenant_id、application_id、类型、名称、加密后的 Webhook、预览、加密后的签名密钥、订阅的事件数组、启用状态、创建人、时间戳。与应用的外键是 `(tenant_id, application_id)` 组合外键。
- `notification_deliveries`：id、channel_id、release_event_id、role_request_id、事件类型、快照、状态、尝试次数、下次尝试时间、最后错误、时间戳。release_event_id 和 role_request_id 恰好有一个非空；`(channel_id, release_event_id)` 唯一，`(channel_id, role_request_id)` 在非空时唯一。
- 角色申请的投递在写入申请的同一个事务里入队，用 savepoint 隔离：入队失败只记日志，申请照常提交。

迁移文件 `migrations/000013_notifications.sql`、`migrations/000022_role_request_notifications.sql`。

## 6. 接口

- `GET /api/v1/applications/:slug/notification-channels`
- `POST /api/v1/applications/:slug/notification-channels`
- `PATCH /api/v1/applications/:slug/notification-channels/:id`（名称、事件、启用状态；Webhook 和密钥留空表示沿用）
- `DELETE /api/v1/applications/:slug/notification-channels/:id`
- `POST /api/v1/applications/:slug/notification-channels/:id/test`：同步发送测试消息，返回 `{"mentioned": bool}`，表示是否 @ 了操作人
- `GET /api/v1/applications/:slug/notification-channels/:id/deliveries`：最近 20 条投递记录

## 7. 配置项

- `FORGE_CONSOLE_URL`：控制台的外部地址，用于消息里的链接。可选。

## 8. 第二期（未做）

- Sentry 崩溃率适配器作为第二个指标来源（见 [release-health.md](release-health.md) 第 10 节）。
- 邮件通道，以及应用机器人（私聊负责人）。通道类型扩展不需要改投递流程。
- 更多事件：人工停用、全量发布、构建失败。
- 投递记录的筛选和手动重试。第一期界面只展示每个通道最近 20 条投递。
