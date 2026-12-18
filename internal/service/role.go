package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"forge-server/internal/domain"
)

// 角色管理、授权与申请审批，规则见 docs/permissions.md。

type RoleRepository interface {
	ListCustomRoles(ctx context.Context) ([]domain.Role, error)
	GetCustomRole(ctx context.Context, id string) (domain.Role, error)
	CountBuiltinRoleBindings(ctx context.Context) (map[string]int, error)
	CreateCustomRole(ctx context.Context, input domain.RoleInput, createdByUserID string) (domain.Role, error)
	UpdateCustomRole(ctx context.Context, id string, input domain.RoleInput) (domain.Role, error)
	DeleteCustomRole(ctx context.Context, id string) error
	ListRoleBindings(ctx context.Context, filters domain.RoleBindingFilters) ([]domain.RoleBinding, error)
	GetRoleBinding(ctx context.Context, id string) (domain.RoleBinding, error)
	FindRoleBinding(ctx context.Context, userID string, roleKey string, applicationID string) (domain.RoleBinding, error)
	UpsertRoleBinding(ctx context.Context, grant domain.RoleGrant) (domain.RoleBinding, error)
	DeleteRoleBinding(ctx context.Context, id string) error
	CreateRoleRequest(ctx context.Context, requesterUserID string, input domain.RoleRequestInput) (domain.RoleRequest, error)
	GetRoleRequest(ctx context.Context, id string) (domain.RoleRequest, error)
	ListRoleRequests(ctx context.Context, filters domain.RoleRequestFilters) ([]domain.RoleRequest, error)
	DecideRoleRequest(ctx context.Context, decision domain.RoleRequestDecision) (domain.RoleRequest, error)
}

// RoleGrantsProvider 返回用户在当前租户的权限，由 AuthorizationService 实现。
type RoleGrantsProvider interface {
	Grants(ctx context.Context, userID string, tenantID string) (domain.Grants, error)
}

type RoleService struct {
	repository RoleRepository
	grants     RoleGrantsProvider
	now        func() time.Time
}

func NewRoleService(repository RoleRepository, grants RoleGrantsProvider) *RoleService {
	return &RoleService{repository: repository, grants: grants, now: time.Now}
}

// ListRoles 返回内置角色和当前租户的自定义角色，内置角色在前。
func (s *RoleService) ListRoles(ctx context.Context) ([]domain.Role, error) {
	counts, err := s.repository.CountBuiltinRoleBindings(ctx)
	if err != nil {
		return nil, err
	}
	custom, err := s.repository.ListCustomRoles(ctx)
	if err != nil {
		return nil, err
	}
	roles := make([]domain.Role, 0, len(domain.BuiltinRoles)+len(custom))
	for _, role := range domain.BuiltinRoles {
		role.BindingCount = counts[role.Key]
		roles = append(roles, role)
	}
	return append(roles, custom...), nil
}

func (s *RoleService) CreateRole(ctx context.Context, actorUserID string, input domain.RoleInput) (domain.Role, error) {
	if err := s.requireTenantPermission(ctx, actorUserID, domain.PermissionRoleManage); err != nil {
		return domain.Role{}, err
	}
	normalized, err := normalizeRoleInput(input, input.Scope)
	if err != nil {
		return domain.Role{}, err
	}
	return s.repository.CreateCustomRole(ctx, normalized, actorUserID)
}

func (s *RoleService) UpdateRole(ctx context.Context, actorUserID string, key string, input domain.RoleInput) (domain.Role, error) {
	if err := s.requireTenantPermission(ctx, actorUserID, domain.PermissionRoleManage); err != nil {
		return domain.Role{}, err
	}
	if _, ok := domain.BuiltinRole(key); ok {
		return domain.Role{}, domain.ErrBuiltinRoleReadOnly
	}
	existing, err := s.repository.GetCustomRole(ctx, key)
	if err != nil {
		return domain.Role{}, err
	}
	normalized, err := normalizeRoleInput(input, existing.Scope)
	if err != nil {
		return domain.Role{}, err
	}
	return s.repository.UpdateCustomRole(ctx, key, normalized)
}

