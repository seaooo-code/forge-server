package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"forge-server/internal/domain"
)

type fakeGrants map[string]domain.Grants

func (g fakeGrants) Grants(_ context.Context, userID string, _ string) (domain.Grants, error) {
	if grants, ok := g[userID]; ok {
		return grants, nil
	}
	return domain.NewGrants(false, nil), nil
}

func grantsOf(bindings ...domain.ActiveRoleBinding) domain.Grants {
	return domain.NewGrants(false, bindings)
}

// 租户管理员 admin、app-a 负责人 owner、普通用户 dev。
func testRoleGrants() fakeGrants {
	return fakeGrants{
		"admin": grantsOf(domain.ActiveRoleBinding{RoleKey: domain.RoleTenantAdmin}),
		"owner": grantsOf(domain.ActiveRoleBinding{RoleKey: domain.RoleOwner, ApplicationID: "app-a"}),
	}
}

func newTestRoleService(repository *fakeRoleRepository) *RoleService {
	service := NewRoleService(repository, testRoleGrants())
	service.now = func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) }
	return service
}

func TestRoleServiceGrantRules(t *testing.T) {
	tests := []struct {
		name    string
		actor   string
		input   domain.RoleBindingInput
		wantErr error
	}{
		{name: "tenant admin grants tenant role", actor: "admin", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleAuditor}},
		{name: "owner grants application role", actor: "owner", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleDeveloper, ApplicationID: "app-a"}},
		{name: "owner cannot grant in other application", actor: "owner", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleDeveloper, ApplicationID: "app-b"}, wantErr: domain.ErrForbidden},
		{name: "owner cannot grant tenant role", actor: "owner", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleAuditor}, wantErr: domain.ErrForbidden},
		{name: "plain user cannot grant", actor: "dev", input: domain.RoleBindingInput{UserID: "other", RoleKey: domain.RoleDeveloper, ApplicationID: "app-a"}, wantErr: domain.ErrForbidden},
		{name: "cannot grant to yourself", actor: "admin", input: domain.RoleBindingInput{UserID: "admin", RoleKey: domain.RoleReleaseAdmin}, wantErr: domain.ErrSelfGrant},
		{name: "application role needs application", actor: "admin", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleDeveloper}, wantErr: domain.ErrInvalidRoleBindingInput},
		{name: "tenant role must not have application", actor: "admin", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleAuditor, ApplicationID: "app-a"}, wantErr: domain.ErrInvalidRoleBindingInput},
		{name: "unknown role", actor: "admin", input: domain.RoleBindingInput{UserID: "dev", RoleKey: "SuperAdmin"}, wantErr: domain.ErrInvalidRoleBindingInput},
		{name: "duration over limit", actor: "admin", input: domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleAuditor, DurationDays: 366}, wantErr: domain.ErrInvalidRoleBindingInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &fakeRoleRepository{}
			_, err := newTestRoleService(repository).GrantRole(testCtx, tt.actor, tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("expected %v, got %v", tt.wantErr, err)
			}
			if tt.wantErr == nil && (repository.lastGrant == nil || repository.lastGrant.TenantID != "tenant-a" || repository.lastGrant.Source != domain.RoleBindingSourceDirect) {
				t.Fatalf("unexpected grant %#v", repository.lastGrant)
			}
		})
	}
}

func TestRoleServiceGrantExpiry(t *testing.T) {
	repository := &fakeRoleRepository{}
	if _, err := newTestRoleService(repository).GrantRole(testCtx, "admin", domain.RoleBindingInput{UserID: "dev", RoleKey: domain.RoleAuditor, DurationDays: 7}); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	if repository.lastGrant.ExpiresAt == nil || !repository.lastGrant.ExpiresAt.Equal(want) {
		t.Fatalf("expected expiry %v, got %v", want, repository.lastGrant.ExpiresAt)
	}
}

