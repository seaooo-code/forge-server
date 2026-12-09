package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
)

// 分阶段自动放量的读写，规则见 docs/release-rollouts.md。

// activeGrayRolloutSQL 是「发布仍是生效中的比例灰度」的条件，rr 是 release_records，route 是 left join 的比例灰度路由。
const activeGrayRolloutSQL = `(rr.status = 'active' and rr.release_type = 'gray' and rr.gray_strategy = 'percentage' and coalesce(route.status, '') = 'active')`

// WithRolloutLock 在事务级 advisory lock 下执行 fn，多个 API 实例同时检查时只有一个实例执行。没拿到锁时返回 false。
func (r *ReleaseRepository) WithRolloutLock(ctx context.Context, fn func(context.Context) error) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin release rollout lock: %w", err)
	}
	defer rollbackMigration(ctx, tx)
	var locked bool
	if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock(hashtextextended('forge:release_rollout:check', 0))`).Scan(&locked); err != nil {
		return false, fmt.Errorf("acquire release rollout lock: %w", err)
	}
	if !locked {
		return false, nil
	}
	if err := fn(ctx); err != nil {
		return true, err
	}
	return true, tx.Commit(ctx)
}

// ListDueReleaseRollouts 返回需要检查的计划：running 且到了 next_step_at，或 waiting。后台任务用系统范围调用。
func (r *ReleaseRepository) ListDueReleaseRollouts(ctx context.Context, limit int) ([]domain.ReleaseRolloutDue, error) {
	rows, err := r.pool.Query(ctx, `
		select ro.release_id::text, ro.steps, ro.interval_minutes, ro.current_step, ro.status, ro.reason,
			ro.next_step_at, ro.created_at, ro.updated_at, `+activeGrayRolloutSQL+`
		from release_rollouts ro
		join release_records rr on rr.id = ro.release_id
		left join release_routes route on route.release_id = rr.id and route.route_type = 'percentage'
		where ro.status = 'waiting' or (ro.status = 'running' and ro.next_step_at <= now())
		order by ro.next_step_at
		limit $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("query due release rollouts: %w", err)
	}
	defer rows.Close()
	due := []domain.ReleaseRolloutDue{}
	for rows.Next() {
		var item domain.ReleaseRolloutDue
		rollout := &item.Rollout
		if err := rows.Scan(&rollout.ReleaseID, &rollout.Steps, &rollout.IntervalMinutes, &rollout.CurrentStep, &rollout.Status, &rollout.Reason,
			&rollout.NextStepAt, &rollout.CreatedAt, &rollout.UpdatedAt, &item.ActiveGray); err != nil {
			return nil, fmt.Errorf("scan due release rollout: %w", err)
		}
		due = append(due, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due release rollouts: %w", err)
	}
	return due, nil
}

// lockedRollout 是事务内加锁读到的计划和发布状态。
type lockedRollout struct {
	steps           []int
	intervalMinutes int
	currentStep     int
	status          domain.ReleaseRolloutStatus
	reason          string
	grayPercentage  int
	routeID         string
	activeGray      bool
}

// lockRollout 在事务里锁住计划、发布和比例灰度路由。发布不在当前租户或没有计划时返回 ErrReleaseRolloutNotFound。
func lockRollout(ctx context.Context, tx pgx.Tx, releaseID string) (lockedRollout, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return lockedRollout{}, err
	}
	var locked lockedRollout
	err = tx.QueryRow(ctx, `
		select ro.steps, ro.interval_minutes, ro.current_step, ro.status, ro.reason,
			rr.gray_percentage, coalesce(route.id::text, ''), `+activeGrayRolloutSQL+`
		from release_rollouts ro
		join release_records rr on rr.id = ro.release_id
		join modules m on m.id = rr.module_id
		left join release_routes route on route.release_id = rr.id and route.route_type = 'percentage'
		where ro.release_id = $1 and ($2::text = '' or m.tenant_id = $2)
		for update of ro, rr
	`, releaseID, tenantID).Scan(&locked.steps, &locked.intervalMinutes, &locked.currentStep, &locked.status, &locked.reason,
		&locked.grayPercentage, &locked.routeID, &locked.activeGray)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedRollout{}, domain.ErrReleaseRolloutNotFound
	}
	if err != nil {
		return lockedRollout{}, fmt.Errorf("lock release rollout: %w", err)
	}
	return locked, nil
}