func (s *RoleService) DeleteRole(ctx context.Context, actorUserID string, key string) error {
	if err := s.requireTenantPermission(ctx, actorUserID, domain.PermissionRoleManage); err != nil {
		return err
	}
	if _, ok := domain.BuiltinRole(key); ok {
		return domain.ErrBuiltinRoleReadOnly
	}
	return s.repository.DeleteCustomRole(ctx, key)
}

func (s *RoleService) ListRoleBindings(ctx context.Context, filters domain.RoleBindingFilters) ([]domain.RoleBinding, error) {
	return s.repository.ListRoleBindings(ctx, domain.RoleBindingFilters{
		ApplicationID: strings.TrimSpace(filters.ApplicationID),
		UserID:        strings.TrimSpace(filters.UserID),
	})
}

// GrantRole 直接授予角色；同一「用户 + 角色 + 应用」已有授权时更新有效期。
func (s *RoleService) GrantRole(ctx context.Context, actorUserID string, input domain.RoleBindingInput) (domain.RoleBinding, error) {
	input.UserID = strings.TrimSpace(input.UserID)
	input.ApplicationID = strings.TrimSpace(input.ApplicationID)
	if input.UserID == "" || !validGrantDays(input.DurationDays) {
		return domain.RoleBinding{}, domain.ErrInvalidRoleBindingInput
	}
	role, err := s.resolveRole(ctx, input.RoleKey)
	if err != nil {
		if errors.Is(err, domain.ErrRoleNotFound) {
			return domain.RoleBinding{}, domain.ErrInvalidRoleBindingInput
		}
		return domain.RoleBinding{}, err
	}
	if !scopeMatches(role.Scope, input.ApplicationID) {
		return domain.RoleBinding{}, domain.ErrInvalidRoleBindingInput
	}
	if err := s.requireGrantPermission(ctx, actorUserID, role.Scope, input.ApplicationID); err != nil {
		return domain.RoleBinding{}, err
	}
	if input.UserID == actorUserID {
		return domain.RoleBinding{}, domain.ErrSelfGrant
	}
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleBinding{}, err
	}
	return s.repository.UpsertRoleBinding(ctx, domain.RoleGrant{
		TenantID:        tenantID,
		UserID:          input.UserID,
		RoleKey:         role.Key,
		ApplicationID:   input.ApplicationID,
		ExpiresAt:       expiresAfter(s.now(), input.DurationDays),
		Source:          domain.RoleBindingSourceDirect,
		GrantedByUserID: actorUserID,
	})
}

