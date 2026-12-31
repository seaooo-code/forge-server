package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type EnvironmentRepository struct {
	pool *pgxpool.Pool
}

func NewEnvironmentRepository(pool *pgxpool.Pool) *EnvironmentRepository {
	return &EnvironmentRepository{pool: pool}
}

func (r *EnvironmentRepository) ListEnvironments(ctx context.Context) ([]domain.Environment, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		select
			e.code,
			e.name,
			e.status,
			e.tone,
			e.icon,
			e.description,
			coalesce(e.storage_configuration_id, '') as storage_configuration_id,
			coalesce(s.name, '') as storage_configuration_name,
			e.allow_test_plans,
			e.default_update_mode,
			e.protected,
			e.updated_at
		from environments e
		left join storage_configurations s on s.id = e.storage_configuration_id
		where $1::text = '' or e.tenant_id = $1
		order by e.sort_order asc, e.code asc
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query environments: %w", err)
	}
	defer rows.Close()

	environments := make([]domain.Environment, 0)
	for rows.Next() {
		environment, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		environments = append(environments, environment)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate environments: %w", err)
	}

	return environments, nil
}

func (r *EnvironmentRepository) CreateEnvironment(ctx context.Context, input domain.EnvironmentInput) (domain.Environment, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Environment{}, err
	}
	environment, err := scanEnvironment(r.pool.QueryRow(ctx, `
		with inserted as (
			insert into environments (
				id,
				tenant_id,
				code,
				name,
				status,
				tone,
				icon,
				description,
				storage_configuration_id,
				allow_test_plans,
				default_update_mode,
				protected,
				sort_order
			) values (
				$8,
				$9,
				$1,
				$2,
				$3,
				$4,
				$12,
				$5,
				$6,
				$7,
				$10,
				$11,
				coalesce((select max(sort_order) + 10 from environments where tenant_id = $9), 10)
			)
			returning
				code,
				name,
				status,
				tone,
				icon,
				description,
				storage_configuration_id,
				allow_test_plans,
				default_update_mode,
				protected,
				updated_at
		)
		select
			i.code,
			i.name,
			i.status,
			i.tone,
			i.icon,
			i.description,
			coalesce(i.storage_configuration_id, '') as storage_configuration_id,
			coalesce(s.name, '') as storage_configuration_name,
			i.allow_test_plans,
			i.default_update_mode,
			i.protected,
			i.updated_at
		from inserted i
		left join storage_configurations s on s.id = i.storage_configuration_id
	`,
		input.Code,
		input.Name,
		input.Status,
		input.Tone,
		input.Description,
		input.StorageConfigurationID,
		input.AllowTestPlans,
		newPrefixedID("env"),
		tenantID,
		input.DefaultUpdateMode,
		input.Protected,
		input.Icon,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Environment{}, domain.ErrInvalidEnvironmentInput
		}
		if isForeignKeyViolation(err) {
			// 存储配置不存在，或者属于其他租户。
			return domain.Environment{}, domain.ErrStorageConfigurationNotFound
		}
		return domain.Environment{}, fmt.Errorf("insert environment: %w", err)
	}
	return environment, nil
}

func (r *EnvironmentRepository) GetEnvironmentDetail(ctx context.Context, code string) (domain.Environment, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Environment{}, err
	}
	environment, err := scanEnvironment(r.pool.QueryRow(ctx, `
		select
			e.code,
			e.name,
			e.status,
			e.tone,
			e.icon,
			e.description,
			coalesce(e.storage_configuration_id, '') as storage_configuration_id,
			coalesce(s.name, '') as storage_configuration_name,
			e.allow_test_plans,
			e.default_update_mode,
			e.protected,
			e.updated_at
		from environments e
		left join storage_configurations s on s.id = e.storage_configuration_id
		where e.code = $1 and e.tenant_id = $2
	`, code, tenantID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Environment{}, domain.ErrEnvironmentNotFound
		}
		return domain.Environment{}, fmt.Errorf("query environment detail: %w", err)
	}

	return environment, nil
}

