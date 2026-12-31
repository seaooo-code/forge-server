package httpserver

import (
	"errors"
	"net/http"
	"time"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

type environmentHandler struct {
	authService AuthorizationService
	service     EnvironmentService
}

type environmentsResponse struct {
	Environments []environmentResponse `json:"environments"`
}

type environmentDetailResponse struct {
	Environment environmentResponse `json:"environment"`
}

type environmentRequest struct {
	AllowTestPlans    bool   `json:"allowTestPlans"`
	Code              string `json:"code"`
	DefaultUpdateMode string `json:"defaultUpdateMode"`
	Description       string `json:"description"`
	Icon              string `json:"icon"`
	Name              string `json:"name"`
	// Protected 不传时按受保护处理，见 docs/permissions.md。
	Protected              *bool  `json:"protected"`
	Status                 string `json:"status"`
	StorageConfigurationID string `json:"storageConfigurationId"`
	Tone                   string `json:"tone"`
}

type environmentOrderRequest struct {
	Codes []string `json:"codes"`
}

type environmentResponse struct {
	AllowTestPlans           bool   `json:"allowTestPlans"`
	DefaultUpdateMode        string `json:"defaultUpdateMode"`
	Icon                     string `json:"icon"`
	ID                       string `json:"id"`
	Name                     string `json:"name"`
	Protected                bool   `json:"protected"`
	Status                   string `json:"status"`
	Tone                     string `json:"tone"`
	Description              string `json:"description"`
	StorageConfigurationID   string `json:"storageConfigurationId"`
	StorageConfigurationName string `json:"storageConfigurationName"`
	UpdatedAt                string `json:"updatedAt"`
}

func registerEnvironmentRoutes(group *echo.Group, service EnvironmentService, authService AuthorizationService) {
	handler := environmentHandler{authService: authService, service: service}

	group.GET("/environments", handler.list)
	group.POST("/environments", handler.create)
	group.PUT("/environments/order", handler.reorder)
	group.GET("/environments/:code", handler.detail)
	group.PATCH("/environments/:code", handler.update)
}

func (h environmentHandler) list(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "environment service unavailable"})
	}

	environments, err := h.service.ListEnvironments(c.Request().Context())
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}

	return c.JSON(http.StatusOK, newEnvironmentsResponse(environments))
}

func (h environmentHandler) create(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "environment service unavailable"})
	}

	input, ok := bindEnvironmentRequest(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid environment request"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionEnvironmentManage, domain.AuthorizationResource{}); err != nil {
		return err
	}

	environment, err := h.service.CreateEnvironment(c.Request().Context(), input)
	if err != nil {
		return environmentErrorResponse(c, err)
	}

	return c.JSON(http.StatusCreated, newEnvironmentDetailResponse(environment))
}

func (h environmentHandler) detail(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "environment service unavailable"})
	}

	detail, err := h.service.GetEnvironmentDetail(c.Request().Context(), c.Param("code"))
	if err != nil {
		return environmentErrorResponse(c, err)
	}

	return c.JSON(http.StatusOK, newEnvironmentDetailResponse(detail))
}

func (h environmentHandler) update(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "environment service unavailable"})
	}

	input, ok := bindEnvironmentRequest(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid environment request"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionEnvironmentManage, domain.AuthorizationResource{}); err != nil {
		return err
	}

	environment, err := h.service.UpdateEnvironment(c.Request().Context(), c.Param("code"), input)
	if err != nil {
		return environmentErrorResponse(c, err)
	}

	return c.JSON(http.StatusOK, newEnvironmentDetailResponse(environment))
}

func (h environmentHandler) reorder(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "environment service unavailable"})
	}

	var request environmentOrderRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid environment request"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionEnvironmentManage, domain.AuthorizationResource{}); err != nil {
		return err
	}

	environments, err := h.service.ReorderEnvironments(c.Request().Context(), request.Codes)
	if err != nil {
		return environmentErrorResponse(c, err)
	}

	return c.JSON(http.StatusOK, newEnvironmentsResponse(environments))
}

func bindEnvironmentRequest(c echo.Context) (domain.EnvironmentInput, bool) {
	var request environmentRequest
	if err := c.Bind(&request); err != nil {
		return domain.EnvironmentInput{}, false
	}

	return domain.EnvironmentInput{
		Code:                   request.Code,
		Icon:                   request.Icon,
		Name:                   request.Name,
		Status:                 domain.EnvironmentStatus(request.Status),
		Tone:                   request.Tone,
		AllowTestPlans:         request.AllowTestPlans,
		DefaultUpdateMode:      domain.UpdateMode(request.DefaultUpdateMode),
		Description:            request.Description,
		Protected:              request.Protected == nil || *request.Protected,
		StorageConfigurationID: request.StorageConfigurationID,
	}, true
}

func environmentErrorResponse(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrEnvironmentNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "environment not found"})
	case errors.Is(err, domain.ErrInvalidEnvironmentInput):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid environment request"})
	case errors.Is(err, domain.ErrEnvironmentOrderOutdated):
		return c.JSON(http.StatusConflict, map[string]string{"error": "environment order outdated"})
	case errors.Is(err, domain.ErrStorageConfigurationNotFound):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "storage configuration not found"})
	case errors.Is(err, domain.ErrForbidden):
		return c.JSON(http.StatusForbidden, map[string]string{"error": "forbidden"})
	default:
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}

func newEnvironmentsResponse(environments []domain.Environment) environmentsResponse {
	response := environmentsResponse{
		Environments: make([]environmentResponse, 0, len(environments)),
	}
	for _, environment := range environments {
		response.Environments = append(response.Environments, newEnvironmentResponse(environment))
	}
	return response
}

func newEnvironmentResponse(environment domain.Environment) environmentResponse {
	icon := environment.Icon
	if icon == "" {
		icon = domain.DefaultEnvironmentIcon
	}

	return environmentResponse{
		ID:                       environment.Code,
		Icon:                     icon,
		Name:                     environment.Name,
		Status:                   string(environment.Status),
		Tone:                     environment.Tone,
		Description:              environment.Description,
		StorageConfigurationID:   environment.StorageConfigurationID,
		StorageConfigurationName: environment.StorageConfigurationName,
		AllowTestPlans:           environment.AllowTestPlans,
		DefaultUpdateMode:        string(environment.DefaultUpdateMode),
		Protected:                environment.Protected,
		UpdatedAt:                formatTime(environment.UpdatedAt),
	}
}

func newEnvironmentDetailResponse(environment domain.Environment) environmentDetailResponse {
	return environmentDetailResponse{
		Environment: newEnvironmentResponse(environment),
	}
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

func formatOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return formatTime(*value)
}
