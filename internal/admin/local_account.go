package admin

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"forge-server/internal/domain"
)

var ErrPasswordConfirmationMismatch = errors.New("password confirmation does not match")

type LocalPasswordResetter interface {
	ResetPassword(ctx context.Context, tenantID string, username string, newPassword string) (domain.User, error)
}

type AuditRecorder interface {
	Record(ctx context.Context, log domain.AuditLog)
}

type PasswordReader func(prompt string) (string, error)

// Run 执行 forge-admin 子命令。密码只通过 PasswordReader 读取，命令行参数不接受密码。
func Run(ctx context.Context, args []string, output io.Writer, resetter LocalPasswordResetter, audit AuditRecorder, readPassword PasswordReader) error {
	if len(args) == 0 || args[0] != "reset-local-password" {
		return errors.New("usage: forge-admin reset-local-password --tenant <id> --username <name>")
	}
	flags := flag.NewFlagSet("reset-local-password", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tenantID := flags.String("tenant", "", "tenant id")
	username := flags.String("username", "", "local username")
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("parse reset-local-password arguments: %w", err)
	}
	if flags.NArg() != 0 || strings.TrimSpace(*tenantID) == "" || strings.TrimSpace(*username) == "" {
		return errors.New("usage: forge-admin reset-local-password --tenant <id> --username <name>")
	}
	password, err := readPassword("新密码：")
	if err != nil {
		return fmt.Errorf("read new password: %w", err)
	}
	confirmation, err := readPassword("再次输入新密码：")
	if err != nil {
		return fmt.Errorf("read password confirmation: %w", err)
	}
	if password != confirmation {
		return ErrPasswordConfirmationMismatch
	}
	user, err := resetter.ResetPassword(ctx, *tenantID, *username, password)
	if err != nil {
		return err
	}
	if audit != nil {
		audit.Record(ctx, domain.AuditLog{
			TenantID: *tenantID, ActorName: "forge-admin",
			Action: domain.AuditActionPasswordReset, ResourceType: "user", ResourceID: user.ID,
			Method: "CLI", Path: "forge-admin reset-local-password", Status: 200,
		})
	}
	_, err = fmt.Fprintf(output, "已重置本地账号 %s/%s 的密码，并撤销全部会话。\n", *tenantID, domain.NormalizeLocalUsername(*username))
	return err
}
