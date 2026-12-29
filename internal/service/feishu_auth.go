package service

import (
	"context"
	"strings"
	"time"

	"forge-server/internal/domain"
)

type FeishuOAuthClient interface {
	AuthorizationURL(app domain.FeishuApp, redirectURI string, state string) (string, error)
	ExchangeCode(ctx context.Context, app domain.FeishuApp, redirectURI string, code string) (domain.FeishuToken, error)
	GetUserInfo(ctx context.Context, accessToken string) (domain.FeishuUser, error)
	RefreshAccessToken(ctx context.Context, app domain.FeishuApp, refreshToken string) (domain.FeishuToken, error)
}

type FeishuTenantResolver interface {
	ResolveApp(ctx context.Context, id string) (domain.Tenant, domain.FeishuApp, error)
	ResolveLoginTenant(ctx context.Context, id string) (domain.Tenant, domain.FeishuApp, error)
}

// FeishuAuthService 是飞书身份源 adapter，只处理 OAuth 协议与飞书 token 刷新。
type FeishuAuthService struct {
	client  FeishuOAuthClient
	tenants FeishuTenantResolver
	auth    *AuthService
}

func NewFeishuAuthService(client FeishuOAuthClient, tenants FeishuTenantResolver, auth *AuthService) *FeishuAuthService {
	return &FeishuAuthService{client: client, tenants: tenants, auth: auth}
}

func (s *FeishuAuthService) AuthorizationURL(ctx context.Context, tenantID string, redirectURI string, state string) (string, string, error) {
	if !domain.IsValidFeishuRedirectURI(redirectURI) {
		return "", "", domain.ErrInvalidFeishuRedirectURI
	}
	tenant, app, err := s.tenants.ResolveLoginTenant(ctx, tenantID)
	if err != nil {
		return "", "", err
	}
	authURL, err := s.client.AuthorizationURL(app, redirectURI, state)
	if err != nil {
		return "", "", err
	}
	return authURL, tenant.ID, nil
}

func (s *FeishuAuthService) CompleteAuthorization(ctx context.Context, tenantID string, redirectURI string, code string) (domain.ConsoleSession, error) {
	if !domain.IsValidFeishuRedirectURI(redirectURI) {
		return domain.ConsoleSession{}, domain.ErrInvalidFeishuRedirectURI
	}
	tenant, app, err := s.tenants.ResolveApp(ctx, tenantID)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	token, err := s.client.ExchangeCode(ctx, app, redirectURI, code)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	feishuUser, err := s.client.GetUserInfo(ctx, token.AccessToken)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	if strings.TrimSpace(feishuUser.OpenID) == "" {
		return domain.ConsoleSession{}, domain.ErrFeishuAuthorization
	}
	return s.auth.CreateExternalSession(ctx, tenant, feishuUser.ExternalUser(app.AppID), feishuIdentitySession(token, time.Now()))
}

func (s *FeishuAuthService) RefreshIdentitySession(ctx context.Context, session domain.AuthSession, now time.Time) (domain.AuthSession, error) {
	if session.ProviderRefreshToken == "" || session.ProviderRefreshTokenExpiresAt.IsZero() || !now.Before(session.ProviderRefreshTokenExpiresAt) {
		return domain.AuthSession{}, domain.ErrSessionExpired
	}
	_, app, err := s.tenants.ResolveApp(ctx, session.HomeTenant.ID)
	if err != nil {
		return domain.AuthSession{}, err
	}
	token, err := s.client.RefreshAccessToken(ctx, app, session.ProviderRefreshToken)
	if err != nil {
		return domain.AuthSession{}, err
	}
	refreshed := feishuIdentitySession(token, now)
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = session.ProviderRefreshToken
	}
	if refreshed.RefreshTokenExpiresAt.IsZero() {
		refreshed.RefreshTokenExpiresAt = session.ProviderRefreshTokenExpiresAt
		refreshed.ExpiresAt = session.ProviderRefreshTokenExpiresAt
	}
	applyIdentitySession(&session, refreshed)
	return session, nil
}

func feishuIdentitySession(token domain.FeishuToken, now time.Time) domain.IdentitySession {
	accessExpiresAt := tokenExpiresAt(token.ExpiresIn, now)
	refreshExpiresAt := time.Time{}
	expiresAt := accessExpiresAt
	if token.RefreshToken != "" && token.RefreshTokenExpiresIn > 0 {
		refreshExpiresAt = tokenExpiresAt(token.RefreshTokenExpiresIn, now)
		expiresAt = refreshExpiresAt
	}
	return domain.IdentitySession{
		ExpiresAt: expiresAt, AccessToken: token.AccessToken, AccessTokenExpiresAt: accessExpiresAt,
		RefreshToken: token.RefreshToken, RefreshTokenExpiresAt: refreshExpiresAt, TokenType: token.TokenType, Scope: token.Scope,
	}
}

func tokenExpiresAt(expiresIn int, now time.Time) time.Time {
	if expiresIn <= 0 {
		return now
	}
	return now.Add(time.Duration(expiresIn) * time.Second)
}
