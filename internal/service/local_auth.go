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
