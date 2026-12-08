-- 存量明文密钥改为 secretbox 密文：S3 的 Secret Access Key，GitHub App 的私钥和 webhook secret。
-- 列改名后，同一个事务里由 Go 数据迁移（internal/infra/postgres/migration_secrets.go）把已有的值加密。
-- 旧版本进程读不到改名后的列，不能和新结构共存，部署期间新旧实例重叠时旧实例的相关请求会报错。
do $$
begin
    if exists (
        select 1 from information_schema.columns
        where table_schema = 'public' and table_name = 'storage_configurations' and column_name = 'secret_access_key'
    ) then
        alter table storage_configurations rename column secret_access_key to secret_access_key_encrypted;
    end if;
    if exists (
        select 1 from information_schema.columns
        where table_schema = 'public' and table_name = 'code_source_app_configs' and column_name = 'private_key'
    ) then
        alter table code_source_app_configs rename column private_key to private_key_encrypted;
    end if;
    if exists (
        select 1 from information_schema.columns
        where table_schema = 'public' and table_name = 'code_source_app_configs' and column_name = 'webhook_secret'
    ) then
        alter table code_source_app_configs rename column webhook_secret to webhook_secret_encrypted;
    end if;
end $$;
