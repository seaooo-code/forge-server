-- 差分补丁：发布时为新构建排队生成相对最近几次发布构建的 bsdiff 补丁，规则见 docs/client-protocol.md 第 6 节。
-- 所有语句可重复执行。只新增表，旧版本进程不读写它们；旧 worker 不处理任务，任务留在 pending，客户端照常下载完整文件。

create table if not exists artifact_patch_jobs (
    id bigserial primary key,
    target_build_id uuid not null references build_records(id) on delete cascade,
    base_build_id uuid not null references build_records(id) on delete cascade,
    status text not null default 'pending' check (status in ('pending', 'running', 'done', 'failed')),
    attempts integer not null default 0,
    lease_owner text not null default '',
    lease_expires_at timestamptz,
    error text not null default '',
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    unique (target_build_id, base_build_id)
);

create index if not exists idx_artifact_patch_jobs_queue
    on artifact_patch_jobs(created_at)
    where status in ('pending', 'running');

-- 每个文件、每个基线一行。skipped 表示补丁不划算（超过目标文件一半大小），记下来避免重复生成。
create table if not exists artifact_patches (
    target_build_id uuid not null references build_records(id) on delete cascade,
    -- 构建清单里的完整路径，带平台前缀，例如 android/index.android.bundle。
    file_path text not null,
    base_sha256 text not null,
    target_sha256 text not null,
    algorithm text not null default 'bsdiff',
    status text not null check (status in ('ready', 'skipped')),
    object_key text not null default '',
    size_bytes bigint not null default 0,
    sha256 text not null default '',
    created_at timestamptz not null default now(),
    primary key (target_build_id, file_path, base_sha256)
);
