-- 提测单跟随条目允许暂时没有构建，见 docs/test-plans.md 第 3.1 节。
-- 研发可以先把分支加进提测单，分支第一次构建成功后由跟随回调填上构建。
-- 固定模式必须指定构建。所有语句可重复执行；旧进程读详情时用内连接，会暂时看不到没有构建的条目。

alter table test_plan_items alter column build_record_id drop not null;

alter table test_plan_items drop constraint if exists test_plan_items_pinned_build_check;
alter table test_plan_items add constraint test_plan_items_pinned_build_check
    check (mode = 'follow' or build_record_id is not null);
