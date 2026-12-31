package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"go.opentelemetry.io/contrib/instrumentation/github.com/labstack/echo/otelecho"
	otellog "go.opentelemetry.io/otel/log"
	logglobal "go.opentelemetry.io/otel/log/global"
)

const httpExchangeStartedAtKey = "http_exchange_started_at"

type Dependencies struct {
	ApplicationService         ApplicationService
	ArtifactService            ArtifactService
	ArtifactAccessTokenService ArtifactAccessTokenService
	ArtifactPullStatsService   ArtifactPullStatsService
	ArtifactSigningService     ArtifactSigningService
	ReleaseHealthService       ReleaseHealthService
	BuildService               BuildService
	BuildQueueService          BuildQueueService
	BuildAdapterService        BuildAdapterService
	BuildLogService            BuildLogService
	BuildVariableService       BuildVariableService
	DashboardService           DashboardService
	AuthorizationService       AuthorizationService
	RoleService                RoleService
	CodeSourceService          CodeSourceService
	WebhookService             WebhookService
	EnvironmentService         EnvironmentService
	AuthService                ConsoleAuthService
	LocalAuthService           LocalAuthService
	FeishuAuthService          FeishuAuthService
	FeishuContactService       FeishuContactService
	TenantService              TenantService
	SetupService               SetupService
	ModuleService              ModuleService
	ReleaseService             ReleaseService
	ReleaseChannelService      ReleaseChannelService
	NotificationService        NotificationService
	StorageService             StorageService
	TestPlanService            TestPlanService
	AuditService               AuditService
	Postgres                   *pgxpool.Pool
}

// AuditService 记录和查询审计日志，实现见 service.AuditService。
type AuditService interface {
	Record(ctx context.Context, log domain.AuditLog)
	ListAuditLogs(ctx context.Context, filters domain.AuditLogFilters) ([]domain.AuditLog, int, error)
	GetAuditLog(ctx context.Context, id int64) (domain.AuditLog, error)
}

type ApplicationService interface {
	CheckApplicationDelete(ctx context.Context, slug string) (domain.ApplicationDeleteCheck, error)
	CreateApplication(ctx context.Context, input domain.ApplicationInput) (domain.ApplicationDetail, error)
	DeleteApplication(ctx context.Context, slug string) error
	GetApplicationDetail(ctx context.Context, slug string) (domain.ApplicationDetail, error)
	GetApplicationOptions(ctx context.Context) (domain.ApplicationOptions, error)
	ListApplications(ctx context.Context, filters domain.ApplicationListFilters) ([]domain.Application, domain.ApplicationSummary, error)
	UpdateApplication(ctx context.Context, slug string, input domain.ApplicationInput) (domain.ApplicationDetail, error)
	UpdateApplicationStatus(ctx context.Context, slug string, status domain.ApplicationStatus) (domain.ApplicationDetail, error)
}

type AuthorizationService interface {
	Authorize(ctx context.Context, userID string, permission domain.Permission, resource domain.AuthorizationResource) error
}

// RoleService 管理角色、授权和角色申请，实现见 service.RoleService，规则见 docs/permissions.md。
type RoleService interface {
	ListRoles(ctx context.Context) ([]domain.Role, error)
	CreateRole(ctx context.Context, actorUserID string, input domain.RoleInput) (domain.Role, error)
	UpdateRole(ctx context.Context, actorUserID string, key string, input domain.RoleInput) (domain.Role, error)
	DeleteRole(ctx context.Context, actorUserID string, key string) error
	ListRoleBindings(ctx context.Context, filters domain.RoleBindingFilters) ([]domain.RoleBinding, error)
	GrantRole(ctx context.Context, actorUserID string, input domain.RoleBindingInput) (domain.RoleBinding, error)
	RevokeRoleBinding(ctx context.Context, actorUserID string, id string) error
	CreateRoleRequest(ctx context.Context, requesterUserID string, input domain.RoleRequestInput) (domain.RoleRequest, error)
	ListRoleRequests(ctx context.Context, actorUserID string, view domain.RoleRequestView, status domain.RoleRequestStatus) ([]domain.RoleRequest, error)
	ApproveRoleRequest(ctx context.Context, actorUserID string, id string, input domain.RoleReviewInput) (domain.RoleRequest, error)
	RejectRoleRequest(ctx context.Context, actorUserID string, id string, input domain.RoleReviewInput) (domain.RoleRequest, error)
	CancelRoleRequest(ctx context.Context, actorUserID string, id string) (domain.RoleRequest, error)
}

