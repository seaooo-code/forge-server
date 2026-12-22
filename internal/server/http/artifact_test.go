package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
	"forge-server/internal/service"
)

func TestDownloadArtifactFile(t *testing.T) {
	service := &fakeArtifactService{
		object: domain.ArtifactObject{
			Body:          io.NopCloser(strings.NewReader("image-body")),
			ContentType:   "image/png",
			ContentLength: 10,
			ETag:          `"etag"`,
			Name:          "icon.png",
		},
	}
	e := New(config.Config{}, testArtifactDependencies(service))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=assets/icon.png", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "image-body" {
		t.Fatalf("unexpected response body: %q", rec.Body.String())
	}
	if rec.Header().Get(echoHeaderContentType) != "image/png" {
		t.Fatalf("unexpected content type: %q", rec.Header().Get(echoHeaderContentType))
	}
	if rec.Header().Get("Etag") != `"etag"` {
		t.Fatalf("unexpected etag: %q", rec.Header().Get("Etag"))
	}
	if rec.Header().Get("Content-Disposition") != `attachment; filename=icon.png` {
		t.Fatalf("unexpected content disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	if service.lastDownloadInput.ApplicationSlug != "seaooo" ||
		service.lastDownloadInput.ModuleID != "module-profile" ||
		service.lastDownloadInput.Environment != "qa" ||
		service.lastDownloadInput.Path != "assets/icon.png" {
		t.Fatalf("unexpected download input: %+v", service.lastDownloadInput)
	}
}

func TestDownloadArtifactFileRejectsInvalidRequest(t *testing.T) {
	e := New(config.Config{}, testArtifactDependencies(&fakeArtifactService{err: domain.ErrInvalidArtifactInput}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=../secret", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}

func TestDownloadArtifactFileNotFound(t *testing.T) {
	e := New(config.Config{}, testArtifactDependencies(&fakeArtifactService{err: domain.ErrArtifactNotFound}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=assets/icon.png", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusNotFound, rec.Code, rec.Body.String())
	}
}

func TestGetArtifactManifest(t *testing.T) {
	service := &fakeArtifactService{
		manifest: domain.ArtifactApplicationManifest{
			Application:    domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
			Environment:    domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
			Platform:       domain.PlatformAndroid,
			RuntimeVersion: "1.0.0",
			UserID:         "1001",
			Modules: []domain.ArtifactModuleManifest{
				{
					ID:            "module-profile",
					Name:          "profile",
					Kind:          domain.ModuleKindFeature,
					Source:        domain.ArtifactSourceTestPlan,
					UpdateMode:    domain.UpdateModeImmediate,
					TestPlanID:    "018f4d7a-0a6c-789b-9c12-36a4dfd9e001",
					TestPlanName:  "登录改版",
					BuildRecordID: "018f4d7a-0a6c-789b-9c12-36a4dfd9c001",
					Signature:     domain.ArtifactSignature{KeyID: "3fa1c2d4e5b60718", Payload: `{"version":1}`, Signature: "c2ln"},
					Branch:        "feature/login",
					CommitSHA:     "abc123",
					ArtifactKey:   "rn-bundles/seaooo/profile/QA/build-1",
					ManifestKey:   "rn-bundles/seaooo/profile/QA/build-1/manifest.json",
					Files: []domain.ArtifactManifestResolvedFile{
						{
							Path:        "assets/icon.png",
							URL:         "https://cdn.example.com/assets/icon.png",
							ContentType: "image/png",
							SizeBytes:   12,
							SHA256:      "hash",
							Digests:     map[string]string{"sha256": "hash", "md5": "md5-hash"},
						},
					},
				},
			},
			MissingModules: []domain.ArtifactMissingModule{
				{ID: "module-home", Name: "home", Kind: domain.ModuleKindFeature, Reason: domain.ArtifactMissingReasonPlatformUnavailable},
			},
		},
	}
	service.manifest.Modules = append(service.manifest.Modules, domain.ArtifactModuleManifest{ID: "module-unsigned", Kind: domain.ModuleKindFeature, Source: domain.ArtifactSourceFull})
	e := New(config.Config{}, testArtifactDependencies(service))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest?platform=android&runtimeVersion=1.0.0&userId=1001&deviceId=dev-1&appVersion=5.10.0&osVersion=Android+14&channel=beta", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	// 没有补丁时 patches 是空数组，不是 null，客户端不用判空。
	if !strings.Contains(rec.Body.String(), `"patches":[]`) {
		t.Fatalf("expected empty patches array, got %s", rec.Body.String())
	}
	var response artifactManifestResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Application.Slug != "seaooo" ||
		response.Environment.ID != "qa" ||
		response.UserID != "1001" ||
		len(response.Modules) != 2 ||
		len(response.MissingModules) != 1 ||
		response.Modules[0].Files[0].URL != "https://cdn.example.com/assets/icon.png" {
		t.Fatalf("unexpected manifest response: %#v", response)
	}
	if response.Platform != "android" || response.RuntimeVersion != "1.0.0" ||
		response.Modules[0].Branch != "feature/login" || response.Modules[0].CommitSHA != "abc123" ||
		response.MissingModules[0].Reason != "platform_unavailable" {
		t.Fatalf("expected runtime echo and build source fields, got %#v", response)
	}
	if response.ProtocolVersion != domain.ClientProtocolVersion || response.Modules[0].UpdateMode != "immediate" {
		t.Fatalf("expected protocol version and update mode, got %d %q", response.ProtocolVersion, response.Modules[0].UpdateMode)
	}
	if module := response.Modules[0]; module.Source != "testPlan" || module.TestPlan == nil || module.TestPlan.Name != "登录改版" || module.ReleaseID != "" {
		t.Fatalf("expected test plan source on module, got %#v", module)
	}
	// payload 下发被签名 JSON 原文的 base64；未签名的模块 signature 为 null。
	if signature := response.Modules[0].Signature; signature == nil || signature.Algorithm != "ed25519" || signature.KeyID != "3fa1c2d4e5b60718" ||
		signature.Payload != base64.StdEncoding.EncodeToString([]byte(`{"version":1}`)) || signature.Signature != "c2ln" {
		t.Fatalf("unexpected module signature: %#v", response.Modules[0].Signature)
	}
	if response.Modules[1].Signature != nil {
		t.Fatalf("unsigned module should have a null signature, got %#v", response.Modules[1].Signature)
	}
	file := response.Modules[0].Files[0]
	if file.SHA256 != "hash" || len(file.Digests) != 2 || file.Digests["sha256"] != "hash" || file.Digests["md5"] != "md5-hash" {
		t.Fatalf("expected sha256 and digests on manifest file, got %#v", file)
	}
	if service.lastManifestInput.Client != (domain.ClientContext{UserID: "1001", DeviceID: "dev-1", AppVersion: "5.10.0", OSVersion: "Android 14"}) ||
		service.lastManifestInput.Platform != "android" ||
		service.lastManifestInput.RuntimeVersion != "1.0.0" ||
		service.lastManifestInput.Channel != "beta" {
		t.Fatalf("expected query params to be passed to service, got %+v", service.lastManifestInput)
	}
}

func TestGetArtifactManifestRequiresPlatformAndRuntimeVersion(t *testing.T) {
	e := New(config.Config{}, testArtifactDependencies(service.NewArtifactService(nil, nil, nil, nil)))

	for _, query := range []string{
		"",
		"?platform=android",
		"?runtimeVersion=1.0.0",
		"?platform=web&runtimeVersion=1.0.0",
		"?platform=android&runtimeVersion=" + strings.Repeat("x", 65),
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest"+query, nil)
		addTestArtifactBearer(req)
		rec := httptest.NewRecorder()

		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("query %q: expected status %d, got %d: %s", query, http.StatusBadRequest, rec.Code, rec.Body.String())
		}
	}
}

func TestDownloadArtifactFilePassesPlatform(t *testing.T) {
	artifacts := &fakeArtifactService{object: domain.ArtifactObject{Body: io.NopCloser(strings.NewReader("js"))}}
	e := New(config.Config{}, testArtifactDependencies(artifacts))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?platform=ios&path=index.bundle", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || artifacts.lastDownloadInput.Platform != "ios" || artifacts.lastDownloadInput.Path != "index.bundle" {
		t.Fatalf("expected platform relative download, got %d %+v", rec.Code, artifacts.lastDownloadInput)
	}
}

func TestGetArtifactManifestRejectsMissingToken(t *testing.T) {
	e := New(config.Config{}, Dependencies{ArtifactService: &fakeArtifactService{}})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d: %s", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
}

func TestGetArtifactManifestAcceptsManagedToken(t *testing.T) {
	service := &fakeArtifactService{
		manifest: domain.ArtifactApplicationManifest{
			Application: domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
			Environment: domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
		},
	}
	tokenService := &fakeArtifactAccessTokenService{
		validation: domain.ArtifactAccessTokenValidationResult{Matched: true, Allowed: true},
	}
	e := New(config.Config{}, Dependencies{
		ArtifactService:            service,
		ArtifactAccessTokenService: tokenService,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest", nil)
	req.Header.Set("Authorization", "Bearer managed-token-123456")
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if tokenService.validatedToken != "managed-token-123456" {
		t.Fatalf("expected managed token validation, got %q", tokenService.validatedToken)
	}
}

func TestGetArtifactManifestRejectsDisabledManagedToken(t *testing.T) {
	tokenService := &fakeArtifactAccessTokenService{
		validation: domain.ArtifactAccessTokenValidationResult{Matched: true, Allowed: false},
	}
	e := New(config.Config{}, Dependencies{
		ArtifactService:            &fakeArtifactService{},
		ArtifactAccessTokenService: tokenService,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d: %s", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
}

func TestDownloadArtifactFileAcceptsSession(t *testing.T) {
	service := &fakeArtifactService{
		object: domain.ArtifactObject{
			Body:        io.NopCloser(strings.NewReader("bundle-body")),
			ContentType: "application/javascript",
			Name:        "index.bundle",
		},
	}
	e := New(config.Config{}, Dependencies{
		ArtifactService: service,
		FeishuAuthService: &fakeFeishuAuthService{result: domain.ConsoleSession{
			ExpiresAt:    time.Now().Add(time.Hour),
			SessionToken: "session-token",
			User:         domain.User{ID: "user-1"},
		}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=index.bundle", nil)
	req.AddCookie(&http.Cookie{Name: feishuSessionCookieName, Value: "session-token"})
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
}

func TestDownloadArtifactFileRejectsMissingAuth(t *testing.T) {
	e := New(config.Config{}, Dependencies{ArtifactService: &fakeArtifactService{}})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=index.bundle", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d: %s", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
}

type fakeArtifactService struct {
	object            domain.ArtifactObject
	manifest          domain.ArtifactApplicationManifest
	err               error
	lastDownloadInput domain.ArtifactDownloadInput
	lastManifestInput domain.ArtifactManifestInput
	lastScope         domain.TenantScope
}

func (s *fakeArtifactService) DownloadArtifactFile(ctx context.Context, input domain.ArtifactDownloadInput) (domain.ArtifactObject, error) {
	s.lastDownloadInput = input
	s.lastScope, _ = domain.TenantScopeFromContext(ctx)
	if s.err != nil {
		return domain.ArtifactObject{}, s.err
	}
	return s.object, nil
}

func (s *fakeArtifactService) GetApplicationManifest(ctx context.Context, input domain.ArtifactManifestInput) (domain.ArtifactApplicationManifest, error) {
	s.lastManifestInput = input
	s.lastScope, _ = domain.TenantScopeFromContext(ctx)
	if s.err != nil {
		return domain.ArtifactApplicationManifest{}, s.err
	}
	return s.manifest, nil
}

const echoHeaderContentType = "Content-Type"

func testArtifactDependencies(service ArtifactService) Dependencies {
	return Dependencies{
		ArtifactService: service,
		ArtifactAccessTokenService: &fakeArtifactAccessTokenService{
			validation: domain.ArtifactAccessTokenValidationResult{Matched: true, Allowed: true},
		},
	}
}

func addTestArtifactBearer(req *http.Request) {
	req.Header.Set("Authorization", "Bearer managed-token-123456")
}

func TestDownloadArtifactFileStopsWhenTokenAndSessionAreInvalid(t *testing.T) {
	service := &fakeArtifactService{}
	e := New(config.Config{}, Dependencies{
		ArtifactService:            service,
		ArtifactAccessTokenService: &fakeArtifactAccessTokenService{},
		FeishuAuthService:          testConsoleAuthService(),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=index.bundle", nil)
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized || service.lastDownloadInput.Path != "" {
		t.Fatalf("expected unauthorized without download, got %d (input=%+v): %s", rec.Code, service.lastDownloadInput, rec.Body.String())
	}
}

func TestGetArtifactManifestConditionalRequest(t *testing.T) {
	service := &fakeArtifactService{
		manifest: domain.ArtifactApplicationManifest{
			Application:    domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
			Environment:    domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
			Platform:       domain.PlatformAndroid,
			RuntimeVersion: "1.0.0",
			Modules: []domain.ArtifactModuleManifest{
				{ID: "module-profile", Kind: domain.ModuleKindFeature, BuildRecordID: "build-1"},
			},
		},
	}
	e := New(config.Config{}, testArtifactDependencies(service))
	request := func(ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/environments/qa/manifest?platform=android&runtimeVersion=1.0.0", nil)
		addTestArtifactBearer(req)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}

	first := request("")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || first.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected 200 with ETag and no-cache, got %d etag=%q cache=%q", first.Code, etag, first.Header().Get("Cache-Control"))
	}
	var response artifactManifestResponse
	if err := json.NewDecoder(first.Body).Decode(&response); err != nil || len(response.Modules) != 1 {
		t.Fatalf("expected manifest body, got %v %#v", err, response)
	}

	for _, ifNoneMatch := range []string{etag, "W/" + etag, `"stale", ` + etag, "*"} {
		rec := request(ifNoneMatch)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
			t.Fatalf("If-None-Match %q: expected empty 304 with same ETag, got %d etag=%q body=%q", ifNoneMatch, rec.Code, rec.Header().Get("ETag"), rec.Body.String())
		}
	}

	if rec := request(`"stale"`); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("expected 200 for stale ETag, got %d", rec.Code)
	}

	service.manifest.Modules[0].BuildRecordID = "build-2"
	changed := request(etag)
	if changed.Code != http.StatusOK || changed.Header().Get("ETag") == etag {
		t.Fatalf("expected 200 with new ETag after manifest changed, got %d etag=%q", changed.Code, changed.Header().Get("ETag"))
	}
}

// 带 Range 请求时把 Range 交给服务，服务返回区间就回 206 和 Content-Range；下载都带长期缓存头。
func TestDownloadArtifactFileRange(t *testing.T) {
	service := &fakeArtifactService{object: domain.ArtifactObject{
		Body:          io.NopCloser(strings.NewReader("body")),
		ContentType:   "image/png",
		ContentLength: 4,
		ContentRange:  "bytes 6-9/10",
		Name:          "icon.png",
	}}
	e := New(config.Config{}, testArtifactDependencies(service))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/applications/seaooo/modules/module-profile/environments/qa/builds/018f4d7a-0a6c-789b-9c12-36a4dfd9c001/file?path=assets/icon.png", nil)
	req.Header.Set("Range", "bytes=6-")
	addTestArtifactBearer(req)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent || rec.Body.String() != "body" {
		t.Fatalf("expected 206 with the range body, got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Range") != "bytes 6-9/10" || rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("unexpected range headers: %v", rec.Header())
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Fatalf("unexpected cache control: %q", rec.Header().Get("Cache-Control"))
	}
	if service.lastDownloadInput.Range != "bytes=6-" {
		t.Fatalf("expected the range header to reach the service, got %q", service.lastDownloadInput.Range)
	}
}
