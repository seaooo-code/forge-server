-- 审计日志，设计见 docs/audit-logs.md。
-- 所有语句可重复执行。只新增表，旧版本进程不读写它。

create table if not exists audit_logs (
    id bigserial primary key,
    -- 操作发生时会话所在的租户，日志按它隔离。不加外键：租户删除后日志仍要保留。
    tenant_id text not null,
    -- 操作人和姓名快照，用户删除或改名后仍能看到当时是谁。
    actor_user_id text not null default '',
    actor_name text not null default '',
    action text not null,
    resource_type text not null default '',
    resource_id text not null default '',
    method text not null,
    path text not null,
    route text not null default '',
    params jsonb not null default '{}'::jsonb,
    -- 请求体，敏感字段已脱敏；不是 JSON 或太大时为 null。
    request jsonb,
    status integer not null,
    request_id text not null default '',
    ip text not null default '',
    user_agent text not null default '',
    created_at timestamptz not null default now()
);

create index if not exists idx_audit_logs_tenant_time
    on audit_logs(tenant_id, created_at desc, id desc);
create index if not exists idx_audit_logs_tenant_resource
    on audit_logs(tenant_id, resource_type, resource_id, created_at desc);
create index if not exists idx_audit_logs_tenant_actor
    on audit_logs(tenant_id, actor_user_id, created_at desc);
create index if not exists idx_audit_logs_created_at
    on audit_logs(created_at);
