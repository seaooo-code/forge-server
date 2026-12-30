package httpserver

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"golang.org/x/time/rate"
)

const (
	feishuOAuthStateCookieName    = "forge_feishu_oauth_state"
	feishuOAuthTenantCookieName   = "forge_feishu_oauth_tenant"
	feishuOAuthRedirectCookieName = "forge_feishu_oauth_redirect"
	feishuOAuthStateMaxAge        = 5 * time.Minute
	consoleSessionCookieName      = "forge_console_session"
	// 兼容已有测试与历史内部命名；运行时代码统一使用 consoleSessionCookieName。
	feishuSessionCookieName = consoleSessionCookieName
)

type authHandler struct {
	auth         ConsoleAuthService
	local        LocalAuthService
	feishu       FeishuAuthService
	tenants      TenantService
	audit        AuditService
	cookieSecure bool
}

type authSessionResponse struct {
	PlatformAdmin          bool                           `json:"platformAdmin"`
	Roles                  []sessionRoleResponse          `json:"roles"`
	Permissions            []domain.Permission            `json:"permissions"`
	ApplicationPermissions map[string][]domain.Permission `json:"applicationPermissions"`
	User                   sessionUserResponse            `json:"user"`
	Identity               sessionIdentityResponse        `json:"identity"`
	HomeTenant             tenantSummaryResponse          `json:"homeTenant"`
	ActiveTenant           tenantSummaryResponse          `json:"activeTenant"`
	Token                  sessionTokenResponse           `json:"token"`
}

type sessionRoleResponse struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

type tenantSummaryResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type loginTenantResponse struct {
	ID            string                    `json:"id"`
	Name          string                    `json:"name"`
	AuthProviders []domain.IdentityProvider `json:"authProviders"`
}

type loginTenantsResponse struct {
	Tenants []loginTenantResponse `json:"tenants"`
}

type localLoginRequest struct {
	TenantID string `json:"tenantId"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type localAccountUpdateRequest struct {
	CurrentPassword string `json:"currentPassword"`
	Username        string `json:"username"`
	NewPassword     string `json:"newPassword"`
}

type sessionUserResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatarUrl"`
}

type sessionIdentityResponse struct {
	Provider domain.IdentityProvider `json:"provider"`
	Username string                  `json:"username,omitempty"`
}

type sessionTokenResponse struct {
	ExpiresIn             int    `json:"expiresIn"`
	RefreshTokenExpiresIn int    `json:"refreshTokenExpiresIn,omitempty"`
	TokenType             string `json:"tokenType"`
	Scope                 string `json:"scope"`
	HasRefreshToken       bool   `json:"hasRefreshToken"`
}

type switchTenantRequest struct {
	TenantID string `json:"tenantId"`
}

func registerAuthRoutes(group *echo.Group, auth ConsoleAuthService, local LocalAuthService, feishu FeishuAuthService, tenants TenantService, audit AuditService, cookieSecure bool) {
	handler := authHandler{auth: auth, local: local, feishu: feishu, tenants: tenants, audit: audit, cookieSecure: cookieSecure}
	group.GET("/auth/tenants", handler.loginTenants)
	localLimiter := middleware.RateLimiter(middleware.NewRateLimiterMemoryStoreWithConfig(middleware.RateLimiterMemoryStoreConfig{Rate: rate.Limit(1), Burst: 5}))
	group.POST("/auth/local/login", handler.localLogin, localLimiter)
	group.PATCH("/auth/local/account", handler.updateLocalAccount, localLimiter)
	group.GET("/auth/feishu/authorize", handler.authorizeFeishu)
	group.GET("/auth/feishu/callback", handler.callbackFeishu)
	group.GET("/auth/session", handler.session)
	group.PUT("/auth/session/tenant", handler.switchTenant)
	group.POST("/auth/logout", handler.logout)
}

func (h authHandler) loginTenants(c echo.Context) error {
	if h.tenants == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "auth unavailable"})
	}
	tenants, err := h.tenants.ListLoginTenants(c.Request().Context())
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	response := loginTenantsResponse{Tenants: make([]loginTenantResponse, 0, len(tenants))}
	for _, tenant := range tenants {
		response.Tenants = append(response.Tenants, loginTenantResponse{ID: tenant.ID, Name: tenant.Name, AuthProviders: tenant.AuthProviders})
	}
	return c.JSON(http.StatusOK, response)
}

func (h authHandler) localLogin(c echo.Context) error {
	if h.local == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "local auth unavailable"})
	}
	var request localLoginRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	}
	result, err := h.local.Login(c.Request().Context(), request.TenantID, request.Username, request.Password)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidCredentials) {
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	setConsoleSessionCookie(c, result, h.cookieSecure)
	recordAuthAudit(c, h.audit, domain.AuditActionLogin, result, http.StatusOK)
	return c.JSON(http.StatusOK, newAuthSessionResponse(result))
}

