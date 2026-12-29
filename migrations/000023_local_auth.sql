-- 通用身份源第一期：本地管理员凭据与身份源无关的会话过期时间。
alter table user_identities drop constraint if exists user_identities_provider_check;
alter table user_identities add constraint user_identities_provider_check
    check (provider in ('feishu', 'local'));

create table if not exists local_credentials (
    identity_id text primary key references user_identities(id) on delete cascade,
    password_hash text not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

alter table auth_sessions add column if not exists expires_at timestamptz;
update auth_sessions
set expires_at = coalesce(provider_refresh_token_expires_at, provider_access_token_expires_at)
where expires_at is null;
alter table auth_sessions alter column expires_at set default (now() + interval '24 hours');
alter table auth_sessions alter column expires_at set not null;
