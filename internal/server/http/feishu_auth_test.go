package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
)

func TestFeishuAuthorizeRedirectsWithStateCookie(t *testing.T) {
	service := &fakeFeishuAuthService{}
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: service,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/authorize?tenant=xiaomi&redirect="+url.QueryEscape("https://forge.example.com/login/feishu/callback"), nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusFound, rec.Code, rec.Body.String())
	}
	if service.authorizeState == "" {
		t.Fatal("expected generated state")
	}
	if location := rec.Header().Get("Location"); !strings.Contains(location, service.authorizeState) {
		t.Fatalf("expected redirect location to include state, got %q", location)
	}

	if service.authorizeTenant != "xiaomi" {
		t.Fatalf("expected tenant from query, got %q", service.authorizeTenant)
	}
	cookies := map[string]string{}
	for _, cookie := range rec.Result().Cookies() {
		cookies[cookie.Name] = cookie.Value
	}
	if cookies[feishuOAuthStateCookieName] != service.authorizeState || cookies[feishuOAuthTenantCookieName] != "xiaomi" ||
		cookies[feishuOAuthRedirectCookieName] != "https://forge.example.com/login/feishu/callback" {
		t.Fatalf("expected state and tenant cookies, got %#v", cookies)
	}
}

func TestFeishuAuthorizeRejectsInvalidRedirect(t *testing.T) {
	e := New(config.Config{}, Dependencies{FeishuAuthService: &fakeFeishuAuthService{}})

	for _, redirect := range []string{"", "https://forge.example.com/other", "javascript:alert(1)", "https://forge.example.com/login/feishu/callback?x=1"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/authorize?redirect="+url.QueryEscape(redirect), nil)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("redirect %q: expected 400, got %d", redirect, rec.Code)
		}
	}
}

func TestFeishuAuthorizeRequiresTenantWhenSeveralActive(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: &fakeFeishuAuthService{authorizeErr: domain.ErrTenantRequired},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/authorize", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "tenant required") {
		t.Fatalf("expected tenant required, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLoginTenantsListsAvailableProvidersWithoutCredentials(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		TenantService: &fakeTenantService{active: []domain.Tenant{
			{ID: "xiaomi", Name: "小米", FeishuAppID: "cli_aaaaaaaaaaaa", FeishuAppSecret: "secret", Status: domain.TenantStatusActive, AuthProviders: []domain.IdentityProvider{domain.IdentityProviderFeishu}},
		}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/tenants", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "{\"tenants\":[{\"id\":\"xiaomi\",\"name\":\"小米\",\"authProviders\":[\"feishu\"]}]}\n" {
		t.Fatalf("expected provider metadata without credentials, got %s", body)
	}
}

func TestLocalLoginCreatesConsoleSession(t *testing.T) {
	local := &fakeLocalAuthService{result: domain.ConsoleSession{
		SessionToken: "local-session", ExpiresAt: time.Now().Add(time.Hour), PlatformAdmin: true,
		User:         domain.User{ID: "user-local", Name: "管理员"},
		Identity:     domain.UserIdentity{Provider: domain.IdentityProviderLocal, Subject: "admin"},
		HomeTenant:   domain.TenantSummary{ID: "default", Name: "默认租户"},
		ActiveTenant: domain.TenantSummary{ID: "other", Name: "其他租户"},
		Grants:       domain.NewGrants(true, nil), Token: domain.SessionTokenMeta{ExpiresIn: 3600},
	}}
	e := New(config.Config{}, Dependencies{LocalAuthService: local})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/local/login", strings.NewReader(`{"tenantId":"default","username":"admin","password":"password-long-enough"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || local.tenantID != "default" || local.username != "admin" {
		t.Fatalf("expected local login, got %d %s local=%+v", rec.Code, rec.Body.String(), local)
	}
	if !strings.Contains(rec.Body.String(), `"identity":{"provider":"local","username":"admin"}`) {
		t.Fatalf("expected local identity metadata, got %s", rec.Body.String())
	}
	foundCookie := false
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == consoleSessionCookieName && cookie.Value == "local-session" {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Fatal("expected console session cookie")
	}
}

