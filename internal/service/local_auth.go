package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"forge-server/internal/domain"
)

type LocalCredentialRepository interface {
	FindLocalCredential(ctx context.Context, tenantID string, username string) (domain.Tenant, domain.User, domain.UserIdentity, string, error)
	RecordIdentityLogin(ctx context.Context, identityID string) error
	ResetLocalPassword(ctx context.Context, tenantID string, username string, passwordHash string) (domain.User, error)
	UpdateLocalCredential(ctx context.Context, identityID string, expectedPasswordHash string, username string, passwordHash string, currentSessionTokenHash string, nextSessionTokenHash string) error
}

// LocalAuthService 是本地用户名密码身份源 adapter。密码只在这里校验，通用会话交给 AuthService。
type LocalAuthService struct {
	repository LocalCredentialRepository
	hasher     PasswordHasher
	auth       *AuthService
	sessionTTL time.Duration
	dummyHash  string
}

func NewLocalAuthService(repository LocalCredentialRepository, hasher PasswordHasher, auth *AuthService, sessionTTL time.Duration) (*LocalAuthService, error) {
	dummyHash, err := hasher.Hash("forge-dummy-password-never-used")
	if err != nil {
		return nil, fmt.Errorf("prepare local auth password comparison: %w", err)
	}
	return &LocalAuthService{repository: repository, hasher: hasher, auth: auth, sessionTTL: sessionTTL, dummyHash: dummyHash}, nil
}

func (s *LocalAuthService) Login(ctx context.Context, tenantID string, username string, password string) (domain.ConsoleSession, error) {
	tenantID = strings.TrimSpace(tenantID)
	username = domain.NormalizeLocalUsername(username)
	if !domain.IsValidTenantID(tenantID) || !domain.IsValidLocalUsername(username) || password == "" {
		return domain.ConsoleSession{}, domain.ErrInvalidCredentials
	}

	tenant, user, identity, passwordHash, err := s.repository.FindLocalCredential(ctx, tenantID, username)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidCredentials) {
			_, _ = s.hasher.Verify(s.dummyHash, password)
			return domain.ConsoleSession{}, domain.ErrInvalidCredentials
		}
		return domain.ConsoleSession{}, err
	}
	matched, err := s.hasher.Verify(passwordHash, password)
	if err != nil {
		return domain.ConsoleSession{}, fmt.Errorf("verify local password: %w", err)
	}
	if !matched {
		return domain.ConsoleSession{}, domain.ErrInvalidCredentials
	}
	if err := s.repository.RecordIdentityLogin(ctx, identity.ID); err != nil {
		return domain.ConsoleSession{}, err
	}
	return s.auth.CreateUserSession(ctx, tenant, user, identity, domain.IdentitySession{ExpiresAt: time.Now().Add(s.sessionTTL)})
}

// UpdateAccount 校验当前密码后修改本地身份，并轮换当前会话、撤销同一身份的其他会话。
func (s *LocalAuthService) UpdateAccount(ctx context.Context, session domain.ConsoleSession, input domain.LocalAccountUpdateInput) (domain.ConsoleSession, error) {
	if session.Identity.Provider != domain.IdentityProviderLocal {
		return domain.ConsoleSession{}, domain.ErrLocalIdentityRequired
	}
	username := domain.NormalizeLocalUsername(input.Username)
	if !domain.IsValidLocalUsername(username) || input.CurrentPassword == "" {
		return domain.ConsoleSession{}, domain.ErrInvalidLocalAccountInput
	}
	if username == session.Identity.Subject && input.NewPassword == "" {
		return domain.ConsoleSession{}, domain.ErrInvalidLocalAccountInput
	}

	_, _, identity, passwordHash, err := s.repository.FindLocalCredential(ctx, session.HomeTenant.ID, session.Identity.Subject)
	if err != nil || identity.ID != session.Identity.ID {
		return domain.ConsoleSession{}, domain.ErrInvalidCredentials
	}
	matched, err := s.hasher.Verify(passwordHash, input.CurrentPassword)
	if err != nil {
		return domain.ConsoleSession{}, fmt.Errorf("verify current local password: %w", err)
	}
	if !matched {
		return domain.ConsoleSession{}, domain.ErrInvalidCredentials
	}

	nextPasswordHash := passwordHash
	if input.NewPassword != "" {
		if !domain.IsValidLocalPassword(input.NewPassword) {
			return domain.ConsoleSession{}, domain.ErrInvalidLocalAccountInput
		}
		nextPasswordHash, err = s.hasher.Hash(input.NewPassword)
		if err != nil {
			return domain.ConsoleSession{}, fmt.Errorf("hash new local password: %w", err)
		}
	}
	nextSessionToken, err := randomSessionToken()
	if err != nil {
		return domain.ConsoleSession{}, err
	}
	if err := s.repository.UpdateLocalCredential(
		ctx, identity.ID, passwordHash, username, nextPasswordHash,
		sessionTokenHash(session.SessionToken), sessionTokenHash(nextSessionToken),
	); err != nil {
		return domain.ConsoleSession{}, err
	}
	session.SessionToken = nextSessionToken
	session.Identity.Subject = username
	if session.Identity.Profile == nil {
		session.Identity.Profile = map[string]string{}
	}
	session.Identity.Profile["username"] = username
	return session, nil
}

// ResetPassword 供服务器管理员在登录凭据丢失时应急重置密码；成功后该身份的全部会话失效。
func (s *LocalAuthService) ResetPassword(ctx context.Context, tenantID string, username string, newPassword string) (domain.User, error) {
	tenantID = strings.TrimSpace(tenantID)
	username = domain.NormalizeLocalUsername(username)
	if !domain.IsValidTenantID(tenantID) || !domain.IsValidLocalUsername(username) || !domain.IsValidLocalPassword(newPassword) {
		return domain.User{}, domain.ErrInvalidLocalAccountInput
	}
	passwordHash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash reset local password: %w", err)
	}
	return s.repository.ResetLocalPassword(ctx, tenantID, username, passwordHash)
}
