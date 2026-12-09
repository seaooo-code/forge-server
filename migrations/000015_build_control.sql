-- 构建取消、重试和同分支串行，设计见 docs/build-control.md。
-- 所有语句可重复执行。只放宽状态取值、加列和加索引，旧版本进程不写 canceled、不读新列，可以和新版本并存。

alter table build_records drop constraint if exists build_records_status_check;
alter table build_records add constraint build_records_status_check
    check (status in ('pending', 'running', 'succeeded', 'failed', 'canceled'));

-- 重试来源构建，来源被删除时置空。
alter table build_records add column if not exists retry_of_build_id uuid references build_records(id) on delete set null;

-- 领取时判断同模块、同环境、同分支是否有执行中或排在前面的构建。
create index if not exists idx_build_records_active_branch
    on build_records(module_id, environment_id, branch, queued_at)
    where status in ('pending', 'running');
