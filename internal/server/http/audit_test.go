package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
)

// 控制台的每个写操作都要在 auditRoutes 里登记，登记的路由也必须真实存在。
// 不需要会话的公开路由（登录、初始化、客户端上报、webhook）不经过审计中间件，不登记。
func TestAuditRoutesCoverWriteRoutes(t *testing.T) {
	e := New(config.Config{}, Dependencies{FeishuAuthService: testConsoleAuthService()})
	public := []string{"/auth/", "/setup/", "/webhooks/", "/artifacts/"}
	registered := map[string]bool{}
	for _, route := range e.Routes() {
		path := strings.TrimPrefix(route.Path, apiPrefix)
		if path == route.Path || strings.HasSuffix(path, "/*") || path == "" {
			continue
		}
		key := route.Method + " " + path
		registered[key] = true
		if !isWriteMethod(route.Method) {
			continue
		}
		isPublic := false
		for _, prefix := range public {
			if strings.HasPrefix(path, prefix) {
				isPublic = true
			}
		}
		if _, ok := auditRoutes[key]; !ok && !isPublic {
			t.Errorf("write route %q is not registered in auditRoutes", key)
		}
	}
	if len(registered) < len(auditRoutes) {
		t.Fatalf("only %d routes registered, test server is missing routes", len(registered))
	}
	for key := range auditRoutes {
		if !registered[key] {
			t.Errorf("auditRoutes entry %q does not match any route", key)
		}
	}
}

// 写操作记录操作人、租户、动作、资源和脱敏后的请求体；新建资源的 ID 从响应里取。
func TestAuditWritesRecordsRedactedRequest(t *testing.T) {
	audit := &fakeAuditService{}
	storage := &fakeStorageService{configuration: domain.StorageConfiguration{ID: "storage-1", Name: "fds"}}
	e := newAuthorizedTestServer(Dependencies{StorageService: storage, AuditService: audit, FeishuAuthService: auditTestAuthService()})

	body := `{"name":"fds","adapter":"S3","bucket":"b","endpoint":"https://s3.example.com","region":"r","ownerUserId":"ou-test-user","accessKeyId":"ak","secretAccessKey":"sk-plain"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/configurations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "10.1.2.3")
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create storage: %d %s", rec.Code, rec.Body.String())
	}
	if storage.lastCreateInput.SecretAccessKey != "sk-plain" {
		t.Fatalf("handler must still read the full body, got %+v", storage.lastCreateInput)
	}

	log := audit.single(t)
	if log.TenantID != "tnt-audit" || log.ActorUserID != "ou-test-user" || log.ActorName != "测试用户" || log.Action != "storage.create" ||
		log.ResourceType != "storage" || log.ResourceID != "storage-1" || log.Status != http.StatusCreated || log.IP != "10.1.2.3" ||
		log.Route != "/storage/configurations" || log.RequestID == "" {
		t.Fatalf("unexpected audit log: %+v", log)
	}
	if strings.Contains(string(log.Request), "sk-plain") || !strings.Contains(string(log.Request), `"secretAccessKey":"******"`) ||
		!strings.Contains(string(log.Request), `"accessKeyId":"ak"`) {
		t.Fatalf("secret must be redacted and other fields kept, got %s", log.Request)
	}
}

// 失败的写操作（例如没有权限）也记录；只读的 POST 和普通 GET 不记录。
func TestAuditWritesRecordsFailuresAndSkipsReads(t *testing.T) {
	audit := &fakeAuditService{}
	e := newAuthorizedTestServer(Dependencies{
		StorageService:       &fakeStorageService{},
		AuditService:         audit,
		FeishuAuthService:    auditTestAuthService(),
		AuthorizationService: fakeAuthorizationService{err: domain.ErrForbidden},
	})
	send := func(method string, path string, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		addTestConsoleSession(req)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := send(http.MethodDelete, "/api/v1/storage/configurations/storage-1", ""); code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", code)
	}
	log := audit.single(t)
	if log.Action != "storage.delete" || log.ResourceID != "storage-1" || log.Status != http.StatusForbidden || log.Succeeded() {
		t.Fatalf("expected failed delete recorded, got %+v", log)
	}

	audit.reset()
	send(http.MethodPost, "/api/v1/storage/configurations/test", `{"bucket":"b"}`)
	send(http.MethodGet, "/api/v1/storage/configurations", "")
	if logs := audit.all(); len(logs) != 0 {
		t.Fatalf("read-only requests must not be recorded, got %+v", logs)
	}
}

func TestRedactAuditRequest(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"nested secrets and kept empties": {
			body: `{"name":"a","webhookUrl":"https://open.feishu.cn/x","secret":"","nested":{"appSecret":"s","items":[{"token":"t","n":1}]}}`,
			want: `{"name":"a","nested":{"appSecret":"******","items":[{"n":1,"token":"******"}]},"secret":"","webhookUrl":"******"}`,
		},
		"secret build variable value": {
			body: `{"key":"API_KEY","value":"plain","isSecret":true}`,
			want: `{"isSecret":true,"key":"API_KEY","value":"******"}`,
		},
		"plain build variable value kept": {
			body: `{"key":"MODE","value":"debug","isSecret":false}`,
			want: `{"isSecret":false,"key":"MODE","value":"debug"}`,
		},
		"numbers kept exactly": {
			body: `{"grayPercentage":10,"rollout":{"steps":[1,10,50],"intervalMinutes":30}}`,
			want: `{"grayPercentage":10,"rollout":{"intervalMinutes":30,"steps":[1,10,50]}}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := string(redactAuditRequest([]byte(tc.body))); got != tc.want {
				t.Fatalf("got %s\nwant %s", got, tc.want)
			}
		})
	}
	if got := redactAuditRequest([]byte("not json")); got != nil {
		t.Fatalf("non-JSON body must not be stored, got %s", got)
	}
	big := `{"files":"` + strings.Repeat("x", domain.MaxAuditRequestBytes) + `"}`
	if got := string(redactAuditRequest([]byte(big))); !strings.HasPrefix(got, `{"_truncated":true`) {
		t.Fatalf("large body must be truncated, got %.60s", got)
	}
}

