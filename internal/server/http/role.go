package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

// 角色、授权与角色申请接口，规则见 docs/permissions.md。

type roleHandler struct {
	service RoleService
}

type permissionResponse struct {
	Key         string `json:"key"`
	Scope       string `json:"scope"`
	Group       string `json:"group"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type permissionsResponse struct {
	Permissions []permissionResponse `json:"permissions"`
}

type roleResponse struct {
	Key          string              `json:"key"`
	Name         string              `json:"name"`
	Description  string              `json:"description"`
	Scope        string              `json:"scope"`
	Builtin      bool                `json:"builtin"`
	Permissions  []domain.Permission `json:"permissions"`
	BindingCount int                 `json:"bindingCount"`
	UpdatedAt    string              `json:"updatedAt"`
}

type rolesResponse struct {
	Roles []roleResponse `json:"roles"`
}

type roleRequestBody struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Scope       string              `json:"scope"`
	Permissions []domain.Permission `json:"permissions"`
}

type roleUserResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
}

type roleBindingResponse struct {
	ID              string            `json:"id"`
	User            roleUserResponse  `json:"user"`
	UserEmail       string            `json:"userEmail"`
	RoleKey         string            `json:"roleKey"`
	RoleName        string            `json:"roleName"`
	RoleScope       string            `json:"roleScope"`
	ApplicationID   string            `json:"applicationId"`
	ApplicationSlug string            `json:"applicationSlug"`
	ApplicationName string            `json:"applicationName"`
	ExpiresAt       string            `json:"expiresAt"`
	Expired         bool              `json:"expired"`
	Source          string            `json:"source"`
	RequestID       string            `json:"requestId"`
	GrantedBy       *roleUserResponse `json:"grantedBy"`
	CreatedAt       string            `json:"createdAt"`
	UpdatedAt       string            `json:"updatedAt"`
}

type roleBindingsResponse struct {
	Bindings []roleBindingResponse `json:"bindings"`
}

type roleBindingRequestBody struct {
	UserID        string `json:"userId"`
	RoleKey       string `json:"roleKey"`
	ApplicationID string `json:"applicationId"`
	DurationDays  int    `json:"durationDays"`
}

type roleRequestResponse struct {
	ID              string            `json:"id"`
	Requester       roleUserResponse  `json:"requester"`
	RoleKey         string            `json:"roleKey"`
	RoleName        string            `json:"roleName"`
	RoleScope       string            `json:"roleScope"`
	ApplicationID   string            `json:"applicationId"`
	ApplicationSlug string            `json:"applicationSlug"`
	ApplicationName string            `json:"applicationName"`
	Reason          string            `json:"reason"`
	DurationDays    int               `json:"durationDays"`
	Status          string            `json:"status"`
	Reviewer        *roleUserResponse `json:"reviewer"`
	ReviewComment   string            `json:"reviewComment"`
	ReviewedAt      string            `json:"reviewedAt"`
	CreatedAt       string            `json:"createdAt"`
}

type roleRequestsResponse struct {
	Requests []roleRequestResponse `json:"requests"`
}

type roleRequestCreateBody struct {
	RoleKey       string `json:"roleKey"`
	ApplicationID string `json:"applicationId"`
	Reason        string `json:"reason"`
	DurationDays  int    `json:"durationDays"`
}

type roleReviewBody struct {
	Comment string `json:"comment"`
}

func registerRoleRoutes(group *echo.Group, service RoleService) {
	handler := roleHandler{service: service}

	group.GET("/permissions", handler.permissions)
	group.GET("/roles", handler.listRoles)
	group.POST("/roles", handler.createRole)
	group.PATCH("/roles/:key", handler.updateRole)
	group.DELETE("/roles/:key", handler.deleteRole)
	group.GET("/role-bindings", handler.listBindings)
	group.POST("/role-bindings", handler.grant)
	group.DELETE("/role-bindings/:id", handler.revoke)
	group.GET("/role-requests", handler.listRequests)
	group.POST("/role-requests", handler.createRequest)
	group.POST("/role-requests/:id/approve", handler.approve)
	group.POST("/role-requests/:id/reject", handler.reject)
	group.POST("/role-requests/:id/cancel", handler.cancel)
}

func (h roleHandler) permissions(c echo.Context) error {
	response := permissionsResponse{Permissions: make([]permissionResponse, 0, len(domain.PermissionCatalog))}
	for _, info := range domain.PermissionCatalog {
		response.Permissions = append(response.Permissions, permissionResponse{
			Key: string(info.Key), Scope: string(info.Scope), Group: info.Group, Name: info.Name, Description: info.Description,
		})
	}
	return c.JSON(http.StatusOK, response)
}

func (h roleHandler) listRoles(c echo.Context) error {
	if h.service == nil {
		return roleServiceUnavailable(c)
	}
	roles, err := h.service.ListRoles(c.Request().Context())
	if err != nil {
		return roleErrorResponse(c, err)
	}
	response := rolesResponse{Roles: make([]roleResponse, 0, len(roles))}
	for _, role := range roles {
		response.Roles = append(response.Roles, newRoleResponse(role))
	}
	return c.JSON(http.StatusOK, response)
}

func (h roleHandler) createRole(c echo.Context) error {
	actor, input, ok, err := h.bindRole(c)
	if !ok {
		return err
	}
	role, err := h.service.CreateRole(c.Request().Context(), actor, input)
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusCreated, newRoleResponse(role))
}

func (h roleHandler) updateRole(c echo.Context) error {
	actor, input, ok, err := h.bindRole(c)
	if !ok {
		return err
	}
	role, err := h.service.UpdateRole(c.Request().Context(), actor, c.Param("key"), input)
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, newRoleResponse(role))
}

func (h roleHandler) deleteRole(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	if err := h.service.DeleteRole(c.Request().Context(), actor, c.Param("key")); err != nil {
		return roleErrorResponse(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h roleHandler) listBindings(c echo.Context) error {
	if h.service == nil {
		return roleServiceUnavailable(c)
	}
	bindings, err := h.service.ListRoleBindings(c.Request().Context(), domain.RoleBindingFilters{
		ApplicationID: c.QueryParam("applicationId"),
		UserID:        c.QueryParam("userId"),
	})
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, roleBindingsResponse{Bindings: newRoleBindingResponses(bindings)})
}

func (h roleHandler) grant(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	var body roleBindingRequestBody
	if err := c.Bind(&body); err != nil {
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role binding request")
	}
	binding, err := h.service.GrantRole(c.Request().Context(), actor, domain.RoleBindingInput{
		UserID: body.UserID, RoleKey: body.RoleKey, ApplicationID: body.ApplicationID, DurationDays: body.DurationDays,
	})
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, newRoleBindingResponse(binding, time.Now()))
}

func (h roleHandler) revoke(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	if err := h.service.RevokeRoleBinding(c.Request().Context(), actor, c.Param("id")); err != nil {
		return roleErrorResponse(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h roleHandler) listRequests(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	view := domain.RoleRequestView(c.QueryParam("view"))
	if view == "" {
		view = domain.RoleRequestViewMine
	}
	requests, err := h.service.ListRoleRequests(c.Request().Context(), actor, view, domain.RoleRequestStatus(c.QueryParam("status")))
	if err != nil {
		return roleErrorResponse(c, err)
	}
	response := roleRequestsResponse{Requests: make([]roleRequestResponse, 0, len(requests))}
	for _, request := range requests {
		response.Requests = append(response.Requests, newRoleRequestResponse(request))
	}
	return c.JSON(http.StatusOK, response)
}

func (h roleHandler) createRequest(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	var body roleRequestCreateBody
	if err := c.Bind(&body); err != nil {
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role request")
	}
	request, err := h.service.CreateRoleRequest(c.Request().Context(), actor, domain.RoleRequestInput{
		RoleKey: body.RoleKey, ApplicationID: body.ApplicationID, Reason: body.Reason, DurationDays: body.DurationDays,
	})
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusCreated, newRoleRequestResponse(request))
}

func (h roleHandler) approve(c echo.Context) error {
	return h.review(c, RoleService.ApproveRoleRequest)
}

func (h roleHandler) reject(c echo.Context) error {
	return h.review(c, RoleService.RejectRoleRequest)
}

func (h roleHandler) review(c echo.Context, decide func(RoleService, context.Context, string, string, domain.RoleReviewInput) (domain.RoleRequest, error)) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	var body roleReviewBody
	if err := c.Bind(&body); err != nil {
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role review request")
	}
	request, err := decide(h.service, c.Request().Context(), actor, c.Param("id"), domain.RoleReviewInput{Comment: body.Comment})
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, newRoleRequestResponse(request))
}

func (h roleHandler) cancel(c echo.Context) error {
	actor, ok, err := h.actor(c)
	if !ok {
		return err
	}
	request, err := h.service.CancelRoleRequest(c.Request().Context(), actor, c.Param("id"))
	if err != nil {
		return roleErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, newRoleRequestResponse(request))
}

// actor 返回当前用户 ID；ok 为 false 时 err 是已经写出的错误响应。
func (h roleHandler) actor(c echo.Context) (string, bool, error) {
	if h.service == nil {
		return "", false, roleServiceUnavailable(c)
	}
	session, found := consoleSession(c)
	if !found || session.User.ID == "" {
		return "", false, writeErrorResponse(c, http.StatusUnauthorized, "unauthorized")
	}
	return session.User.ID, true, nil
}

func (h roleHandler) bindRole(c echo.Context) (string, domain.RoleInput, bool, error) {
	actor, ok, err := h.actor(c)
	if !ok {
		return "", domain.RoleInput{}, false, err
	}
	var body roleRequestBody
	if err := c.Bind(&body); err != nil {
		return "", domain.RoleInput{}, false, writeErrorResponse(c, http.StatusBadRequest, "invalid role request")
	}
	return actor, domain.RoleInput{
		Name: body.Name, Description: body.Description, Scope: domain.RoleScope(body.Scope), Permissions: body.Permissions,
	}, true, nil
}

func roleServiceUnavailable(c echo.Context) error {
	return writeErrorResponse(c, http.StatusServiceUnavailable, "role service unavailable")
}

func roleErrorResponse(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		return writeErrorResponse(c, http.StatusForbidden, "forbidden")
	case errors.Is(err, domain.ErrRoleNotFound):
		return writeErrorResponse(c, http.StatusNotFound, "role not found")
	case errors.Is(err, domain.ErrRoleBindingNotFound):
		return writeErrorResponse(c, http.StatusNotFound, "role binding not found")
	case errors.Is(err, domain.ErrRoleRequestNotFound):
		return writeErrorResponse(c, http.StatusNotFound, "role request not found")
	case errors.Is(err, domain.ErrInvalidRoleInput):
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role request")
	case errors.Is(err, domain.ErrInvalidRoleBindingInput):
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role binding request")
	case errors.Is(err, domain.ErrInvalidRoleRequestInput):
		return writeErrorResponse(c, http.StatusBadRequest, "invalid role request")
	case errors.Is(err, domain.ErrSelfGrant):
		return writeErrorResponse(c, http.StatusBadRequest, "cannot grant role to yourself")
	case errors.Is(err, domain.ErrBuiltinRoleReadOnly):
		return writeErrorResponse(c, http.StatusBadRequest, "builtin role is read only")
	case errors.Is(err, domain.ErrRoleNameConflict):
		return writeErrorResponse(c, http.StatusConflict, "role name already exists")
	case errors.Is(err, domain.ErrRoleInUse):
		return writeErrorResponse(c, http.StatusConflict, "role in use")
	case errors.Is(err, domain.ErrLastOwner):
		return writeErrorResponse(c, http.StatusConflict, "application must keep a permanent owner")
	case errors.Is(err, domain.ErrRoleRequestConflict):
		return writeErrorResponse(c, http.StatusConflict, "role request conflict")
	case errors.Is(err, domain.ErrRoleRequestNotPending):
		return writeErrorResponse(c, http.StatusConflict, "role request is not pending")
	default:
		return writeErrorResponse(c, http.StatusInternalServerError, "internal server error")
	}
}

func newRoleResponse(role domain.Role) roleResponse {
	permissions := role.Permissions
	if permissions == nil {
		permissions = []domain.Permission{}
	}
	response := roleResponse{
		Key: role.Key, Name: role.Name, Description: role.Description, Scope: string(role.Scope),
		Builtin: role.Builtin, Permissions: permissions, BindingCount: role.BindingCount,
	}
	if !role.UpdatedAt.IsZero() {
		response.UpdatedAt = formatTime(role.UpdatedAt)
	}
	return response
}

func newRoleUserResponse(user domain.UserSummary) roleUserResponse {
	return roleUserResponse{ID: user.ID, Name: user.Name, AvatarURL: user.AvatarURL}
}

func optionalRoleUserResponse(user *domain.UserSummary) *roleUserResponse {
	if user == nil {
		return nil
	}
	response := newRoleUserResponse(*user)
	return &response
}

func newRoleBindingResponses(bindings []domain.RoleBinding) []roleBindingResponse {
	now := time.Now()
	response := make([]roleBindingResponse, 0, len(bindings))
	for _, binding := range bindings {
		response = append(response, newRoleBindingResponse(binding, now))
	}
	return response
}

func newRoleBindingResponse(binding domain.RoleBinding, now time.Time) roleBindingResponse {
	return roleBindingResponse{
		ID:              binding.ID,
		User:            newRoleUserResponse(binding.User),
		UserEmail:       binding.UserEmail,
		RoleKey:         binding.RoleKey,
		RoleName:        binding.RoleName,
		RoleScope:       string(binding.RoleScope),
		ApplicationID:   binding.ApplicationID,
		ApplicationSlug: binding.ApplicationSlug,
		ApplicationName: binding.ApplicationName,
		ExpiresAt:       formatOptionalTime(binding.ExpiresAt),
		Expired:         !binding.Active(now),
		Source:          string(binding.Source),
		RequestID:       binding.RequestID,
		GrantedBy:       optionalRoleUserResponse(binding.GrantedBy),
		CreatedAt:       formatTime(binding.CreatedAt),
		UpdatedAt:       formatTime(binding.UpdatedAt),
	}
}

func newRoleRequestResponse(request domain.RoleRequest) roleRequestResponse {
	return roleRequestResponse{
		ID:              request.ID,
		Requester:       newRoleUserResponse(request.Requester),
		RoleKey:         request.RoleKey,
		RoleName:        request.RoleName,
		RoleScope:       string(request.RoleScope),
		ApplicationID:   request.ApplicationID,
		ApplicationSlug: request.ApplicationSlug,
		ApplicationName: request.ApplicationName,
		Reason:          request.Reason,
		DurationDays:    request.DurationDays,
		Status:          string(request.Status),
		Reviewer:        optionalRoleUserResponse(request.Reviewer),
		ReviewComment:   request.ReviewComment,
		ReviewedAt:      formatOptionalTime(request.ReviewedAt),
		CreatedAt:       formatTime(request.CreatedAt),
	}
}
