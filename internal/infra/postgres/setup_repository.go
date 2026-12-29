package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SetupRepository 在一个事务里创建首个租户、本地管理员身份、密码凭据和 SuperAdmin 授权。
type SetupRepository struct {
	pool *pgxpool.Pool
}

func NewSetupRepository(pool *pgxpool.Pool) *SetupRepository {
	return &SetupRepository{pool: pool}
}

func (r *SetupRepository) SetupRequired(ctx context.Context) (bool, error) {
	var required bool
	if err := r.pool.QueryRow(ctx, `select not exists (select 1 from tenants)`).Scan(&required); err != nil {
		return false, fmt.Errorf("check platform setup: %w", err)
	}
	return required, nil
}

func (r *SetupRepository) CreateFirstLocalAdmin(ctx context.Context, tenant domain.Tenant, input domain.PlatformSetupInput, passwordHash string) (domain.Tenant, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Tenant{}, false, fmt.Errorf("begin platform setup: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `lock table tenants in exclusive mode`); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("lock platform setup: %w", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from tenants)`).Scan(&exists); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("check platform setup: %w", err)
	}
	if exists {
		return domain.Tenant{}, false, nil
	}
	if err := insertTenant(ctx, tx, tenant); err != nil {
		return domain.Tenant{}, false, err
	}

	userID := newPrefixedID("user")
	identityID := newPrefixedID("identity")
	if _, err := tx.Exec(ctx, `
		insert into users (id, tenant_id, name, email, avatar_url) values ($1, $2, $3, $4, '')
	`, userID, tenant.ID, input.AdminName, input.AdminEmail); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("insert local admin user: %w", err)
	}
	profile, _ := json.Marshal(map[string]string{"username": input.AdminUsername})
	if _, err := tx.Exec(ctx, `
		insert into user_identities (id, user_id, provider, issuer, subject, profile)
		values ($1, $2, 'local', $3, $4, $5)
	`, identityID, userID, tenant.ID, input.AdminUsername, profile); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("insert local admin identity: %w", err)
	}
	if _, err := tx.Exec(ctx, `insert into local_credentials (identity_id, password_hash) values ($1, $2)`, identityID, passwordHash); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("insert local admin credential: %w", err)
	}
	if _, err := tx.Exec(ctx, `insert into platform_admins (user_id, created_by_user_id) values ($1, $1)`, userID); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("grant local platform admin: %w", err)
	}
	created, err := scanTenant(tx.QueryRow(ctx, tenantSelect+` where t.id = $1`, tenant.ID))
	if err != nil {
		return domain.Tenant{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Tenant{}, false, fmt.Errorf("commit platform setup: %w", err)
	}
	return created, true, nil
}
