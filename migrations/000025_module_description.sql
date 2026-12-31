alter table modules
    add column if not exists description text not null default '';
