package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
)

// 客户端接口只在拉包令牌所属的租户里查询：manifest、下载产物、启动上报交给 service 的都是令牌的租户，不是系统范围。
// 下载接口同时带令牌和控制台会话时，以令牌为准。
func TestClientRequestsUseTokenTenant(t *testing.T) {
	artifacts := &fakeArtifactService{object: domain.ArtifactObject{Body: http.NoBody, Name: "index.bundle"}}
	health := &fakeReleaseHealthService{}
	e := New(config.Config{}, Dependencies{
		ArtifactService:      artifacts,
		ReleaseHealthService: health,
		ArtifactAccessTokenService: &fakeArtifactAccessTokenService{
			validation: domain.ArtifactAccessTokenValidationResult{Matched: true, Allowed: true, TenantID: "tnt-token"},
		},
		FeishuAuthService: &fakeFeishuAuthService{result: domain.ConsoleSession{
			ExpiresAt:    time.Now().Add(time.Hour),
			SessionToken: "session-token",
			User:         domain.User{ID: "user-1"},
			ActiveTenant: domain.TenantSummary{ID: "tnt-session"},
		}},
	})
	want := domain.TenantScope{TenantID: "tnt-token"}

	manifest := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/car/environments/prod/manifest?platform=android&runtimeVersion=725", nil)
	addTestArtifactBearer(manifest)
	if rec := serve(e, manifest); rec.Code != http.StatusOK || artifacts.lastScope != want {
		t.Fatalf("manifest: status=%d scope=%+v body=%s", rec.Code, artifacts.lastScope, rec.Body.String())
	}

	artifacts.lastScope = domain.TenantScope{}
	download := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/car/modules/m/environments/prod/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=index.bundle", nil)
	addTestArtifactBearer(download)
	download.AddCookie(&http.Cookie{Name: feishuSessionCookieName, Value: "session-token"})
	if rec := serve(e, download); rec.Code != http.StatusOK || artifacts.lastScope != want {
		t.Fatalf("download: status=%d scope=%+v body=%s", rec.Code, artifacts.lastScope, rec.Body.String())
	}

	report := httptest.NewRequest(http.MethodPost, "/api/v1/artifacts/applications/car/environments/prod/launch-reports",
		strings.NewReader(`{"platform":"android","runtimeVersion":"725","events":[{"moduleId":"m","buildRecordId":"018f4d7a-0a6c-789b-9c12-36a4dfd9c001","outcome":"launched","occurredAt":"2026-12-08T08:00:00Z"}]}`))
	report.Header.Set("Content-Type", "application/json")
	addTestArtifactBearer(report)
	if rec := serve(e, report); rec.Code != http.StatusAccepted || health.lastScope != want {
		t.Fatalf("launch report: status=%d scope=%+v body=%s", rec.Code, health.lastScope, rec.Body.String())
	}
}

func serve(e http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
