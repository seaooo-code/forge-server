package postgres

import (
	"errors"
	"testing"
	"time"

	"forge-server/internal/domain"
)

// 授权、负责人保护、申请审批、自定义角色删除限制和过期授权，规则见 docs/permissions.md。
func TestIntegrationRoleBindingsAndRequests(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, _ := seedIntegrationModule(t, pool)
	ctx := moduleTenantCtx(t, pool, moduleID)
	tenantID, _ := domain.TenantIDFromContext(ctx)
	roles := NewRoleRepository(pool)
	authz := NewAuthorizationRepository(pool)

	var applicationID, ownerID string
	if err := pool.QueryRow(ctx, `select application_id, owner_user_id from modules where id = $1`, moduleID).Scan(&applicationID, &ownerID); err != nil {
		t.Fatalf("query module: %v", err)
	}
	developerID := ownerID + "-dev"
	if _, err := pool.Exec(ctx, `insert into users (id, tenant_id, name) values ($1, $2, 'dev')`, developerID, tenantID); err != nil {
		t.Fatalf("seed developer: %v", err)
	}
	otherTenant, otherUser := newIntegrationTenant(t, pool)
	_ = otherTenant

	owner, err := roles.UpsertRoleBinding(ctx, domain.RoleGrant{TenantID: tenantID, UserID: ownerID, RoleKey: domain.RoleOwner, ApplicationID: applicationID, Source: domain.RoleBindingSourceBootstrap})
	if err != nil || owner.RoleName != "负责人" || owner.RoleScope != domain.RoleScopeApplication || owner.ApplicationSlug == "" {
		t.Fatalf("grant owner: %+v err=%v", owner, err)
	}
	if err := roles.DeleteRoleBinding(ctx, owner.ID); !errors.Is(err, domain.ErrLastOwner) {
		t.Fatalf("expected last owner protected, got %v", err)
	}
	if _, err := roles.UpsertRoleBinding(ctx, domain.RoleGrant{TenantID: tenantID, UserID: otherUser, RoleKey: domain.RoleDeveloper, ApplicationID: applicationID, Source: domain.RoleBindingSourceDirect}); !errors.Is(err, domain.ErrInvalidRoleBindingInput) {
		t.Fatalf("expected user of another tenant rejected, got %v", err)
	}

	// 已过期的授权不参与鉴权。
	past := time.Now().Add(-time.Hour)
	if _, err := roles.UpsertRoleBinding(ctx, domain.RoleGrant{TenantID: tenantID, UserID: developerID, RoleKey: domain.RoleAuditor, ExpiresAt: &past, Source: domain.RoleBindingSourceDirect, GrantedByUserID: ownerID}); err != nil {
		t.Fatalf("grant expired auditor: %v", err)
	}
	active, err := authz.ListActiveRoleBindings(ctx, tenantID, developerID)
	if err != nil || len(active) != 0 {
		t.Fatalf("expected expired binding ignored, got %+v err=%v", active, err)
	}

	// 申请：同一角色只能有一条待审批；通过时在同一个事务里写入授权。
	request, err := roles.CreateRoleRequest(ctx, developerID, domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: applicationID, Reason: "上线", DurationDays: 7})
	if err != nil || request.Status != domain.RoleRequestPending || request.RoleName != "发布" || request.DurationDays != 7 {
		t.Fatalf("create request: %+v err=%v", request, err)
	}
	if _, err := roles.CreateRoleRequest(ctx, developerID, domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: applicationID, Reason: "again"}); !errors.Is(err, domain.ErrRoleRequestConflict) {
		t.Fatalf("expected duplicate pending rejected, got %v", err)
	}
	if _, err := roles.CreateRoleRequest(ctx, developerID, domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: "app-missing", Reason: "x"}); !errors.Is(err, domain.ErrInvalidRoleRequestInput) {
		t.Fatalf("expected unknown application rejected, got %v", err)
	}
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	approved, err := roles.DecideRoleRequest(ctx, domain.RoleRequestDecision{
		RequestID: request.ID, Status: domain.RoleRequestApproved, ReviewerUserID: ownerID, ReviewedAt: time.Now(),
		Grant: &domain.RoleGrant{TenantID: tenantID, UserID: developerID, RoleKey: domain.RoleRelease, ApplicationID: applicationID, ExpiresAt: &expiresAt, Source: domain.RoleBindingSourceRequest, RequestID: request.ID, GrantedByUserID: ownerID},
	})
	if err != nil || approved.Status != domain.RoleRequestApproved || approved.Reviewer == nil || approved.Reviewer.ID != ownerID {
		t.Fatalf("approve: %+v err=%v", approved, err)
	}
	if _, err := roles.DecideRoleRequest(ctx, domain.RoleRequestDecision{RequestID: request.ID, Status: domain.RoleRequestRejected, ReviewedAt: time.Now()}); !errors.Is(err, domain.ErrRoleRequestNotPending) {
		t.Fatalf("expected decided request not pending, got %v", err)
	}
	active, err = authz.ListActiveRoleBindings(ctx, tenantID, developerID)
	if err != nil || len(active) != 1 || active[0].RoleKey != domain.RoleRelease || active[0].ApplicationID != applicationID {
		t.Fatalf("expected release binding from request, got %+v err=%v", active, err)
	}
	pending, err := roles.ListRoleRequests(ctx, domain.RoleRequestFilters{Status: domain.RoleRequestPending})
	if err != nil || len(pending) != 0 {
		t.Fatalf("expected no pending requests, got %+v err=%v", pending, err)
	}

	// 自定义角色：鉴权带上数据库里的权限；有授权时不能删除。
	custom, err := roles.CreateCustomRole(ctx, domain.RoleInput{Name: "模块维护", Scope: domain.RoleScopeApplication, Permissions: []domain.Permission{domain.PermissionModuleUpdate}}, ownerID)
	if err != nil || custom.Key[:5] != "role-" {
		t.Fatalf("create custom role: %+v err=%v", custom, err)
	}
	if _, err := roles.CreateCustomRole(ctx, domain.RoleInput{Name: "模块维护", Scope: domain.RoleScopeTenant, Permissions: []domain.Permission{domain.PermissionAuditView}}, ownerID); !errors.Is(err, domain.ErrRoleNameConflict) {
		t.Fatalf("expected name conflict, got %v", err)
	}
	binding, err := roles.UpsertRoleBinding(ctx, domain.RoleGrant{TenantID: tenantID, UserID: developerID, RoleKey: custom.Key, ApplicationID: applicationID, Source: domain.RoleBindingSourceDirect})
	if err != nil || binding.RoleName != "模块维护" {
		t.Fatalf("grant custom: %+v err=%v", binding, err)
	}
	active, err = authz.ListActiveRoleBindings(ctx, tenantID, developerID)
	if err != nil || len(active) != 2 || !active[1].IsCustom || len(active[1].CustomPermissions) != 1 {
		t.Fatalf("expected custom binding with permissions, got %+v err=%v", active, err)
	}
	if err := roles.DeleteCustomRole(ctx, custom.Key); !errors.Is(err, domain.ErrRoleInUse) {
		t.Fatalf("expected role in use, got %v", err)
	}
	if err := roles.DeleteRoleBinding(ctx, binding.ID); err != nil {
		t.Fatalf("revoke custom: %v", err)
	}
	if err := roles.DeleteCustomRole(ctx, custom.Key); err != nil {
		t.Fatalf("delete custom role: %v", err)
	}

	members, err := roles.ListRoleBindings(ctx, domain.RoleBindingFilters{ApplicationID: applicationID})
	if err != nil || len(members) != 2 {
		t.Fatalf("expected owner and release bindings, got %+v err=%v", members, err)
	}
	tenantBindings, err := roles.ListRoleBindings(ctx, domain.RoleBindingFilters{})
	if err != nil || len(tenantBindings) != 1 || tenantBindings[0].GrantedBy == nil {
		t.Fatalf("expected one expired tenant binding, got %+v err=%v", tenantBindings, err)
	}
}

