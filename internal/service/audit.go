package service

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"forge-server/internal/domain"
)

const (
	auditCleanupInterval = 24 * time.Hour
	// auditWriteTimeout 是写一条审计日志的超时。写入发生在响应之后，不能无限等。
	auditWriteTimeout = 5 * time.Second
	// maxAuditFieldRunes 限制 path、user agent 等文本字段的长度，避免异常请求撑大日志。
	maxAuditFieldRunes = 512
)

type AuditRepository interface {
	InsertAuditLog(ctx context.Context, log domain.AuditLog) error
	ListAuditLogs(ctx context.Context, filters domain.AuditLogFilters) ([]domain.AuditLog, int, error)
	GetAuditLog(ctx context.Context, id int64) (domain.AuditLog, error)
	DeleteAuditLogsBefore(ctx context.Context, before time.Time) (int64, error)
}

// AuditService 记录和查询审计日志，规则见 docs/audit-logs.md。
type AuditService struct {
	repository AuditRepository
	logger     *slog.Logger
	now        func() time.Time
}

func NewAuditService(repository AuditRepository, logger *slog.Logger) *AuditService {
	return &AuditService{repository: repository, logger: logger, now: time.Now}
}

// Record 写一条审计日志。写失败只记错误日志，不影响业务请求：响应已经发出去了。
func (s *AuditService) Record(ctx context.Context, log domain.AuditLog) {
	if s == nil || s.repository == nil {
		return
	}
	if strings.TrimSpace(log.TenantID) == "" || strings.TrimSpace(log.Action) == "" {
		s.logger.WarnContext(ctx, "audit log skipped: missing tenant or action", "action", log.Action, "path", log.Path)
		return
	}
	log.Path = truncateAuditField(log.Path)
	log.Route = truncateAuditField(log.Route)
	log.UserAgent = truncateAuditField(log.UserAgent)
	log.ResourceID = truncateAuditField(log.ResourceID)
	if log.Params == nil {
		log.Params = map[string]string{}
	}
	// 客户端断开连接也要写完，所以不用请求的取消信号。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditWriteTimeout)
	defer cancel()
	if err := s.repository.InsertAuditLog(writeCtx, log); err != nil {
		s.logger.ErrorContext(ctx, "write audit log failed", "action", log.Action, "path", log.Path, "error", err)
	}
}

func (s *AuditService) ListAuditLogs(ctx context.Context, filters domain.AuditLogFilters) ([]domain.AuditLog, int, error) {
	normalized := domain.AuditLogFilters{
		Action:       strings.TrimSpace(filters.Action),
		ResourceType: strings.TrimSpace(filters.ResourceType),
		ResourceID:   strings.TrimSpace(filters.ResourceID),
		ActorUserID:  strings.TrimSpace(filters.ActorUserID),
		Result:       strings.TrimSpace(filters.Result),
		Pagination:   filters.Pagination,
	}
	if !normalized.Pagination.IsValid() ||
		normalized.Result != "" && normalized.Result != domain.AuditResultSuccess && normalized.Result != domain.AuditResultFailure {
		return nil, 0, domain.ErrInvalidAuditLogFilter
	}
	return s.repository.ListAuditLogs(ctx, normalized)
}

func (s *AuditService) GetAuditLog(ctx context.Context, id int64) (domain.AuditLog, error) {
	if id <= 0 {
		return domain.AuditLog{}, domain.ErrAuditLogNotFound
	}
	return s.repository.GetAuditLog(ctx, id)
}

// Run 每天清理一次过期的审计日志，直到 ctx 结束。
func (s *AuditService) Run(ctx context.Context) {
	s.deleteExpired(ctx)
	ticker := time.NewTicker(auditCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.deleteExpired(ctx)
		}
	}
}

func (s *AuditService) deleteExpired(ctx context.Context) {
	before := s.now().UTC().AddDate(0, 0, -domain.AuditLogRetentionDays)
	deleted, err := s.repository.DeleteAuditLogsBefore(ctx, before)
	if err != nil {
		s.logger.ErrorContext(ctx, "delete expired audit logs failed", "error", err)
		return
	}
	if deleted > 0 {
		s.logger.InfoContext(ctx, "expired audit logs deleted", "rows", deleted)
	}
}

func truncateAuditField(value string) string {
	if utf8.RuneCountInString(value) <= maxAuditFieldRunes {
		return value
	}
	return string([]rune(value)[:maxAuditFieldRunes])
}
