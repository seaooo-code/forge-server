package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"forge-server/internal/admin"
	"forge-server/internal/domain"
)

func TestResetLocalPasswordReadsTwoLinesFromNonTerminalInput(t *testing.T) {
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create input pipe: %v", err)
	}
	t.Cleanup(func() { _ = input.Close() })
	if _, err := io.WriteString(writer, "reset-password-long-enough\nreset-password-long-enough\n"); err != nil {
		t.Fatalf("write input: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close input writer: %v", err)
	}

	resetter := &recordingPasswordResetter{}
	var output, prompts strings.Builder
	err = admin.Run(
		context.Background(),
		[]string{"reset-local-password", "--tenant", "default", "--username", "admin"},
		&output,
		resetter,
		nil,
		newPasswordReader(input, &prompts),
	)
	if err != nil {
		t.Fatalf("run reset command: %v", err)
	}
	if resetter.password != "reset-password-long-enough" {
		t.Fatalf("unexpected reset password: %q", resetter.password)
	}
	if prompts.String() != "新密码：再次输入新密码：" {
		t.Fatalf("unexpected prompts: %q", prompts.String())
	}
}

type recordingPasswordResetter struct {
	password string
}

func (r *recordingPasswordResetter) ResetPassword(_ context.Context, _, _, password string) (domain.User, error) {
	r.password = password
	return domain.User{ID: "user-local"}, nil
}