type ArtifactService interface {
	DownloadArtifactFile(ctx context.Context, input domain.ArtifactDownloadInput) (domain.ArtifactObject, error)
	GetApplicationManifest(ctx context.Context, input domain.ArtifactManifestInput) (domain.ArtifactApplicationManifest, error)
}

type ArtifactAccessTokenService interface {
	CreateArtifactAccessToken(ctx context.Context, input domain.ArtifactAccessTokenCreateInput) (domain.ArtifactAccessTokenCreateResult, error)
	DeleteArtifactAccessToken(ctx context.Context, id string) error
	GenerateArtifactAccessToken(ctx context.Context) (domain.ArtifactAccessTokenGenerateResult, error)
	ListArtifactAccessTokens(ctx context.Context) ([]domain.ArtifactAccessToken, error)
	UpdateArtifactAccessToken(ctx context.Context, id string, input domain.ArtifactAccessTokenUpdateInput) (domain.ArtifactAccessToken, error)
	ValidateArtifactAccessToken(ctx context.Context, token string) (domain.ArtifactAccessTokenValidationResult, error)
}

type BuildService interface {
	CancelBuildRecord(ctx context.Context, id string, actorName string) (domain.BuildRecord, error)
	CreateBuildRecord(ctx context.Context, input domain.BuildRecordInput) (domain.BuildRecord, error)
	GetBuildRecord(ctx context.Context, id string) (domain.BuildRecord, error)
	ListBuildRecords(ctx context.Context, filters domain.BuildRecordFilters) ([]domain.BuildRecord, domain.BuildRecordSummary, error)
	RetryBuildRecord(ctx context.Context, id string, actorUserID string) (domain.BuildRecord, error)
}

type BuildQueueService interface {
	GetBuildQueueStats(ctx context.Context) (domain.BuildQueueStats, error)
}

type DashboardService interface {
	GetDashboardSnapshot(ctx context.Context) (domain.DashboardSnapshot, error)
}

type ArtifactPullStatsService interface {
	ListArtifactPullStats(ctx context.Context, filters domain.ArtifactPullStatsFilters) ([]domain.ArtifactPullStatsRow, time.Time, time.Time, error)
}

type ReleaseService interface {
	CreateRelease(ctx context.Context, input domain.ReleaseCreateInput) (domain.ReleaseRecord, domain.ReleaseRoute, error)
	ListReleases(ctx context.Context, filters domain.ReleaseRecordFilters) ([]domain.ReleaseRecord, domain.ReleaseRecordSummary, error)
	ResolveReleaseRoute(ctx context.Context, input domain.ReleaseResolveInput) (domain.ReleaseRoute, error)
	UpdateReleaseGrayPercentage(ctx context.Context, input domain.ReleaseGrayPercentageUpdateInput) (domain.ReleaseRecord, domain.ReleaseRoute, error)
	DeactivateRelease(ctx context.Context, input domain.ReleaseDeactivateInput) (domain.ReleaseRecord, domain.ReleaseRoute, error)
	RollbackRelease(ctx context.Context, input domain.ReleaseRollbackInput) (domain.ReleaseRecord, domain.ReleaseRoute, error)
	ListReleaseEvents(ctx context.Context, releaseID string) ([]domain.ReleaseEvent, error)
	AdvanceReleaseRollout(ctx context.Context, releaseID string, actorUserID string) (domain.ReleaseRecord, error)
	PauseReleaseRollout(ctx context.Context, releaseID string, actorUserID string) (domain.ReleaseRecord, error)
	ResumeReleaseRollout(ctx context.Context, releaseID string, actorUserID string) (domain.ReleaseRecord, error)
}

