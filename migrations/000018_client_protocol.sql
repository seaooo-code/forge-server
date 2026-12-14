-- 客户端协议 v1：发布的生效方式和环境的默认生效方式，规则见 docs/client-protocol.md。
-- 所有语句可重复执行。只新增带默认值的列，旧版本进程不读写它们。

alter table environments
    add column if not exists default_update_mode text not null default 'next_launch'
        check (default_update_mode in ('next_launch', 'immediate'));

alter table release_records
    add column if not exists update_mode text not null default 'next_launch'
        check (update_mode in ('next_launch', 'immediate'));