func (h authHandler) updateLocalAccount(c echo.Context) error {
	if h.auth == nil || h.local == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "local auth unavailable"})
	}
	sessionToken, ok := consoleSessionToken(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	}
	current, err := h.auth.GetSession(c.Request().Context(), sessionToken)
	if err != nil {
		return consoleSessionErrorResponse(c, err, h.cookieSecure)
	}
	var request localAccountUpdateRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid local account input"})
	}
	result, err := h.local.UpdateAccount(c.Request().Context(), current, domain.LocalAccountUpdateInput{
		CurrentPassword: request.CurrentPassword, Username: request.Username, NewPassword: request.NewPassword,
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidCredentials):
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		case errors.Is(err, domain.ErrInvalidLocalAccountInput):
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid local account input"})
		case errors.Is(err, domain.ErrLocalIdentityRequired):
			return c.JSON(http.StatusConflict, map[string]string{"error": "local identity required"})
		case errors.Is(err, domain.ErrLocalUsernameConflict):
			return c.JSON(http.StatusConflict, map[string]string{"error": "local username conflict"})
		case errors.Is(err, domain.ErrSessionNotFound), errors.Is(err, domain.ErrSessionExpired):
			return consoleSessionErrorResponse(c, err, h.cookieSecure)
		default:
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		}
	}
	setConsoleSessionCookie(c, result, h.cookieSecure)
	auditSession := result
	auditSession.ActiveTenant = result.HomeTenant
	if result.Identity.Subject != current.Identity.Subject {
		recordAuthAudit(c, h.audit, domain.AuditActionUsernameUpdate, auditSession, http.StatusOK)
	}
	if request.NewPassword != "" {
		recordAuthAudit(c, h.audit, domain.AuditActionPasswordUpdate, auditSession, http.StatusOK)
	}
	return c.JSON(http.StatusOK, newAuthSessionResponse(result))
}

func (h authHandler) authorizeFeishu(c echo.Context) error {
	if h.feishu == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "feishu auth unavailable"})
	}
	state, err := randomOAuthState()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	redirectURI := c.QueryParam("redirect")
	authURL, tenantID, err := h.feishu.AuthorizationURL(c.Request().Context(), c.QueryParam("tenant"), redirectURI, state)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidFeishuRedirectURI):
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid redirect uri"})
		case errors.Is(err, domain.ErrFeishuAuthNotConfigured):
			return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "feishu auth not configured"})
		case errors.Is(err, domain.ErrTenantRequired):
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "tenant required"})
		case errors.Is(err, domain.ErrTenantNotFound):
			return c.JSON(http.StatusNotFound, map[string]string{"error": "tenant not found"})
		}
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "feishu authorization failed"})
	}
	setFeishuStateCookie(c, feishuOAuthStateCookieName, state, h.cookieSecure)
	setFeishuStateCookie(c, feishuOAuthTenantCookieName, tenantID, h.cookieSecure)
	setFeishuStateCookie(c, feishuOAuthRedirectCookieName, redirectURI, h.cookieSecure)
	return c.Redirect(http.StatusFound, authURL)
}

func (h authHandler) callbackFeishu(c echo.Context) error {
	if h.feishu == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "feishu auth unavailable"})
	}
	tenantID, redirectURI := "", ""
	if cookie, err := c.Cookie(feishuOAuthTenantCookieName); err == nil {
		tenantID = cookie.Value
	}
	if cookie, err := c.Cookie(feishuOAuthRedirectCookieName); err == nil {
		redirectURI = cookie.Value
	}
	clearFeishuStateCookie(c, feishuOAuthStateCookieName, h.cookieSecure)
	clearFeishuStateCookie(c, feishuOAuthTenantCookieName, h.cookieSecure)
	clearFeishuStateCookie(c, feishuOAuthRedirectCookieName, h.cookieSecure)
	if c.QueryParam("error") != "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "feishu authorization denied"})
	}
	code, state := c.QueryParam("code"), c.QueryParam("state")
	if code == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "missing authorization code"})
	}
	if !validFeishuOAuthState(c, state) || tenantID == "" || redirectURI == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid oauth state"})
	}
	result, err := h.feishu.CompleteAuthorization(c.Request().Context(), tenantID, redirectURI, code)
	if err != nil {
		if errors.Is(err, domain.ErrTenantNotFound) {
			return c.JSON(http.StatusNotFound, map[string]string{"error": "tenant not found"})
		}
		if errors.Is(err, domain.ErrFeishuAuthNotConfigured) {
			return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "feishu auth not configured"})
		}
		if errors.Is(err, domain.ErrFeishuAuthorization) {
			return c.JSON(http.StatusBadGateway, map[string]string{"error": "feishu authorization failed"})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	setConsoleSessionCookie(c, result, h.cookieSecure)
	recordAuthAudit(c, h.audit, domain.AuditActionLogin, result, http.StatusOK)
	return c.JSON(http.StatusOK, newAuthSessionResponse(result))
}

