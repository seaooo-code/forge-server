package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"forge-server/internal/domain"
)

var testCtx = domain.WithTenant(context.Background(), "tenant-a")

// 每个内置角色在应用 app-a 上的期望权限，独立于 domain.BuiltinRoles 写出来，规则改动时两边都要改。见 docs/permissions.md 第 3 节。
var builtinRoleMatrix = map[string][]domain.Permission{
	domain.RoleTenantAdmin: {
		domain.PermissionApplicationCreate, domain.PermissionEnvironmentManage, domain.PermissionStorageManage,
		domain.PermissionCodeSourceManage, domain.PermissionBuildAdapterManage, domain.PermissionAccessTokenManage,
		domain.PermissionAuditView, domain.PermissionRoleManage,
		domain.PermissionApplicationUpdate, domain.PermissionApplicationStatus, domain.PermissionApplicationDelete,
		domain.PermissionApplicationMemberManage, domain.PermissionModuleCreate, domain.PermissionModuleUpdate,
		domain.PermissionModuleDelete, domain.PermissionBuildCreate, domain.PermissionTestPlanManage,
		domain.PermissionCodeSourceUse, domain.PermissionBuildAdapterUse,
	},
	domain.RoleReleaseAdmin: {
		domain.PermissionBuildCreate, domain.PermissionReleaseCreate, domain.PermissionReleaseRollback, domain.PermissionReleaseProtected,
	},
	domain.RoleAuditor: {domain.PermissionAuditView},
	domain.RoleOwner: {
		domain.PermissionApplicationUpdate, domain.PermissionApplicationStatus, domain.PermissionApplicationMemberManage,
		domain.PermissionModuleCreate, domain.PermissionModuleUpdate, domain.PermissionModuleDelete,
		domain.PermissionBuildCreate, domain.PermissionReleaseCreate, domain.PermissionReleaseRollback,
		domain.PermissionReleaseProtected, domain.PermissionTestPlanManage,
		domain.PermissionCodeSourceUse, domain.PermissionBuildAdapterUse,
	},
	domain.RoleDeveloper: {domain.PermissionBuildCreate, domain.PermissionTestPlanManage, domain.PermissionReleaseCreate, domain.PermissionReleaseRollback},
	domain.RoleQA:        {domain.PermissionBuildCreate, domain.PermissionTestPlanManage, domain.PermissionReleaseCreate, domain.PermissionReleaseRollback},
	domain.RoleRelease:   {domain.PermissionReleaseCreate, domain.PermissionReleaseRollback, domain.PermissionReleaseProtected},
}

// 受保护环境里只有带 release:protected 的角色能发布、回滚。
var protectedReleaseRoles = []string{domain.RoleReleaseAdmin, domain.RoleOwner, domain.RoleRelease}

func checkedPermissions() []domain.Permission {
	return append(domain.AllPermissions(), domain.PermissionCodeSourceUse, domain.PermissionBuildAdapterUse)
}

func bindingFor(roleKey string) domain.ActiveRoleBinding {
	role, _ := domain.BuiltinRole(roleKey)
	binding := domain.ActiveRoleBinding{RoleKey: roleKey}
	if role.Scope == domain.RoleScopeApplication {
		binding.ApplicationID = "app-a"
	}
	return binding
}

func TestAuthorizationBuiltinRoleMatrix(t *testing.T) {
	for roleKey, allowed := range builtinRoleMatrix {
		for _, permission := range checkedPermissions() {
			for _, protected := range []bool{false, true} {
				repository := &fakeAuthorizationRepository{
					bindings: []domain.ActiveRoleBinding{bindingFor(roleKey)},
					resource: domain.ResolvedResource{ApplicationID: "app-a", EnvironmentProtected: protected},
				}
				service := NewAuthorizationService(repository)
				err := service.Authorize(testCtx, "user-1", permission, domain.AuthorizationResource{ReleaseID: "release-1"})

				want := slices.Contains(allowed, permission)
				if protected && (permission == domain.PermissionReleaseCreate || permission == domain.PermissionReleaseRollback) {
					want = want && slices.Contains(protectedReleaseRoles, roleKey)
				}
				if want != (err == nil) {
					t.Errorf("%s %s protected=%v: want allowed=%v, got %v", roleKey, permission, protected, want, err)
				}
				if err != nil && !errors.Is(err, domain.ErrForbidden) {
					t.Errorf("%s %s: unexpected error %v", roleKey, permission, err)
				}
			}
		}
	}
	if len(builtinRoleMatrix) != len(domain.BuiltinRoles) {
		t.Fatalf("matrix covers %d roles, builtin roles are %d", len(builtinRoleMatrix), len(domain.BuiltinRoles))
	}
}

func TestAuthorizationApplicationRoleOnlyAppliesToItsApplication(t *testing.T) {
	repository := &fakeAuthorizationRepository{
		bindings: []domain.ActiveRoleBinding{bindingFor(domain.RoleOwner)},
		resource: domain.ResolvedResource{ApplicationID: "app-b"},
	}
	err := NewAuthorizationService(repository).Authorize(testCtx, "user-1", domain.PermissionBuildCreate, domain.AuthorizationResource{BuildRecordID: "build-1"})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("owner of app-a must not build in app-b, got %v", err)
	}
}