func (r *EnvironmentRepository) UpdateEnvironment(ctx context.Context, code string, input domain.EnvironmentInput) (domain.Environment, error) {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.Environment{}, err
	}
	environment, err := scanEnvironment(r.pool.QueryRow(ctx, `
		with updated as (
			update environments
			set
				name = $2,
				status = $3,
				tone = $4,
				icon = $11,
				description = $5,
				storage_configuration_id = $6,
				allow_test_plans = $7,
				default_update_mode = $9,
				protected = $10,
				updated_at = now()
			where code = $1 and tenant_id = $8
			returning
				code,
				name,
				status,
				tone,
				icon,
				description,
				storage_configuration_id,
				allow_test_plans,
				default_update_mode,
				protected,
				updated_at
		)
		select
			u.code,
			u.name,
			u.status,
			u.tone,
			u.icon,
			u.description,
			coalesce(u.storage_configuration_id, '') as storage_configuration_id,
			coalesce(s.name, '') as storage_configuration_name,
			u.allow_test_plans,
			u.default_update_mode,
			u.protected,
			u.updated_at
		from updated u
		left join storage_configurations s on s.id = u.storage_configuration_id
	`,
		code,
		input.Name,
		input.Status,
		input.Tone,
		input.Description,
		input.StorageConfigurationID,
		input.AllowTestPlans,
		tenantID,
		input.DefaultUpdateMode,
		input.Protected,
		input.Icon,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Environment{}, domain.ErrEnvironmentNotFound
		}
		if isUniqueViolation(err) {
			return domain.Environment{}, domain.ErrInvalidEnvironmentInput
		}
		if isForeignKeyViolation(err) {
			return domain.Environment{}, domain.ErrStorageConfigurationNotFound
		}
		return domain.Environment{}, fmt.Errorf("update environment: %w", err)
	}
	return environment, nil
}

// ReorderEnvironments 按 codes 的先后重写当前租户的环境顺序。codes 和现有环境对不上时不改任何一条。
func (r *EnvironmentRepository) ReorderEnvironments(ctx context.Context, codes []string) error {
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin reorder environments: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 固定按 id 加锁，两个人同时调整时依次执行，不会互相死锁。
	rows, err := tx.Query(ctx, `
		select code from environments where tenant_id = $1 order by id for update
	`, tenantID)
	if err != nil {
		return fmt.Errorf("lock environments: %w", err)
	}
	current, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("lock environments: %w", err)
	}
	requested := slices.Clone(codes)
	slices.Sort(requested)
	slices.Sort(current)
	if !slices.Equal(requested, current) {
		return domain.ErrEnvironmentOrderOutdated
	}

	// 顺序不是环境配置，不更新 updated_at。
	if _, err := tx.Exec(ctx, `
		update environments e
		set sort_order = o.position * 10
		from unnest($2::text[]) with ordinality as o(code, position)
		where e.tenant_id = $1 and e.code = o.code
	`, tenantID, codes); err != nil {
		return fmt.Errorf("reorder environments: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit reorder environments: %w", err)
	}
	return nil
}

type environmentRow interface {
	Scan(dest ...any) error
}

func scanEnvironment(row environmentRow) (domain.Environment, error) {
	var environment domain.Environment
	if err := row.Scan(
		&environment.Code,
		&environment.Name,
		&environment.Status,
		&environment.Tone,
		&environment.Icon,
		&environment.Description,
		&environment.StorageConfigurationID,
		&environment.StorageConfigurationName,
		&environment.AllowTestPlans,
		&environment.DefaultUpdateMode,
		&environment.Protected,
		&environment.UpdatedAt,
	); err != nil {
		return domain.Environment{}, fmt.Errorf("scan environment: %w", err)
	}
	return environment, nil
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

type environmentQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// environmentIDByCode 在指定租户内按编码查环境 ID。环境编码只在租户内唯一，所有按编码写入的地方都要先经过这里。
func environmentIDByCode(ctx context.Context, querier environmentQuerier, tenantID string, code string) (string, error) {
	var id string
	if err := querier.QueryRow(ctx, `
		select id from environments where tenant_id = $1 and code = $2
	`, tenantID, code).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domain.ErrEnvironmentNotFound
		}
		return "", fmt.Errorf("query environment by code: %w", err)
	}
	return id, nil
}

// optionalEnvironmentID 用于可以不指定环境的字段：编码为空时返回 nil。
func optionalEnvironmentID(ctx context.Context, querier environmentQuerier, tenantID string, code string) (*string, error) {
	if code == "" {
		return nil, nil
	}
	id, err := environmentIDByCode(ctx, querier, tenantID, code)
	if err != nil {
		return nil, err
	}
	return &id, nil
}
