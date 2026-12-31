-- 环境视觉图标。旧记录统一使用 server，客户端只提交内置图标标识。
alter table environments add column if not exists icon text;

update environments
set icon = 'server'
where icon is null or btrim(icon) = '';

alter table environments alter column icon set default 'server';
alter table environments alter column icon set not null;
alter table environments drop constraint if exists environments_icon_check;
alter table environments add constraint environments_icon_check
    check (icon in ('server', 'cloud', 'laptop', 'smartphone', 'flask-conical', 'rocket', 'shield-check', 'globe-2'));