func TestRoleServiceRevokeOwnBindingWithoutPermission(t *testing.T) {
	repository := &fakeRoleRepository{binding: domain.RoleBinding{ID: "rb-1", User: domain.UserSummary{ID: "dev"}, RoleKey: domain.RoleDeveloper, RoleScope: domain.RoleScopeApplication, ApplicationID: "app-a"}}
	service := newTestRoleService(repository)
	if err := service.RevokeRoleBinding(testCtx, "dev", "rb-1"); err != nil {
		t.Fatalf("revoke own binding: %v", err)
	}
	repository.binding.User.ID = "someone"
	if err := service.RevokeRoleBinding(testCtx, "dev", "rb-1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden revoking others, got %v", err)
	}
}

func TestRoleServiceRequestConflictWithPermanentBinding(t *testing.T) {
	repository := &fakeRoleRepository{findBinding: &domain.RoleBinding{ID: "rb-1"}}
	_, err := newTestRoleService(repository).CreateRoleRequest(testCtx, "dev", domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: "app-a", Reason: "上线"})
	if !errors.Is(err, domain.ErrRoleRequestConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}

	expires := time.Now().Add(time.Hour)
	repository = &fakeRoleRepository{findBinding: &domain.RoleBinding{ID: "rb-1", ExpiresAt: &expires}}
	if _, err := newTestRoleService(repository).CreateRoleRequest(testCtx, "dev", domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: "app-a", Reason: "续期"}); err != nil {
		t.Fatalf("temporary binding can be extended by request: %v", err)
	}
}

func TestRoleServiceRequestValidation(t *testing.T) {
	cases := map[string]domain.RoleRequestInput{
		"empty reason":         {RoleKey: domain.RoleRelease, ApplicationID: "app-a"},
		"missing application":  {RoleKey: domain.RoleRelease, Reason: "x"},
		"unexpected app":       {RoleKey: domain.RoleAuditor, ApplicationID: "app-a", Reason: "x"},
		"unknown role":         {RoleKey: "Nope", Reason: "x"},
		"negative duration":    {RoleKey: domain.RoleAuditor, Reason: "x", DurationDays: -1},
		"custom role missing":  {RoleKey: "role-missing", Reason: "x"},
		"super admin not role": {RoleKey: "SuperAdmin", Reason: "x"},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newTestRoleService(&fakeRoleRepository{}).CreateRoleRequest(testCtx, "dev", input)
			if !errors.Is(err, domain.ErrInvalidRoleRequestInput) {
				t.Fatalf("expected invalid, got %v", err)
			}
		})
	}
}

