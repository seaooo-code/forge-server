package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"forge-server/internal/domain"
)

func createBranchBuild(t *testing.T, repository *BuildRepository, moduleID string, environment string, branch string) domain.BuildRecord {
	t.Helper()
	record, err := repository.CreateBuildRecord(integrationCtx(), domain.BuildRecordInput{ModuleID: moduleID, Environment: environment, Branch: branch, TriggerType: domain.BuildTriggerTypeManual})
	if err != nil {
		t.Fatalf("create build on %s: %v", branch, err)
	}
	return record
}

func acquireID(t *testing.T, repository *BuildRepository, worker string) string {
	t.Helper()
	record, err := repository.AcquireNextBuildRecord(integrationCtx(), worker, time.Minute, domain.BuildModes)
	if errors.Is(err, domain.ErrNoBuildRecord) {
		return ""
	}
	if err != nil {
		t.Fatalf("acquire by %s: %v", worker, err)
	}
	return record.ID
}

// 同模块、同环境、同分支的构建一次只执行一个，按排队顺序；不同分支互不影响。排在后面的构建不计入等待数。
func TestIntegrationBuildsSerializedPerBranch(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, environment := seedIntegrationModule(t, pool)
	repository := NewBuildRepository(pool, integrationSecrets(t))
	resetBuildQueue(t, integrationCtx(), repository)

	main1 := createBranchBuild(t, repository, moduleID, environment, "main")
	main2 := createBranchBuild(t, repository, moduleID, environment, "main")
	feature := createBranchBuild(t, repository, moduleID, environment, "feature/login")

	if got := acquireID(t, repository, "worker-1"); got != main1.ID {
		t.Fatalf("expected the earliest main build first, got %s", got)
	}
	if got := acquireID(t, repository, "worker-2"); got != feature.ID {
		t.Fatalf("expected the feature branch build while main is busy, got %s", got)
	}
	if got := acquireID(t, repository, "worker-3"); got != "" {
		t.Fatalf("expected the second main build to wait, got %s", got)
	}
	stats, err := repository.GetBuildQueueStats(integrationCtx())
	if err != nil || stats.Waiting != 0 || stats.OldestWaitSeconds != 0 || stats.Running != 2 {
		t.Fatalf("expected blocked build excluded from waiting, got %+v err=%v", stats, err)
	}

	if _, err := repository.FailBuildRecord(integrationCtx(), main1.ID, "worker-1", "boom"); err != nil {
		t.Fatalf("fail first main build: %v", err)
	}
	if got := acquireID(t, repository, "worker-3"); got != main2.ID {
		t.Fatalf("expected the second main build after the first finished, got %s", got)
	}

	// 执行中的构建租约过期后，它自己仍可被接管，排在后面的同分支构建继续等。
	main3 := createBranchBuild(t, repository, moduleID, environment, "main")
	if _, err := pool.Exec(integrationCtx(), `update build_records set lease_expires_at = now() - interval '1 second' where id = $1`, main2.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	if got := acquireID(t, repository, "worker-4"); got != main2.ID {
		t.Fatalf("expected the expired main build to be taken over before %s, got %s", main3.ID, got)
	}
	if got := acquireID(t, repository, "worker-5"); got != "" {
		t.Fatalf("expected the third main build to wait, got %s", got)
	}
}

// 取消排队中或执行中的构建：立即标为已取消，持有它的 worker 续租时收到 ErrBuildCanceled，写回被拒绝；
// 同分支排在后面的构建随即可以领取。已结束的构建不能取消，其他租户看不到。
func TestIntegrationCancelBuild(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, environment := seedIntegrationModule(t, pool)
	repository := NewBuildRepository(pool, integrationSecrets(t))
	resetBuildQueue(t, integrationCtx(), repository)
	ctx := integrationCtx()

	pending := createBranchBuild(t, repository, moduleID, environment, "release")
	canceled, err := repository.CancelBuildRecord(ctx, pending.ID, "已由 测试用户 取消")
	if err != nil || canceled.Status != domain.BuildStatusCanceled || canceled.ErrorMessage != "已由 测试用户 取消" || canceled.FinishedAt == nil {
		t.Fatalf("cancel pending: %+v err=%v", canceled, err)
	}
	if got := acquireID(t, repository, "worker-1"); got != "" {
		t.Fatalf("canceled build must not be acquired, got %s", got)
	}
	if _, err := repository.CancelBuildRecord(ctx, pending.ID, "again"); !errors.Is(err, domain.ErrBuildNotCancelable) {
		t.Fatalf("expected finished build not cancelable, got %v", err)
	}

	running := createBranchBuild(t, repository, moduleID, environment, "main")
	next := createBranchBuild(t, repository, moduleID, environment, "main")
	if got := acquireID(t, repository, "worker-1"); got != running.ID {
		t.Fatalf("acquire running build: %s", got)
	}
	if _, err := repository.CancelBuildRecord(domain.WithTenant(context.Background(), "tnt-other"), running.ID, "x"); !errors.Is(err, domain.ErrBuildRecordNotFound) {
		t.Fatalf("expected other tenant to get not found, got %v", err)
	}
	if _, err := repository.CancelBuildRecord(ctx, running.ID, "已由 测试用户 取消"); err != nil {
		t.Fatalf("cancel running: %v", err)
	}
	if err := repository.RenewBuildLease(ctx, running.ID, "worker-1", time.Minute); !errors.Is(err, domain.ErrBuildCanceled) {
		t.Fatalf("expected holder renew to see cancel, got %v", err)
	}
	if err := repository.RenewBuildLease(ctx, running.ID, "worker-2", time.Minute); !errors.Is(err, domain.ErrBuildLeaseLost) {
		t.Fatalf("expected other worker renew to be lease lost, got %v", err)
	}
	if _, err := repository.FailBuildRecord(ctx, running.ID, "worker-1", "late"); !errors.Is(err, domain.ErrBuildLeaseLost) {
		t.Fatalf("expected write after cancel rejected, got %v", err)
	}
	if got := acquireID(t, repository, "worker-2"); got != next.ID {
		t.Fatalf("expected the next main build after cancel, got %s", got)
	}

	summary := mustBuildSummary(t, repository, moduleID)
	if summary.Canceled != 2 || summary.Running != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

// 重试新建的构建记录来源，读取时带上来源构建号。
func TestIntegrationRetryOfBuild(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, environment := seedIntegrationModule(t, pool)
	repository := NewBuildRepository(pool, integrationSecrets(t))

	source := createBranchBuild(t, repository, moduleID, environment, "main")
	retried, err := repository.CreateBuildRecord(integrationCtx(), domain.BuildRecordInput{
		ModuleID: moduleID, Environment: environment, Branch: "main", TriggerType: domain.BuildTriggerTypeManual, RetryOfBuildID: source.ID,
	})
	if err != nil {
		t.Fatalf("create retry: %v", err)
	}
	if retried.RetryOfBuildID != source.ID || retried.RetryOfBuildNumber != source.Number || source.RetryOfBuildID != "" {
		t.Fatalf("unexpected retry link: retried=%s/%d source=%q", retried.RetryOfBuildID, retried.RetryOfBuildNumber, source.RetryOfBuildID)
	}
}

func mustBuildSummary(t *testing.T, repository *BuildRepository, moduleID string) domain.BuildRecordSummary {
	t.Helper()
	_, summary, err := repository.ListBuildRecords(integrationCtx(), domain.BuildRecordFilters{ModuleID: moduleID, Pagination: domain.Pagination{Page: 1, PageSize: 20}})
	if err != nil {
		t.Fatalf("list builds: %v", err)
	}
	return summary
}

// 同分支连续推送时，排队中的旧 webhook 构建被更新的推送取代，不再执行；手动构建和其他分支不受影响。
func TestIntegrationSupersededWebhookBuildsAreSkipped(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, environment := seedIntegrationModule(t, pool)
	repository := NewBuildRepository(pool, integrationSecrets(t))
	resetBuildQueue(t, integrationCtx(), repository)

	webhook := func(branch string, commit string) domain.BuildRecord {
		t.Helper()
		record, err := repository.CreateBuildRecord(integrationCtx(), domain.BuildRecordInput{
			ModuleID: moduleID, Environment: environment, Branch: branch, CommitSHA: commit,
			TriggerType: domain.BuildTriggerTypeWebhook, TriggerID: "push-" + commit,
		})
		if err != nil {
			t.Fatalf("create webhook build %s: %v", commit, err)
		}
		return record
	}
	running := webhook("main", "aaaaaaa1")
	if got := acquireID(t, repository, "worker-1"); got != running.ID {
		t.Fatalf("expected the first push to run, got %s", got)
	}
	older := webhook("main", "aaaaaaa2")
	manual := createBranchBuild(t, repository, moduleID, environment, "main")
	newest := webhook("main", "aaaaaaa3")
	other := webhook("feature/login", "bbbbbbb1")

	// 领取时 older 被 newest 取代；main 上还有执行中的构建，所以这次领到的是其他分支。
	if got := acquireID(t, repository, "worker-2"); got != other.ID {
		t.Fatalf("expected the other branch build, got %s", got)
	}
	status := func(id string) (string, string) {
		var value, message string
		if err := pool.QueryRow(integrationCtx(), `select status, error_message from build_records where id = $1`, id).Scan(&value, &message); err != nil {
			t.Fatalf("query build: %v", err)
		}
		return value, message
	}
	if value, message := status(older.ID); value != "canceled" || message != supersededBuildMessage {
		t.Fatalf("expected the older push to be skipped, got %s %q", value, message)
	}
	for _, id := range []string{running.ID, manual.ID, newest.ID} {
		if value, _ := status(id); value == "canceled" {
			t.Fatalf("expected %s not to be skipped", id)
		}
	}

	// 执行中的构建结束后，按顺序先执行手动构建，再执行最新的推送。
	if _, err := repository.FailBuildRecord(integrationCtx(), running.ID, "worker-1", "boom"); err != nil {
		t.Fatalf("finish running build: %v", err)
	}
	if got := acquireID(t, repository, "worker-3"); got != manual.ID {
		t.Fatalf("expected the manual build next, got %s", got)
	}
}
