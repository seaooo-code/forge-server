package postgres

import (
	"context"
	"fmt"

	"forge-server/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AuthorizationRepository struct {
	pool *pgxpool.Pool
}

func NewAuthorizationRepository(pool *pgxpool.Pool) *AuthorizationRepository {
	return &AuthorizationRepository{pool: pool}
}

func (r *AuthorizationRepository) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return isPlatformAdmin(ctx, r.pool, userID)
}

func isPlatformAdmin(ctx context.Context, querier applicationQuerier, userID string) (bool, error) {
	var exists bool
	if err := querier.QueryRow(ctx, `select exists(select 1 from platform_admins where user_id = $1)`, userID).Scan(&exists); err != nil {
		return false, fmt.Errorf("query platform admin: %w", err)
	}
	return exists, nil
}

// ListActiveRoleBindings 返回用户在租户内未过期的授权，自定义角色带上当前权限。
func (r *AuthorizationRepository) ListActiveRoleBindings(ctx context.Context, tenantID string, userID string) ([]domain.ActiveRoleBinding, error) {
	rows, err := r.pool.Query(ctx, `
		select
			b.role_key,
			coalesce(b.application_id, ''),
			b.expires_at,
			cr.id is not null,
			coalesce(cr.name, ''),
			coalesce(cr.permissions, '{}')
		from role_bindings b
		left join custom_roles cr on cr.id = b.role_key and cr.tenant_id = b.tenant_id
		where b.tenant_id = $1 and b.user_id = $2 and (b.expires_at is null or b.expires_at > now())
		order by b.created_at asc
	`, tenantID, userID)
	if err != nil {
		return nil, fmt.Errorf("query role bindings: %w", err)
	}
	defer rows.Close()

	bindings := []domain.ActiveRoleBinding{}
	for rows.Next() {
		var binding domain.ActiveRoleBinding
		var permissions []string
		if err := rows.Scan(&binding.RoleKey, &binding.ApplicationID, &binding.ExpiresAt, &binding.IsCustom, &binding.CustomRoleName, &permissions); err != nil {
			return nil, fmt.Errorf("scan role binding: %w", err)
		}
		for _, permission := range permissions {
			binding.CustomPermissions = append(binding.CustomPermissions, domain.Permission(permission))
		}
		bindings = append(bindings, binding)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role bindings: %w", err)
	}
	return bindings, nil
}

func (r *AuthorizationRepository) ApplicationIDBySlug(ctx context.Context, slug string) (string, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return "", err
	}
	var id string
	if err := r.pool.QueryRow(ctx, `
		select id from applications where slug = $1 and ($2::text = '' or tenant_id = $2)
	`, slug, tenantID).Scan(&id); err != nil {
		if err == pgx.ErrNoRows {
			return "", domain.ErrApplicationNotFound
		}
		return "", fmt.Errorf("query application by slug: %w", err)
	}
	return id, nil
}

func (r *AuthorizationRepository) ApplicationIDByModuleID(ctx context.Context, moduleID string) (string, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return "", err
	}
	var id string
	if err := r.pool.QueryRow(ctx, `
		select application_id from modules where id = $1 and ($2::text = '' or tenant_id = $2)
	`, moduleID, tenantID).Scan(&id); err != nil {
		if err == pgx.ErrNoRows {
			return "", domain.ErrModuleNotFound
		}
		return "", fmt.Errorf("query module application: %w", err)
	}
	return id, nil
}

func (r *AuthorizationRepository) ResolveBuild(ctx context.Context, buildID string) (domain.ResolvedResource, error) {
	if _, err := uuid.Parse(buildID); err != nil {
		return domain.ResolvedResource{}, domain.ErrBuildRecordNotFound
	}
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ResolvedResource{}, err
	}
	var resource domain.ResolvedResource
	if err := r.pool.QueryRow(ctx, `
		select m.application_id, e.protected
		from build_records b
		join modules m on m.id = b.module_id
		join environments e on e.id = b.environment_id
		where b.id = $1 and ($2::text = '' or m.tenant_id = $2)
	`, buildID, tenantID).Scan(&resource.ApplicationID, &resource.EnvironmentProtected); err != nil {
		if err == pgx.ErrNoRows {
			return domain.ResolvedResource{}, domain.ErrBuildRecordNotFound
		}
		return domain.ResolvedResource{}, fmt.Errorf("query build application: %w", err)
	}
	return resource, nil
}

func (r *AuthorizationRepository) ResolveRelease(ctx context.Context, releaseID string) (domain.ResolvedResource, error) {
	if _, err := uuid.Parse(releaseID); err != nil {
		return domain.ResolvedResource{}, domain.ErrReleaseNotFound
	}
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ResolvedResource{}, err
	}
	var resource domain.ResolvedResource
	if err := r.pool.QueryRow(ctx, `
		select m.application_id, e.protected
		from release_records r
		join modules m on m.id = r.module_id
		join environments e on e.id = r.environment_id
		where r.id = $1 and ($2::text = '' or m.tenant_id = $2)
	`, releaseID, tenantID).Scan(&resource.ApplicationID, &resource.EnvironmentProtected); err != nil {
		if err == pgx.ErrNoRows {
			return domain.ResolvedResource{}, domain.ErrReleaseNotFound
		}
		return domain.ResolvedResource{}, fmt.Errorf("query release application: %w", err)
	}
	return resource, nil
}

func (r *AuthorizationRepository) ApplicationIDByTestPlanID(ctx context.Context, testPlanID string) (string, error) {
	if _, err := uuid.Parse(testPlanID); err != nil {
		return "", domain.ErrTestPlanNotFound
	}
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return "", err
	}
	var id string
	if err := r.pool.QueryRow(ctx, `
		select p.application_id
		from test_plans p
		join applications a on a.id = p.application_id
		where p.id = $1 and ($2::text = '' or a.tenant_id = $2)
	`, testPlanID, tenantID).Scan(&id); err != nil {
		if err == pgx.ErrNoRows {
			return "", domain.ErrTestPlanNotFound
		}
		return "", fmt.Errorf("query test plan application: %w", err)
	}
	return id, nil
}