func TestAuthorizationPlatformAdminHasEverything(t *testing.T) {
	repository := &fakeAuthorizationRepository{platformAdmin: true, resource: domain.ResolvedResource{ApplicationID: "app-a", EnvironmentProtected: true}}
	service := NewAuthorizationService(repository)
	for _, permission := range checkedPermissions() {
		if err := service.Authorize(testCtx, "user-1", permission, domain.AuthorizationResource{ReleaseID: "release-1"}); err != nil {
			t.Errorf("super admin %s: %v", permission, err)
		}
	}
}

func TestAuthorizationTenantManageOnlyPlatformAdmin(t *testing.T) {
	repository := &fakeAuthorizationRepository{bindings: []domain.ActiveRoleBinding{bindingFor(domain.RoleTenantAdmin)}}
	err := NewAuthorizationService(repository).Authorize(testCtx, "user-1", domain.PermissionTenantManage, domain.AuthorizationResource{})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("tenant admin must not manage tenants, got %v", err)
	}
}

func TestAuthorizationCustomRole(t *testing.T) {
	repository := &fakeAuthorizationRepository{
		bindings: []domain.ActiveRoleBinding{{
			RoleKey: "role-1", ApplicationID: "app-a", IsCustom: true,
			CustomPermissions: []domain.Permission{domain.PermissionModuleUpdate},
		}},
		resource: domain.ResolvedResource{ApplicationID: "app-a"},
	}
	service := NewAuthorizationService(repository)
	if err := service.Authorize(testCtx, "user-1", domain.PermissionModuleUpdate, domain.AuthorizationResource{ModuleID: "module-1"}); err != nil {
		t.Fatalf("custom role should allow module:update: %v", err)
	}
	if err := service.Authorize(testCtx, "user-1", domain.PermissionCodeSourceUse, domain.AuthorizationResource{}); err != nil {
		t.Fatalf("module:update anywhere should allow using code sources: %v", err)
	}
	if err := service.Authorize(testCtx, "user-1", domain.PermissionModuleDelete, domain.AuthorizationResource{ModuleID: "module-1"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("custom role should not allow module:delete, got %v", err)
	}
}

func TestAuthorizationResourceNotFound(t *testing.T) {
	repository := &fakeAuthorizationRepository{platformAdmin: true, resolveErr: domain.ErrReleaseNotFound}
	err := NewAuthorizationService(repository).Authorize(testCtx, "user-1", domain.PermissionReleaseCreate, domain.AuthorizationResource{ReleaseID: "x"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found even for super admin, got %v", err)
	}
}

func TestGrantsSessionPermissions(t *testing.T) {
	grants := domain.NewGrants(false, []domain.ActiveRoleBinding{bindingFor(domain.RoleAuditor), bindingFor(domain.RoleDeveloper)})
	if got := grants.TenantPermissions(); !slices.Equal(got, []domain.Permission{domain.PermissionAuditView}) {
		t.Fatalf("tenant permissions: %v", got)
	}
	if got := grants.ApplicationPermissions()["app-a"]; !slices.Contains(got, domain.PermissionReleaseCreate) || slices.Contains(got, domain.PermissionReleaseProtected) {
		t.Fatalf("application permissions: %v", got)
	}
	if len(grants.TenantRoles) != 1 || grants.TenantRoles[0].Name != "审计员" {
		t.Fatalf("tenant roles: %#v", grants.TenantRoles)
	}
}

type fakeAuthorizationRepository struct {
	platformAdmin bool
	bindings      []domain.ActiveRoleBinding
	resource      domain.ResolvedResource
	resolveErr    error
	lastBuildID   string
}

func (r *fakeAuthorizationRepository) IsPlatformAdmin(context.Context, string) (bool, error) {
	return r.platformAdmin, nil
}

func (r *fakeAuthorizationRepository) ListActiveRoleBindings(context.Context, string, string) ([]domain.ActiveRoleBinding, error) {
	return r.bindings, nil
}

func (r *fakeAuthorizationRepository) ApplicationIDBySlug(context.Context, string) (string, error) {
	return r.resource.ApplicationID, r.resolveErr
}

func (r *fakeAuthorizationRepository) ApplicationIDByModuleID(context.Context, string) (string, error) {
	return r.resource.ApplicationID, r.resolveErr
}

func (r *fakeAuthorizationRepository) ApplicationIDByTestPlanID(context.Context, string) (string, error) {
	return r.resource.ApplicationID, r.resolveErr
}

func (r *fakeAuthorizationRepository) ResolveBuild(_ context.Context, buildID string) (domain.ResolvedResource, error) {
	r.lastBuildID = buildID
	return r.resource, r.resolveErr
}

func (r *fakeAuthorizationRepository) ResolveRelease(context.Context, string) (domain.ResolvedResource, error) {
	return r.resource, r.resolveErr
}
