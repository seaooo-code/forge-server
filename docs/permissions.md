# 角色与权限

状态：已实现（2026-12-17）。迁移文件 `migrations/000020_roles.sql`。

取代旧的两套写死枚举（租户级 `user_roles`、应用级 `application_members`）。项目处于前期阶段，不保留旧表、旧接口和旧字段。

## 1. 模型

- **权限**：最小授权单位，例如 `release:create`。权限清单写在代码里（`domain.PermissionCatalog`），界面不能增删权限，只能组合。
- **角色**：权限的集合，分两种范围：
  - 租户级角色：在当前租户内生效。可以包含租户权限和应用权限，其中应用权限对租户内**所有应用**生效。
  - 应用级角色：只在被授予的那个应用内生效，只能包含应用权限。
- **内置角色**：见第 3 节。权限由代码定义，跟随版本更新，不能编辑、删除。
- **自定义角色**：租户管理员在租户内新建，选择范围和权限。范围建好后不能改。
- **授权（role binding）**：「用户 + 角色 + 应用（仅应用级）+ 有效期」。一个用户可以有多个租户级角色，在一个应用里也可以有多个应用级角色，实际权限是并集。
- **超级管理员（SuperAdmin）**：平台级身份，不属于任何租户的角色体系，存放在 `platform_admins`。在任意租户拥有全部权限，并且独有 `tenant:manage`（管理租户）。

## 2. 权限清单

### 2.1 租户权限（只能放进租户级角色）

| 权限 | 说明 |
| --- | --- |
| `application:create` | 新建应用 |
| `environment:manage` | 新增、编辑环境，包括「受保护环境」标记 |
| `storage:manage` | 管理存储配置 |
| `code_source:manage` | 管理代码源连接、GitHub App |
| `build_adapter:manage` | 新增、编辑、停用构建适配器 |
| `access_token:manage` | 管理制品访问令牌 |
| `audit:view` | 查看审计日志 |
| `role:manage` | 管理自定义角色；授予、收回租户级角色；审批租户级角色申请 |

### 2.2 应用权限（两种角色都能放）

| 权限 | 说明 |
| --- | --- |
| `application:update` | 编辑应用、发布渠道、通知通道、签名、发布健康策略 |
| `application:status` | 启用、停用应用 |
| `application:delete` | 删除应用 |
| `application:member:manage` | 授予、收回该应用的应用级角色；审批该应用的角色申请 |
| `module:create` / `module:update` / `module:delete` | 管理模块和构建变量 |
| `build:create` | 发起、取消、重试构建；查看分支 |
| `release:create` | 发布、调整灰度比例、暂停 / 继续 / 推进放量 |
| `release:rollback` | 停用发布、回滚 |
| `release:protected` | 在受保护环境执行上面两类操作，必须和对应权限同时具备 |
| `test_plan:manage` | 新建、编辑、关闭提测单，管理条目和成员 |

### 2.3 派生规则（不是独立权限）

- 读取、选用代码源连接（选仓库、看 webhook 配置）：具备 `code_source:manage`，或在任一应用具备 `module:create` / `module:update`。
- 读取、预览、选用构建适配器：具备 `build_adapter:manage`，或在任一应用具备 `module:create` / `module:update`。
- 查询类接口（列表、详情、日志、发布记录）：租户内登录用户都可以读，不做权限控制。
- 加入、退出提测单（用自己的测试账号）：不需要权限，见 `docs/test-plans.md`。

### 2.4 受保护环境

环境新增 `protected` 标记。对受保护环境里的构建、发布执行 `release:create` 或 `release:rollback` 时，还要求 `release:protected`。

- 迁移把所有已有环境标为受保护，保持升级前的行为：只有负责人、发布、发布管理员能发布。测试环境需要管理员手动取消保护，之后开发、测试同学可以自己发布。
- 新建环境默认受保护。

## 3. 内置角色

| 键 | 名称 | 范围 | 权限 |
| --- | --- | --- | --- |
| `TenantAdmin` | 租户管理员 | 租户 | 全部租户权限；除 `release:*` 外的全部应用权限 |
| `ReleaseAdmin` | 发布管理员 | 租户 | `build:create`、`release:create`、`release:rollback`、`release:protected` |
| `Auditor` | 审计员 | 租户 | `audit:view` |
| `Owner` | 负责人 | 应用 | 除 `application:delete` 外的全部应用权限 |
| `Developer` | 开发 | 应用 | `build:create`、`test_plan:manage`、`release:create`、`release:rollback` |
| `QA` | 测试 | 应用 | 同开发 |
| `Release` | 发布 | 应用 | `release:create`、`release:rollback`、`release:protected` |

- 租户管理员默认没有发布权限（职责分离）；需要时按第 5 节申请，由他人审批。
- 开发、测试只能在非受保护环境发布。
- 应用的「负责人」字段（`applications.owner_user_id`）只是展示和通知用的联系人，不授予权限；新建应用时会给负责人授予一条 `Owner` 角色。

## 4. 授权规则

- 授予、收回租户级角色需要 `role:manage`；授予、收回某个应用的应用级角色需要该应用的 `application:member:manage`。
- 不能给自己授权，也不能审批自己的申请；可以收回自己的角色。
- 同一个「用户 + 角色 + 应用」只有一条授权；重复授予会更新有效期和授权人。
- 有效期：永久，或从授予时起若干天（1–365）。到期后在鉴权查询时自动失效（`expires_at > now()`），不需要定时任务；界面上显示为已过期，可以删除或重新授予。
- 每个应用至少保留一条永久的 `Owner` 授权，最后一条不能收回。
- 自定义角色有授权或待审批申请时不能删除，需先收回。编辑权限立即对所有持有人生效。
- 用户只能被授予本租户的角色；SuperAdmin 进入其他租户时，也只能给该租户的用户授权。

