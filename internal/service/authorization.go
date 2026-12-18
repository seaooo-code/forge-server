package service

import (
	"context"
	"errors"
	"strings"

	"forge-server/internal/domain"
)

// 鉴权规则见 docs/permissions.md。

type AuthorizationRepository interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
	ListActiveRoleBindings(ctx context.Context, tenantID string, userID string) ([]domain.ActiveRoleBinding, error)
	ApplicationIDByModuleID(ctx context.Context, moduleID string) (string, error)
	ApplicationIDBySlug(ctx context.Context, slug string) (string, error)
	ApplicationIDByTestPlanID(ctx context.Context, testPlanID string) (string, error)
	ResolveBuild(ctx context.Context, buildID string) (domain.ResolvedResource, error)
	ResolveRelease(ctx context.Context, releaseID string) (domain.ResolvedResource, error)
}

type AuthorizationService struct {
	repository AuthorizationRepository
}

func NewAuthorizationService(repository AuthorizationRepository) *AuthorizationService {
	return &AuthorizationService{repository: repository}
}

// Grants 返回用户在租户内生效的全部权限。tenantID 为空时取 context 里的当前租户。
func (s *AuthorizationService) Grants(ctx context.Context, userID string, tenantID string) (domain.Grants, error) {
	if s == nil || s.repository == nil {
		return domain.NewGrants(false, nil), nil
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.NewGrants(false, nil), nil
	}
	if tenantID == "" {
		current, err := domain.TenantIDFromContext(ctx)
		if err != nil {
			return domain.Grants{}, err
		}
		tenantID = current
	}
	platformAdmin, err := s.repository.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return domain.Grants{}, err
	}
	bindings, err := s.repository.ListActiveRoleBindings(ctx, tenantID, userID)
	if err != nil {
		return domain.Grants{}, err
	}
	return domain.NewGrants(platformAdmin, bindings), nil
}

func (s *AuthorizationService) Authorize(ctx context.Context, userID string, permission domain.Permission, resource domain.AuthorizationResource) error {
	if s == nil || s.repository == nil {
		return domain.ErrForbidden
	}
	if strings.TrimSpace(userID) == "" {
		return domain.ErrForbidden
	}

	// 先解析资源：资源查询按当前租户过滤，其他租户的资源在这里就是不存在，租户级角色也不能越过。
	resolved, err := s.resolve(ctx, resource)
	if err != nil {
		if isResourceNotFound(err) {
			return domain.ErrNotFound
		}
		return err
	}
	grants, err := s.Grants(ctx, userID, "")
	if err != nil {
		return err
	}
	if !Allowed(grants, permission, resolved) {
		return domain.ErrForbidden
	}
	return nil
}

// Allowed 判断权限集合是否允许在资源上执行操作，包括派生权限和受保护环境规则。
func Allowed(grants domain.Grants, permission domain.Permission, resource domain.ResolvedResource) bool {
	switch permission {
	case domain.PermissionCodeSourceUse:
		return grants.Has(domain.PermissionCodeSourceManage, "") || canEditModulesAnywhere(grants)
	case domain.PermissionBuildAdapterUse:
		return grants.Has(domain.PermissionBuildAdapterManage, "") || canEditModulesAnywhere(grants)
	case domain.PermissionTenantManage:
		return grants.PlatformAdmin
	}
	if !grants.Has(permission, resource.ApplicationID) {
		return false
	}
	if resource.EnvironmentProtected && (permission == domain.PermissionReleaseCreate || permission == domain.PermissionReleaseRollback) {
		return grants.Has(domain.PermissionReleaseProtected, resource.ApplicationID)
	}
	return true
}

func canEditModulesAnywhere(grants domain.Grants) bool {
	return grants.HasAnywhere(domain.PermissionModuleCreate) || grants.HasAnywhere(domain.PermissionModuleUpdate)
}

func (s *AuthorizationService) resolve(ctx context.Context, resource domain.AuthorizationResource) (domain.ResolvedResource, error) {
	if applicationID := strings.TrimSpace(resource.ApplicationID); applicationID != "" {
		return domain.ResolvedResource{ApplicationID: applicationID}, nil
	}
	if slug := strings.TrimSpace(resource.ApplicationSlug); slug != "" {
		id, err := s.repository.ApplicationIDBySlug(ctx, slug)
		return domain.ResolvedResource{ApplicationID: id}, err
	}
	if moduleID := strings.TrimSpace(resource.ModuleID); moduleID != "" {
		id, err := s.repository.ApplicationIDByModuleID(ctx, moduleID)
		return domain.ResolvedResource{ApplicationID: id}, err
	}
	if buildID := strings.TrimSpace(resource.BuildRecordID); buildID != "" {
		return s.repository.ResolveBuild(ctx, buildID)
	}
	if releaseID := strings.TrimSpace(resource.ReleaseID); releaseID != "" {
		return s.repository.ResolveRelease(ctx, releaseID)
	}
	if testPlanID := strings.TrimSpace(resource.TestPlanID); testPlanID != "" {
		id, err := s.repository.ApplicationIDByTestPlanID(ctx, testPlanID)
		return domain.ResolvedResource{ApplicationID: id}, err
	}
	return domain.ResolvedResource{}, nil
}

func isResourceNotFound(err error) bool {
	return errors.Is(err, domain.ErrApplicationNotFound) ||
		errors.Is(err, domain.ErrModuleNotFound) ||
		errors.Is(err, domain.ErrBuildRecordNotFound) ||
		errors.Is(err, domain.ErrReleaseNotFound) ||
		errors.Is(err, domain.ErrTestPlanNotFound)
}
