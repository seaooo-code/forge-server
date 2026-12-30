package domain

import (
	"encoding/json"
	"errors"
	"time"
)

// 审计日志，规则见 docs/audit-logs.md。

var (
	ErrAuditLogNotFound      = errors.New("audit log not found")
	ErrInvalidAuditLogFilter = errors.New("invalid audit log filter")
)

const (
	// AuditLogRetentionDays 是审计日志的保留天数，过期的由 API 进程每天清理一次。
	AuditLogRetentionDays = 365
	// MaxAuditRequestBytes 是请求体超过多大时不再保存内容，只记 {"_truncated": true}。
	MaxAuditRequestBytes = 16 << 10
)

// 审计结果筛选：成功是状态码小于 400。
const (
	AuditResultSuccess = "success"
	AuditResultFailure = "failure"
)

// 不经过通用写操作中间件、由处理函数直接记录的动作。
const (
	AuditActionLogin          = "auth.login"
	AuditActionLogout         = "auth.logout"
	AuditActionSwitchTenant   = "auth.switch_tenant"
	AuditActionUsernameUpdate = "auth.local_username_update"
	AuditActionPasswordUpdate = "auth.local_password_update"
	AuditActionPasswordReset  = "auth.local_password_reset"
)

type AuditLog struct {
	ID           int64
	TenantID     string
	ActorUserID  string
	ActorName    string
	Action       string
	ResourceType string
	ResourceID   string
	Method       string
	Path         string
	Route        string
	Params       map[string]string
	// Request 是脱敏后的请求体，没有时为空。
	Request   json.RawMessage
	Status    int
	RequestID string
	IP        string
	UserAgent string
	CreatedAt time.Time
}

// Succeeded 表示操作成功（状态码小于 400）。
func (l AuditLog) Succeeded() bool {
	return l.Status > 0 && l.Status < 400
}

type AuditLogFilters struct {
	Action       string
	ResourceType string
	ResourceID   string
	ActorUserID  string
	// Result 为 success、failure 或空（全部）。
	Result     string
	Pagination Pagination
}
