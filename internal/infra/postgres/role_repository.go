package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RoleRepository 读写自定义角色、授权和角色申请，规则见 docs/permissions.md。
type RoleRepository struct {
	pool *pgxpool.Pool
}

func NewRoleRepository(pool *pgxpool.Pool) *RoleRepository {
	return &RoleRepository{pool: pool}
}

// ListCustomRoles 返回当前租户的自定义角色和每个角色的授权数。
func (r *RoleRepository) ListCustomRoles(ctx context.Context) ([]domain.Role, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, customRoleSelect+`
		where cr.tenant_id = $1
		order by cr.created_at asc
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query custom roles: %w", err)
	}
	defer rows.Close()

	roles := []domain.Role{}
	for rows.Next() {
		role, err := scanCustomRole(rows)
		if err != nil {
			return nil, err
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate custom roles: %w", err)
	}
	return roles, nil
}

func (r *RoleRepository) GetCustomRole(ctx context.Context, id string) (domain.Role, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Role{}, err
	}
	return scanCustomRole(r.pool.QueryRow(ctx, customRoleSelect+`
		where cr.tenant_id = $1 and cr.id = $2
	`, tenantID, id))
}

// CountBuiltinRoleBindings 返回当前租户里每个内置角色的授权数（含已过期）。
func (r *RoleRepository) CountBuiltinRoleBindings(ctx context.Context) (map[string]int, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		select role_key, count(*)::integer
		from role_bindings
		where tenant_id = $1 and role_key not like 'role-%'
		group by role_key
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("count role bindings: %w", err)
	}
	defer rows.Close()

	counts := map[string]int{}
	for rows.Next() {
		var key string
		var count int
		if err := rows.Scan(&key, &count); err != nil {
			return nil, fmt.Errorf("scan role binding count: %w", err)
		}
		counts[key] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role binding counts: %w", err)
	}
	return counts, nil
}

func (r *RoleRepository) CreateCustomRole(ctx context.Context, input domain.RoleInput, createdByUserID string) (domain.Role, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Role{}, err
	}
	id := newPrefixedID("role")
	if _, err := r.pool.Exec(ctx, `
		insert into custom_roles (id, tenant_id, name, description, scope, permissions, created_by_user_id)
		values ($1, $2, $3, $4, $5, $6, nullif($7, ''))
	`, id, tenantID, input.Name, input.Description, input.Scope, permissionStrings(input.Permissions), createdByUserID); err != nil {
		if isUniqueViolation(err) {
			return domain.Role{}, domain.ErrRoleNameConflict
		}
		if isForeignKeyViolation(err) {
			return domain.Role{}, domain.ErrInvalidRoleInput
		}
		return domain.Role{}, fmt.Errorf("insert custom role: %w", err)
	}
	return r.GetCustomRole(ctx, id)
}

func (r *RoleRepository) UpdateCustomRole(ctx context.Context, id string, input domain.RoleInput) (domain.Role, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Role{}, err
	}
	tag, err := r.pool.Exec(ctx, `
		update custom_roles
		set name = $3, description = $4, permissions = $5, updated_at = now()
		where tenant_id = $1 and id = $2
	`, tenantID, id, input.Name, input.Description, permissionStrings(input.Permissions))
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Role{}, domain.ErrRoleNameConflict
		}
		return domain.Role{}, fmt.Errorf("update custom role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Role{}, domain.ErrRoleNotFound
	}
	return r.GetCustomRole(ctx, id)
}

// DeleteCustomRole 删除没有授权和待审批申请的自定义角色；已结束的申请随之删除。
func (r *RoleRepository) DeleteCustomRole(ctx context.Context, id string) error {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete custom role: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	if _, err := tx.Exec(ctx, `select 1 from custom_roles where tenant_id = $1 and id = $2 for update`, tenantID, id); err != nil {
		return fmt.Errorf("lock custom role: %w", err)
	}
	var inUse bool
	if err := tx.QueryRow(ctx, `
		select exists(select 1 from role_bindings where tenant_id = $1 and role_key = $2)
			or exists(select 1 from role_requests where tenant_id = $1 and role_key = $2 and status = 'pending')
	`, tenantID, id).Scan(&inUse); err != nil {
		return fmt.Errorf("check custom role usage: %w", err)
	}
	if inUse {
		return domain.ErrRoleInUse
	}
	if _, err := tx.Exec(ctx, `delete from role_requests where tenant_id = $1 and role_key = $2`, tenantID, id); err != nil {
		return fmt.Errorf("delete custom role requests: %w", err)
	}
	tag, err := tx.Exec(ctx, `delete from custom_roles where tenant_id = $1 and id = $2`, tenantID, id)
	if err != nil {
		return fmt.Errorf("delete custom role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrRoleNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete custom role: %w", err)
	}
	return nil
}

func (r *RoleRepository) ListRoleBindings(ctx context.Context, filters domain.RoleBindingFilters) ([]domain.RoleBinding, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return listRoleBindings(ctx, r.pool, tenantID, filters)
}

func (r *RoleRepository) GetRoleBinding(ctx context.Context, id string) (domain.RoleBinding, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleBinding{}, err
	}
	return getRoleBinding(ctx, r.pool, tenantID, "b.id = $2", id)
}

// FindRoleBinding 按「用户 + 角色 + 应用」查找授权，不存在时返回 ErrRoleBindingNotFound。
func (r *RoleRepository) FindRoleBinding(ctx context.Context, userID string, roleKey string, applicationID string) (domain.RoleBinding, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleBinding{}, err
	}
	var id string
	if err := r.pool.QueryRow(ctx, `
		select id from role_bindings
		where tenant_id = $1 and user_id = $2 and role_key = $3 and coalesce(application_id, '') = $4
	`, tenantID, userID, roleKey, applicationID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RoleBinding{}, domain.ErrRoleBindingNotFound
		}
		return domain.RoleBinding{}, fmt.Errorf("find role binding: %w", err)
	}
	return getRoleBinding(ctx, r.pool, tenantID, "b.id = $2", id)
}

func (r *RoleRepository) UpsertRoleBinding(ctx context.Context, grant domain.RoleGrant) (domain.RoleBinding, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.RoleBinding{}, fmt.Errorf("begin upsert role binding: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	id, err := upsertRoleBinding(ctx, tx, grant)
	if err != nil {
		return domain.RoleBinding{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.RoleBinding{}, fmt.Errorf("commit upsert role binding: %w", err)
	}
	return getRoleBinding(ctx, r.pool, grant.TenantID, "b.id = $2", id)
}

// DeleteRoleBinding 收回授权。应用至少保留一条永久的负责人授权。
func (r *RoleRepository) DeleteRoleBinding(ctx context.Context, id string) error {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete role binding: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	var roleKey, applicationID string
	var expiresAt *time.Time
	if err := tx.QueryRow(ctx, `
		select role_key, coalesce(application_id, ''), expires_at
		from role_bindings
		where tenant_id = $1 and id = $2
		for update
	`, tenantID, id).Scan(&roleKey, &applicationID, &expiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrRoleBindingNotFound
		}
		return fmt.Errorf("query role binding before delete: %w", err)
	}
	if roleKey == domain.RoleOwner && applicationID != "" && expiresAt == nil {
		// 锁住应用，避免两个人同时收回最后两条负责人授权。
		if _, err := tx.Exec(ctx, `select 1 from applications where id = $1 for update`, applicationID); err != nil {
			return fmt.Errorf("lock application: %w", err)
		}
		var others int
		if err := tx.QueryRow(ctx, `
			select count(*)::integer from role_bindings
			where application_id = $1 and role_key = $2 and expires_at is null and id <> $3
		`, applicationID, domain.RoleOwner, id).Scan(&others); err != nil {
			return fmt.Errorf("count application owners: %w", err)
		}
		if others == 0 {
			return domain.ErrLastOwner
		}
	}
	if _, err := tx.Exec(ctx, `delete from role_bindings where id = $1`, id); err != nil {
		return fmt.Errorf("delete role binding: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete role binding: %w", err)
	}
	return nil
}

func (r *RoleRepository) CreateRoleRequest(ctx context.Context, requesterUserID string, input domain.RoleRequestInput) (domain.RoleRequest, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.RoleRequest{}, fmt.Errorf("begin create role request: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	id := newPrefixedID("rr")
	tag, err := tx.Exec(ctx, `
		insert into role_requests (id, tenant_id, requester_user_id, role_key, application_id, reason, duration_days, status)
		select $1, $2, $3, $4, nullif($5, ''), $6, nullif($7::integer, 0), 'pending'
		where $5 = '' or exists(select 1 from applications where id = $5 and tenant_id = $2)
	`, id, tenantID, requesterUserID, input.RoleKey, input.ApplicationID, input.Reason, input.DurationDays)
	if err == nil && tag.RowsAffected() == 0 {
		return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
	}
	if err != nil {
		if isUniqueViolation(err) {
			return domain.RoleRequest{}, domain.ErrRoleRequestConflict
		}
		if isForeignKeyViolation(err) || isCheckViolation(err) {
			return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
		}
		return domain.RoleRequest{}, fmt.Errorf("insert role request: %w", err)
	}
	notifyErr := enqueueRoleRequestNotificationsSafely(ctx, tx, id)
	if err := tx.Commit(ctx); err != nil {
		return domain.RoleRequest{}, fmt.Errorf("commit create role request: %w", err)
	}
	if notifyErr != nil {
		// 申请已经提交，通知没写进去只记日志：通知是次要功能，不能让申请失败。
		slog.WarnContext(ctx, "enqueue role request notification failed", "request", id, "error", notifyErr)
	}
	return r.GetRoleRequest(ctx, id)
}

// enqueueRoleRequestNotificationsSafely 在 savepoint 里给申请所属应用订阅了 role_request.created 的通道写投递。
// 只有应用级申请有所属应用；租户级申请没有应用通道，不发。写入失败只回滚到 savepoint，申请照常提交。
func enqueueRoleRequestNotificationsSafely(ctx context.Context, tx pgx.Tx, requestID string) error {
	if _, err := tx.Exec(ctx, `savepoint role_request_notifications`); err != nil {
		return fmt.Errorf("savepoint role request notifications: %w", err)
	}
	if err := enqueueRoleRequestNotifications(ctx, tx, requestID); err != nil {
		if _, rollbackErr := tx.Exec(ctx, `rollback to savepoint role_request_notifications`); rollbackErr != nil {
			return fmt.Errorf("%w; rollback savepoint: %v", err, rollbackErr)
		}
		return err
	}
	return nil
}

func enqueueRoleRequestNotifications(ctx context.Context, tx pgx.Tx, requestID string) error {
	var applicationID, applicationSlug, applicationName, ownerUserID string
	var requesterName, roleKey, customRoleName, reason string
	var durationDays int
	err := tx.QueryRow(ctx, `
		select coalesce(a.id, ''), coalesce(a.slug, ''), coalesce(a.name, ''), coalesce(a.owner_user_id, ''),
			u.name, q.role_key, coalesce(cr.name, ''), q.reason, coalesce(q.duration_days, 0)
		from role_requests q
		join users u on u.id = q.requester_user_id
		left join applications a on a.id = q.application_id
		left join custom_roles cr on cr.id = q.role_key and cr.tenant_id = q.tenant_id
		where q.id = $1
	`, requestID).Scan(&applicationID, &applicationSlug, &applicationName, &ownerUserID,
		&requesterName, &roleKey, &customRoleName, &reason, &durationDays)
	if err != nil {
		return fmt.Errorf("query role request for notification: %w", err)
	}
	if applicationID == "" {
		return nil
	}
	roleName, _ := roleDisplay(roleKey, customRoleName, "")
	raw, err := json.Marshal(map[string]any{
		"applicationId":   applicationID,
		"applicationName": applicationName,
		"applicationSlug": applicationSlug,
		"ownerUserId":     ownerUserID,
		"requestId":       requestID,
		"requesterName":   requesterName,
		"roleName":        roleName,
		"reason":          reason,
		"durationDays":    durationDays,
	})
	if err != nil {
		return fmt.Errorf("encode role request notification: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into notification_deliveries (channel_id, role_request_id, event_type, payload, status, next_attempt_at)
		select c.id, $1, $2, $3, 'pending', now()
		from notification_channels c
		where c.application_id = $4 and c.enabled and $2::text = any(c.events)
		on conflict (channel_id, role_request_id) where role_request_id is not null do nothing
	`, requestID, string(domain.NotificationEventRoleRequestCreated), raw, applicationID); err != nil {
		return fmt.Errorf("enqueue role request notifications: %w", err)
	}
	return nil
}

