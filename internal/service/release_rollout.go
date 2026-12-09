package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"forge-server/internal/domain"
)

// releaseRolloutBatchSize 是一次检查最多处理的计划数，剩下的下一分钟再处理。
const releaseRolloutBatchSize = 100

// ReleaseRolloutRepository 是后台推进放量计划用到的仓储，实现见 postgres.ReleaseRepository。
type ReleaseRolloutRepository interface {
	WithRolloutLock(ctx context.Context, fn func(context.Context) error) (bool, error)
	ListDueReleaseRollouts(ctx context.Context, limit int) ([]domain.ReleaseRolloutDue, error)
	AdvanceReleaseRollout(ctx context.Context, releaseID string, expectedStep int, actorUserID string) (domain.ReleaseRecord, error)
	MarkReleaseRolloutWaiting(ctx context.Context, releaseID string, expectedStep int, reason string) error
	EndReleaseRollout(ctx context.Context, releaseID string) error
}

// ReleaseHealthChecker 现场计算一条发布的健康状态，实现见 ReleaseHealthService.GetReleaseHealth。
type ReleaseHealthChecker interface {
	GetReleaseHealth(ctx context.Context, releaseID string) (domain.ReleaseHealth, error)
}

// ReleaseRolloutService 每分钟检查到期的放量计划：健康就推进到下一步，不能确认健康就停在当前比例，规则见 docs/release-rollouts.md。
type ReleaseRolloutService struct {
	repository ReleaseRolloutRepository
	health     ReleaseHealthChecker
	logger     *slog.Logger
}

func NewReleaseRolloutService(repository ReleaseRolloutRepository, health ReleaseHealthChecker, logger *slog.Logger) *ReleaseRolloutService {
	return &ReleaseRolloutService{repository: repository, health: health, logger: logger}
}

// Run 按固定间隔检查到期的计划，直到 ctx 结束。多个 API 实例时只有拿到锁的实例执行。
func (s *ReleaseRolloutService) Run(ctx context.Context) {
	ticker := time.NewTicker(domain.ReleaseRolloutCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.CheckDue(ctx); err != nil {
				s.logger.ErrorContext(ctx, "check release rollouts failed", "error", err)
			}
		}
	}
}

// CheckDue 处理一批到期的计划。单个计划出错只记日志，不影响其他计划。
func (s *ReleaseRolloutService) CheckDue(ctx context.Context) error {
	_, err := s.repository.WithRolloutLock(ctx, func(ctx context.Context) error {
		due, err := s.repository.ListDueReleaseRollouts(ctx, releaseRolloutBatchSize)
		if err != nil {
			return err
		}
		for _, item := range due {
			if err := s.check(ctx, item); err != nil {
				s.logger.ErrorContext(ctx, "check release rollout failed", "release", item.Rollout.ReleaseID, "error", err)
			}
		}
		return nil
	})
	return err
}

func (s *ReleaseRolloutService) check(ctx context.Context, item domain.ReleaseRolloutDue) error {
	rollout := item.Rollout
	if !item.ActiveGray {
		return s.repository.EndReleaseRollout(ctx, rollout.ReleaseID)
	}
	health, err := s.health.GetReleaseHealth(ctx, rollout.ReleaseID)
	if err != nil {
		return err
	}
	if reason := domain.ReleaseRolloutWaitReason(health); reason != "" {
		return s.repository.MarkReleaseRolloutWaiting(ctx, rollout.ReleaseID, rollout.CurrentStep, reason)
	}
	record, err := s.repository.AdvanceReleaseRollout(ctx, rollout.ReleaseID, rollout.CurrentStep, "")
	if errors.Is(err, domain.ErrReleaseRolloutConflict) {
		// 检查期间有人手动推进、暂停或改了比例，以人的操作为准。
		return nil
	}
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "release rollout advanced", "release", rollout.ReleaseID, "grayPercentage", record.GrayPercentage)
	return nil
}