// 受保护环境标记随构建、发布的资源解析一起返回。
func TestIntegrationResolveBuildEnvironmentProtection(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, environment := seedIntegrationModule(t, pool)
	ctx := moduleTenantCtx(t, pool, moduleID)
	builds := NewBuildRepository(pool, integrationSecrets(t))
	record, err := builds.CreateBuildRecord(ctx, domain.BuildRecordInput{ModuleID: moduleID, Environment: environment, TriggerType: domain.BuildTriggerTypeManual})
	if err != nil {
		t.Fatalf("create build: %v", err)
	}
	authz := NewAuthorizationRepository(pool)
	resolved, err := authz.ResolveBuild(ctx, record.ID)
	if err != nil || !resolved.EnvironmentProtected || resolved.ApplicationID == "" {
		t.Fatalf("expected protected by default, got %+v err=%v", resolved, err)
	}
	if _, err := pool.Exec(ctx, `update environments set protected = false where code = $1`, environment); err != nil {
		t.Fatal(err)
	}
	if resolved, err = authz.ResolveBuild(ctx, record.ID); err != nil || resolved.EnvironmentProtected {
		t.Fatalf("expected unprotected, got %+v err=%v", resolved, err)
	}
	if _, err := authz.ResolveBuild(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrBuildRecordNotFound) {
		t.Fatalf("expected not found for invalid id, got %v", err)
	}
}

