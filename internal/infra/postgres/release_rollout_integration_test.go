package postgres

import (
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"forge-server/internal/domain"
	"forge-server/internal/service"
)

// 放量计划随比例灰度创建，健康时按步推进，到最后一步标为 completed、停在最后的比例；
// 不能确认健康时停在当前比例；人工暂停、恢复、推进；手动改比例自动暂停；停用后计划结束。
func TestIntegrationReleaseRolloutLifecycle(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	healthRepository := NewReleaseHealthRepository(f.pool)
	healthService := service.NewReleaseHealthService(healthRepository, f.releases, nil)
	rollouts := service.NewReleaseRolloutService(f.releases, healthService, slog.New(slog.NewTextHandler(io.Discard, nil)))
	releases := service.NewReleaseService(f.releases)

	fullBuild, _ := f.build(t, f.feature, "main", "rt-1")
	grayBuild, _ := f.build(t, f.feature, "main", "rt-1")
	full := f.mustRelease(t, fullBuild, "", 0)
	gray, _, err := releases.CreateRelease(ctx, domain.ReleaseCreateInput{
		BuildRecordID: grayBuild, ReleaseType: domain.ReleaseTypeGray, GrayStrategy: domain.ReleaseGrayStrategyPercentage,
		GrayPercentage: 1, CreatedByUserID: f.userID, Rollout: &domain.ReleaseRolloutInput{Steps: []int{1, 10, 50}, IntervalMinutes: 30},
	})
	if err != nil {
		t.Fatalf("create gray with rollout: %v", err)
	}
	if gray.Rollout == nil || gray.Rollout.Status != domain.ReleaseRolloutRunning || gray.Rollout.CurrentStep != 0 || !gray.Rollout.NextStepAt.After(time.Now().Add(29*time.Minute)) {
		t.Fatalf("unexpected rollout on create: %+v", gray.Rollout)
	}
	due := func() {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `update release_rollouts set next_step_at = now() - interval '1 second' where release_id = $1`, gray.ID); err != nil {
			t.Fatalf("make due: %v", err)
		}
		if err := rollouts.CheckDue(ctx); err != nil {
			t.Fatalf("check due: %v", err)
		}
	}
	reload := func() domain.ReleaseRecord {
		t.Helper()
		record, err := f.releases.GetRelease(ctx, gray.ID)
		if err != nil {
			t.Fatalf("get release: %v", err)
		}
		return record
	}

	// 健康策略没开：到期后停在当前比例。
	due()
	if record := reload(); record.GrayPercentage != 1 || record.Rollout.Status != domain.ReleaseRolloutWaiting || record.Rollout.Reason != domain.ReleaseRolloutReasonPolicyDisabled {
		t.Fatalf("expected waiting for policy, got %d %+v", record.GrayPercentage, record.Rollout)
	}

	// 开启策略，灰度和全量都健康：推进到 10%，重新计时。
	if _, err := healthService.UpdateReleaseHealthPolicy(ctx, f.slug, domain.ReleaseHealthPolicy{
		Environment: f.environment, Enabled: true, WindowMinutes: 30, MinUsers: 10, MaxFailureRate: 0.05, MinDelta: 0.02, AutoStopGray: true, UpdatedByUserID: f.userID,
	}); err != nil {
		t.Fatalf("update policy: %v", err)
	}
	bucket := time.Now().UTC().Truncate(domain.ReleaseHealthBucketSize)
	launched := func(releaseID string, buildID string, users int64) domain.ReleaseHealthBucketIncrement {
		return domain.ReleaseHealthBucketIncrement{ReleaseHealthBucketKey: domain.ReleaseHealthBucketKey{BucketStart: bucket, ApplicationID: f.application, Environment: f.environment,
			ModuleID: f.feature, BuildRecordID: buildID, ReleaseID: releaseID, Platform: "android", Outcome: domain.LaunchOutcomeLaunched}, Users: users, Events: users}
	}
	if err := healthRepository.IncrementReleaseHealthBuckets(ctx, []domain.ReleaseHealthBucketIncrement{launched(full.ID, fullBuild, 100), launched(gray.ID, grayBuild, 20)}); err != nil {
		t.Fatalf("increment: %v", err)
	}
	due()
	record := reload()
	if record.GrayPercentage != 10 || record.Rollout.Status != domain.ReleaseRolloutRunning || record.Rollout.CurrentStep != 1 || record.Rollout.Reason != "" ||
		!record.Rollout.NextStepAt.After(time.Now().Add(29*time.Minute)) {
		t.Fatalf("expected advanced to 10%%, got %d %+v", record.GrayPercentage, record.Rollout)
	}

	// 人工暂停后不会推进；恢复后到期推进到最后一步，标为 completed，停在 50%。
	if _, err := releases.PauseReleaseRollout(ctx, gray.ID, f.userID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	due()
	if record := reload(); record.GrayPercentage != 10 || record.Rollout.Status != domain.ReleaseRolloutPaused {
		t.Fatalf("paused rollout must not advance, got %d %+v", record.GrayPercentage, record.Rollout)
	}
	if _, err := releases.ResumeReleaseRollout(ctx, gray.ID, f.userID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	due()
	if record := reload(); record.GrayPercentage != 50 || record.Rollout.Status != domain.ReleaseRolloutCompleted || record.Status != domain.ReleaseStatusActive || record.ReleaseType != domain.ReleaseTypeGray {
		t.Fatalf("expected completed at 50%% gray, got %d %s %+v", record.GrayPercentage, record.ReleaseType, record.Rollout)
	}
	if _, err := releases.AdvanceReleaseRollout(ctx, gray.ID, f.userID); !errors.Is(err, domain.ErrReleaseRolloutConflict) {
		t.Fatalf("advance past the last step must conflict, got %v", err)
	}
	events, err := f.releases.ListReleaseEvents(ctx, gray.ID)
	if err != nil || events[0].Kind != domain.ReleaseEventRolloutCompleted || events[1].Kind != domain.ReleaseEventGrayPercentageUpdated ||
		events[1].Detail["rollout"] != true || events[1].ActorUserID != "" {
		t.Fatalf("expected system gray update then rollout_completed, got %+v %v", events, err)
	}

	// 停用后计划结束。
	if _, _, err := f.releases.DeactivateRelease(ctx, domain.ReleaseDeactivateInput{ID: gray.ID, ActorUserID: f.userID}); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if record := reload(); record.Rollout.Status != domain.ReleaseRolloutEnded {
		t.Fatalf("expected ended after deactivation, got %+v", record.Rollout)
	}
}

// 手动调整比例时暂停计划；推进时跳过不大于当前比例的步骤；新全量结束灰度时计划结束；手动转全量时计划结束。
func TestIntegrationReleaseRolloutManualChanges(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	releases := service.NewReleaseService(f.releases)

	createGray := func(buildID string) domain.ReleaseRecord {
		t.Helper()
		record, _, err := releases.CreateRelease(ctx, domain.ReleaseCreateInput{
			BuildRecordID: buildID, ReleaseType: domain.ReleaseTypeGray, GrayStrategy: domain.ReleaseGrayStrategyPercentage,
			GrayPercentage: 1, CreatedByUserID: f.userID, Rollout: &domain.ReleaseRolloutInput{Steps: []int{1, 10, 50, 80}, IntervalMinutes: 30},
		})
		if err != nil {
			t.Fatalf("create gray: %v", err)
		}
		return record
	}
	firstBuild, _ := f.build(t, f.feature, "main", "rt-1")
	first := createGray(firstBuild)

	if _, _, err := releases.UpdateReleaseGrayPercentage(ctx, domain.ReleaseGrayPercentageUpdateInput{ID: first.ID, GrayPercentage: 60, UpdatedByUserID: f.userID}); err != nil {
		t.Fatalf("manual update: %v", err)
	}
	record, _ := f.releases.GetRelease(ctx, first.ID)
	if record.Rollout.Status != domain.ReleaseRolloutPaused || record.Rollout.Reason != domain.ReleaseRolloutReasonManual {
		t.Fatalf("expected paused by manual change, got %+v", record.Rollout)
	}
	// 当前 60%，下一步的 10%、50% 都不大于它，直接推进到 80%。
	record, err := releases.AdvanceReleaseRollout(ctx, first.ID, f.userID)
	if err != nil || record.GrayPercentage != 80 || record.Rollout.CurrentStep != 3 || record.Rollout.Status != domain.ReleaseRolloutCompleted {
		t.Fatalf("expected skip to 80%%, got %d %+v %v", record.GrayPercentage, record.Rollout, err)
	}

	// 新的全量发布结束进行中的比例灰度，计划随之结束。
	fullBuild, _ := f.build(t, f.feature, "main", "rt-1")
	f.mustRelease(t, fullBuild, "", 0)
	if record, _ := f.releases.GetRelease(ctx, first.ID); record.Status != domain.ReleaseStatusInactive || record.Rollout.Status != domain.ReleaseRolloutEnded {
		t.Fatalf("replaced gray's rollout should end, got %s %+v", record.Status, record.Rollout)
	}
	secondBuild, _ := f.build(t, f.feature, "main", "rt-1")
	second := createGray(secondBuild)
	if _, _, err := releases.UpdateReleaseGrayPercentage(ctx, domain.ReleaseGrayPercentageUpdateInput{ID: second.ID, GrayPercentage: 100, UpdatedByUserID: f.userID}); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if record, _ := f.releases.GetRelease(ctx, second.ID); record.ReleaseType != domain.ReleaseTypeFull || record.Rollout.Status != domain.ReleaseRolloutEnded {
		t.Fatalf("promoted release's rollout should end, got %s %+v", record.ReleaseType, record.Rollout)
	}
	if _, err := releases.ResumeReleaseRollout(ctx, second.ID, f.userID); !errors.Is(err, domain.ErrReleaseRolloutConflict) {
		t.Fatalf("resume after end must conflict, got %v", err)
	}
	if _, err := releases.PauseReleaseRollout(ctx, "11111111-1111-4111-8111-111111111111", f.userID); !errors.Is(err, domain.ErrReleaseRolloutNotFound) {
		t.Fatalf("expected not found for a release without rollout, got %v", err)
	}
}
