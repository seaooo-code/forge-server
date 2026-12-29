package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"forge-server/internal/config"
	"forge-server/internal/domain"
	feishuinfra "forge-server/internal/infra/feishu"
	githubinfra "forge-server/internal/infra/github"
	gitlabinfra "forge-server/internal/infra/gitlab"
	otelinfra "forge-server/internal/infra/otel"
	passwordinfra "forge-server/internal/infra/password"
	"forge-server/internal/infra/postgres"
	s3infra "forge-server/internal/infra/s3"
	"forge-server/internal/infra/secretbox"
	httpserver "forge-server/internal/server/http"
	"forge-server/internal/service"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v4"
)

type App struct {
	cfg    config.Config
	logger *slog.Logger
	// buildLogService 用于后台巡检清理过期的构建日志。
	buildLogService *service.BuildLogService
	// pullStats 在后台定期写入拉包统计，关闭时在断开数据库前写入最后一批。
	pullStats *service.ArtifactPullStatsService
	// releaseHealth 在后台写入启动结果统计并判定发布健康，关闭时在断开数据库前写入最后一批。
	releaseHealth *service.ReleaseHealthService
	// notifications 在后台投递发布健康相关的通知，见 docs/notifications.md。
	notifications *service.NotificationService
	// releaseRollouts 在后台按健康判定推进分阶段放量，见 docs/release-rollouts.md。
	releaseRollouts *service.ReleaseRolloutService
	// audit 记录控制台写操作，并在后台清理过期的审计日志，见 docs/audit-logs.md。
	audit    *service.AuditService
	server   *echo.Echo
	postgres *pgxpool.Pool
	otel     otelinfra.ShutdownFunc
}

const buildLogCleanupInterval = time.Hour

