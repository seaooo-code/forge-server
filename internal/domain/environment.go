package domain

import (
	"errors"
	"time"
)

var (
	ErrEnvironmentNotFound     = errors.New("environment not found")
	ErrInvalidEnvironmentInput = errors.New("invalid environment request")
	// ErrEnvironmentOrderOutdated 表示提交的顺序和现有环境对不上：调整期间有人增加了环境。
	ErrEnvironmentOrderOutdated = errors.New("environment order outdated")
)

type EnvironmentStatus string

const (
	EnvironmentStatusHealthy EnvironmentStatus = "healthy"
	EnvironmentStatusGray    EnvironmentStatus = "gray"
	DefaultEnvironmentIcon                     = "development"
)

// EnvironmentTones 是环境可选的颜色，数据库约束（migrations/000027）和前端调色板与它保持一致。
var EnvironmentTones = []string{
	"rose", "orange", "amber", "lime", "emerald", "teal",
	"sky", "blue", "indigo", "violet", "fuchsia", "slate",
}

type Environment struct {
	Code                     string
	Icon                     string
	Name                     string
	Status                   EnvironmentStatus
	Tone                     string
	Description              string
	StorageConfigurationID   string
	StorageConfigurationName string
	// AllowTestPlans 表示该环境里的提测单会在 manifest 解析中生效，默认关闭，见 docs/test-plans.md。
	AllowTestPlans bool
	// DefaultUpdateMode 是新建发布不指定生效方式时使用的值，见 docs/client-protocol.md。
	DefaultUpdateMode UpdateMode
	// Protected 表示在该环境发布、回滚还需要 release:protected，见 docs/permissions.md。
	Protected bool
	UpdatedAt time.Time
}

type EnvironmentInput struct {
	Code                   string
	Icon                   string
	Name                   string
	Status                 EnvironmentStatus
	Tone                   string
	Description            string
	StorageConfigurationID string
	AllowTestPlans         bool
	DefaultUpdateMode      UpdateMode
	Protected              bool
}

func (s EnvironmentStatus) Label() string {
	switch s {
	case EnvironmentStatusHealthy:
		return "健康"
	case EnvironmentStatusGray:
		return "灰度中"
	default:
		return string(s)
	}
}

func IsValidEnvironmentStatus(status EnvironmentStatus) bool {
	switch status {
	case EnvironmentStatusHealthy, EnvironmentStatusGray:
		return true
	default:
		return false
	}
}