type TestPlanService interface {
	ListTestPlans(ctx context.Context, filters domain.TestPlanFilters) ([]domain.TestPlan, int, error)
	GetTestPlan(ctx context.Context, id string) (domain.TestPlan, error)
	GetTestPlanDetail(ctx context.Context, id string) (domain.TestPlanDetail, error)
	CreateTestPlan(ctx context.Context, input domain.TestPlanCreateInput) (domain.TestPlanMutationResult, error)
	UpdateTestPlan(ctx context.Context, id string, input domain.TestPlanUpdateInput) (domain.TestPlanDetail, error)
	CloseTestPlan(ctx context.Context, id string, actorUserID string) (domain.TestPlanDetail, error)
	ExtendTestPlan(ctx context.Context, id string, input domain.TestPlanExtendInput) (domain.TestPlanDetail, error)
	SetTestPlanItem(ctx context.Context, id string, item domain.TestPlanItemInput, resolveConflicts bool, actorUserID string) (domain.TestPlanMutationResult, error)
	DeleteTestPlanItem(ctx context.Context, id string, moduleID string, actorUserID string) (domain.TestPlanDetail, error)
	AddTestPlanMembers(ctx context.Context, id string, members []domain.TestPlanMemberInput, resolveConflicts bool, actorUserID string) (domain.TestPlanMutationResult, error)
	RemoveTestPlanMember(ctx context.Context, id string, userID string, actorUserID string) (domain.TestPlanDetail, error)
	JoinTestPlan(ctx context.Context, id string, ownerUserID string, userIDs []string, resolveConflicts bool) (domain.TestPlanMutationResult, error)
	LeaveTestPlan(ctx context.Context, id string, ownerUserID string, userIDs []string) (domain.TestPlanDetail, error)
	ListTestAccounts(ctx context.Context, ownerUserID string, environment string) ([]domain.TestAccount, error)
	UpsertTestAccount(ctx context.Context, input domain.TestAccountInput) (domain.TestAccount, error)
	DeleteTestAccount(ctx context.Context, ownerUserID string, environment string, userID string) error
}

type EnvironmentService interface {
	CreateEnvironment(ctx context.Context, input domain.EnvironmentInput) (domain.Environment, error)
	GetEnvironmentDetail(ctx context.Context, code string) (domain.Environment, error)
	ListEnvironments(ctx context.Context) ([]domain.Environment, error)
	ReorderEnvironments(ctx context.Context, codes []string) ([]domain.Environment, error)
	UpdateEnvironment(ctx context.Context, code string, input domain.EnvironmentInput) (domain.Environment, error)
}

type CodeSourceService interface {
	CompleteAppManifest(ctx context.Context, code string) (domain.CodeSourceInstallURL, error)
	CompleteInstallation(ctx context.Context, userID string, installationID int64, setupAction string) (domain.CodeSourceConnection, error)
	GetAppManifest(ctx context.Context) (domain.CodeSourceAppManifest, error)
	GetInstallURL(ctx context.Context) (domain.CodeSourceInstallURL, error)
	ListCodeSources(ctx context.Context) ([]domain.CodeSourceApp, error)

	CreateConnection(ctx context.Context, input domain.CodeSourceConnectionCreateInput) (domain.CodeSourceConnection, error)
	DeleteConnection(ctx context.Context, id string) error
	GetConnection(ctx context.Context, id string) (domain.CodeSourceConnection, error)
	GetConnectionWebhook(ctx context.Context, id string) (domain.CodeSourceConnectionWebhook, error)
	ListConnections(ctx context.Context, filters domain.CodeSourceConnectionFilters) ([]domain.CodeSourceConnection, error)
	SearchRepositories(ctx context.Context, connectionID string, input domain.RepositorySearchInput) (domain.RepositoryPage, error)
	UpdateConnection(ctx context.Context, id string, input domain.CodeSourceConnectionUpdateInput) (domain.CodeSourceConnection, error)
	VerifyConnection(ctx context.Context, id string) (domain.CodeSourceConnection, error)
}

type WebhookService interface {
	HandleWebhook(ctx context.Context, req domain.WebhookRequest) (domain.WebhookResult, error)
}

type ModuleService interface {
	CreateModule(ctx context.Context, input domain.ModuleInput) (domain.Module, error)
	DeleteModule(ctx context.Context, id string) error
	GetModule(ctx context.Context, id string) (domain.Module, error)
	ListModules(ctx context.Context, filters domain.ModuleListFilters) ([]domain.Module, domain.ModuleSummary, error)
	SearchBranches(ctx context.Context, id string, query string) ([]string, error)
	LatestBranchCommit(ctx context.Context, id string, branch string) (domain.BranchCommit, error)
	CompareCommits(ctx context.Context, id string, from string, to string) (domain.CommitComparison, error)
	UpdateModule(ctx context.Context, id string, input domain.ModuleInput) (domain.Module, error)
}

type ConsoleAuthService interface {
	GetSession(ctx context.Context, sessionToken string) (domain.ConsoleSession, error)
	SwitchTenant(ctx context.Context, sessionToken string, tenantID string) (domain.ConsoleSession, error)
	Logout(ctx context.Context, sessionToken string) error
}