// 应用级角色申请提交时，给该应用订阅了 role_request.created 的启用通道各写一条投递，@ 应用负责人；
// 租户级申请没有所属应用，不写投递。
func TestIntegrationRoleRequestNotifications(t *testing.T) {
	pool := newIntegrationPool(t)
	moduleID, _ := seedIntegrationModule(t, pool)
	ctx := moduleTenantCtx(t, pool, moduleID)
	tenantID, _ := domain.TenantIDFromContext(ctx)
	roles := NewRoleRepository(pool)
	notifications := NewNotificationRepository(pool)

	var applicationID, slug, ownerID string
	if err := pool.QueryRow(ctx, `select a.id, a.slug, coalesce(a.owner_user_id, '') from modules m join applications a on a.id = m.application_id where m.id = $1`, moduleID).Scan(&applicationID, &slug, &ownerID); err != nil {
		t.Fatalf("query application: %v", err)
	}
	requesterID := "u-req-" + moduleID
	if _, err := pool.Exec(ctx, `insert into users (id, tenant_id, name) values ($1, $2, '张三')`, requesterID, tenantID); err != nil {
		t.Fatalf("seed requester: %v", err)
	}
	subscribed, err := notifications.CreateNotificationChannel(ctx, slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "审批群", WebhookURL: "enc:hook", WebhookPreview: "…123456",
		Events: []domain.NotificationEvent{domain.NotificationEventRoleRequestCreated}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("create subscribed channel: %v", err)
	}
	if _, err := notifications.CreateNotificationChannel(ctx, slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "发布群", WebhookURL: "enc:hook2", WebhookPreview: "…654321",
		Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	}); err != nil {
		t.Fatalf("create unrelated channel: %v", err)
	}

	request, err := roles.CreateRoleRequest(ctx, requesterID, domain.RoleRequestInput{RoleKey: domain.RoleRelease, ApplicationID: applicationID, Reason: "上线", DurationDays: 7})
	if err != nil {
		t.Fatalf("create application request: %v", err)
	}
	deliveries, err := notifications.ListNotificationDeliveries(ctx, slug, subscribed.ID, 10)
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("expected one delivery on the subscribed channel, got %+v err=%v", deliveries, err)
	}
	delivery := deliveries[0]
	if delivery.EventType != domain.NotificationEventRoleRequestCreated || delivery.RoleRequestID != request.ID || delivery.ReleaseEventID != 0 {
		t.Fatalf("unexpected delivery: %+v", delivery)
	}
	if delivery.Payload["requesterName"] != "张三" || delivery.Payload["roleName"] != "发布" || delivery.Payload["ownerUserId"] != ownerID || delivery.Payload["applicationSlug"] != slug {
		t.Fatalf("unexpected payload: %+v", delivery.Payload)
	}
	var total int
	if err := pool.QueryRow(ctx, `select count(*) from notification_deliveries where role_request_id = $1`, request.ID).Scan(&total); err != nil || total != 1 {
		t.Fatalf("expected only the subscribed channel to get a delivery, got %d err=%v", total, err)
	}

	tenantRequest, err := roles.CreateRoleRequest(ctx, requesterID, domain.RoleRequestInput{RoleKey: domain.RoleAuditor, Reason: "审计"})
	if err != nil {
		t.Fatalf("create tenant request: %v", err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from notification_deliveries where role_request_id = $1`, tenantRequest.ID).Scan(&total); err != nil || total != 0 {
		t.Fatalf("expected no delivery for a tenant-level request, got %d err=%v", total, err)
	}
}