func (h authHandler) session(c echo.Context) error {
	if h.auth == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "auth unavailable"})
	}
	sessionToken, ok := consoleSessionToken(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	}
	result, err := h.auth.GetSession(c.Request().Context(), sessionToken)
	if err != nil {
		return consoleSessionErrorResponse(c, err, h.cookieSecure)
	}
	setConsoleSessionCookie(c, result, h.cookieSecure)
	return c.JSON(http.StatusOK, newAuthSessionResponse(result))
}

func (h authHandler) logout(c echo.Context) error {
	if h.auth == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "auth unavailable"})
	}
	if sessionToken, ok := consoleSessionToken(c); ok {
		session, sessionErr := h.auth.GetSession(c.Request().Context(), sessionToken)
		if err := h.auth.Logout(c.Request().Context(), sessionToken); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		}
		if sessionErr == nil {
			recordAuthAudit(c, h.audit, domain.AuditActionLogout, session, http.StatusNoContent)
		}
	}
	clearConsoleSessionCookie(c, h.cookieSecure)
	return c.NoContent(http.StatusNoContent)
}

func (h authHandler) switchTenant(c echo.Context) error {
	if h.auth == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "auth unavailable"})
	}
	sessionToken, ok := consoleSessionToken(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	}
	var request switchTenantRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	result, err := h.auth.SwitchTenant(c.Request().Context(), sessionToken, request.TenantID)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrTenantSwitchForbidden):
			return c.JSON(http.StatusForbidden, map[string]string{"error": "forbidden"})
		case errors.Is(err, domain.ErrTenantNotFound):
			return c.JSON(http.StatusNotFound, map[string]string{"error": "tenant not found"})
		}
		return consoleSessionErrorResponse(c, err, h.cookieSecure)
	}
	recordAuthAudit(c, h.audit, domain.AuditActionSwitchTenant, result, http.StatusOK)
	return c.JSON(http.StatusOK, newAuthSessionResponse(result))
}

func newAuthSessionResponse(result domain.ConsoleSession) authSessionResponse {
	identity := sessionIdentityResponse{Provider: result.Identity.Provider}
	if result.Identity.Provider == domain.IdentityProviderLocal {
		identity.Username = result.Identity.Subject
	}
	return authSessionResponse{
		PlatformAdmin: result.PlatformAdmin, Roles: newSessionRoleResponses(result.Grants.TenantRoles),
		Permissions: result.Grants.TenantPermissions(), ApplicationPermissions: result.Grants.ApplicationPermissions(),
		User:         sessionUserResponse{ID: result.User.ID, Name: result.User.Name, Email: result.User.Email, AvatarURL: result.User.AvatarURL},
		Identity:     identity,
		HomeTenant:   tenantSummaryResponse{ID: result.HomeTenant.ID, Name: result.HomeTenant.Name},
		ActiveTenant: tenantSummaryResponse{ID: result.ActiveTenant.ID, Name: result.ActiveTenant.Name},
		Token: sessionTokenResponse{
			ExpiresIn: result.Token.ExpiresIn, RefreshTokenExpiresIn: result.Token.RefreshTokenExpiresIn,
			TokenType: result.Token.TokenType, Scope: result.Token.Scope, HasRefreshToken: result.Token.HasRefreshToken,
		},
	}
}

func randomOAuthState() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func setFeishuStateCookie(c echo.Context, name string, value string, secure bool) {
	c.SetCookie(&http.Cookie{Name: name, Value: value, Path: "/api/v1/auth/feishu", MaxAge: int(feishuOAuthStateMaxAge.Seconds()), HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func clearFeishuStateCookie(c echo.Context, name string, secure bool) {
	c.SetCookie(&http.Cookie{Name: name, Value: "", Path: "/api/v1/auth/feishu", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func setConsoleSessionCookie(c echo.Context, result domain.ConsoleSession, secure bool) {
	if result.SessionToken == "" {
		return
	}
	maxAge := int(time.Until(result.ExpiresAt).Seconds())
	if maxAge <= 0 {
		return
	}
	c.SetCookie(&http.Cookie{Name: consoleSessionCookieName, Value: result.SessionToken, Path: "/api/v1", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func clearConsoleSessionCookie(c echo.Context, secure bool) {
	c.SetCookie(&http.Cookie{Name: consoleSessionCookieName, Value: "", Path: "/api/v1", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func consoleSessionToken(c echo.Context) (string, bool) {
	cookie, err := c.Cookie(consoleSessionCookieName)
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

func validFeishuOAuthState(c echo.Context, state string) bool {
	if state == "" {
		return false
	}
	cookie, err := c.Cookie(feishuOAuthStateCookieName)
	return err == nil && cookie.Value != "" && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) == 1
}

func newSessionRoleResponses(roles []domain.SessionRole) []sessionRoleResponse {
	response := make([]sessionRoleResponse, 0, len(roles))
	for _, role := range roles {
		item := sessionRoleResponse{Key: role.Key, Name: role.Name}
		if role.ExpiresAt != nil {
			item.ExpiresAt = formatTime(*role.ExpiresAt)
		}
		response = append(response, item)
	}
	return response
}
