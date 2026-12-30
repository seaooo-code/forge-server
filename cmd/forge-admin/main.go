package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"forge-server/internal/admin"
	"forge-server/internal/config"
	passwordinfra "forge-server/internal/infra/password"
	"forge-server/internal/infra/postgres"
	"forge-server/internal/service"

	"golang.org/x/term"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config failed", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := postgres.NewPool(ctx, cfg.Postgres)
	if err != nil {
		logger.Error("initialize postgres failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	localAuth, err := service.NewLocalAuthService(postgres.NewUserRepository(pool), passwordinfra.Argon2ID{}, nil, cfg.Auth.LocalSessionTTL)
	if err != nil {
		logger.Error("initialize local auth failed", "error", err)
		os.Exit(1)
	}
	reader := newPasswordReader(os.Stdin, os.Stderr)
	if err := admin.Run(ctx, os.Args[1:], os.Stdout, localAuth, service.NewAuditService(postgres.NewAuditRepository(pool), logger), reader); err != nil {
		logger.Error("forge admin command failed", "error", err)
		os.Exit(1)
	}
}

func newPasswordReader(input *os.File, promptOutput io.Writer) admin.PasswordReader {
	reader := bufio.NewReader(input)
	return func(prompt string) (string, error) {
		if _, err := fmt.Fprint(promptOutput, prompt); err != nil {
			return "", err
		}
		if term.IsTerminal(int(input.Fd())) {
			value, err := term.ReadPassword(int(input.Fd()))
			_, _ = fmt.Fprintln(promptOutput)
			return string(value), err
		}
		value, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if errors.Is(err, io.EOF) && value == "" {
			return "", io.EOF
		}
		return strings.TrimRight(value, "\r\n"), nil
	}
}