// AdvanceReleaseRollout 把计划推进到下一步：灰度比例改为下一步的值，重新计时，到最后一步时标为 completed。
// expectedStep >= 0 时要求计划仍在这一步（后台推进用来做归属校验），否则返回 ErrReleaseRolloutConflict。
// actorUserID 为空表示系统推进。手动改过比例时跳过不大于当前比例的步骤。
func (r *ReleaseRepository) AdvanceReleaseRollout(ctx context.Context, releaseID string, expectedStep int, actorUserID string) (domain.ReleaseRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("begin advance release rollout: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	locked, err := lockRollout(ctx, tx, releaseID)
	if err != nil {
		return domain.ReleaseRecord{}, err
	}
	if !locked.activeGray ||
		!slices.Contains([]domain.ReleaseRolloutStatus{domain.ReleaseRolloutRunning, domain.ReleaseRolloutWaiting, domain.ReleaseRolloutPaused}, locked.status) ||
		expectedStep >= 0 && locked.currentStep != expectedStep ||
		locked.currentStep >= len(locked.steps)-1 {
		return domain.ReleaseRecord{}, domain.ErrReleaseRolloutConflict
	}

	next := locked.currentStep + 1
	for next < len(locked.steps)-1 && locked.steps[next] <= locked.grayPercentage {
		next++
	}
	completed := next == len(locked.steps)-1
	if to := locked.steps[next]; to > locked.grayPercentage {
		if _, err := tx.Exec(ctx, `update release_records set gray_percentage = $2, updated_at = now() where id = $1`, releaseID, to); err != nil {
			return domain.ReleaseRecord{}, fmt.Errorf("update rollout gray percentage: %w", err)
		}
		if _, err := tx.Exec(ctx, `update release_routes set updated_at = now() where id = $1`, locked.routeID); err != nil {
			return domain.ReleaseRecord{}, fmt.Errorf("touch rollout route: %w", err)
		}
		detail := map[string]any{"from": locked.grayPercentage, "to": to, "rollout": true, "step": next}
		if err := insertReleaseEvent(ctx, tx, releaseID, domain.ReleaseEventGrayPercentageUpdated, detail, actorUserID); err != nil {
			return domain.ReleaseRecord{}, err
		}
	}

	status := domain.ReleaseRolloutRunning
	if completed {
		status = domain.ReleaseRolloutCompleted
	}
	if _, err := tx.Exec(ctx, `
		update release_rollouts
		set current_step = $2, status = $3, reason = '', next_step_at = now() + make_interval(mins => interval_minutes), updated_at = now()
		where release_id = $1
	`, releaseID, next, status); err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("advance release rollout: %w", err)
	}
	if completed {
		if err := insertReleaseEvent(ctx, tx, releaseID, domain.ReleaseEventRolloutCompleted, map[string]any{"steps": locked.steps}, actorUserID); err != nil {
			return domain.ReleaseRecord{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("commit advance release rollout: %w", err)
	}
	return r.GetRelease(ctx, releaseID)
}

// MarkReleaseRolloutWaiting 把到期的计划标为 waiting 并记下原因。计划已不在 expectedStep、已不是 running/waiting 时什么都不做。
// 状态或原因变化时写一条 rollout_waiting 操作记录，同一原因不重复写。
func (r *ReleaseRepository) MarkReleaseRolloutWaiting(ctx context.Context, releaseID string, expectedStep int, reason string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin mark release rollout waiting: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	locked, err := lockRollout(ctx, tx, releaseID)
	if err != nil {
		return err
	}
	if locked.currentStep != expectedStep ||
		locked.status != domain.ReleaseRolloutRunning && locked.status != domain.ReleaseRolloutWaiting ||
		locked.status == domain.ReleaseRolloutWaiting && locked.reason == reason {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		update release_rollouts set status = 'waiting', reason = $2, updated_at = now() where release_id = $1
	`, releaseID, reason); err != nil {
		return fmt.Errorf("mark release rollout waiting: %w", err)
	}
	if err := insertReleaseEvent(ctx, tx, releaseID, domain.ReleaseEventRolloutWaiting, map[string]any{"reason": reason, "step": locked.currentStep}, ""); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit mark release rollout waiting: %w", err)
	}
	return nil
}

// EndReleaseRollout 把灰度已不生效的计划标为 ended。
func (r *ReleaseRepository) EndReleaseRollout(ctx context.Context, releaseID string) error {
	if _, err := r.pool.Exec(ctx, `
		update release_rollouts set status = 'ended', reason = '', updated_at = now()
		where release_id = $1 and status <> 'ended'
	`, releaseID); err != nil {
		return fmt.Errorf("end release rollout: %w", err)
	}
	return nil
}

// PauseReleaseRollout 人工暂停 running、waiting 的计划。
func (r *ReleaseRepository) PauseReleaseRollout(ctx context.Context, releaseID string, actorUserID string) (domain.ReleaseRecord, error) {
	return r.setRolloutStatus(ctx, releaseID, actorUserID,
		[]domain.ReleaseRolloutStatus{domain.ReleaseRolloutRunning, domain.ReleaseRolloutWaiting},
		domain.ReleaseRolloutPaused, domain.ReleaseEventRolloutPaused)
}

// ResumeReleaseRollout 恢复 paused 的计划为 running。next_step_at 已过时下一次检查就会推进。
func (r *ReleaseRepository) ResumeReleaseRollout(ctx context.Context, releaseID string, actorUserID string) (domain.ReleaseRecord, error) {
	return r.setRolloutStatus(ctx, releaseID, actorUserID,
		[]domain.ReleaseRolloutStatus{domain.ReleaseRolloutPaused},
		domain.ReleaseRolloutRunning, domain.ReleaseEventRolloutResumed)
}

func (r *ReleaseRepository) setRolloutStatus(ctx context.Context, releaseID string, actorUserID string, from []domain.ReleaseRolloutStatus, to domain.ReleaseRolloutStatus, event domain.ReleaseEventKind) (domain.ReleaseRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("begin update release rollout: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	locked, err := lockRollout(ctx, tx, releaseID)
	if err != nil {
		return domain.ReleaseRecord{}, err
	}
	if !locked.activeGray || !slices.Contains(from, locked.status) {
		return domain.ReleaseRecord{}, domain.ErrReleaseRolloutConflict
	}
	if _, err := tx.Exec(ctx, `
		update release_rollouts set status = $2, reason = '', updated_at = now() where release_id = $1
	`, releaseID, to); err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("update release rollout status: %w", err)
	}
	if err := insertReleaseEvent(ctx, tx, releaseID, event, map[string]any{"step": locked.currentStep}, actorUserID); err != nil {
		return domain.ReleaseRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ReleaseRecord{}, fmt.Errorf("commit update release rollout: %w", err)
	}
	return r.GetRelease(ctx, releaseID)
}

// pauseRolloutForManualChange 在手动调整灰度比例的事务里调用：转全量时结束计划，其他比例暂停进行中的计划并记下原因。
func pauseRolloutForManualChange(ctx context.Context, tx pgx.Tx, releaseID string, promote bool, actorUserID string) error {
	if promote {
		return endRollouts(ctx, tx, releaseID)
	}
	var paused bool
	err := tx.QueryRow(ctx, `
		with paused as (
			update release_rollouts set status = 'paused', reason = $2, updated_at = now()
			where release_id = $1 and status in ('running', 'waiting')
			returning current_step
		)
		select exists(select 1 from paused)
	`, releaseID, domain.ReleaseRolloutReasonManual).Scan(&paused)
	if err != nil {
		return fmt.Errorf("pause release rollout: %w", err)
	}
	if !paused {
		return nil
	}
	return insertReleaseEvent(ctx, tx, releaseID, domain.ReleaseEventRolloutPaused, map[string]any{"reason": domain.ReleaseRolloutReasonManual}, actorUserID)
}

// endRollouts 在停用、替换发布的事务里结束这些发布的放量计划。
func endRollouts(ctx context.Context, tx pgx.Tx, releaseIDs ...string) error {
	if len(releaseIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		update release_rollouts set status = 'ended', reason = '', updated_at = now()
		where release_id = any($1::uuid[]) and status <> 'ended'
	`, releaseIDs); err != nil {
		return fmt.Errorf("end release rollouts: %w", err)
	}
	return nil
}
