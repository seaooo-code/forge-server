-- 环境图标改用环境阶段语义值；开发期旧视觉图标统一重置为开发环境。
alter table environments drop constraint if exists environments_icon_check;

update environments
set icon = 'development'
where icon in (
    'server', 'cloud', 'laptop', 'smartphone',
    'flask-conical', 'rocket', 'shield-check', 'globe-2'
);

alter table environments alter column icon set default 'development';
alter table environments add constraint environments_icon_check
    check (icon in (
        'development', 'integration', 'test', 'acceptance',
        'preview', 'staging', 'production', 'sandbox'
    ));