func TestRoleServiceApproveRequest(t *testing.T) {
	request := domain.RoleRequest{
		ID: "rr-1", Requester: domain.UserSummary{ID: "dev"}, RoleKey: domain.RoleRelease, RoleScope: domain.RoleScopeApplication,
		ApplicationID: "app-a", DurationDays: 30, Status: domain.RoleRequestPending,
	}
	repository := &fakeRoleRepository{request: request}
	service := newTestRoleService(repository)

	if _, err := service.ApproveRoleRequest(testCtx, "dev", "rr-1", domain.RoleReviewInput{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("requester without permission must not approve, got %v", err)
	}
	if _, err := service.ApproveRoleRequest(testCtx, "owner", "rr-1", domain.RoleReviewInput{Comment: "ok"}); err != nil {
		t.Fatalf("owner approves: %v", err)
	}
	decision := repository.lastDecision
	if decision.Status != domain.RoleRequestApproved || decision.Grant == nil || decision.Grant.Source != domain.RoleBindingSourceRequest ||
		decision.Grant.UserID != "dev" || decision.Grant.RequestID != "rr-1" || decision.Grant.ExpiresAt == nil {
		t.Fatalf("unexpected decision %#v", decision)
	}
}

func TestRoleServiceCannotApproveOwnRequest(t *testing.T) {
	repository := &fakeRoleRepository{request: domain.RoleRequest{
		ID: "rr-1", Requester: domain.UserSummary{ID: "admin"}, RoleKey: domain.RoleReleaseAdmin, RoleScope: domain.RoleScopeTenant, Status: domain.RoleRequestPending,
	}}
	if _, err := newTestRoleService(repository).ApproveRoleRequest(testCtx, "admin", "rr-1", domain.RoleReviewInput{}); !errors.Is(err, domain.ErrSelfGrant) {
		t.Fatalf("expected self grant rejected, got %v", err)
	}
}

func TestRoleServiceRejectNeedsComment(t *testing.T) {
	repository := &fakeRoleRepository{request: domain.RoleRequest{
		ID: "rr-1", Requester: domain.UserSummary{ID: "dev"}, RoleKey: domain.RoleAuditor, RoleScope: domain.RoleScopeTenant, Status: domain.RoleRequestPending,
	}}
	service := newTestRoleService(repository)
	if _, err := service.RejectRoleRequest(testCtx, "admin", "rr-1", domain.RoleReviewInput{}); !errors.Is(err, domain.ErrInvalidRoleRequestInput) {
		t.Fatalf("expected comment required, got %v", err)
	}
	if _, err := service.RejectRoleRequest(testCtx, "admin", "rr-1", domain.RoleReviewInput{Comment: "不需要"}); err != nil {
		t.Fatal(err)
	}
	if repository.lastDecision.Grant != nil || repository.lastDecision.Status != domain.RoleRequestRejected {
		t.Fatalf("unexpected decision %#v", repository.lastDecision)
	}
}

func TestRoleServiceReviewListOnlyReviewable(t *testing.T) {
	repository := &fakeRoleRepository{requests: []domain.RoleRequest{
		{ID: "app-a", Requester: domain.UserSummary{ID: "dev"}, RoleScope: domain.RoleScopeApplication, ApplicationID: "app-a"},
		{ID: "app-b", Requester: domain.UserSummary{ID: "dev"}, RoleScope: domain.RoleScopeApplication, ApplicationID: "app-b"},
		{ID: "tenant", Requester: domain.UserSummary{ID: "dev"}, RoleScope: domain.RoleScopeTenant},
		{ID: "own", Requester: domain.UserSummary{ID: "owner"}, RoleScope: domain.RoleScopeApplication, ApplicationID: "app-a"},
	}}
	requests, err := newTestRoleService(repository).ListRoleRequests(testCtx, "owner", domain.RoleRequestViewReview, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].ID != "app-a" || repository.lastRequestFilters.Status != domain.RoleRequestPending {
		t.Fatalf("expected only app-a pending, got %#v filters=%#v", requests, repository.lastRequestFilters)
	}
}

func TestRoleServiceCustomRoleValidation(t *testing.T) {
	service := newTestRoleService(&fakeRoleRepository{})
	if _, err := service.CreateRole(testCtx, "owner", domain.RoleInput{Name: "x", Scope: domain.RoleScopeTenant, Permissions: []domain.Permission{domain.PermissionAuditView}}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("owner cannot create roles, got %v", err)
	}
	invalid := map[string]domain.RoleInput{
		"tenant permission in application role": {Name: "x", Scope: domain.RoleScopeApplication, Permissions: []domain.Permission{domain.PermissionAuditView}},
		"unknown permission":                    {Name: "x", Scope: domain.RoleScopeTenant, Permissions: []domain.Permission{"nope"}},
		"platform permission":                   {Name: "x", Scope: domain.RoleScopeTenant, Permissions: []domain.Permission{domain.PermissionTenantManage}},
		"empty permissions":                     {Name: "x", Scope: domain.RoleScopeTenant},
		"empty name":                            {Scope: domain.RoleScopeTenant, Permissions: []domain.Permission{domain.PermissionAuditView}},
		"bad scope":                             {Name: "x", Scope: "platform", Permissions: []domain.Permission{domain.PermissionAuditView}},
	}
	for name, input := range invalid {
		if _, err := service.CreateRole(testCtx, "admin", input); !errors.Is(err, domain.ErrInvalidRoleInput) {
			t.Errorf("%s: expected invalid, got %v", name, err)
		}
	}
	if _, err := service.CreateRole(testCtx, "admin", domain.RoleInput{Name: "负责人", Scope: domain.RoleScopeApplication, Permissions: []domain.Permission{domain.PermissionBuildCreate}}); !errors.Is(err, domain.ErrRoleNameConflict) {
		t.Fatalf("expected builtin name conflict, got %v", err)
	}

	repository := &fakeRoleRepository{}
	service = newTestRoleService(repository)
	if _, err := service.CreateRole(testCtx, "admin", domain.RoleInput{
		Name: " 模块维护 ", Scope: domain.RoleScopeApplication,
		Permissions: []domain.Permission{domain.PermissionModuleUpdate, domain.PermissionBuildCreate, domain.PermissionModuleUpdate},
	}); err != nil {
		t.Fatal(err)
	}
	if repository.lastRoleInput.Name != "模块维护" || !slices.Equal(repository.lastRoleInput.Permissions, []domain.Permission{domain.PermissionModuleUpdate, domain.PermissionBuildCreate}) {
		t.Fatalf("expected normalized input, got %#v", repository.lastRoleInput)
	}
	if err := service.DeleteRole(testCtx, "admin", domain.RoleOwner); !errors.Is(err, domain.ErrBuiltinRoleReadOnly) {
		t.Fatalf("expected builtin read only, got %v", err)
	}
}

type fakeRoleRepository struct {
	lastGrant          *domain.RoleGrant
	binding            domain.RoleBinding
	findBinding        *domain.RoleBinding
	request            domain.RoleRequest
	requests           []domain.RoleRequest
	lastDecision       domain.RoleRequestDecision
	lastRequestFilters domain.RoleRequestFilters
	lastRoleInput      domain.RoleInput
}

func (r *fakeRoleRepository) ListCustomRoles(context.Context) ([]domain.Role, error) { return nil, nil }

func (r *fakeRoleRepository) GetCustomRole(context.Context, string) (domain.Role, error) {
	return domain.Role{}, domain.ErrRoleNotFound
}

func (r *fakeRoleRepository) CountBuiltinRoleBindings(context.Context) (map[string]int, error) {
	return map[string]int{}, nil
}

func (r *fakeRoleRepository) CreateCustomRole(_ context.Context, input domain.RoleInput, _ string) (domain.Role, error) {
	r.lastRoleInput = input
	return domain.Role{Key: "role-1", Name: input.Name, Scope: input.Scope, Permissions: input.Permissions}, nil
}

func (r *fakeRoleRepository) UpdateCustomRole(_ context.Context, _ string, input domain.RoleInput) (domain.Role, error) {
	r.lastRoleInput = input
	return domain.Role{}, nil
}

func (r *fakeRoleRepository) DeleteCustomRole(context.Context, string) error { return nil }

func (r *fakeRoleRepository) ListRoleBindings(context.Context, domain.RoleBindingFilters) ([]domain.RoleBinding, error) {
	return nil, nil
}

func (r *fakeRoleRepository) GetRoleBinding(context.Context, string) (domain.RoleBinding, error) {
	return r.binding, nil
}

func (r *fakeRoleRepository) FindRoleBinding(context.Context, string, string, string) (domain.RoleBinding, error) {
	if r.findBinding == nil {
		return domain.RoleBinding{}, domain.ErrRoleBindingNotFound
	}
	return *r.findBinding, nil
}

func (r *fakeRoleRepository) UpsertRoleBinding(_ context.Context, grant domain.RoleGrant) (domain.RoleBinding, error) {
	r.lastGrant = &grant
	return domain.RoleBinding{ID: "rb-1"}, nil
}

func (r *fakeRoleRepository) DeleteRoleBinding(context.Context, string) error { return nil }

func (r *fakeRoleRepository) CreateRoleRequest(_ context.Context, requesterUserID string, input domain.RoleRequestInput) (domain.RoleRequest, error) {
	return domain.RoleRequest{ID: "rr-1", Requester: domain.UserSummary{ID: requesterUserID}, RoleKey: input.RoleKey}, nil
}

func (r *fakeRoleRepository) GetRoleRequest(context.Context, string) (domain.RoleRequest, error) {
	return r.request, nil
}

func (r *fakeRoleRepository) ListRoleRequests(_ context.Context, filters domain.RoleRequestFilters) ([]domain.RoleRequest, error) {
	r.lastRequestFilters = filters
	return r.requests, nil
}

func (r *fakeRoleRepository) DecideRoleRequest(_ context.Context, decision domain.RoleRequestDecision) (domain.RoleRequest, error) {
	r.lastDecision = decision
	return r.request, nil
}
