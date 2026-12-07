-- 通知：应用的通知通道和投递记录，设计见 docs/notifications.md。
-- 所有语句可重复执行。只新增表，旧版本进程不读写它们。

-- 应用的通知通道，归属租户。webhook_encrypted 和 secret_encrypted 为 secretbox 密文，接口只返回 webhook_preview。
create table if not exists notification_channels (
    id text primary key,
    tenant_id text not null references tenants(id) on delete restrict,
    application_id text not null,
    type text not null check (type in ('feishu_bot')),
    name text not null check (name <> ''),
    webhook_encrypted text not null,
    webhook_preview text not null,
    secret_encrypted text not null default '',
    events text[] not null default '{}',
    enabled boolean not null default true,
    created_by_user_id text references users(id) on delete set null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    foreign key (tenant_id, application_id) references applications(tenant_id, id) on delete cascade
);

create index if not exists idx_notification_channels_application
    on notification_channels(application_id);

-- 每个事件、每个通道一条投递记录。事件和投递在同一事务写入，事件存在就一定有投递。
create table if not exists notification_deliveries (
    id bigserial primary key,
    channel_id text not null references notification_channels(id) on delete cascade,
    release_event_id bigint not null references release_events(id) on delete cascade,
    event_type text not null,
    payload jsonb not null,
    status text not null check (status in ('pending', 'sending', 'sent', 'failed')),
    attempts integer not null default 0 check (attempts >= 0),
    next_attempt_at timestamptz not null default now(),
    last_error text not null default '',
    created_at timestamptz not null default now(),
    sent_at timestamptz,
    unique (channel_id, release_event_id)
);

create index if not exists idx_notification_deliveries_due
    on notification_deliveries(status, next_attempt_at);

create index if not exists idx_notification_deliveries_channel
    on notification_deliveries(channel_id, id desc);