type LocalAuthService interface {
	Login(ctx context.Context, tenantID string, username string, password string) (domain.ConsoleSession, error)
	UpdateAccount(ctx context.Context, session domain.ConsoleSession, input domain.LocalAccountUpdateInput) (domain.ConsoleSession, error)
}

type FeishuAuthService interface {
	AuthorizationURL(ctx context.Context, tenantID string, redirectURI string, state string) (string, string, error)
	CompleteAuthorization(ctx context.Context, tenantID string, redirectURI string, code string) (domain.ConsoleSession, error)
}

type TenantService interface {
	CreateTenant(ctx context.Context, input domain.TenantInput) (domain.Tenant, error)
	ListLoginTenants(ctx context.Context) ([]domain.LoginTenant, error)
	ListTenants(ctx context.Context) ([]domain.Tenant, error)
	UpdateTenant(ctx context.Context, id string, input domain.TenantInput) (domain.Tenant, error)
}

type SetupService interface {
	Initialize(ctx context.Context, token string, input domain.PlatformSetupInput) (domain.Tenant, error)
	SetupRequired(ctx context.Context) (bool, error)
}

type FeishuContactService interface {
	SearchUsers(ctx context.Context, session domain.ConsoleSession, query string, pageSize int, pageToken string) (domain.FeishuUserSearchPage, error)
	ResolveUser(ctx context.Context, session domain.ConsoleSession, result domain.FeishuUserSearchResult) (domain.User, error)
	SearchLocalUsers(ctx context.Context, query string, limit int) ([]domain.User, error)
}

type StorageService interface {
	CreateStorageConfiguration(ctx context.Context, input domain.StorageConfigurationInput) (domain.StorageConfiguration, error)
	DeleteStorageConfiguration(ctx context.Context, id string) (domain.StorageConfiguration, error)
	GetStorageConfiguration(ctx context.Context, id string) (domain.StorageConfiguration, error)
	ListStorageConfigurations(ctx context.Context, pagination domain.Pagination) ([]domain.StorageConfiguration, int, error)
	TestStorageConfiguration(ctx context.Context, id string, input domain.StorageConfigurationInput) (domain.StorageConfigurationTestResult, error)
	UpdateStorageConfiguration(ctx context.Context, id string, input domain.StorageConfigurationInput) (domain.StorageConfiguration, error)
}

