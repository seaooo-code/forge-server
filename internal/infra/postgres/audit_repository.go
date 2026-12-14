package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AuditRepository 读写审计日志，规则见 docs/audit-logs.md。
type AuditRepository struct {
	pool *pgxpool.Pool
}

func NewAuditRepository(pool *pgxpool.Pool) *AuditRepository {
	return &AuditRepository{pool: pool}
}

// InsertAuditLog 写一条审计日志。租户取 log.TenantID，不看 context：登录时 context 里还没有租户。
func (r *AuditRepository) InsertAuditLog(ctx context.Context, log domain.AuditLog) error {
	params, err := json.Marshal(log.Params)
	if err != nil {
		return fmt.Errorf("encode audit params: %w", err)
	}
	var request any
	if len(log.Request) > 0 {
		request = []byte(log.Request)
	}
	if _, err := r.pool.Exec(ctx, `
		insert into audit_logs (tenant_id, actor_user_id, actor_name, action, resource_type, resource_id,
			method, path, route, params, request, status, request_id, ip, user_agent)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	`, log.TenantID, log.ActorUserID, log.ActorName, log.Action, log.ResourceType, log.ResourceID,
		log.Method, log.Path, log.Route, params, request, log.Status, log.RequestID, log.IP, log.UserAgent); err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

const auditLogFilterSQL = `
	where ($1::text = '' or tenant_id = $1)
		and ($2::text = '' or action = $2)
		and ($3::text = '' or resource_type = $3)
		and ($4::text = '' or resource_id = $4)
		and ($5::text = '' or actor_user_id = $5)
		and ($6::text = '' or ($6 = 'success' and status < 400) or ($6 = 'failure' and status >= 400))
`

// ListAuditLogs 按当前租户列出审计日志，最新的在前。
func (r *AuditRepository) ListAuditLogs(ctx context.Context, filters domain.AuditLogFilters) ([]domain.AuditLog, int, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return nil, 0, err
	}
	args := []any{tenantID, filters.Action, filters.ResourceType, filters.ResourceID, filters.ActorUserID, filters.Result}
	var total int
	if err := r.pool.QueryRow(ctx, `select count(*)::integer from audit_logs `+auditLogFilterSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit logs: %w", err)
	}
	rows, err := r.pool.Query(ctx, auditLogSelectSQL+auditLogFilterSQL+`
		order by created_at desc, id desc
		limit nullif($7, 0) offset $8
	`, append(args, filters.Pagination.Limit(), filters.Pagination.Offset())...)
	if err != nil {
		return nil, 0, fmt.Errorf("query audit logs: %w", err)
	}
	defer rows.Close()
	logs := []domain.AuditLog{}
	for rows.Next() {
		log, err := scanAuditLog(rows)
		if err != nil {
			return nil, 0, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate audit logs: %w", err)
	}
	return logs, total, nil
}

// GetAuditLog 读一条审计日志，不在当前租户时返回 ErrAuditLogNotFound。
func (r *AuditRepository) GetAuditLog(ctx context.Context, id int64) (domain.AuditLog, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.AuditLog{}, err
	}
	return scanAuditLog(r.pool.QueryRow(ctx, auditLogSelectSQL+` where id = $1 and ($2::text = '' or tenant_id = $2)`, id, tenantID))
}

// DeleteAuditLogsBefore 删除早于 before 的审计日志，返回删除的行数。
func (r *AuditRepository) DeleteAuditLogsBefore(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `delete from audit_logs where created_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("delete expired audit logs: %w", err)
	}
	return tag.RowsAffected(), nil
}

const auditLogSelectSQL = `
	select id, tenant_id, actor_user_id, actor_name, action, resource_type, resource_id,
		method, path, route, params, request, status, request_id, ip, user_agent, created_at
	from audit_logs
`

func scanAuditLog(row pgx.Row) (domain.AuditLog, error) {
	var log domain.AuditLog
	var params, request []byte
	if err := row.Scan(&log.ID, &log.TenantID, &log.ActorUserID, &log.ActorName, &log.Action, &log.ResourceType, &log.ResourceID,
		&log.Method, &log.Path, &log.Route, &params, &request, &log.Status, &log.RequestID, &log.IP, &log.UserAgent, &log.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AuditLog{}, domain.ErrAuditLogNotFound
		}
		return domain.AuditLog{}, fmt.Errorf("scan audit log: %w", err)
	}
	log.Params = map[string]string{}
	if err := json.Unmarshal(params, &log.Params); err != nil {
		return domain.AuditLog{}, fmt.Errorf("decode audit params: %w", err)
	}
	if len(request) > 0 {
		log.Request = json.RawMessage(request)
	}
	return log, nil
}