func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	otelShutdown, err := otelinfra.NewTracerProvider(ctx, cfg.Telemetry)
	if err != nil {
		return nil, err
	}
	cleanupOTel := func() {
		_ = otelShutdown(context.Background())
	}

	postgresPool, err := postgres.NewPool(ctx, cfg.Postgres)
	if err != nil {
		cleanupOTel()
		return nil, err
	}

	// 所有加密字段共用一个 secretbox：迁移要用它加密存量明文，仓储和 service 用它加解密。
	secrets, err := secretbox.New(cfg.Security.SecretKey)
	if err != nil {
		postgresPool.Close()
		cleanupOTel()
		return nil, fmt.Errorf("initialize secretbox: %w", err)
	}

	if err := postgres.RunMigrations(ctx, postgresPool, "migrations", secrets); err != nil {
		postgresPool.Close()
		cleanupOTel()
		return nil, fmt.Errorf("run postgres migrations: %w", err)
	}

	environmentRepository := postgres.NewEnvironmentRepository(postgresPool)
	environmentService := service.NewEnvironmentService(environmentRepository)
	applicationRepository := postgres.NewApplicationRepository(postgresPool)
	applicationService := service.NewApplicationService(applicationRepository)
	authorizationRepository := postgres.NewAuthorizationRepository(postgresPool)
	authorizationService := service.NewAuthorizationService(authorizationRepository)
	codeSourceRepository := postgres.NewCodeSourceRepository(postgresPool, secrets)
	buildRepository := postgres.NewBuildRepository(postgresPool, secrets)
	buildTriggerService := newBuildTriggerService(postgresPool, buildRepository, logger)
	codeSourceService, err := newCodeSourceService(cfg, codeSourceRepository, secrets, buildTriggerService)
	if err != nil {
		postgresPool.Close()
		cleanupOTel()
		return nil, err
	}
	buildVariableService := service.NewBuildVariableService(postgres.NewBuildVariableRepository(postgresPool), secrets)
	buildLogService := service.NewBuildLogService(postgres.NewBuildLogRepository(postgresPool))
	moduleRepository := postgres.NewModuleRepository(postgresPool)
	buildAdapterRepository := postgres.NewBuildAdapterRepository(postgresPool)
	moduleService := service.NewModuleService(moduleRepository, codeSourceRepository, cfg.Worker.Dockerfile).
		WithBuildAdapters(buildAdapterRepository).
		WithBranchSearcher(codeSourceService).
		WithBuildVariables(buildVariableService)
	buildAdapterService := service.NewBuildAdapterService(service.BuildAdapterServiceDependencies{
		Modules:    moduleRepository,
		Repository: buildAdapterRepository,
	})
	artifactManifestReader := s3infra.NewManifestReader()
	artifactObjectReader := s3infra.NewObjectReader()
	buildService := service.NewBuildServiceWithManifestReader(buildRepository, artifactManifestReader).WithSucceededHook(buildTriggerService)
	artifactRepository := postgres.NewArtifactRepository(postgresPool, secrets)
	pullStatsService := service.NewArtifactPullStatsService(postgres.NewArtifactPullStatsRepository(postgresPool), logger)
	// 拉包和下载都读产物清单，构建成功后清单不变，按构建缓存在进程内。
	cachedManifestReader := service.NewCachedArtifactManifestReader(artifactManifestReader, service.DefaultArtifactManifestCacheSize)
	artifactService := service.NewArtifactService(artifactRepository, buildRepository, cachedManifestReader, artifactObjectReader).
		WithPullRecorder(pullStatsService).
		WithPatches(postgres.NewArtifactPatchRepository(postgresPool))
	artifactAccessTokenRepository := postgres.NewArtifactAccessTokenRepository(postgresPool)
	artifactAccessTokenService := service.NewArtifactAccessTokenService(artifactAccessTokenRepository)
	releaseRepository := postgres.NewReleaseRepository(postgresPool)
	releaseService := service.NewReleaseService(releaseRepository)
	auditService := service.NewAuditService(postgres.NewAuditRepository(postgresPool), logger)
	releaseHealthService := service.NewReleaseHealthService(postgres.NewReleaseHealthRepository(postgresPool), releaseRepository, logger)
	testPlanService := service.NewTestPlanService(postgres.NewTestPlanRepository(postgresPool))
	storageRepository := postgres.NewStorageRepository(postgresPool, secrets)
	storageService := service.NewStorageService(storageRepository, s3infra.NewTester())
	userRepository := postgres.NewUserRepository(postgresPool)
	feishuClient := feishuinfra.NewClient(cfg.Feishu, cfg.Telemetry.Enabled)
	passwordHasher := passwordinfra.Argon2ID{}
	// 首次初始化原子创建租户、本地管理员和 SuperAdmin；飞书应用是租户的可选身份源配置。
	tenantService := service.NewTenantService(postgres.NewTenantRepository(postgresPool), secrets)
	setupService := service.NewSetupService(postgres.NewSetupRepository(postgresPool), passwordHasher)
	setupToken, err := setupService.Prepare(ctx)
	if err != nil {
		postgresPool.Close()
		cleanupOTel()
		return nil, fmt.Errorf("prepare platform setup: %w", err)
	}
	if setupToken != "" {
		logger.Warn("platform not initialized: open the console and enter this setup token to create the local administrator", "setupToken", setupToken)
	}
	authService := service.NewAuthService(userRepository, authorizationService)
	feishuAuthService := service.NewFeishuAuthService(feishuClient, tenantService, authService)
	authService.RegisterSessionRefresher(domain.IdentityProviderFeishu, feishuAuthService)
	localAuthService, err := service.NewLocalAuthService(userRepository, passwordHasher, authService, cfg.Auth.LocalSessionTTL)
	if err != nil {
		postgresPool.Close()
		cleanupOTel()
		return nil, fmt.Errorf("initialize local auth: %w", err)
	}
	roleService := service.NewRoleService(postgres.NewRoleRepository(postgresPool), authorizationService)
	feishuContactService := service.NewFeishuContactService(feishuClient, userRepository)
	// 通知通道的 Webhook 和签名密钥用 FORGE_SECRET_KEY 加密，投递由 API 进程里的 dispatcher 发送。
	notificationService := service.NewNotificationService(
		postgres.NewNotificationRepository(postgresPool),
		secrets,
		feishuinfra.NewBotSender(),
		cfg.App.ConsoleURL,
		logger,
	)
	dashboardService := service.NewDashboardService(service.DashboardDependencies{
		ApplicationService:         applicationService,
		ModuleService:              moduleService,
		BuildService:               buildService,
		ReleaseService:             releaseService,
		CodeSourceService:          codeSourceService,
		StorageService:             storageService,
		EnvironmentService:         environmentService,
		ArtifactAccessTokenService: artifactAccessTokenService,
	})

	server := httpserver.New(cfg, httpserver.Dependencies{
		ApplicationService:         applicationService,
		ArtifactService:            artifactService,
		ArtifactAccessTokenService: artifactAccessTokenService,
		AuthorizationService:       authorizationService,
		RoleService:                roleService,
		BuildService:               buildService,
		BuildQueueService:          buildService,
		BuildAdapterService:        buildAdapterService,
		BuildLogService:            buildLogService,
		BuildVariableService:       buildVariableService,
		DashboardService:           dashboardService,
		CodeSourceService:          codeSourceService,
		WebhookService:             codeSourceService,
		EnvironmentService:         environmentService,
		AuthService:                authService,
		LocalAuthService:           localAuthService,
		FeishuAuthService:          feishuAuthService,
		FeishuContactService:       feishuContactService,
		TenantService:              tenantService,
		SetupService:               setupService,
		ModuleService:              moduleService,
		ReleaseService:             releaseService,
		ReleaseChannelService:      service.NewReleaseChannelService(postgres.NewReleaseChannelRepository(postgresPool)),
		NotificationService:        notificationService,
		ArtifactSigningService:     service.NewArtifactSigningService(postgres.NewSigningKeyRepository(postgresPool), secrets),
		ReleaseHealthService:       releaseHealthService,
		AuditService:               auditService,
		ArtifactPullStatsService:   pullStatsService,
		StorageService:             storageService,
		TestPlanService:            testPlanService,
		Postgres:                   postgresPool,
	})

	return &App{
		cfg:             cfg,
		logger:          logger,
		buildLogService: buildLogService,
		pullStats:       pullStatsService,
		releaseHealth:   releaseHealthService,
		notifications:   notificationService,
		releaseRollouts: service.NewReleaseRolloutService(releaseRepository, releaseHealthService, logger),
		audit:           auditService,
		server:          server,
		postgres:        postgresPool,
		otel:            otelShutdown,
	}, nil
}

