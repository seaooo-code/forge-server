package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"forge-server/internal/domain"
)

type PasswordHasher interface {
	Hash(plaintext string) (string, error)
	Verify(encoded string, plaintext string) (bool, error)
}

type PlatformSetupStore interface {
	CreateFirstLocalAdmin(ctx context.Context, tenant domain.Tenant, input domain.PlatformSetupInput, passwordHash string) (domain.Tenant, bool, error)
	SetupRequired(ctx context.Context) (bool, error)
}

// SetupService 只开放一次平台初始化：创建首个租户、本地管理员和 SuperAdmin 授权。
type SetupService struct {
	store  PlatformSetupStore
	hasher PasswordHasher

	mu    sync.Mutex
	token string
}

func NewSetupService(store PlatformSetupStore, hasher PasswordHasher) *SetupService {
	return &SetupService{store: store, hasher: hasher}
}

func (s *SetupService) Prepare(ctx context.Context) (string, error) {
	required, err := s.SetupRequired(ctx)
	if err != nil || !required {
		return "", err
	}
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate setup token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(value[:])
	s.mu.Lock()
	s.token = token
	s.mu.Unlock()
	return token, nil
}

func (s *SetupService) SetupRequired(ctx context.Context) (bool, error) {
	return s.store.SetupRequired(ctx)
}

func (s *SetupService) Initialize(ctx context.Context, token string, input domain.PlatformSetupInput) (domain.Tenant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" {
		return domain.Tenant{}, domain.ErrPlatformSetupCompleted
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(s.token)) != 1 {
		return domain.Tenant{}, domain.ErrInvalidSetupToken
	}

	input.TenantID = strings.TrimSpace(input.TenantID)
	input.TenantName = strings.TrimSpace(input.TenantName)
	input.AdminUsername = domain.NormalizeLocalUsername(input.AdminUsername)
	input.AdminName = strings.TrimSpace(input.AdminName)
	input.AdminEmail = strings.TrimSpace(input.AdminEmail)
	if !domain.IsValidTenantID(input.TenantID) || utf8.RuneCountInString(input.TenantName) == 0 || utf8.RuneCountInString(input.TenantName) > domain.MaxTenantNameLength ||
		!domain.IsValidLocalUsername(input.AdminUsername) || !domain.IsValidLocalPassword(input.AdminPassword) ||
		utf8.RuneCountInString(input.AdminName) == 0 || utf8.RuneCountInString(input.AdminName) > 64 || len(input.AdminEmail) > 254 {
		return domain.Tenant{}, domain.ErrInvalidTenantInput
	}

	passwordHash, err := s.hasher.Hash(input.AdminPassword)
	if err != nil {
		return domain.Tenant{}, fmt.Errorf("hash local admin password: %w", err)
	}
	tenant, created, err := s.store.CreateFirstLocalAdmin(ctx, domain.Tenant{
		ID: input.TenantID, Name: input.TenantName, Status: domain.TenantStatusActive, AuthProviders: []domain.IdentityProvider{domain.IdentityProviderLocal},
	}, input, passwordHash)
	if err != nil {
		return domain.Tenant{}, err
	}
	if !created {
		s.token = ""
		return domain.Tenant{}, domain.ErrPlatformSetupCompleted
	}
	s.token = ""
	return tenant, nil
}
