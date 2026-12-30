package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"forge-server/internal/domain"
)

func TestIntegrationUpdateLocalCredentialRotatesCurrentSessionAndRevokesOthers(t *testing.T) {
	pool := newIntegrationPool(t)
	ctx := integrationCtx()
	repository := NewUserRepository(pool)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantID, userID, identityID := "tnt-"+suffix, "user-"+suffix, "identity-"+suffix
	currentToken, otherToken, nextToken := "current-"+suffix, "other-"+suffix, "next-"+suffix

	if _, err := pool.Exec(ctx, `insert into tenants (id, name, status) values ($1, 't', 'active')`, tenantID); err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into users (id, tenant_id, name) values ($1, $2, 'admin')`, userID, tenantID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		insert into user_identities (id, user_id, provider, issuer, subject, profile)
		values ($1, $2, 'local', $3, 'admin', '{"username":"admin"}')
	`, identityID, userID, tenantID); err != nil {
		t.Fatalf("seed identity: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into local_credentials (identity_id, password_hash) values ($1, 'hash:old-password')`, identityID); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
	for _, token := range []string{currentToken, otherToken} {
		if err := repository.CreateSession(ctx, domain.AuthSession{
			TokenHash: token, UserID: userID, IdentityID: identityID, ActiveTenantID: tenantID,
			ExpiresAt: time.Now().Add(time.Hour), ProviderAccessTokenExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("seed session %s: %v", token, err)
		}
	}

	if err := repository.UpdateLocalCredential(ctx, identityID, "hash:old-password", "renamed.admin", "hash:new-password", currentToken, nextToken); err != nil {
		t.Fatalf("update local credential: %v", err)
	}
	_, _, identity, passwordHash, err := repository.FindLocalCredential(ctx, tenantID, "renamed.admin")
	if err != nil || identity.Subject != "renamed.admin" || identity.Profile["username"] != "renamed.admin" || passwordHash != "hash:new-password" {
		t.Fatalf("unexpected updated credential: identity=%+v hash=%q err=%v", identity, passwordHash, err)
	}
	if _, err := repository.FindSession(ctx, nextToken); err != nil {
		t.Fatalf("find rotated session: %v", err)
	}
	for _, revoked := range []string{currentToken, otherToken} {
		if _, err := repository.FindSession(ctx, revoked); !errors.Is(err, domain.ErrSessionNotFound) {
			t.Fatalf("expected session %s revoked, got %v", revoked, err)
		}
	}
}

func TestIntegrationResetLocalPasswordRevokesEverySession(t *testing.T) {
	pool := newIntegrationPool(t)
	ctx := integrationCtx()
	repository := NewUserRepository(pool)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantID, userID, identityID := "tnt-reset-"+suffix, "user-reset-"+suffix, "identity-reset-"+suffix
	token := "reset-session-" + suffix

	if _, err := pool.Exec(ctx, `insert into tenants (id, name, status) values ($1, 't', 'active')`, tenantID); err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into users (id, tenant_id, name) values ($1, $2, 'admin')`, userID, tenantID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		insert into user_identities (id, user_id, provider, issuer, subject, profile)
		values ($1, $2, 'local', $3, 'admin', '{"username":"admin"}')
	`, identityID, userID, tenantID); err != nil {
		t.Fatalf("seed identity: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into local_credentials (identity_id, password_hash) values ($1, 'hash:old-password')`, identityID); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
	if err := repository.CreateSession(ctx, domain.AuthSession{
		TokenHash: token, UserID: userID, IdentityID: identityID, ActiveTenantID: tenantID,
		ExpiresAt: time.Now().Add(time.Hour), ProviderAccessTokenExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	user, err := repository.ResetLocalPassword(ctx, tenantID, "admin", "hash:reset-password")
	if err != nil || user.ID != userID {
		t.Fatalf("reset local password: user=%+v err=%v", user, err)
	}
	_, _, _, passwordHash, err := repository.FindLocalCredential(ctx, tenantID, "admin")
	if err != nil || passwordHash != "hash:reset-password" {
		t.Fatalf("unexpected reset hash %q err=%v", passwordHash, err)
	}
	if _, err := repository.FindSession(ctx, token); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("expected reset session revoked, got %v", err)
	}
}
