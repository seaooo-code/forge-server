package service

import (
	"context"
	"testing"
	"time"

	"forge-server/internal/domain"
)

func TestLocalAuthServiceVerifiesPasswordAndCreatesSession(t *testing.T) {
	authRepository := &fakeAuthUserRepository{platformAdmin: true}
	auth := NewAuthService(authRepository, nil)
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Name: "默认租户", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default", Name: "管理员"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, auth, time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}
	if _, err := service.Login(context.Background(), "default", "ADMIN", "wrong-password"); err != domain.ErrInvalidCredentials {
		t.Fatalf("expected invalid credentials, got %v", err)
	}
	result, err := service.Login(context.Background(), "default", "ADMIN", "password-long-enough")
	if err != nil {
		t.Fatalf("local login: %v", err)
	}
	if result.User.ID != "user-local" || result.Identity.Provider != domain.IdentityProviderLocal || !result.PlatformAdmin {
		t.Fatalf("unexpected local session: %+v", result)
	}
	if authRepository.createdSession.ExpiresAt.IsZero() || credentials.loggedInIdentityID != "identity-local" {
		t.Fatalf("expected persisted session and login time, session=%+v identity=%q", authRepository.createdSession, credentials.loggedInIdentityID)
	}
}

type fakeLocalCredentialRepository struct {
	tenant             domain.Tenant
	user               domain.User
	identity           domain.UserIdentity
	passwordHash       string
	loggedInIdentityID string
}

func (r *fakeLocalCredentialRepository) FindLocalCredential(_ context.Context, _ string, username string) (domain.Tenant, domain.User, domain.UserIdentity, string, error) {
	if username != r.identity.Subject {
		return domain.Tenant{}, domain.User{}, domain.UserIdentity{}, "", domain.ErrInvalidCredentials
	}
	return r.tenant, r.user, r.identity, r.passwordHash, nil
}

func (r *fakeLocalCredentialRepository) RecordIdentityLogin(_ context.Context, identityID string) error {
	r.loggedInIdentityID = identityID
	return nil
}
