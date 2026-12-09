package domain

import (
	"errors"
	"time"
)

// 分阶段自动放量，规则见 docs/release-rollouts.md。

var (
	ErrInvalidReleaseRollout = errors.New("invalid release rollout")
	// ErrReleaseRolloutNotFound 表示发布没有放量计划。
	ErrReleaseRolloutNotFound = errors.New("release rollout not found")
	// ErrReleaseRolloutConflict 表示放量计划当前的状态不允许这个操作，或推进时计划已被别人改动。
	ErrReleaseRolloutConflict = errors.New("release rollout conflict")
)

const (
	MinReleaseRolloutSteps           = 2
	MaxReleaseRolloutSteps           = 10
	MinReleaseRolloutIntervalMinutes = 5
	MaxReleaseRolloutIntervalMinutes = 1440
	// ReleaseRolloutCheckInterval 是检查到期计划的间隔。
	ReleaseRolloutCheckInterval = time.Minute
)

type ReleaseRolloutStatus string

const (
	ReleaseRolloutRunning   ReleaseRolloutStatus = "running"
	ReleaseRolloutWaiting   ReleaseRolloutStatus = "waiting"
	ReleaseRolloutPaused    ReleaseRolloutStatus = "paused"
	ReleaseRolloutCompleted ReleaseRolloutStatus = "completed"
	ReleaseRolloutEnded     ReleaseRolloutStatus = "ended"
)

// 放量计划停在当前比例的原因。
const (
	ReleaseRolloutReasonPolicyDisabled   = "policy_disabled"
	ReleaseRolloutReasonNoReports        = "no_reports"
	ReleaseRolloutReasonInsufficientData = "insufficient_data"
	ReleaseRolloutReasonUnhealthy        = "unhealthy"
	// ReleaseRolloutReasonManual 表示有人手动调整了灰度比例，计划自动暂停。
	ReleaseRolloutReasonManual = "manual"
)

const (
	ReleaseEventRolloutWaiting   ReleaseEventKind = "rollout_waiting"
	ReleaseEventRolloutCompleted ReleaseEventKind = "rollout_completed"
	ReleaseEventRolloutPaused    ReleaseEventKind = "rollout_paused"
	ReleaseEventRolloutResumed   ReleaseEventKind = "rollout_resumed"
)

// ReleaseRolloutInput 是创建比例灰度时附带的放量计划。
type ReleaseRolloutInput struct {
	Steps           []int
	IntervalMinutes int
}

type ReleaseRollout struct {
	ReleaseID       string
	Steps           []int
	IntervalMinutes int
	CurrentStep     int
	Status          ReleaseRolloutStatus
	Reason          string
	NextStepAt      time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// IsLastStep 表示已经在最后一步。
func (r ReleaseRollout) IsLastStep() bool {
	return r.CurrentStep >= len(r.Steps)-1
}

// ReleaseRolloutDue 是检查到期计划时需要的输入：计划本身，加上发布当前是否仍是生效中的比例灰度。
type ReleaseRolloutDue struct {
	Rollout ReleaseRollout
	// ActiveGray 为 false 时发布已被停用、替换或转全量，计划结束。
	ActiveGray bool
}

// ValidateReleaseRollout 校验放量计划：步骤数、比例严格递增且在 1 到 99 之间，第一步等于灰度创建时的比例。
func ValidateReleaseRollout(input ReleaseRolloutInput, grayPercentage int) error {
	if len(input.Steps) < MinReleaseRolloutSteps || len(input.Steps) > MaxReleaseRolloutSteps ||
		input.IntervalMinutes < MinReleaseRolloutIntervalMinutes || input.IntervalMinutes > MaxReleaseRolloutIntervalMinutes ||
		input.Steps[0] != grayPercentage {
		return ErrInvalidReleaseRollout
	}
	for i, step := range input.Steps {
		if step < 1 || step > 99 || i > 0 && step <= input.Steps[i-1] {
			return ErrInvalidReleaseRollout
		}
	}
	return nil
}

// ReleaseRolloutWaitReason 把健康判定转换成计划停在当前比例的原因；可以进入下一步时返回空字符串。
func ReleaseRolloutWaitReason(health ReleaseHealth) string {
	if !health.PolicyEnabled {
		return ReleaseRolloutReasonPolicyDisabled
	}
	switch health.Status {
	case ReleaseHealthHealthy:
		return ""
	case ReleaseHealthNoReports:
		return ReleaseRolloutReasonNoReports
	case ReleaseHealthUnhealthy:
		return ReleaseRolloutReasonUnhealthy
	default:
		return ReleaseRolloutReasonInsufficientData
	}
}
