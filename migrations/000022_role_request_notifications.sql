-- 角色申请的飞书群通知，见 docs/permissions.md 第 5 节、docs/notifications.md。
-- 投递记录原来只关联发布事件，这里允许改为关联角色申请：两者恰好有一个。所有语句可重复执行。
-- 旧进程只按 release_event_id 写入和去重，不受影响。

alter table notification_deliveries alter column release_event_id drop not null;
alter table notification_deliveries add column if not exists role_request_id text references role_requests(id) on delete cascade;

alter table notification_deliveries drop constraint if exists notification_deliveries_source_check;
alter table notification_deliveries add constraint notification_deliveries_source_check
    check ((release_event_id is null) <> (role_request_id is null));

create unique index if not exists idx_notification_deliveries_role_request
    on notification_deliveries(channel_id, role_request_id)
    where role_request_id is not null;
