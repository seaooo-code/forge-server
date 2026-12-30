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

func TestLocalAuthServiceUpdatesUsernameAfterVerifyingCurrentPassword(t *testing.T) {
	authRepository := &fakeAuthUserRepository{platformAdmin: true}
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Name: "默认租户", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default", Name: "管理员"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, NewAuthService(authRepository, nil), time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}

	result, err := service.UpdateAccount(context.Background(), domain.ConsoleSession{
		SessionToken: "current-session",
		User:         credentials.user,
		Identity:     credentials.identity,
		HomeTenant:   domain.TenantSummary{ID: "default", Name: "默认租户"},
	}, domain.LocalAccountUpdateInput{CurrentPassword: "password-long-enough", Username: "RENAMED.ADMIN"})
	if err != nil {
		t.Fatalf("update local account: %v", err)
	}
	if result.Identity.Subject != "renamed.admin" {
		t.Fatalf("expected normalized username, got %q", result.Identity.Subject)
	}
	if result.SessionToken == "" || result.SessionToken == "current-session" {
		t.Fatalf("expected rotated session token, got %q", result.SessionToken)
	}
	if _, err := service.Login(context.Background(), "default", "renamed.admin", "password-long-enough"); err != nil {
		t.Fatalf("login with updated username: %v", err)
	}
}

func TestLocalAuthServiceRejectsInvalidNewPassword(t *testing.T) {
	authRepository := &fakeAuthUserRepository{platformAdmin: true}
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Name: "默认租户", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default", Name: "管理员"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, NewAuthService(authRepository, nil), time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}

	_, err = service.UpdateAccount(context.Background(), domain.ConsoleSession{
		SessionToken: "current-session",
		Identity:     credentials.identity,
		HomeTenant:   domain.TenantSummary{ID: "default"},
	}, domain.LocalAccountUpdateInput{CurrentPassword: "password-long-enough", Username: "admin", NewPassword: "too-short"})
	if err != domain.ErrInvalidLocalAccountInput {
		t.Fatalf("expected invalid local account input, got %v", err)
	}
}

func TestLocalAuthServiceRejectsAccountUpdateWithoutChanges(t *testing.T) {
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, NewAuthService(&fakeAuthUserRepository{}, nil), time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}

	_, err = service.UpdateAccount(context.Background(), domain.ConsoleSession{
		SessionToken: "current-session", Identity: credentials.identity, HomeTenant: domain.TenantSummary{ID: "default"},
	}, domain.LocalAccountUpdateInput{CurrentPassword: "password-long-enough", Username: "ADMIN"})
	if err != domain.ErrInvalidLocalAccountInput {
		t.Fatalf("expected no-op update rejected, got %v", err)
	}
}

func TestLocalAuthServiceChangesPasswordAndRejectsOldPassword(t *testing.T) {
	authRepository := &fakeAuthUserRepository{platformAdmin: true}
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Name: "默认租户", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default", Name: "管理员"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, NewAuthService(authRepository, nil), time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}
	current := domain.ConsoleSession{SessionToken: "current-session", Identity: credentials.identity, HomeTenant: domain.TenantSummary{ID: "default"}}

	if _, err := service.UpdateAccount(context.Background(), current, domain.LocalAccountUpdateInput{
		CurrentPassword: "wrong-password", Username: "admin", NewPassword: "new-password-long-enough",
	}); err != domain.ErrInvalidCredentials {
		t.Fatalf("expected invalid current password, got %v", err)
	}
	if _, err := service.UpdateAccount(context.Background(), current, domain.LocalAccountUpdateInput{
		CurrentPassword: "password-long-enough", Username: "admin", NewPassword: "new-password-long-enough",
	}); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, err := service.Login(context.Background(), "default", "admin", "password-long-enough"); err != domain.ErrInvalidCredentials {
		t.Fatalf("expected old password rejected, got %v", err)
	}
	if _, err := service.Login(context.Background(), "default", "admin", "new-password-long-enough"); err != nil {
		t.Fatalf("login with new password: %v", err)
	}
}

func TestLocalAuthServiceResetsPasswordAndRevokesSessions(t *testing.T) {
	credentials := &fakeLocalCredentialRepository{
		tenant:       domain.Tenant{ID: "default", Name: "默认租户", Status: domain.TenantStatusActive},
		user:         domain.User{ID: "user-local", TenantID: "default", Name: "管理员"},
		identity:     domain.UserIdentity{ID: "identity-local", UserID: "user-local", Provider: domain.IdentityProviderLocal, Issuer: "default", Subject: "admin"},
		passwordHash: "hash:password-long-enough",
	}
	service, err := NewLocalAuthService(credentials, fakePasswordHasher{}, NewAuthService(&fakeAuthUserRepository{}, nil), time.Hour)
	if err != nil {
		t.Fatalf("new local auth service: %v", err)
	}

	user, err := service.ResetPassword(context.Background(), "default", "ADMIN", "reset-password-long-enough")
	if err != nil {
		t.Fatalf("reset local password: %v", err)
	}
	if user.ID != "user-local" || !credentials.sessionsRevoked {
		t.Fatalf("expected reset user and revoked sessions, user=%+v revoked=%v", user, credentials.sessionsRevoked)
	}
	if _, err := service.Login(context.Background(), "default", "admin", "password-long-enough"); err != domain.ErrInvalidCredentials {
		t.Fatalf("expected old password rejected, got %v", err)
	}
	if _, err := service.Login(context.Background(), "default", "admin", "reset-password-long-enough"); err != nil {
		t.Fatalf("login with reset password: %v", err)
	}
}

type fakeLocalCredentialRepository struct {
	tenant             domain.Tenant
	user               domain.User
	identity           domain.UserIdentity
	passwordHash       string
	loggedInIdentityID string
	sessionsRevoked    bool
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

func (r *fakeLocalCredentialRepository) ResetLocalPassword(_ context.Context, tenantID string, username string, passwordHash string) (domain.User, error) {
	if tenantID != r.tenant.ID || username != r.identity.Subject {
		return domain.User{}, domain.ErrUserNotFound
	}
	r.passwordHash = passwordHash
	r.sessionsRevoked = true
	return r.user, nil
}

func (r *fakeLocalCredentialRepository) UpdateLocalCredential(_ context.Context, identityID string, expectedPasswordHash string, username string, passwordHash string, _ string, _ string) error {
	if identityID != r.identity.ID || expectedPasswordHash != r.passwordHash {
		return domain.ErrInvalidCredentials
	}
	r.identity.Subject = username
	r.passwordHash = passwordHash
	return nil
}
