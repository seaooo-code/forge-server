-- 环境颜色从 5 种增加到 12 种，已有环境的颜色不变。
alter table environments drop constraint if exists environments_tone_check;
alter table environments add constraint environments_tone_check
    check (tone in (
        'rose', 'orange', 'amber', 'lime', 'emerald', 'teal',
        'sky', 'blue', 'indigo', 'violet', 'fuchsia', 'slate'
    ));
