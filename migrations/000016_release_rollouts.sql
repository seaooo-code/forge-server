-- 分阶段自动放量，设计见 docs/release-rollouts.md。
-- 所有语句可重复执行。只新增表，旧版本进程不读写它。

create table if not exists release_rollouts (
    release_id uuid primary key references release_records(id) on delete cascade,
    steps integer[] not null check (cardinality(steps) between 2 and 10),
    interval_minutes integer not null check (interval_minutes between 5 and 1440),
    -- 当前比例在 steps 里的下标，从 0 开始。
    current_step integer not null default 0 check (current_step >= 0 and current_step < cardinality(steps)),
    status text not null check (status in ('running', 'waiting', 'paused', 'completed', 'ended')),
    reason text not null default '',
    next_step_at timestamptz not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create index if not exists idx_release_rollouts_due
    on release_rollouts(next_step_at)
    where status in ('running', 'waiting');
