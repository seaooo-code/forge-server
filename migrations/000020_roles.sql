-- 角色与权限，设计见 docs/permissions.md。
-- 新表都可以重复创建；旧表 user_roles、application_members 的数据转换只在旧表还存在时执行，之后删除旧表。
-- 部署期间旧实例读旧表会报错，属于短暂重叠。

create table if not exists platform_admins (
    user_id text primary key references users(id) on delete cascade,
    created_by_user_id text references users(id) on delete set null,
    created_at timestamptz not null default now()
);

create table if not exists custom_roles (
    -- 自定义角色的键，role- 前缀，和内置角色的英文键不会冲突。
    id text primary key,
    tenant_id text not null references tenants(id) on delete cascade,
    name text not null,
    description text not null default '',
    scope text not null check (scope in ('tenant', 'application')),
    permissions text[] not null default '{}',
    created_by_user_id text references users(id) on delete set null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    unique (tenant_id, name)
);

create table if not exists role_requests (
    id text primary key,
    tenant_id text not null references tenants(id) on delete cascade,
    requester_user_id text not null,
    -- 内置角色键或 custom_roles.id；自定义角色删除前要求没有待审批申请。
    role_key text not null,
    application_id text references applications(id) on delete cascade,
    reason text not null,
    -- null 表示永久。
    duration_days integer check (duration_days is null or duration_days between 1 and 365),
    status text not null check (status in ('pending', 'approved', 'rejected', 'canceled')),
    reviewer_user_id text references users(id) on delete set null,
    review_comment text not null default '',
    reviewed_at timestamptz,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    foreign key (tenant_id, requester_user_id) references users(tenant_id, id) on delete cascade
);

create unique index if not exists idx_role_requests_pending
    on role_requests(requester_user_id, role_key, coalesce(application_id, ''))
    where status = 'pending';
create index if not exists idx_role_requests_tenant_status
    on role_requests(tenant_id, status, created_at desc);

create table if not exists role_bindings (
    id text primary key,
    tenant_id text not null references tenants(id) on delete cascade,
    user_id text not null,
    role_key text not null,
    -- 为空表示租户级授权。
    application_id text references applications(id) on delete cascade,
    -- 为空表示永久。
    expires_at timestamptz,
    source text not null check (source in ('direct', 'request', 'bootstrap', 'migration')),
    request_id text references role_requests(id) on delete set null,
    granted_by_user_id text references users(id) on delete set null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    foreign key (tenant_id, user_id) references users(tenant_id, id) on delete cascade
);

create unique index if not exists idx_role_bindings_unique
    on role_bindings(user_id, role_key, coalesce(application_id, ''));
create index if not exists idx_role_bindings_tenant_application
    on role_bindings(tenant_id, application_id);
create index if not exists idx_role_bindings_role
    on role_bindings(tenant_id, role_key);

-- 受保护环境：已有环境全部标为受保护，保持升级前只有负责人、发布、发布管理员能发布的行为。
alter table environments add column if not exists protected boolean not null default true;

do $$
begin
    if to_regclass('public.user_roles') is not null then
        insert into platform_admins (user_id, created_by_user_id, created_at)
        select user_id, created_by_user_id, created_at
        from user_roles
        where role = 'SuperAdmin'
        on conflict (user_id) do nothing;

        insert into role_bindings (id, tenant_id, user_id, role_key, source, granted_by_user_id, created_at, updated_at)
        select
            'rb-' || md5(r.user_id || ':' || r.role),
            u.tenant_id,
            r.user_id,
            r.role,
            'migration',
            r.created_by_user_id,
            r.created_at,
            r.created_at
        from user_roles r
        join users u on u.id = r.user_id
        where r.role in ('TenantAdmin', 'ReleaseAdmin', 'Auditor')
        on conflict do nothing;

        drop table user_roles;
    end if;

    if to_regclass('public.application_members') is not null then
        insert into role_bindings (id, tenant_id, user_id, role_key, application_id, source, created_at, updated_at)
        select
            'rb-' || md5(m.user_id || ':' || m.role || ':' || m.application_id),
            a.tenant_id,
            m.user_id,
            m.role,
            m.application_id,
            'migration',
            m.created_at,
            m.updated_at
        from application_members m
        join applications a on a.id = m.application_id
        join users u on u.id = m.user_id and u.tenant_id = a.tenant_id
        on conflict do nothing;

        drop table application_members;
    end if;
end $$;
