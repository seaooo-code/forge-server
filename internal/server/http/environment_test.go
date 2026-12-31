package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
)

func TestListEnvironments(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		EnvironmentService: &fakeEnvironmentService{
			environments: testEnvironments(),
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var response environmentsResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	expectedCodes := []string{"qa", "prod-cn"}
	if len(response.Environments) != len(expectedCodes) {
		t.Fatalf("expected %d environments, got %d", len(expectedCodes), len(response.Environments))
	}

	for index, expectedCode := range expectedCodes {
		if response.Environments[index].ID != expectedCode {
			t.Fatalf("expected environment %d to be %q, got %q", index, expectedCode, response.Environments[index].ID)
		}
	}

	if response.Environments[0].Status != "healthy" {
		t.Fatalf("expected healthy status, got %q", response.Environments[0].Status)
	}
	if response.Environments[1].Status != "gray" {
		t.Fatalf("expected gray status, got %q", response.Environments[1].Status)
	}
}

func TestCreateEnvironment(t *testing.T) {
	service := fakeEnvironmentService{}
	e := newAuthorizedTestServer(Dependencies{EnvironmentService: &service})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/environments", jsonBody(environmentRequest{
		Code:                   "qa",
		Icon:                   "test",
		Name:                   "QA 环境",
		Status:                 "healthy",
		Tone:                   "blue",
		StorageConfigurationID: "storage-qa",
	}))
	req.Header.Set("Content-Type", "application/json")
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d: %s", http.StatusCreated, rec.Code, rec.Body.String())
	}

	if service.lastCreateInput.StorageConfigurationID != "storage-qa" {
		t.Fatalf("expected storage configuration id, got %q", service.lastCreateInput.StorageConfigurationID)
	}
	if service.lastCreateInput.Icon != "test" {
		t.Fatalf("expected icon test, got %q", service.lastCreateInput.Icon)
	}

	var response environmentDetailResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Environment.StorageConfigurationID != "storage-qa" {
		t.Fatalf("expected storage configuration in response, got %#v", response.Environment)
	}
	if response.Environment.Icon != "test" {
		t.Fatalf("expected icon test in response, got %q", response.Environment.Icon)
	}
}

func TestUpdateEnvironment(t *testing.T) {
	service := fakeEnvironmentService{}
	e := newAuthorizedTestServer(Dependencies{EnvironmentService: &service})

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/environments/qa", jsonBody(environmentRequest{
		Code:                   "qa",
		Icon:                   "acceptance",
		Name:                   "QA 验收环境",
		Status:                 "gray",
		Tone:                   "sky",
		StorageConfigurationID: "storage-qa-2",
	}))
	req.Header.Set("Content-Type", "application/json")
	addTestConsoleSession(req)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	if service.lastUpdateCode != "qa" {
		t.Fatalf("expected update code qa, got %q", service.lastUpdateCode)
	}
	if service.lastUpdateInput.StorageConfigurationID != "storage-qa-2" {
		t.Fatalf("expected storage configuration id, got %q", service.lastUpdateInput.StorageConfigurationID)
	}
	if service.lastUpdateInput.Icon != "acceptance" {
		t.Fatalf("expected icon acceptance, got %q", service.lastUpdateInput.Icon)
	}

	var response environmentDetailResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Environment.ID != "qa" {
		t.Fatalf("expected qa environment, got %q", response.Environment.ID)
	}
	if response.Environment.StorageConfigurationID != "storage-qa-2" {
		t.Fatalf("expected updated storage configuration, got %#v", response.Environment)
	}
	if response.Environment.Icon != "acceptance" {
		t.Fatalf("expected icon acceptance in response, got %q", response.Environment.Icon)
	}
}

func TestReorderEnvironments(t *testing.T) {
	service := fakeEnvironmentService{environments: testEnvironments()}
	e := newAuthorizedTestServer(Dependencies{EnvironmentService: &service})
	reorder := func(codes ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/environments/order", jsonBody(environmentOrderRequest{Codes: codes}))
		req.Header.Set("Content-Type", "application/json")
		addTestConsoleSession(req)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}

	rec := reorder("prod-cn", "qa")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}
	var response environmentsResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Environments) != 2 || response.Environments[0].ID != "prod-cn" || response.Environments[1].ID != "qa" {
		t.Fatalf("expected environments in the new order, got %#v", response.Environments)
	}

	if rec := reorder("prod-cn"); rec.Code != http.StatusConflict {
		t.Fatalf("expected status %d for outdated order, got %d: %s", http.StatusConflict, rec.Code, rec.Body.String())
	}
}

