package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"forge-server/internal/domain"
)

// 查看通道和投递记录不需要修改权限；新建和测试发送需要 application:update。
func TestNotificationReadOpenWriteRequiresUpdate(t *testing.T) {
	service := &fakeNotificationService{}
	e := newAuthorizedTestServer(Dependencies{
		AuthorizationService: fakeAuthorizationService{err: domain.ErrForbidden},
		NotificationService:  service,
	})

	for _, path := range []string{
		"/api/v1/applications/car/notification-channels",
		"/api/v1/applications/car/notification-channels/notify-1/deliveries",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		addTestConsoleSession(req)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: expected 200 for a member without update permission, got %d", path, rec.Code)
		}
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/applications/car/notification-channels", `{"name":"群"}`},
		{http.MethodPost, "/api/v1/applications/car/notification-channels/notify-1/test", ""},
		{http.MethodDelete, "/api/v1/applications/car/notification-channels/notify-1", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		addTestConsoleSession(req)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}
	if service.tests != 0 || service.creates != 0 {
		t.Fatalf("forbidden requests must not reach the service, got tests=%d creates=%d", service.tests, service.creates)
	}
}

func TestNotificationTestReturnsMentioned(t *testing.T) {
	service := &fakeNotificationService{mentioned: true}
	e := newAuthorizedTestServer(Dependencies{NotificationService: service})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/applications/car/notification-channels/notify-1/test", nil)
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mentioned":true`) {
		t.Fatalf("expected mentioned in response, got %d %s", rec.Code, rec.Body.String())
	}
	if service.testActor == "" {
		t.Fatal("expected the current user to be passed as the test actor")
	}
}

type fakeNotificationService struct {
	creates   int
	tests     int
	testActor string
	mentioned bool
}

func (s *fakeNotificationService) ListNotificationChannels(context.Context, string) ([]domain.NotificationChannel, error) {
	return []domain.NotificationChannel{}, nil
}

func (s *fakeNotificationService) CreateNotificationChannel(context.Context, string, domain.NotificationChannelInput) (domain.NotificationChannel, error) {
	s.creates++
	return domain.NotificationChannel{}, nil
}

func (s *fakeNotificationService) UpdateNotificationChannel(context.Context, string, string, domain.NotificationChannelInput) (domain.NotificationChannel, error) {
	return domain.NotificationChannel{}, nil
}

func (s *fakeNotificationService) DeleteNotificationChannel(context.Context, string, string) error {
	return nil
}

func (s *fakeNotificationService) SendTestNotification(_ context.Context, _ string, _ string, actor string) (bool, error) {
	s.tests++
	s.testActor = actor
	return s.mentioned, nil
}

func (s *fakeNotificationService) ListNotificationDeliveries(context.Context, string, string) ([]domain.NotificationDelivery, error) {
	return []domain.NotificationDelivery{}, nil
}
