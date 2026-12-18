package httpserver

import (
	"context"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

type fakeAuthorizationService struct {
	err error
}

func newAuthorizedTestServer(deps Dependencies) *echo.Echo {
	return newAuthorizedTestServerWithConfig(config.Config{}, deps)
}

func newAuthorizedTestServerWithConfig(cfg config.Config, deps Dependencies) *echo.Echo {
	if deps.FeishuAuthService == nil {
		deps.FeishuAuthService = testConsoleAuthService()
	}
	if deps.AuthorizationService == nil {
		deps.AuthorizationService = fakeAuthorizationService{}
	}
	return New(cfg, deps)
}

func testConsoleAuthService() *fakeFeishuAuthService {
	return &fakeFeishuAuthService{result: domain.ConsoleSession{
		ExpiresAt:    time.Now().Add(time.Hour),
		SessionToken: "session-token",
		User: domain.User{
			ID:   "ou-test-user",
			Name: "测试用户",
		},
	}}
}

func (s fakeAuthorizationService) Authorize(context.Context, string, domain.Permission, domain.AuthorizationResource) error {
	return s.err
}