func TestLocalAccountUpdateRotatesConsoleSessionCookie(t *testing.T) {
	current := domain.ConsoleSession{
		SessionToken: "current-session", ExpiresAt: time.Now().Add(time.Hour), PlatformAdmin: true,
		User:         domain.User{ID: "user-local", Name: "管理员"},
		Identity:     domain.UserIdentity{ID: "identity-local", Provider: domain.IdentityProviderLocal, Subject: "admin"},
		HomeTenant:   domain.TenantSummary{ID: "default", Name: "默认租户"},
		ActiveTenant: domain.TenantSummary{ID: "default", Name: "默认租户"},
		Grants:       domain.NewGrants(true, nil), Token: domain.SessionTokenMeta{ExpiresIn: 3600},
	}
	auth := &fakeFeishuAuthService{result: current}
	audit := &fakeAuditService{}
	local := &fakeLocalAuthService{result: current}
	local.result.SessionToken = "rotated-session"
	local.result.Identity.Subject = "renamed.admin"
	e := New(config.Config{}, Dependencies{AuthService: auth, LocalAuthService: local, AuditService: audit})
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/local/account", strings.NewReader(`{"currentPassword":"password-long-enough","username":"renamed.admin","newPassword":"new-password-long-enough"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: consoleSessionCookieName, Value: "current-session"})
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if local.session.SessionToken != "current-session" || local.input.Username != "renamed.admin" || local.input.CurrentPassword != "password-long-enough" {
		t.Fatalf("unexpected local account update: session=%+v input=%+v", local.session, local.input)
	}
	var rotated bool
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == consoleSessionCookieName && cookie.Value == "rotated-session" {
			rotated = true
		}
	}
	if !rotated {
		t.Fatal("expected rotated console session cookie")
	}
	logs := audit.all()
	if len(logs) != 2 || logs[0].Action != domain.AuditActionUsernameUpdate || logs[1].Action != domain.AuditActionPasswordUpdate {
		t.Fatalf("unexpected account update audit actions: %+v", logs)
	}
	for _, log := range logs {
		if log.TenantID != "default" || len(log.Request) != 0 {
			t.Fatalf("unexpected account update audit log: %+v", log)
		}
	}
}

func TestFeishuCallbackCompletesAuthorization(t *testing.T) {
	service := &fakeFeishuAuthService{
		result: domain.ConsoleSession{
			ExpiresAt:           time.Now().Add(time.Hour),
			SessionToken:        "session-token",
			HomeTenant:          domain.TenantSummary{ID: "xiaomi", Name: "小米"},
			ActiveTenant:        domain.TenantSummary{ID: "xiaomi", Name: "小米"},
			ProviderAccessToken: "secret-token",
			Token: domain.SessionTokenMeta{
				HasRefreshToken: true,
				ExpiresIn:       7200,
				TokenType:       "Bearer",
				Scope:           "offline_access",
			},
			User: domain.User{ID: "user-1", Name: "张三"},
		},
	}
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: service,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/callback?code=auth-code&state=state-value", nil)
	req.AddCookie(&http.Cookie{Name: feishuOAuthStateCookieName, Value: "state-value"})
	req.AddCookie(&http.Cookie{Name: feishuOAuthTenantCookieName, Value: "xiaomi"})
	req.AddCookie(&http.Cookie{Name: feishuOAuthRedirectCookieName, Value: "https://forge.example.com/login/feishu/callback"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if service.callbackCode != "auth-code" || service.callbackTenant != "xiaomi" || service.callbackRedirect != "https://forge.example.com/login/feishu/callback" {
		t.Fatalf("expected callback code and tenant, got %q %q", service.callbackCode, service.callbackTenant)
	}

	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	var response authSessionResponse
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.User.ID != "user-1" || response.User.Name != "张三" {
		t.Fatalf("expected forge user, got %+v", response.User)
	}
	if response.HomeTenant.ID != "xiaomi" || response.ActiveTenant.Name != "小米" {
		t.Fatalf("expected tenants in response, got %+v %+v", response.HomeTenant, response.ActiveTenant)
	}
	if !response.Token.HasRefreshToken {
		t.Fatal("expected refresh token flag")
	}
	if strings.Contains(string(body), "secret-token") {
		t.Fatal("response must not expose access token")
	}

	var hasSessionCookie bool
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == feishuSessionCookieName && cookie.Value == "session-token" {
			hasSessionCookie = true
		}
	}
	if !hasSessionCookie {
		t.Fatalf("expected session cookie, got %#v", rec.Result().Cookies())
	}
}

func TestFeishuSessionReturnsCurrentSession(t *testing.T) {
	service := &fakeFeishuAuthService{
		result: domain.ConsoleSession{
			ExpiresAt:    time.Now().Add(time.Hour),
			SessionToken: "session-token",
			Token: domain.SessionTokenMeta{
				HasRefreshToken: true,
				ExpiresIn:       3600,
				TokenType:       "Bearer",
			},
			User: domain.User{ID: "user-1", Name: "张三"},
		},
	}
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: service,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: feishuSessionCookieName, Value: "session-token"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if service.sessionToken != "session-token" {
		t.Fatalf("expected session token, got %q", service.sessionToken)
	}
}

func TestFeishuSessionTreatsAuthorizationFailureAsUnauthorized(t *testing.T) {
	service := &fakeFeishuAuthService{sessionErr: domain.ErrFeishuAuthorization}
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: service,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: feishuSessionCookieName, Value: "session-token"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d: %s", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
	if service.sessionToken != "session-token" {
		t.Fatalf("expected session token, got %q", service.sessionToken)
	}
	assertClearedSessionCookie(t, rec)
}

func TestSwitchSessionTenant(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"switched":  {code: http.StatusOK},
		"forbidden": {err: domain.ErrTenantSwitchForbidden, code: http.StatusForbidden},
		"not found": {err: domain.ErrTenantNotFound, code: http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			service := &fakeFeishuAuthService{switchErr: tc.err, result: domain.ConsoleSession{
				User:         domain.User{ID: "user-1"},
				HomeTenant:   domain.TenantSummary{ID: "xiaomi"},
				ActiveTenant: domain.TenantSummary{ID: "other"},
			}}
			e := New(config.Config{}, Dependencies{FeishuAuthService: service})

			req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/session/tenant", strings.NewReader(`{"tenantId":"other"}`))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: feishuSessionCookieName, Value: "session-token"})
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != tc.code {
				t.Fatalf("expected %d, got %d: %s", tc.code, rec.Code, rec.Body.String())
			}
			if service.switchTenantID != "other" || service.sessionToken != "session-token" {
				t.Fatalf("expected switch request forwarded, got %q %q", service.switchTenantID, service.sessionToken)
			}
		})
	}
}

