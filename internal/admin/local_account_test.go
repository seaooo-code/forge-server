package admin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"forge-server/internal/domain"
)

func TestRunResetLocalPasswordReadsSecretTwiceAndAudits(t *testing.T) {
	resetter := &fakeLocalPasswordResetter{user: domain.User{ID: "user-1", Name: "管理员"}}
	audit := &fakeAuditRecorder{}
	passwords := []string{"reset-password-long-enough", "reset-password-long-enough"}
	readCount := 0
	readPassword := func(string) (string, error) {
		value := passwords[readCount]
		readCount++
		return value, nil
	}
	var output strings.Builder

	err := Run(context.Background(), []string{"reset-local-password", "--tenant", "default", "--username", "ADMIN"}, &output, resetter, audit, readPassword)
	if err != nil {
		t.Fatalf("run reset local password: %v", err)
	}
	if resetter.tenantID != "default" || resetter.username != "ADMIN" || resetter.password != passwords[0] || readCount != 2 {
		t.Fatalf("unexpected reset input: %+v readCount=%d", resetter, readCount)
	}
	if audit.log.Action != domain.AuditActionPasswordReset || audit.log.TenantID != "default" || audit.log.ResourceID != "user-1" {
		t.Fatalf("unexpected audit log: %+v", audit.log)
	}
	if audit.log.ActorUserID != "" || audit.log.ActorName != "forge-admin" {
		t.Fatalf("expected CLI actor without impersonating target user, got %+v", audit.log)
	}
	if strings.Contains(output.String(), passwords[0]) {
		t.Fatalf("output exposed password: %q", output.String())
	}
}

func TestRunResetLocalPasswordRejectsPasswordArgumentAndMismatch(t *testing.T) {
	resetter := &fakeLocalPasswordResetter{}
	if err := Run(context.Background(), []string{"reset-local-password", "--tenant", "default", "--username", "admin", "--password", "secret"}, &strings.Builder{}, resetter, nil, func(string) (string, error) {
		return "reset-password-long-enough", nil
	}); err == nil {
		t.Fatal("expected password argument rejected")
	}
	values := []string{"reset-password-long-enough", "different-password-long-enough"}
	index := 0
	err := Run(context.Background(), []string{"reset-local-password", "--tenant", "default", "--username", "admin"}, &strings.Builder{}, resetter, nil, func(string) (string, error) {
		value := values[index]
		index++
		return value, nil
	})
	if !errors.Is(err, ErrPasswordConfirmationMismatch) {
		t.Fatalf("expected password mismatch, got %v", err)
	}
}

type fakeLocalPasswordResetter struct {
	tenantID string
	username string
	password string
	user     domain.User
}

func (r *fakeLocalPasswordResetter) ResetPassword(_ context.Context, tenantID string, username string, password string) (domain.User, error) {
	r.tenantID, r.username, r.password = tenantID, username, password
	return r.user, nil
}

type fakeAuditRecorder struct {
	log domain.AuditLog
}

func (r *fakeAuditRecorder) Record(_ context.Context, log domain.AuditLog) {
	r.log = log
}
