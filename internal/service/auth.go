package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"forge-server/internal/domain"
)

const identitySessionRefreshWindow = 5 * time.Minute

type AuthUserRepository interface {
	BootstrapPlatformAdmin(ctx context.Context, user domain.User) error
	CreateSession(ctx context.Context, session domain.AuthSession) error
	DeleteSession(ctx context.Context, tokenHash string) error
	FindSession(ctx context.Context, tokenHash string) (domain.AuthSession, error)
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
	ResolveExternalUser(ctx context.Context, tenantID string, external domain.ExternalUser, login bool) (domain.User, domain.UserIdentity, error)
	SetSessionActiveTenant(ctx context.Context, tokenHash string, tenantID string) error
	UpdateSessionToken(ctx context.Context, session domain.AuthSession) error
}

// IdentitySessionRefresher 是需要续期的身份源适配器 seam。本地身份没有远端 token，不注册 refresher。
type IdentitySessionRefresher interface {
	RefreshIdentitySession(ctx context.Context, session domain.AuthSession, now time.Time) (domain.AuthSession, error)
}

// AuthService 统一管理控制台会话、租户切换与权限装配，不了解本地密码或 OAuth 协议。
type AuthService struct {
	repository AuthUserRepository
	grants     RoleGrantsProvider
	refreshers map[domain.IdentityProvider]IdentitySessionRefresher
}

func NewAuthService(repository AuthUserRepository, grants RoleGrantsProvider) *AuthService {
	return &AuthService{repository: repository, grants: grants, refreshers: make(map[domain.IdentityProvider]IdentitySessionRefresher)}
}

// RegisterSessionRefresher 注册需要刷新远端 token 的身份源适配器。应用启动阶段完成注册，运行中不再修改。
func (s *AuthService) RegisterSessionRefresher(provider domain.IdentityProvider, refresher IdentitySessionRefresher) {
	if refresher != nil {
		s.refreshers[provider] = refresher
	}
}

// CreateExternalSession 按外部身份查找或创建用户，再交给统一会话模块。
func (s *AuthService) CreateExternalSession(ctx context.Context, tenant domain.Tenant, external domain.ExternalUser, identitySession domain.IdentitySession) (domain.ConsoleSession, error) {
	user, identity, err := s.repository.ResolveExternalUser(ctx, tenant.ID, external, true)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	if err := s.repository.BootstrapPlatformAdmin(ctx, user); err != nil {
		return domain.ConsoleSession{}, err
	}
	return s.CreateUserSession(ctx, tenant, user, identity, identitySession)
}

// CreateUserSession 为已经由身份源验证过的用户创建会话。调用方不能绕过身份验证调用它。
func (s *AuthService) CreateUserSession(ctx context.Context, tenant domain.Tenant, user domain.User, identity domain.UserIdentity, identitySession domain.IdentitySession) (domain.ConsoleSession, error) {
	sessionToken, err := randomSessionToken()
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	now := time.Now()
	if identitySession.ExpiresAt.IsZero() || !identitySession.ExpiresAt.After(now) {
		return domain.ConsoleSession{}, domain.ErrSessionExpired
	}
	session := domain.AuthSession{TokenHash: sessionTokenHash(sessionToken), UserID: user.ID, IdentityID: identity.ID, ActiveTenantID: tenant.ID}
	applyIdentitySession(&session, identitySession)
	if err := s.repository.CreateSession(ctx, session); err != nil {
		return domain.ConsoleSession{}, err
	}
	session.User = user
	session.Identity = identity
	session.HomeTenant = domain.TenantSummary{ID: tenant.ID, Name: tenant.Name}
	session.ActiveTenant = session.HomeTenant
	session.HomeTenantStatus = tenant.Status
	session.ActiveTenantStatus = tenant.Status
	return s.consoleSession(ctx, session, sessionToken, now)
}

