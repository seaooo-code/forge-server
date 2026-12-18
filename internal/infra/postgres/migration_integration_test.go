package postgres

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newScratchDatabasePool 在测试实例上建一个空库并返回它的连接池，测试结束后删除。
func newScratchDatabasePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	admin := newIntegrationPool(t)
	name := fmt.Sprintf("forge_migration_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `create database `+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), `drop database if exists `+name+` with (force)`); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
	})

	cfg, err := pgxpool.ParseConfig(os.Getenv("FORGE_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.ConnConfig.Database = name
	cfg.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect scratch database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// API、worker 同时启动时都会执行迁移：并发执行必须全部成功，每个迁移只记录一次。
func TestIntegrationRunMigrationsConcurrently(t *testing.T) {
	pool := newScratchDatabasePool(t)
	ctx := context.Background()

	const runners = 8
	errs := make(chan error, runners)
	var wg sync.WaitGroup
	for range runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- RunMigrations(ctx, pool, "../../../migrations", integrationSecrets(t))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent migrations: %v", err)
		}
	}

	files, err := migrationFiles(os.DirFS("../../../migrations"))
	if err != nil {
		t.Fatalf("migration files: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `select count(*) from schema_migrations`).Scan(&count); err != nil || count != len(files) {
		t.Fatalf("expected %d recorded migrations, got %d (err %v)", len(files), count, err)
	}
}

// 已经执行过基线迁移的库（例如 staging）再启动时，只补执行新增的迁移。
func TestIntegrationRunMigrationsUpgradesExistingDatabase(t *testing.T) {
	pool := newScratchDatabasePool(t)
	ctx := context.Background()

	baseline, err := os.ReadFile("../../../migrations/000001_init_schema.sql")
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	if err := runMigrations(ctx, pool, mapFS("000001_init_schema.sql", baseline), nil); err != nil {
		t.Fatalf("apply baseline: %v", err)
	}
	var hasColumn bool
	query := `select exists(select 1 from information_schema.columns where table_name = 'modules' and column_name = 'ci_job')`
	if err := pool.QueryRow(ctx, query).Scan(&hasColumn); err != nil || hasColumn {
		t.Fatalf("baseline must not have modules.ci_job yet: has=%v err=%v", hasColumn, err)
	}

	if err := RunMigrations(ctx, pool, "../../../migrations", integrationSecrets(t)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if err := pool.QueryRow(ctx, query).Scan(&hasColumn); err != nil || !hasColumn {
		t.Fatalf("expected modules.ci_job after upgrade: has=%v err=%v", hasColumn, err)
	}
	// 再执行一次是空操作。
	if err := RunMigrations(ctx, pool, "../../../migrations", integrationSecrets(t)); err != nil {
		t.Fatalf("rerun: %v", err)
	}
}

func mapFS(name string, content []byte) fstest.MapFS {
	return fstest.MapFS{name: {Data: content}}
}

// 000020 把 user_roles、application_members 转进 platform_admins 和 role_bindings，然后删除旧表。
func TestIntegrationRoleMigrationConvertsOldTables(t *testing.T) {
	pool := newScratchDatabasePool(t)
	ctx := context.Background()

	entries, err := os.ReadDir("../../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, entry := range entries {
		if entry.Name() >= "000020" {
			continue
		}
		data, err := os.ReadFile("../../../migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	if err := runMigrations(ctx, pool, before, integrationSecrets(t)); err != nil {
		t.Fatalf("migrate to 000019: %v", err)
	}
	for _, statement := range []string{
		`insert into tenants (id, name, status, sort_order) values ('t1', 't', 'active', 1)`,
		`insert into users (id, tenant_id, name) values ('u-super', 't1', 's'), ('u-admin', 't1', 'a'), ('u-dev', 't1', 'd')`,
		`insert into user_roles (user_id, role) values ('u-super', 'SuperAdmin'), ('u-super', 'TenantAdmin'), ('u-admin', 'ReleaseAdmin')`,
		`insert into applications (id, tenant_id, slug, name, status, platform, owner_user_id, description, sort_order) values ('app-1', 't1', 'app-1', 'a', 'running', 'rn', 'u-admin', '', 1)`,
		`insert into application_members (application_id, user_id, role, sort_order) values ('app-1', 'u-admin', 'Owner', 10), ('app-1', 'u-dev', 'Developer', 20)`,
		`insert into storage_configurations (id, tenant_id, name, adapter, bucket, endpoint, region, owner_user_id, access_key_id, secret_access_key_encrypted, status, sort_order) values ('s1', 't1', 's', 'S3', 'b', 'http://s3', 'r', 'u-admin', 'k', '', 'healthy', 1)`,
		`insert into environments (id, tenant_id, code, name, status, tone, description, storage_configuration_id, sort_order) values ('e1', 't1', 'prod', 'p', 'healthy', 'blue', '', 's1', 1)`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatalf("seed: %v\n%s", err, statement)
		}
	}

	if err := RunMigrations(ctx, pool, "../../../migrations", integrationSecrets(t)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	var admins, tenantBindings, appBindings int
	var protected bool
	var oldTables int
	if err := pool.QueryRow(ctx, `select
		(select count(*) from platform_admins where user_id = 'u-super'),
		(select count(*) from role_bindings where application_id is null and source = 'migration'),
		(select count(*) from role_bindings where application_id = 'app-1'),
		(select protected from environments where id = 'e1'),
		(select count(*) from information_schema.tables where table_name in ('user_roles', 'application_members'))`).Scan(&admins, &tenantBindings, &appBindings, &protected, &oldTables); err != nil {
		t.Fatal(err)
	}
	if admins != 1 || tenantBindings != 2 || appBindings != 2 || !protected || oldTables != 0 {
		t.Fatalf("unexpected conversion admins=%d tenant=%d app=%d protected=%v oldTables=%d", admins, tenantBindings, appBindings, protected, oldTables)
	}
}