// newCodeSourceService 装配代码源 provider 注册表与 secretbox，API 与 worker 共用同一套实现。
func newCodeSourceService(cfg config.Config, store *postgres.CodeSourceRepository, secrets service.SecretBox, pushHandler service.PushEventHandler) (*service.CodeSourceService, error) {
	githubProvider := githubinfra.NewProvider(githubinfra.NewClient(cfg.GitHub, cfg.Telemetry.Enabled), store)
	return service.NewCodeSourceService(service.CodeSourceServiceDependencies{
		GitHubApp:   githubProvider,
		PushHandler: pushHandler,
		Registry: service.NewCodeSourceProviderRegistry(
			githubProvider,
			gitlabinfra.NewProvider(cfg.Telemetry.Enabled),
		),
		Secrets: secrets,
		Store:   store,
	}), nil
}

// newBuildTriggerService 装配 push 自动构建与构建成功回调，API 与 worker 共用。
// API 进程用它处理 webhook，worker 进程用它在构建成功后更新跟随分支的提测单条目。
func newBuildTriggerService(pool *pgxpool.Pool, buildRepository *postgres.BuildRepository, logger *slog.Logger) *service.BuildTriggerService {
	return service.NewBuildTriggerService(service.BuildTriggerServiceDependencies{
		Builds:    buildRepository,
		Logger:    logger,
		Modules:   postgres.NewModuleRepository(pool),
		TestPlans: postgres.NewTestPlanRepository(pool),
	})
}

func (a *App) Run(ctx context.Context) error {
	errCh := make(chan error, 1)

	// 后台任务按记录处理所有租户的数据，用系统范围；HTTP 请求的租户范围由鉴权中间件设置。
	backgroundCtx := domain.WithSystemScope(ctx)
	if a.buildLogService != nil {
		go a.runBuildLogCleanupLoop(backgroundCtx)
	}
	if a.pullStats != nil {
		go a.pullStats.Run(backgroundCtx)
	}
	if a.releaseHealth != nil {
		go a.releaseHealth.Run(backgroundCtx)
	}
	if a.releaseRollouts != nil {
		go a.releaseRollouts.Run(backgroundCtx)
	}
	if a.audit != nil {
		go a.audit.Run(backgroundCtx)
	}
	if a.notifications != nil {
		go a.notifications.Run(backgroundCtx)
	}

	go func() {
		a.logger.Info("http server starting", "addr", a.cfg.HTTP.Addr)
		errCh <- a.server.Start(a.cfg.HTTP.Addr)
	}()

	select {
	case <-ctx.Done():
		return a.Shutdown(context.Background())
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// runBuildLogCleanupLoop 按 FORGE_BUILD_LOG_RETENTION 定期删除过期的构建日志分片。
func (a *App) runBuildLogCleanupLoop(ctx context.Context) {
	a.cleanupExpiredBuildLogs(ctx)

	ticker := time.NewTicker(buildLogCleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.cleanupExpiredBuildLogs(ctx)
		}
	}
}

func (a *App) cleanupExpiredBuildLogs(ctx context.Context) {
	cleanupCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	deleted, err := a.buildLogService.DeleteExpiredBuildLogs(cleanupCtx, a.cfg.Worker.LogRetention)
	if err != nil {
		a.logger.Error("delete expired build logs failed", "error", err)
		return
	}
	if deleted > 0 {
		a.logger.Info("expired build logs deleted", "chunks", deleted)
	}
}

func (a *App) Shutdown(ctx context.Context) error {
	shutdownCtx, cancel := context.WithTimeout(ctx, a.cfg.App.ShutdownTimeout)
	defer cancel()

	var shutdownErr error

	if a.server != nil {
		if err := a.server.Shutdown(shutdownCtx); err != nil {
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("shutdown http server: %w", err))
		}
	}

	if a.pullStats != nil {
		if err := a.pullStats.Flush(shutdownCtx); err != nil {
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("flush artifact pull stats: %w", err))
		}
	}

	if a.releaseHealth != nil {
		if err := a.releaseHealth.Flush(shutdownCtx); err != nil {
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("flush release health buckets: %w", err))
		}
	}

	if a.postgres != nil {
		a.postgres.Close()
	}

	if a.otel != nil {
		if err := a.otel(shutdownCtx); err != nil {
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("shutdown opentelemetry: %w", err))
		}
	}

	return shutdownErr
}