// GetSession 校验通用会话；有 refresher 的身份源在 access token 即将过期时自行续期。
func (s *AuthService) GetSession(ctx context.Context, sessionToken string) (domain.ConsoleSession, error) {
	session, err := s.repository.FindSession(ctx, sessionTokenHash(sessionToken))
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	now := time.Now()
	tenantsActive := session.HomeTenantStatus == domain.TenantStatusActive && session.ActiveTenantStatus == domain.TenantStatusActive
	if !tenantsActive || !now.Before(session.ExpiresAt) {
		_ = s.repository.DeleteSession(ctx, session.TokenHash)
		return domain.ConsoleSession{}, domain.ErrSessionExpired
	}
	refresher := s.refreshers[session.Identity.Provider]
	if refresher != nil && !session.ProviderAccessTokenExpiresAt.After(now.Add(identitySessionRefreshWindow)) {
		refreshed, refreshErr := refresher.RefreshIdentitySession(ctx, session, now)
		if refreshErr != nil {
			if !now.Before(session.ProviderAccessTokenExpiresAt) {
				return domain.ConsoleSession{}, refreshErr
			}
		} else {
			session = refreshed
			if err := s.repository.UpdateSessionToken(ctx, session); err != nil {
				return domain.ConsoleSession{}, err
			}
		}
	}
	return s.consoleSession(ctx, session, sessionToken, now)
}

func (s *AuthService) SwitchTenant(ctx context.Context, sessionToken string, tenantID string) (domain.ConsoleSession, error) {
	current, err := s.GetSession(ctx, sessionToken)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID != current.HomeTenant.ID && !current.PlatformAdmin {
		return domain.ConsoleSession{}, domain.ErrTenantSwitchForbidden
	}
	if err := s.repository.SetSessionActiveTenant(ctx, sessionTokenHash(sessionToken), tenantID); err != nil {
		return domain.ConsoleSession{}, err
	}
	return s.GetSession(ctx, sessionToken)
}

func (s *AuthService) Logout(ctx context.Context, sessionToken string) error {
	if sessionToken == "" {
		return nil
	}
	return s.repository.DeleteSession(ctx, sessionTokenHash(sessionToken))
}

func (s *AuthService) consoleSession(ctx context.Context, session domain.AuthSession, sessionToken string, now time.Time) (domain.ConsoleSession, error) {
	platformAdmin, err := s.repository.IsPlatformAdmin(ctx, session.UserID)
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	if session.ActiveTenant.ID != session.HomeTenant.ID && !platformAdmin {
		if err := s.repository.SetSessionActiveTenant(ctx, session.TokenHash, session.HomeTenant.ID); err != nil {
			return domain.ConsoleSession{}, err
		}
		session.ActiveTenant = session.HomeTenant
	}
	grants := domain.NewGrants(platformAdmin, nil)
	if s.grants != nil {
		if grants, err = s.grants.Grants(ctx, session.UserID, session.ActiveTenant.ID); err != nil {
			return domain.ConsoleSession{}, err
		}
	}
	return domain.ConsoleSession{
		SessionToken: sessionToken, ExpiresAt: session.ExpiresAt, User: session.User, Identity: session.Identity,
		HomeTenant: session.HomeTenant, ActiveTenant: session.ActiveTenant, PlatformAdmin: platformAdmin, Grants: grants,
		ProviderAccessToken: session.ProviderAccessToken,
		Token: domain.SessionTokenMeta{
			ExpiresIn: secondsUntil(session.ExpiresAt, now), HasRefreshToken: session.ProviderRefreshToken != "",
			RefreshTokenExpiresIn: secondsUntil(session.ProviderRefreshTokenExpiresAt, now),
			TokenType:             session.ProviderTokenType, Scope: session.ProviderScope,
		},
	}, nil
}

func applyIdentitySession(session *domain.AuthSession, value domain.IdentitySession) {
	session.ExpiresAt = value.ExpiresAt
	session.ProviderAccessToken = value.AccessToken
	session.ProviderAccessTokenExpiresAt = value.AccessTokenExpiresAt
	if session.ProviderAccessTokenExpiresAt.IsZero() {
		session.ProviderAccessTokenExpiresAt = value.ExpiresAt
	}
	session.ProviderRefreshToken = value.RefreshToken
	session.ProviderRefreshTokenExpiresAt = value.RefreshTokenExpiresAt
	session.ProviderTokenType = value.TokenType
	session.ProviderScope = value.Scope
}

func secondsUntil(value time.Time, now time.Time) int {
	if value.IsZero() {
		return 0
	}
	seconds := int(value.Sub(now).Seconds())
	if seconds < 0 {
		return 0
	}
	return seconds
}

func randomSessionToken() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func sessionTokenHash(sessionToken string) string {
	sum := sha256.Sum256([]byte(sessionToken))
	return hex.EncodeToString(sum[:])
}
