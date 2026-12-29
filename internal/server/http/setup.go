package httpserver

import (
	"errors"
	"net/http"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"golang.org/x/time/rate"
)

// 平台首次初始化：租户表为空时，持有启动日志里初始化令牌的人可以创建首个租户与本地管理员。
type setupHandler struct {
	service SetupService
}

type setupStatusResponse struct {
	SetupRequired bool `json:"setupRequired"`
}

type setupTenantRequest struct {
	Token         string `json:"token"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	AdminUsername string `json:"adminUsername"`
	AdminName     string `json:"adminName"`
	AdminEmail    string `json:"adminEmail"`
	AdminPassword string `json:"adminPassword"`
}

func registerSetupRoutes(group *echo.Group, service SetupService) {
	handler := setupHandler{service: service}
	// 令牌有 256 位随机性，限流只是额外防护：每个来源 IP 每秒 1 次，突发 5 次。
	limiter := middleware.RateLimiter(middleware.NewRateLimiterMemoryStoreWithConfig(middleware.RateLimiterMemoryStoreConfig{
		Rate:  rate.Limit(1),
		Burst: 5,
	}))
	setup := group.Group("/setup", limiter)
	setup.GET("/status", handler.status)
	setup.POST("/tenant", handler.createFirstTenant)
}

func (h setupHandler) status(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "setup unavailable"})
	}
	required, err := h.service.SetupRequired(c.Request().Context())
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	return c.JSON(http.StatusOK, setupStatusResponse{SetupRequired: required})
}

func (h setupHandler) createFirstTenant(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "setup unavailable"})
	}
	var request setupTenantRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid setup request"})
	}
	tenant, err := h.service.Initialize(c.Request().Context(), request.Token, domain.PlatformSetupInput{
		TenantID: request.ID, TenantName: request.Name, AdminUsername: request.AdminUsername,
		AdminName: request.AdminName, AdminEmail: request.AdminEmail, AdminPassword: request.AdminPassword,
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrPlatformSetupCompleted):
			return c.JSON(http.StatusConflict, map[string]string{"error": "platform setup already completed"})
		case errors.Is(err, domain.ErrInvalidSetupToken):
			return c.JSON(http.StatusForbidden, map[string]string{"error": "invalid setup token"})
		}
		if errors.Is(err, domain.ErrInvalidTenantInput) {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid setup request"})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	return c.JSON(http.StatusCreated, tenantDetailResponse{Tenant: newTenantResponse(tenant)})
}