func New(cfg config.Config, deps Dependencies) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true

	e.Use(middleware.Recover())
	e.Use(middleware.RequestID())
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     cfg.HTTP.CORSAllowOrigins,
		AllowHeaders:     cfg.HTTP.CORSAllowHeaders,
		AllowCredentials: cfg.HTTP.CORSAllowCredentials,
	}))
	if cfg.Telemetry.Enabled {
		// 健康检查和指标抓取是定时请求，不记录 span，避免淹没真实接口的耗时数据。
		e.Use(otelecho.Middleware(cfg.Telemetry.ServiceName, otelecho.WithSkipper(func(c echo.Context) bool {
			switch c.Path() {
			case "/healthz", "/readyz", "/metrics":
				return true
			default:
				return false
			}
		})))
		if cfg.Telemetry.HTTPLogsEnabled {
			e.Use(logHTTPExchanges(logglobal.Logger("forge-server/internal/server/http")))
		}
	}
	e.Use(middleware.Logger())
	e.Use(swallowWrittenResponseErrors)

	authService := deps.AuthService
	if authService == nil {
		// 兼容已有 HTTP handler 测试里的组合 fake；生产装配始终显式提供 AuthService。
		if legacy, ok := deps.FeishuAuthService.(ConsoleAuthService); ok {
			authService = legacy
		}
	}

	registerHealthRoutes(e, deps)
	registerMetricsRoutes(e, cfg.HTTP.MetricsToken, deps.BuildQueueService)
	registerOpenAPIRoutes(e)

	api := e.Group("/api/v1")
	api.GET("/ping", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{
			"app":    "forge-server",
			"env":    cfg.App.Env,
			"status": "ok",
		})
	})
	registerAuthRoutes(api, authService, deps.LocalAuthService, deps.FeishuAuthService, deps.TenantService, deps.AuditService, cfg.Auth.CookieSecure)
	registerSetupRoutes(api, deps.SetupService)
	registerArtifactRoutes(api, deps.ArtifactService, deps.ArtifactAccessTokenService, authService, cfg.Auth.CookieSecure)
	registerLaunchReportRoutes(api, deps.ReleaseHealthService, deps.ArtifactAccessTokenService)
	registerWebhookRoutes(api, deps.WebhookService)

	protectedAPI := api.Group("")
	if authService != nil {
		protectedAPI.Use(requireConsoleSession(authService, cfg.Auth.CookieSecure))
	}
	// 必须在注册路由之前挂上：Echo 的分组中间件只作用于之后注册的路由。
	protectedAPI.Use(auditWrites(deps.AuditService))
	registerEnumRoutes(protectedAPI)
	registerArtifactAccessTokenRoutes(protectedAPI, deps.ArtifactAccessTokenService, deps.AuthorizationService)
	registerApplicationRoutes(protectedAPI, deps.ApplicationService, deps.AuthorizationService)
	registerBuildRoutes(protectedAPI, deps.BuildService, deps.AuthorizationService)
	registerBuildLogRoutes(protectedAPI, deps.BuildLogService)
	registerBuildAdapterRoutes(protectedAPI, deps.BuildAdapterService, deps.AuthorizationService)
	registerCodeSourceRoutes(protectedAPI, deps.CodeSourceService, authService, deps.AuthorizationService, cfg.GitHub.InstallRedirectURL, cfg.Auth.CookieSecure)
	registerDashboardRoutes(protectedAPI, deps.DashboardService)
	registerEnvironmentRoutes(protectedAPI, deps.EnvironmentService, deps.AuthorizationService)
	registerTenantRoutes(protectedAPI, deps.TenantService, deps.AuthorizationService)
	registerFeishuContactRoutes(protectedAPI, deps.FeishuContactService)
	registerModuleRoutes(protectedAPI, deps.ModuleService, deps.AuthorizationService)
	registerBuildVariableRoutes(protectedAPI, deps.BuildVariableService, deps.AuthorizationService)
	registerReleaseRoutes(protectedAPI, deps.ReleaseService, deps.AuthorizationService)
	registerReleaseChannelRoutes(protectedAPI, deps.ReleaseChannelService, deps.AuthorizationService)
	registerNotificationRoutes(protectedAPI, deps.NotificationService, deps.AuthorizationService)
	registerArtifactSigningRoutes(protectedAPI, deps.ArtifactSigningService, deps.AuthorizationService)
	registerReleaseHealthRoutes(protectedAPI, deps.ReleaseHealthService, deps.AuthorizationService)
	registerArtifactPullStatsRoutes(protectedAPI, deps.ArtifactPullStatsService)
	registerStorageRoutes(protectedAPI, deps.StorageService, deps.AuthorizationService)
	registerTestPlanRoutes(protectedAPI, deps.TestPlanService, deps.AuthorizationService)
	registerAuditRoutes(protectedAPI, deps.AuditService, deps.AuthorizationService)
	registerRoleRoutes(protectedAPI, deps.RoleService)

	return e
}

func logHTTPExchanges(logger otellog.Logger) echo.MiddlewareFunc {
	dump := middleware.BodyDump(func(c echo.Context, requestBody []byte, responseBody []byte) {
		emitHTTPExchangeLog(logger, c, requestBody, responseBody)
	})

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return dump(func(c echo.Context) error {
			c.Set(httpExchangeStartedAtKey, time.Now())
			return next(c)
		})
	}
}

func emitHTTPExchangeLog(logger otellog.Logger, c echo.Context, requestBody []byte, responseBody []byte) {
	now := time.Now()
	startedAt := now
	if value, ok := c.Get(httpExchangeStartedAtKey).(time.Time); ok {
		startedAt = value
	}

	request := c.Request()
	response := c.Response()
	statusCode := response.Status
	if statusCode == 0 {
		statusCode = http.StatusOK
	}

	record := otellog.Record{}
	record.SetEventName("http.exchange")
	record.SetTimestamp(startedAt)
	record.SetObservedTimestamp(now)
	record.SetSeverity(otellog.SeverityInfo)
	record.SetSeverityText("INFO")
	record.SetBody(otellog.MapValue(
		otellog.Map("request",
			otellog.String("method", request.Method),
			otellog.String("path", request.URL.Path),
			otellog.String("route", c.Path()),
			otellog.String("remoteAddr", request.RemoteAddr),
			otellog.Map("query",
				otellog.String("raw", redactedQuery(c.QueryParams()).Encode()),
				otellog.KeyValue{Key: "params", Value: queryLogValue(redactedQuery(c.QueryParams()))},
			),
			otellog.KeyValue{Key: "headers", Value: headerLogValue(request.Header)},
			otellog.KeyValue{Key: "body", Value: bodyLogValue(requestBody)},
			otellog.Int("bodySize", len(requestBody)),
		),
		otellog.Map("response",
			otellog.Int("statusCode", statusCode),
			otellog.KeyValue{Key: "headers", Value: headerLogValue(response.Header())},
			otellog.KeyValue{Key: "body", Value: bodyLogValue(responseBody)},
			otellog.Int("bodySize", len(responseBody)),
		),
		otellog.Int64("durationMs", now.Sub(startedAt).Milliseconds()),
	))
	record.AddAttributes(
		otellog.String("event.name", "http.exchange"),
		otellog.String("http.request.method", request.Method),
		otellog.String("url.path", request.URL.Path),
		otellog.String("http.route", c.Path()),
		otellog.Int("http.response.status_code", statusCode),
	)

	logger.Emit(request.Context(), record)
}