// RevokeRoleBinding 收回授权。收回自己的授权不需要管理权限。
func (s *RoleService) RevokeRoleBinding(ctx context.Context, actorUserID string, id string) error {
	binding, err := s.repository.GetRoleBinding(ctx, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if binding.User.ID != actorUserID {
		if err := s.requireGrantPermission(ctx, actorUserID, binding.RoleScope, binding.ApplicationID); err != nil {
			return err
		}
	}
	return s.repository.DeleteRoleBinding(ctx, binding.ID)
}

func (s *RoleService) CreateRoleRequest(ctx context.Context, requesterUserID string, input domain.RoleRequestInput) (domain.RoleRequest, error) {
	input.ApplicationID = strings.TrimSpace(input.ApplicationID)
	input.Reason = strings.TrimSpace(input.Reason)
	if requesterUserID == "" || input.Reason == "" || utf8.RuneCountInString(input.Reason) > domain.MaxRoleRequestReasonLength || !validGrantDays(input.DurationDays) {
		return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
	}
	role, err := s.resolveRole(ctx, input.RoleKey)
	if err != nil {
		if errors.Is(err, domain.ErrRoleNotFound) {
			return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
		}
		return domain.RoleRequest{}, err
	}
	if !scopeMatches(role.Scope, input.ApplicationID) {
		return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
	}
	input.RoleKey = role.Key
	existing, err := s.repository.FindRoleBinding(ctx, requesterUserID, role.Key, input.ApplicationID)
	if err == nil && existing.ExpiresAt == nil {
		return domain.RoleRequest{}, domain.ErrRoleRequestConflict
	}
	if err != nil && !errors.Is(err, domain.ErrRoleBindingNotFound) {
		return domain.RoleRequest{}, err
	}
	return s.repository.CreateRoleRequest(ctx, requesterUserID, input)
}

// ListRoleRequests 返回「我的申请」或「待我审批」。review 只返回当前用户能审批的申请，默认只看待审批。
func (s *RoleService) ListRoleRequests(ctx context.Context, actorUserID string, view domain.RoleRequestView, status domain.RoleRequestStatus) ([]domain.RoleRequest, error) {
	if status != "" && !domain.IsValidRoleRequestStatus(status) {
		return nil, domain.ErrInvalidRoleRequestInput
	}
	switch view {
	case domain.RoleRequestViewMine:
		return s.repository.ListRoleRequests(ctx, domain.RoleRequestFilters{RequesterUserID: actorUserID, Status: status})
	case domain.RoleRequestViewReview:
		if status == "" {
			status = domain.RoleRequestPending
		}
		requests, err := s.repository.ListRoleRequests(ctx, domain.RoleRequestFilters{Status: status})
		if err != nil {
			return nil, err
		}
		grants, err := s.grants.Grants(ctx, actorUserID, "")
		if err != nil {
			return nil, err
		}
		reviewable := []domain.RoleRequest{}
		for _, request := range requests {
			if request.Requester.ID != actorUserID && canGrant(grants, request.RoleScope, request.ApplicationID) {
				reviewable = append(reviewable, request)
			}
		}
		return reviewable, nil
	default:
		return nil, domain.ErrInvalidRoleRequestInput
	}
}

func (s *RoleService) ApproveRoleRequest(ctx context.Context, actorUserID string, id string, input domain.RoleReviewInput) (domain.RoleRequest, error) {
	request, comment, err := s.reviewable(ctx, actorUserID, id, input)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	if _, err := s.resolveRole(ctx, request.RoleKey); err != nil {
		return domain.RoleRequest{}, err
	}
	tenantID, err := domain.TenantIDFromContext(ctx)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	now := s.now()
	return s.repository.DecideRoleRequest(ctx, domain.RoleRequestDecision{
		RequestID:      request.ID,
		Status:         domain.RoleRequestApproved,
		ReviewerUserID: actorUserID,
		ReviewComment:  comment,
		ReviewedAt:     now,
		Grant: &domain.RoleGrant{
			TenantID:        tenantID,
			UserID:          request.Requester.ID,
			RoleKey:         request.RoleKey,
			ApplicationID:   request.ApplicationID,
			ExpiresAt:       expiresAfter(now, request.DurationDays),
			Source:          domain.RoleBindingSourceRequest,
			RequestID:       request.ID,
			GrantedByUserID: actorUserID,
		},
	})
}

func (s *RoleService) RejectRoleRequest(ctx context.Context, actorUserID string, id string, input domain.RoleReviewInput) (domain.RoleRequest, error) {
	request, comment, err := s.reviewable(ctx, actorUserID, id, input)
	if err != nil {
		return domain.RoleRequest{}, err
	}
	if comment == "" {
		return domain.RoleRequest{}, domain.ErrInvalidRoleRequestInput
	}
	return s.repository.DecideRoleRequest(ctx, domain.RoleRequestDecision{
		RequestID:      request.ID,
		Status:         domain.RoleRequestRejected,
		ReviewerUserID: actorUserID,
		ReviewComment:  comment,
		ReviewedAt:     s.now(),
	})
}

// CancelRoleRequest 由申请人撤回自己的待审批申请。
func (s *RoleService) CancelRoleRequest(ctx context.Context, actorUserID string, id string) (domain.RoleRequest, error) {
	request, err := s.repository.GetRoleRequest(ctx, strings.TrimSpace(id))
	if err != nil {
		return domain.RoleRequest{}, err
	}
	if request.Requester.ID != actorUserID {
		return domain.RoleRequest{}, domain.ErrForbidden
	}
	return s.repository.DecideRoleRequest(ctx, domain.RoleRequestDecision{
		RequestID:  request.ID,
		Status:     domain.RoleRequestCanceled,
		ReviewedAt: s.now(),
	})
}

// reviewable 读取申请并校验当前用户能审批它。
func (s *RoleService) reviewable(ctx context.Context, actorUserID string, id string, input domain.RoleReviewInput) (domain.RoleRequest, string, error) {
	comment := strings.TrimSpace(input.Comment)
	if utf8.RuneCountInString(comment) > domain.MaxRoleRequestReasonLength {
		return domain.RoleRequest{}, "", domain.ErrInvalidRoleRequestInput
	}
	request, err := s.repository.GetRoleRequest(ctx, strings.TrimSpace(id))
	if err != nil {
		return domain.RoleRequest{}, "", err
	}
	if request.Status != domain.RoleRequestPending {
		return domain.RoleRequest{}, "", domain.ErrRoleRequestNotPending
	}
	if err := s.requireGrantPermission(ctx, actorUserID, request.RoleScope, request.ApplicationID); err != nil {
		return domain.RoleRequest{}, "", err
	}
	if request.Requester.ID == actorUserID {
		return domain.RoleRequest{}, "", domain.ErrSelfGrant
	}
	return request, comment, nil
}

func (s *RoleService) resolveRole(ctx context.Context, key string) (domain.Role, error) {
	key = strings.TrimSpace(key)
	if role, ok := domain.BuiltinRole(key); ok {
		return role, nil
	}
	if !strings.HasPrefix(key, "role-") {
		return domain.Role{}, domain.ErrRoleNotFound
	}
	return s.repository.GetCustomRole(ctx, key)
}

func (s *RoleService) requireTenantPermission(ctx context.Context, actorUserID string, permission domain.Permission) error {
	grants, err := s.grants.Grants(ctx, actorUserID, "")
	if err != nil {
		return err
	}
	if !grants.Has(permission, "") {
		return domain.ErrForbidden
	}
	return nil
}

func (s *RoleService) requireGrantPermission(ctx context.Context, actorUserID string, scope domain.RoleScope, applicationID string) error {
	grants, err := s.grants.Grants(ctx, actorUserID, "")
	if err != nil {
		return err
	}
	if !canGrant(grants, scope, applicationID) {
		return domain.ErrForbidden
	}
	return nil
}

// canGrant 表示能授予、收回、审批该范围的角色：租户级要 role:manage，应用级要该应用的 application:member:manage。
func canGrant(grants domain.Grants, scope domain.RoleScope, applicationID string) bool {
	if scope == domain.RoleScopeApplication {
		return applicationID != "" && grants.Has(domain.PermissionApplicationMemberManage, applicationID)
	}
	return grants.Has(domain.PermissionRoleManage, "")
}

func scopeMatches(scope domain.RoleScope, applicationID string) bool {
	if scope == domain.RoleScopeApplication {
		return applicationID != ""
	}
	return applicationID == ""
}

func validGrantDays(days int) bool {
	return days >= 0 && days <= domain.MaxRoleGrantDays
}

// expiresAfter 返回 days 天后的到期时间，0 表示永久。
func expiresAfter(now time.Time, days int) *time.Time {
	if days == 0 {
		return nil
	}
	expiresAt := now.Add(time.Duration(days) * 24 * time.Hour)
	return &expiresAt
}

// normalizeRoleInput 校验名称和权限，权限去重并按清单排序。scope 是角色的最终范围，编辑时取原值。
func normalizeRoleInput(input domain.RoleInput, scope domain.RoleScope) (domain.RoleInput, error) {
	normalized := domain.RoleInput{
		Name:        strings.TrimSpace(input.Name),
		Description: strings.TrimSpace(input.Description),
		Scope:       scope,
	}
	nameLength := utf8.RuneCountInString(normalized.Name)
	if nameLength == 0 || nameLength > domain.MaxRoleNameLength ||
		utf8.RuneCountInString(normalized.Description) > domain.MaxRoleDescriptionLength ||
		!domain.IsValidRoleScope(scope) || len(input.Permissions) == 0 {
		return domain.RoleInput{}, domain.ErrInvalidRoleInput
	}
	for _, role := range domain.BuiltinRoles {
		if role.Name == normalized.Name {
			return domain.RoleInput{}, domain.ErrRoleNameConflict
		}
	}
	for _, permission := range input.Permissions {
		permissionScope, ok := domain.PermissionScope(permission)
		if !ok || (scope == domain.RoleScopeApplication && permissionScope != domain.RoleScopeApplication) {
			return domain.RoleInput{}, domain.ErrInvalidRoleInput
		}
	}
	for _, info := range domain.PermissionCatalog {
		if slices.Contains(input.Permissions, info.Key) {
			normalized.Permissions = append(normalized.Permissions, info.Key)
		}
	}
	return normalized, nil
}
