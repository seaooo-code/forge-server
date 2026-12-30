# 审计日志

状态：已实现（2026-12-11）。迁移文件 `migrations/000017_audit_logs.sql`。

## 1. 记录范围

- 控制台的所有写操作（`POST`、`PUT`、`PATCH`、`DELETE`）都记录，成功和失败都记。没有权限（403）、参数错误（400）、冲突（409）也记，方便查谁试过什么。
- 登录、退出登录、切换租户和本地账号修改由处理函数单独记录。用户名与密码修改分别记为 `auth.local_username_update`、`auth.local_password_update`；同时修改时写两条记录。切换租户记在切换后的租户里；账号修改记在账号所属租户里。
- `forge-admin reset-local-password` 的应急密码重置记为 `auth.local_password_reset`，操作人显示为 `forge-admin`，目标账号放在资源字段中。审计记录不包含密码。
- 一个读操作也记：GitHub App 安装回调（`GET /code-sources/github/install/callback`，动作 `code_source.github_install`），它会把安装写进代码源。
- 不记录：
  - 只读的 `POST`：生成令牌预览（`/artifact-access-tokens/generate`）、适配器渲染预览、搜索飞书用户、测试存储连接。
  - 不需要控制台会话的接口：初始化（`/setup/*`）、登录流程本身的跳转、客户端拉包和启动上报、Git webhook、GitHub App manifest 回调。这些请求没有操作人。
  - 普通的 `GET`。

## 2. 实现

- 通用中间件 `auditWrites` 挂在需要会话的路由组上，处理完请求后写一条日志。动作名、资源类型、资源 ID 的取法登记在 `internal/server/http/audit.go` 的 `auditRoutes` 里，按「方法 + 路由模板」查。
- 资源 ID 从路径参数取（`param:id`），新建资源从响应里取（`response:build.id`）。应用下的子资源（渠道、通知、签名、健康策略）资源类型都记成 `application`，ID 是应用 slug，按应用就能查到全部变更。
- 测试 `TestAuditRoutesCoverWriteRoutes` 检查每个需要会话的写路由都已登记，登记的路由也都存在。新增写接口不登记，测试会失败。
- 写日志在响应之后同步进行，超时 5 秒，不跟随请求取消；写失败只打错误日志，不影响业务结果。

## 3. 记录内容

| 字段 | 说明 |
| --- | --- |
| 租户 | 操作时的当前租户 |
| 操作人 | 用户 ID 和名字 |
| 动作 | 例如 `release.create`、`storage.update`、`build.cancel` |
| 资源 | 资源类型和 ID |
| 请求 | 方法、实际路径、路由模板、路径参数、脱敏后的请求体 |
| 结果 | HTTP 状态码，小于 400 算成功 |
| 来源 | 请求 ID、IP、User-Agent |

请求体的处理：

- 只保存 JSON，其他格式不保存内容。
- 超过 16 KB 只记 `{"_truncated": true, "bytes": N}`。
- 字段名（不分大小写）包含 `secret`、`token`、`password`、`privatekey`、`private_key`、`webhook`、`credential`、`apikey`、`api_key`、`cipher`、`pem` 的，非空字符串和对象替换成 `******`；空字符串、布尔值和数字保留，能看出「清空了密钥」这类操作。
- 同一层有 `isSecret: true` 时，`value` 也替换，覆盖构建变量里的密文变量。
- 不记录变更前后的差异，只记请求本身。
- 角色相关写操作的资源类型是 `role`、`role_binding`、`role_request`，见 `docs/permissions.md`。

## 4. 查询

- 接口：`GET /api/v1/audit-logs`，筛选参数 `action`、`resourceType`、`resourceId`、`actorUserId`、`result`（`success` / `failure`），分页 `page`、`pageSize`。最新的在前。
- 详情：`GET /api/v1/audit-logs/:id`。
- 权限 `audit:view`：超级管理员、租户管理员、审计员。审计员只有这一项权限。只能看当前租户的日志。
- 控制台入口：平台 → 审计日志。

## 5. 保留

保留 365 天。API 进程启动时和之后每 24 小时删除一次过期日志。多实例会各自执行，删除是幂等的。

## 6. 数据

表 `audit_logs`，`tenant_id` 不加外键，租户删除后日志仍保留。索引：

- `(tenant_id, created_at desc, id desc)`：列表。
- `(tenant_id, resource_type, resource_id, created_at desc)`：按资源查。
- `(tenant_id, actor_user_id, created_at desc)`：按操作人查。
- `(created_at)`：过期清理。