func TestReorderEnvironmentsRequiresPermission(t *testing.T) {
	service := fakeEnvironmentService{environments: testEnvironments()}
	e := New(config.Config{}, Dependencies{EnvironmentService: &service})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/environments/order", jsonBody(environmentOrderRequest{Codes: []string{"prod-cn", "qa"}}))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code < http.StatusBadRequest || service.environments[0].Code != "qa" {
		t.Fatalf("expected request without permission to be rejected, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetEnvironmentDetail(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		EnvironmentService: &fakeEnvironmentService{
			details: map[string]domain.Environment{
				"product": testEnvironment("product", domain.EnvironmentStatusGray),
			},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/product", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var response environmentDetailResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.Environment.ID != "product" {
		t.Fatalf("expected product environment, got %q", response.Environment.ID)
	}
	if response.Environment.Status != "gray" {
		t.Fatalf("expected gray status, got %q", response.Environment.Status)
	}
}

func TestGetEnvironmentDetailDefaultsLegacyIcon(t *testing.T) {
	environment := testEnvironment("legacy", domain.EnvironmentStatusHealthy)
	environment.Icon = ""
	e := New(config.Config{}, Dependencies{
		EnvironmentService: &fakeEnvironmentService{
			details: map[string]domain.Environment{"legacy": environment},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/legacy", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var response environmentDetailResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Environment.Icon != "development" {
		t.Fatalf("expected legacy environment icon development, got %q", response.Environment.Icon)
	}
}

func TestGetEnvironmentDetailNotFound(t *testing.T) {
	e := New(config.Config{}, Dependencies{
		EnvironmentService: &fakeEnvironmentService{
			details: map[string]domain.Environment{},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/unknown", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusNotFound, rec.Code, rec.Body.String())
	}

	var response map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response["error"] != "environment not found" {
		t.Fatalf("expected not found error, got %q", response["error"])
	}
}

type fakeEnvironmentService struct {
	environments    []domain.Environment
	details         map[string]domain.Environment
	lastCreateInput domain.EnvironmentInput
	lastUpdateCode  string
	lastUpdateInput domain.EnvironmentInput
}

func (s fakeEnvironmentService) ListEnvironments(context.Context) ([]domain.Environment, error) {
	return s.environments, nil
}

func (s *fakeEnvironmentService) CreateEnvironment(_ context.Context, input domain.EnvironmentInput) (domain.Environment, error) {
	s.lastCreateInput = input
	environment := testEnvironment(input.Code, input.Status)
	environment.Icon = input.Icon
	environment.Name = input.Name
	environment.StorageConfigurationID = input.StorageConfigurationID
	environment.StorageConfigurationName = "QA OSS"
	return environment, nil
}

func (s fakeEnvironmentService) GetEnvironmentDetail(_ context.Context, code string) (domain.Environment, error) {
	detail, ok := s.details[code]
	if !ok {
		return domain.Environment{}, domain.ErrEnvironmentNotFound
	}
	return detail, nil
}

func (s *fakeEnvironmentService) UpdateEnvironment(_ context.Context, code string, input domain.EnvironmentInput) (domain.Environment, error) {
	s.lastUpdateCode = code
	s.lastUpdateInput = input
	environment := testEnvironment(input.Code, input.Status)
	environment.Icon = input.Icon
	environment.Name = input.Name
	environment.Tone = input.Tone
	environment.StorageConfigurationID = input.StorageConfigurationID
	environment.StorageConfigurationName = "QA 灰度 OSS"
	return environment, nil
}

func (s *fakeEnvironmentService) ReorderEnvironments(_ context.Context, codes []string) ([]domain.Environment, error) {
	if len(codes) != len(s.environments) {
		return nil, domain.ErrEnvironmentOrderOutdated
	}
	slices.SortFunc(s.environments, func(a, b domain.Environment) int {
		return slices.Index(codes, a.Code) - slices.Index(codes, b.Code)
	})
	return s.environments, nil
}

func testEnvironments() []domain.Environment {
	return []domain.Environment{
		testEnvironment("qa", domain.EnvironmentStatusHealthy),
		testEnvironment("prod-cn", domain.EnvironmentStatusGray),
	}
}

func testEnvironment(code string, status domain.EnvironmentStatus) domain.Environment {
	return domain.Environment{
		Code:                     code,
		Name:                     code + " 环境",
		Status:                   status,
		Tone:                     "blue",
		Description:              "环境说明",
		StorageConfigurationID:   "storage-qa",
		StorageConfigurationName: "QA OSS",
		UpdatedAt:                time.Date(2026, 6, 9, 14, 32, 18, 0, time.UTC),
	}
}