func bodyLogValue(body []byte) otellog.Value {
	if len(body) == 0 {
		return otellog.Value{}
	}

	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return otellog.StringValue(string(body))
	}

	return anyLogValue(decoded)
}

func anyLogValue(value any) otellog.Value {
	switch typed := value.(type) {
	case nil:
		return otellog.Value{}
	case map[string]any:
		items := make([]otellog.KeyValue, 0, len(typed))
		for key, value := range typed {
			if sensitiveLogKey(key) {
				items = append(items, otellog.String(key, "[REDACTED]"))
				continue
			}
			items = append(items, otellog.KeyValue{Key: key, Value: anyLogValue(value)})
		}
		return otellog.MapValue(items...)
	case []any:
		items := make([]otellog.Value, 0, len(typed))
		for _, value := range typed {
			items = append(items, anyLogValue(value))
		}
		return otellog.SliceValue(items...)
	case string:
		return otellog.StringValue(typed)
	case bool:
		return otellog.BoolValue(typed)
	case json.Number:
		if intValue, err := typed.Int64(); err == nil {
			return otellog.Int64Value(intValue)
		}
		if floatValue, err := typed.Float64(); err == nil {
			return otellog.Float64Value(floatValue)
		}
		return otellog.StringValue(typed.String())
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return otellog.StringValue("")
		}
		return otellog.StringValue(string(data))
	}
}

func headerLogValue(header http.Header) otellog.Value {
	if len(header) == 0 {
		return otellog.MapValue()
	}

	items := make([]otellog.KeyValue, 0, len(header))
	for key, values := range header {
		if sensitiveHeaderKey(key) {
			values = []string{"[REDACTED]"}
		}
		items = append(items, otellog.KeyValue{Key: key, Value: stringSliceLogValue(values)})
	}
	return otellog.MapValue(items...)
}

func redactedQuery(query url.Values) url.Values {
	result := make(url.Values, len(query))
	for key, values := range query {
		if sensitiveQueryKey(key) {
			result[key] = []string{"[REDACTED]"}
			continue
		}
		result[key] = append([]string(nil), values...)
	}
	return result
}

func sensitiveLogKey(key string) bool {
	normalized := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key))
	for _, fragment := range []string{"password", "secret", "token", "credential", "privatekey", "webhook"} {
		if strings.Contains(normalized, fragment) {
			return true
		}
	}
	return false
}

func sensitiveHeaderKey(key string) bool {
	normalized := strings.ToLower(key)
	for _, fragment := range []string{"authorization", "cookie", "token", "secret", "signature"} {
		if strings.Contains(normalized, fragment) {
			return true
		}
	}
	return false
}

func sensitiveQueryKey(key string) bool {
	switch strings.ToLower(key) {
	case "code", "state", "token", "secret", "password", "signature":
		return true
	default:
		return sensitiveLogKey(key)
	}
}

func queryLogValue(query url.Values) otellog.Value {
	if len(query) == 0 {
		return otellog.MapValue()
	}

	items := make([]otellog.KeyValue, 0, len(query))
	for key, values := range query {
		items = append(items, otellog.KeyValue{Key: key, Value: stringSliceLogValue(values)})
	}
	return otellog.MapValue(items...)
}

func stringSliceLogValue(values []string) otellog.Value {
	items := make([]otellog.Value, 0, len(values))
	for _, value := range values {
		items = append(items, otellog.StringValue(value))
	}
	return otellog.SliceValue(items...)
}
