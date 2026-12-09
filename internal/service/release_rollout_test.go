package service

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"forge-server/internal/domain"
)

// 到期的计划：健康才推进；不能确认健康时按原因停在当前比例；灰度已不生效时结束计划。
func TestReleaseRolloutCheckDue(t *testing.T) {
	cases := []struct {
		name       string
		activeGray bool
		health     domain.ReleaseHealth
		advanced   bool
		waiting    string
		ended      bool
	}{
		{name: "healthy advances", activeGray: true, health: domain.ReleaseHealth{PolicyEnabled: true, Status: domain.ReleaseHealthHealthy}, advanced: true},
		{name: "policy disabled waits", activeGray: true, health: domain.ReleaseHealth{Status: domain.ReleaseHealthHealthy}, waiting: domain.ReleaseRolloutReasonPolicyDisabled},
		{name: "no reports waits", activeGray: true, health: domain.ReleaseHealth{PolicyEnabled: true, Status: domain.ReleaseHealthNoReports}, waiting: domain.ReleaseRolloutReasonNoReports},
		{name: "insufficient data waits", activeGray: true, health: domain.ReleaseHealth{PolicyEnabled: true, Status: domain.ReleaseHealthInsufficientData}, waiting: domain.ReleaseRolloutReasonInsufficientData},
		{name: "unhealthy waits", activeGray: true, health: domain.ReleaseHealth{PolicyEnabled: true, Status: domain.ReleaseHealthUnhealthy}, waiting: domain.ReleaseRolloutReasonUnhealthy},
		{name: "inactive gray ends", activeGray: false, health: domain.ReleaseHealth{PolicyEnabled: true, Status: domain.ReleaseHealthHealthy}, ended: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repository := &fakeRolloutRepository{due: []domain.ReleaseRolloutDue{{
				Rollout:    domain.ReleaseRollout{ReleaseID: "release-1", Steps: []int{1, 10, 50}, CurrentStep: 1, Status: domain.ReleaseRolloutRunning},
				ActiveGray: tc.activeGray,
			}}}
			service := NewReleaseRolloutService(repository, fakeHealthChecker{health: tc.health}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err := service.CheckDue(context.Background()); err != nil {
				t.Fatalf("check due: %v", err)
			}
			if (repository.advancedStep == 1) != tc.advanced || repository.waitingReason != tc.waiting || repository.ended != tc.ended {
				t.Fatalf("advanced step=%d waiting=%q ended=%v", repository.advancedStep, repository.waitingReason, repository.ended)
			}
			if tc.advanced && repository.advancedActor != "" {
				t.Fatalf("background advance must be by the system, got actor %q", repository.advancedActor)
			}
		})
	}
}

type fakeHealthChecker struct {
	health domain.ReleaseHealth
}

func (f fakeHealthChecker) GetReleaseHealth(context.Context, string) (domain.ReleaseHealth, error) {
	return f.health, nil
}

type fakeRolloutRepository struct {
	due           []domain.ReleaseRolloutDue
	advancedStep  int
	advancedActor string
	waitingReason string
	ended         bool
}

func (r *fakeRolloutRepository) WithRolloutLock(ctx context.Context, fn func(context.Context) error) (bool, error) {
	return true, fn(ctx)
}

func (r *fakeRolloutRepository) ListDueReleaseRollouts(context.Context, int) ([]domain.ReleaseRolloutDue, error) {
	return r.due, nil
}

func (r *fakeRolloutRepository) AdvanceReleaseRollout(_ context.Context, releaseID string, expectedStep int, actorUserID string) (domain.ReleaseRecord, error) {
	r.advancedStep, r.advancedActor = expectedStep, actorUserID
	return domain.ReleaseRecord{ID: releaseID}, nil
}

func (r *fakeRolloutRepository) MarkReleaseRolloutWaiting(_ context.Context, _ string, _ int, reason string) error {
	r.waitingReason = reason
	return nil
}

func (r *fakeRolloutRepository) EndReleaseRollout(context.Context, string) error {
	r.ended = true
	return nil
}