func TestFeishuCallbackRejectsMissingTenantCookie(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: &fakeFeishuAuthService{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/callback?code=auth-code&state=good", nil)
	req.AddCookie(&http.Cookie{Name: feishuOAuthStateCookieName, Value: "good"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}

func TestFeishuCallbackRejectsInvalidState(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		FeishuAuthService: &fakeFeishuAuthService{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/feishu/callback?code=auth-code&state=bad", nil)
	req.AddCookie(&http.Cookie{Name: feishuOAuthStateCookieName, Value: "good"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}

func assertClearedSessionCookie(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == feishuSessionCookieName {
			if cookie.MaxAge < 0 {
				return
			}
			t.Fatalf("expected cleared session cookie, got %#v", cookie)
		}
	}
	t.Fatalf("expected cleared session cookie, got %#v", rec.Result().Cookies())
}

type fakeFeishuAuthService struct {
	authorizeErr     error
	authorizeState   string
	authorizeTenant  string
	callbackCode     string
	callbackTenant   string
	callbackRedirect string
	sessionErr       error
	sessionToken     string
	switchErr        error
	switchTenantID   string
	result           domain.ConsoleSession
}

type fakeLocalAuthService struct {
	tenantID string
	username string
	password string
	session  domain.ConsoleSession
	input    domain.LocalAccountUpdateInput
	result   domain.ConsoleSession
	err      error
}

func (s *fakeLocalAuthService) Login(_ context.Context, tenantID string, username string, password string) (domain.ConsoleSession, error) {
	s.tenantID, s.username, s.password = tenantID, username, password
	return s.result, s.err
}

func (s *fakeLocalAuthService) UpdateAccount(_ context.Context, session domain.ConsoleSession, input domain.LocalAccountUpdateInput) (domain.ConsoleSession, error) {
	s.session, s.input = session, input
	return s.result, s.err
}

func (s *fakeFeishuAuthService) SwitchTenant(_ context.Context, sessionToken string, tenantID string) (domain.ConsoleSession, error) {
	s.sessionToken = sessionToken
	s.switchTenantID = tenantID
	if s.switchErr != nil {
		return domain.ConsoleSession{}, s.switchErr
	}
	return s.result, nil
}

func (s *fakeFeishuAuthService) AuthorizationURL(_ context.Context, tenantID string, redirectURI string, state string) (string, string, error) {
	if s.authorizeErr != nil {
		return "", "", s.authorizeErr
	}
	if !domain.IsValidFeishuRedirectURI(redirectURI) {
		return "", "", domain.ErrInvalidFeishuRedirectURI
	}
	s.authorizeState = state
	s.authorizeTenant = tenantID
	return "https://accounts.feishu.cn/open-apis/authen/v1/authorize?state=" + state, tenantID, nil
}

func (s *fakeFeishuAuthService) CompleteAuthorization(_ context.Context, tenantID string, redirectURI string, code string) (domain.ConsoleSession, error) {
	s.callbackCode = code
	s.callbackTenant = tenantID
	s.callbackRedirect = redirectURI
	return s.result, nil
}

func (s *fakeFeishuAuthService) GetSession(_ context.Context, sessionToken string) (domain.ConsoleSession, error) {
	s.sessionToken = sessionToken
	if s.sessionErr != nil {
		return domain.ConsoleSession{}, s.sessionErr
	}
	return s.result, nil
}

func (s *fakeFeishuAuthService) Logout(_ context.Context, sessionToken string) error {
	s.sessionToken = sessionToken
	return nil
}