// 切换租户记在切换后的租户里。
func TestSwitchTenantRecordsAudit(t *testing.T) {
	audit := &fakeAuditService{}
	auth := &fakeFeishuAuthService{result: domain.ConsoleSession{
		ExpiresAt: time.Now().Add(time.Hour), SessionToken: "session-token",
		User: domain.User{ID: "ou-admin", Name: "管理员"}, ActiveTenant: domain.TenantSummary{ID: "other"},
	}}
	e := New(config.Config{}, Dependencies{FeishuAuthService: auth, AuditService: audit})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/session/tenant", strings.NewReader(`{"tenantId":"other"}`))
	req.Header.Set("Content-Type", "application/json")
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("switch tenant: %d %s", rec.Code, rec.Body.String())
	}
	log := audit.single(t)
	if log.Action != domain.AuditActionSwitchTenant || log.TenantID != "other" || log.ActorUserID != "ou-admin" {
		t.Fatalf("unexpected audit log: %+v", log)
	}
}

// 查看审计日志需要 audit:view；响应带出脱敏后的请求体。
func TestListAuditLogs(t *testing.T) {
	audit := &fakeAuditService{listed: []domain.AuditLog{{
		ID: 7, ActorUserID: "ou-test-user", ActorName: "测试用户", Action: "storage.update", ResourceType: "storage", ResourceID: "storage-1",
		Method: http.MethodPatch, Status: http.StatusOK, Request: json.RawMessage(`{"secretAccessKey":"******"}`), CreatedAt: time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC),
	}}}
	e := newAuthorizedTestServer(Dependencies{AuditService: audit})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs?resourceType=storage&result=success&page=1&pageSize=20", nil)
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"action":"storage.update"`) || !strings.Contains(rec.Body.String(), `"success":true`) ||
		!strings.Contains(rec.Body.String(), `"request":{"secretAccessKey":"******"}`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if audit.lastFilters.ResourceType != "storage" || audit.lastFilters.Result != domain.AuditResultSuccess {
		t.Fatalf("filters not passed: %+v", audit.lastFilters)
	}

	forbidden := newAuthorizedTestServer(Dependencies{AuditService: audit, AuthorizationService: fakeAuthorizationService{err: domain.ErrForbidden}})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs", nil)
	addTestConsoleSession(req)
	rec = httptest.NewRecorder()
	forbidden.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without audit:view, got %d", rec.Code)
	}
}

func auditTestAuthService() *fakeFeishuAuthService {
	service := testConsoleAuthService()
	service.result.ActiveTenant = domain.TenantSummary{ID: "tnt-audit"}
	return service
}

type fakeAuditService struct {
	mu          sync.Mutex
	logs        []domain.AuditLog
	listed      []domain.AuditLog
	lastFilters domain.AuditLogFilters
}

func (s *fakeAuditService) Record(_ context.Context, log domain.AuditLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, log)
}

func (s *fakeAuditService) ListAuditLogs(_ context.Context, filters domain.AuditLogFilters) ([]domain.AuditLog, int, error) {
	s.lastFilters = filters
	return s.listed, len(s.listed), nil
}

func (s *fakeAuditService) GetAuditLog(_ context.Context, id int64) (domain.AuditLog, error) {
	for _, log := range s.listed {
		if log.ID == id {
			return log, nil
		}
	}
	return domain.AuditLog{}, domain.ErrAuditLogNotFound
}

func (s *fakeAuditService) all() []domain.AuditLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.AuditLog(nil), s.logs...)
}

func (s *fakeAuditService) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = nil
}

func (s *fakeAuditService) single(t *testing.T) domain.AuditLog {
	t.Helper()
	logs := s.all()
	if len(logs) != 1 {
		t.Fatalf("expected exactly one audit log, got %+v", logs)
	}
	return logs[0]
}