## 5. 申请与审批

- 任何登录用户都可以申请角色：选择角色（应用级角色还要选应用）、填写理由、选择期限（7 / 30 / 90 天或永久）。
- 已经拥有永久授权、或已有同一角色的待审批申请时，不能再申请。
- 审批人：
  - 应用级角色：该应用具备 `application:member:manage` 的人（负责人、租户管理员）。
  - 租户级角色：具备 `role:manage` 的人（租户管理员）。
  - SuperAdmin 总能审批。租户里没有其他审批人时（例如第一个租户管理员），申请由 SuperAdmin 处理。
- 审批通过：在同一个事务里创建或更新授权，有效期从审批时刻开始算，授权来源记为 `request`。
- 驳回需要填写原因；申请人可以撤回待审批的申请。
- 角色被删除、应用被删除时，相关申请随之删除。
- 控制台入口：「权限申请」页面，分「我的申请」「待我审批」，侧栏显示待审批数。
- 飞书通知：应用级申请提交时，应用下订阅了 `role_request.created` 的群机器人通道收到消息并 @ 应用负责人，见 [notifications.md](notifications.md)。审批结果通知申请人还没做（见第 9 节）。

## 6. 初始化

- 平台还没有 SuperAdmin 时，第一个登录的用户成为 SuperAdmin（`platform_admins`），与初始化页面的说明一致。
- **不再**自动把新租户第一个登录的用户设为租户管理员：同一个飞书组织里谁先登录谁就是管理员，风险太大。新租户由 SuperAdmin 切换进入后，在「角色与权限」里给用户授予租户管理员；用户也可以申请，SuperAdmin 审批。

## 7. 会话

`GET /auth/session` 返回：

- `platformAdmin`：是否 SuperAdmin。
- `roles`：当前租户内的租户级授权（键、名称、到期时间），用于展示。
- `permissions`：当前租户内生效的租户级权限（含租户级角色里的应用权限）。SuperAdmin 返回全部权限。
- `applicationPermissions`：`{ 应用 ID: 权限列表 }`，只包含应用级授权带来的权限。

前端判断某个应用上的权限：`platformAdmin || permissions 包含 || applicationPermissions[应用] 包含`。受保护环境再叠加 `release:protected`。后端是唯一的权限来源，前端只用这些数据决定按钮是否显示。

## 8. 接口

| 方法 | 路径 | 权限 |
| --- | --- | --- |
| GET | `/permissions` | 登录即可，返回权限清单 |
| GET | `/roles` | 登录即可，返回内置和自定义角色 |
| POST | `/roles` | `role:manage` |
| PATCH | `/roles/:key` | `role:manage`，仅自定义角色 |
| DELETE | `/roles/:key` | `role:manage`，仅自定义角色 |
| GET | `/role-bindings?applicationId=` | 登录即可；不带 `applicationId` 列租户级授权 |
| POST | `/role-bindings` | 见第 4 节 |
| DELETE | `/role-bindings/:id` | 见第 4 节 |
| GET | `/role-requests?view=mine\|review&status=` | 登录即可；`review` 只返回当前用户能审批的 |
| POST | `/role-requests` | 登录即可 |
| POST | `/role-requests/:id/approve` | 能审批该申请 |
| POST | `/role-requests/:id/reject` | 能审批该申请 |
| POST | `/role-requests/:id/cancel` | 申请人本人 |

删除的旧接口：`/applications/:slug/members*`。应用详情里的 `members` 改为该应用的授权列表，`capabilities` 删除。

## 9. 后续

- 飞书通知：审批结果通知申请人（需要应用机器人私聊）；租户级申请通知租户管理员（应用群机器人不适用）。
- 审批接入飞书原生审批：作为审批适配器，见 [[forge-compat-as-adapters]] 的思路。
- CLI / CI 发布的服务账号：以范围令牌（应用 + 环境 + 权限）实现，复用本文的权限清单。

## 10. 数据

- `platform_admins(user_id, created_by_user_id, created_at)`。
- `custom_roles(id, tenant_id, name, description, scope, permissions text[], ...)`，租户内名称唯一。自定义角色的键就是 `id`（`role-` 前缀），内置角色的键是固定英文名，两者不会冲突。
- `role_bindings(id, tenant_id, user_id, role_key, application_id, expires_at, source, request_id, granted_by_user_id, ...)`。唯一约束 `(user_id, role_key, coalesce(application_id, ''))`。`source` 取值 `direct`、`request`、`bootstrap`、`migration`。
- `role_requests(id, tenant_id, requester_user_id, role_key, application_id, reason, duration_days, status, reviewer_user_id, review_comment, reviewed_at, ...)`。同一用户、角色、应用只能有一条 `pending`（部分唯一索引）。
- `environments.protected boolean not null default true`。
- 迁移：`user_roles` 的 SuperAdmin 转入 `platform_admins`，其余转入 `role_bindings`（来源 `migration`）；`application_members` 转入 `role_bindings`；然后删除两张旧表。部署期间旧实例读旧表会报错，属于短暂重叠。