func (r *RoleRepository) GetRoleRequest(ctx context.Context, id string) (domain.RoleRequest, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	requests, err := listRoleRequests(ctx, r.pool, tenantID, "and q.id = $2", id)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	if len(requests) == 0 {
		return domain.RoleRequest{}, domain.ErrRoleRequestNotFound
	}
	return requests[0], nil
}

// ListRoleRequests 按创建时间倒序返回申请，最多 500 条。
func (r *RoleRepository) ListRoleRequests(ctx context.Context, filters domain.RoleRequestFilters) ([]domain.RoleRequest, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return listRoleRequests(ctx, r.pool, tenantID, `
		and ($2::text = '' or q.requester_user_id = $2)
		and ($3::text = '' or q.status = $3)
	`, filters.RequesterUserID, string(filters.Status))
}

// DecideRoleRequest 处理一条待审批申请；通过时在同一个事务里写入授权。
func (r *RoleRepository) DecideRoleRequest(ctx context.Context, decision domain.RoleRequestDecision) (domain.RoleRequest, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.RoleRequest{}, fmt.Errorf("begin decide role request: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	tag, err := tx.Exec(ctx, `
		update role_requests
		set status = $3, reviewer_user_id = nullif($4, ''), review_comment = $5, reviewed_at = $6, updated_at = now()
		where tenant_id = $1 and id = $2 and status = 'pending'
	`, tenantID, decision.RequestID, decision.Status, decision.ReviewerUserID, decision.ReviewComment, decision.ReviewedAt)
	if err != nil {
		return domain.RoleRequest{}, fmt.Errorf("update role request: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.RoleRequest{}, domain.ErrRoleRequestNotPending
	}
	if decision.Grant != nil {
		if _, err := upsertRoleBinding(ctx, tx, *decision.Grant); err != nil {
			return domain.RoleRequest{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.RoleRequest{}, fmt.Errorf("commit decide role request: %w", err)
	}
	return r.GetRoleRequest(ctx, decision.RequestID)
}

// upsertRoleBinding 写入或更新一条授权，应用必须属于授权所在租户。
func upsertRoleBinding(ctx context.Context, tx pgx.Tx, grant domain.RoleGrant) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `
		insert into role_bindings (id, tenant_id, user_id, role_key, application_id, expires_at, source, request_id, granted_by_user_id)
		select $1, $2, $3, $4, nullif($5, ''), $6, $7, nullif($8, ''), nullif($9, '')
		where $5 = '' or exists(select 1 from applications where id = $5 and tenant_id = $2)
		on conflict (user_id, role_key, coalesce(application_id, '')) do update set
			expires_at = excluded.expires_at,
			source = excluded.source,
			request_id = excluded.request_id,
			granted_by_user_id = excluded.granted_by_user_id,
			updated_at = now()
		returning id
	`, newPrefixedID("rb"), grant.TenantID, grant.UserID, grant.RoleKey, grant.ApplicationID, grant.ExpiresAt,
		grant.Source, grant.RequestID, grant.GrantedByUserID).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domain.ErrInvalidRoleBindingInput
		}
		if isForeignKeyViolation(err) || isCheckViolation(err) {
			// 用户不存在或不属于该租户。
			return "", domain.ErrInvalidRoleBindingInput
		}
		return "", fmt.Errorf("upsert role binding: %w", err)
	}
	return id, nil
}

// insertOwnerBinding 给新建应用的负责人授予永久的 Owner 角色，和应用在同一个事务里写入。
func insertOwnerBinding(ctx context.Context, tx pgx.Tx, tenantID string, applicationID string, userID string) error {
	_, err := upsertRoleBinding(ctx, tx, domain.RoleGrant{
		TenantID:      tenantID,
		UserID:        userID,
		RoleKey:       domain.RoleOwner,
		ApplicationID: applicationID,
		Source:        domain.RoleBindingSourceBootstrap,
	})
	return err
}

const roleBindingSelect = `
	select
		b.id,
		b.user_id,
		u.name,
		u.avatar_url,
		u.email,
		b.role_key,
		coalesce(cr.name, ''),
		coalesce(cr.scope, ''),
		coalesce(b.application_id, ''),
		coalesce(a.slug, ''),
		coalesce(a.name, ''),
		b.expires_at,
		b.source,
		coalesce(b.request_id, ''),
		coalesce(g.id, ''),
		coalesce(g.name, ''),
		coalesce(g.avatar_url, ''),
		b.created_at,
		b.updated_at
	from role_bindings b
	join users u on u.id = b.user_id
	left join applications a on a.id = b.application_id
	left join custom_roles cr on cr.id = b.role_key and cr.tenant_id = b.tenant_id
	left join users g on g.id = b.granted_by_user_id
`

func listRoleBindings(ctx context.Context, querier applicationQuerier, tenantID string, filters domain.RoleBindingFilters) ([]domain.RoleBinding, error) {
	rows, err := querier.Query(ctx, roleBindingSelect+`
		where ($1::text = '' or b.tenant_id = $1)
			and coalesce(b.application_id, '') = $2
			and ($3::text = '' or b.user_id = $3)
		order by b.created_at asc, b.id asc
	`, tenantID, filters.ApplicationID, filters.UserID)
	if err != nil {
		return nil, fmt.Errorf("query role bindings: %w", err)
	}
	defer rows.Close()

	bindings := []domain.RoleBinding{}
	for rows.Next() {
		binding, err := scanRoleBinding(rows)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role bindings: %w", err)
	}
	return bindings, nil
}

func getRoleBinding(ctx context.Context, querier applicationQuerier, tenantID string, condition string, value string) (domain.RoleBinding, error) {
	binding, err := scanRoleBinding(querier.QueryRow(ctx, roleBindingSelect+`
		where b.tenant_id = $1 and `+condition, tenantID, value))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.RoleBinding{}, domain.ErrRoleBindingNotFound
	}
	return binding, err
}

func scanRoleBinding(row pgx.Row) (domain.RoleBinding, error) {
	var binding domain.RoleBinding
	var customName, customScope string
	var grantedBy domain.UserSummary
	if err := row.Scan(
		&binding.ID,
		&binding.User.ID,
		&binding.User.Name,
		&binding.User.AvatarURL,
		&binding.UserEmail,
		&binding.RoleKey,
		&customName,
		&customScope,
		&binding.ApplicationID,
		&binding.ApplicationSlug,
		&binding.ApplicationName,
		&binding.ExpiresAt,
		&binding.Source,
		&binding.RequestID,
		&grantedBy.ID,
		&grantedBy.Name,
		&grantedBy.AvatarURL,
		&binding.CreatedAt,
		&binding.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RoleBinding{}, err
		}
		return domain.RoleBinding{}, fmt.Errorf("scan role binding: %w", err)
	}
	binding.RoleName, binding.RoleScope = roleDisplay(binding.RoleKey, customName, customScope)
	if grantedBy.ID != "" {
		binding.GrantedBy = &grantedBy
	}
	return binding, nil
}

func listRoleRequests(ctx context.Context, querier applicationQuerier, tenantID string, condition string, args ...any) ([]domain.RoleRequest, error) {
	rows, err := querier.Query(ctx, `
		select
			q.id,
			q.requester_user_id,
			u.name,
			u.avatar_url,
			q.role_key,
			coalesce(cr.name, ''),
			coalesce(cr.scope, ''),
			coalesce(q.application_id, ''),
			coalesce(a.slug, ''),
			coalesce(a.name, ''),
			q.reason,
			coalesce(q.duration_days, 0),
			q.status,
			coalesce(rv.id, ''),
			coalesce(rv.name, ''),
			coalesce(rv.avatar_url, ''),
			q.review_comment,
			q.reviewed_at,
			q.created_at,
			q.updated_at
		from role_requests q
		join users u on u.id = q.requester_user_id
		left join applications a on a.id = q.application_id
		left join custom_roles cr on cr.id = q.role_key and cr.tenant_id = q.tenant_id
		left join users rv on rv.id = q.reviewer_user_id
		where q.tenant_id = $1 `+condition+`
		order by q.created_at desc, q.id desc
		limit 500
	`, append([]any{tenantID}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("query role requests: %w", err)
	}
	defer rows.Close()

	requests := []domain.RoleRequest{}
	for rows.Next() {
		var request domain.RoleRequest
		var customName, customScope string
		var reviewer domain.UserSummary
		if err := rows.Scan(
			&request.ID,
			&request.Requester.ID,
			&request.Requester.Name,
			&request.Requester.AvatarURL,
			&request.RoleKey,
			&customName,
			&customScope,
			&request.ApplicationID,
			&request.ApplicationSlug,
			&request.ApplicationName,
			&request.Reason,
			&request.DurationDays,
			&request.Status,
			&reviewer.ID,
			&reviewer.Name,
			&reviewer.AvatarURL,
			&request.ReviewComment,
			&request.ReviewedAt,
			&request.CreatedAt,
			&request.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan role request: %w", err)
		}
		request.RoleName, request.RoleScope = roleDisplay(request.RoleKey, customName, customScope)
		if reviewer.ID != "" {
			request.Reviewer = &reviewer
		}
		requests = append(requests, request)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role requests: %w", err)
	}
	return requests, nil
}

// roleDisplay 返回角色名称和范围：内置角色从代码取，自定义角色从关联查询取。
func roleDisplay(key string, customName string, customScope string) (string, domain.RoleScope) {
	if role, ok := domain.BuiltinRole(key); ok {
		return role.Name, role.Scope
	}
	return customName, domain.RoleScope(customScope)
}

const customRoleSelect = `
	select
		cr.id,
		cr.name,
		cr.description,
		cr.scope,
		cr.permissions,
		(select count(*)::integer from role_bindings b where b.tenant_id = cr.tenant_id and b.role_key = cr.id),
		cr.created_at,
		cr.updated_at
	from custom_roles cr
`

func scanCustomRole(row pgx.Row) (domain.Role, error) {
	var role domain.Role
	var permissions []string
	if err := row.Scan(&role.Key, &role.Name, &role.Description, &role.Scope, &permissions, &role.BindingCount, &role.CreatedAt, &role.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Role{}, domain.ErrRoleNotFound
		}
		return domain.Role{}, fmt.Errorf("scan custom role: %w", err)
	}
	role.Permissions = make([]domain.Permission, 0, len(permissions))
	for _, permission := range permissions {
		role.Permissions = append(role.Permissions, domain.Permission(permission))
	}
	return role, nil
}

func permissionStrings(permissions []domain.Permission) []string {
	values := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		values = append(values, string(permission))
	}
	return values
}
