package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"forge-server/internal/domain"
)

// 发布健康事件和自动停用在同一事务里为订阅的启用通道写入投递记录，禁用的通道不写，领取后带租约，写回校验租约归属。
func TestIntegrationNotificationEnqueuedWithReleaseEvents(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	var tenantID string
	if err := f.pool.QueryRow(ctx, `select tenant_id from applications where slug = $1`, f.slug).Scan(&tenantID); err != nil {
		t.Fatalf("query tenant: %v", err)
	}
	tenantCtx := domain.WithTenant(context.Background(), tenantID)
	notifications := NewNotificationRepository(f.pool)

	events := []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy, domain.NotificationEventReleaseAutoDeactivated}
	enabled, err := notifications.CreateNotificationChannel(tenantCtx, f.slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "发布群", WebhookURL: "enc:hook", WebhookPreview: "…123456",
		Secret: "enc:secret", Events: events, Enabled: true, CreatedByUserID: f.userID,
	})
	if err != nil {
		t.Fatalf("create enabled channel: %v", err)
	}
	disabled, err := notifications.CreateNotificationChannel(tenantCtx, f.slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "停用的群", WebhookURL: "enc:hook2", WebhookPreview: "…654321",
		Events: events, Enabled: false, CreatedByUserID: f.userID,
	})
	if err != nil {
		t.Fatalf("create disabled channel: %v", err)
	}

	buildID, _ := f.build(t, f.feature, "main", "rt-1")
	gray := f.mustRelease(t, buildID, "", 10)
	health := NewReleaseHealthRepository(f.pool)
	if err := health.RecordReleaseHealthEvent(ctx, gray.ID, domain.ReleaseEventHealthUnhealthy, map[string]any{
		"failureRate": 0.25, "launchedUsers": 15, "failedUsers": 5, "maxFailureRate": 0.05,
	}); err != nil {
		t.Fatalf("record unhealthy event: %v", err)
	}
	if _, _, err := NewReleaseRepository(f.pool).DeactivateRelease(ctx, domain.ReleaseDeactivateInput{
		ID: gray.ID, Reason: "健康判定自动停用", ActorUserID: f.userID,
		Detail: map[string]any{"auto": true, "failureRate": 0.25},
	}); err != nil {
		t.Fatalf("auto deactivate: %v", err)
	}

	deliveries, err := notifications.ListNotificationDeliveries(tenantCtx, f.slug, enabled.ID, 20)
	if err != nil {
		t.Fatalf("list deliveries: %v", err)
	}
	if len(deliveries) != 2 {
		t.Fatalf("expected one delivery per event for the enabled channel, got %d", len(deliveries))
	}
	disabledDeliveries, err := notifications.ListNotificationDeliveries(tenantCtx, f.slug, disabled.ID, 20)
	if err != nil || len(disabledDeliveries) != 0 {
		t.Fatalf("disabled channel must get no deliveries, got %d err=%v", len(disabledDeliveries), err)
	}
	for _, delivery := range deliveries {
		if delivery.Status != domain.NotificationDeliveryPending || delivery.Payload["applicationSlug"] != f.slug || delivery.Payload["releaseId"] != gray.ID {
			t.Fatalf("unexpected delivery snapshot: %+v", delivery)
		}
	}

	items, err := notifications.ClaimNotificationDeliveries(ctx, 10, time.Minute)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	// 测试库共享，只看本测试通道的投递。
	var claimed []domain.NotificationDispatchItem
	for _, item := range items {
		if item.Channel.ID == enabled.ID {
			claimed = append(claimed, item)
			if item.Channel.WebhookURL != "enc:hook" || item.Channel.Secret != "enc:secret" || item.Delivery.Attempts != 1 {
				t.Fatalf("claim should return the encrypted channel config and bump attempts, got %+v", item)
			}
		}
	}
	if len(claimed) != 2 {
		t.Fatalf("expected both deliveries claimed, got %d", len(claimed))
	}
	again, err := notifications.ClaimNotificationDeliveries(ctx, 10, time.Minute)
	if err != nil || len(again) != 0 {
		t.Fatalf("claimed deliveries must not be claimed again while the lease holds, got %d err=%v", len(again), err)
	}

	first, second := claimed[0].Delivery, claimed[1].Delivery
	if err := notifications.MarkNotificationDeliverySent(ctx, first.ID, first.Attempts); err != nil {
		t.Fatalf("mark sent: %v", err)
	}
	// 已经写回过的投递不再处于 sending，重复写回无效。
	if err := notifications.MarkNotificationDeliveryFailed(ctx, first.ID, first.Attempts, "late"); !errors.Is(err, domain.ErrNotificationLeaseLost) {
		t.Fatalf("expected write back after completion to be rejected, got %v", err)
	}

	// 模拟租约过期被另一个实例重新领取：旧的写回作废，新的写回生效。
	if _, err := f.pool.Exec(ctx, `update notification_deliveries set next_attempt_at = now() - interval '1 second' where id = $1`, second.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	reclaimed, err := notifications.ClaimNotificationDeliveries(ctx, 10, time.Minute)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	var retaken domain.NotificationDelivery
	for _, item := range reclaimed {
		if item.Delivery.ID == second.ID {
			retaken = item.Delivery
		}
	}
	if retaken.Attempts != second.Attempts+1 {
		t.Fatalf("expected expired lease to be reclaimed with bumped attempts, got %+v", retaken)
	}
	if err := notifications.MarkNotificationDeliveryRetry(ctx, second.ID, second.Attempts, time.Now().Add(time.Hour), "stale"); !errors.Is(err, domain.ErrNotificationLeaseLost) {
		t.Fatalf("expected stale write back to be rejected, got %v", err)
	}
	if err := notifications.MarkNotificationDeliveryRetry(ctx, retaken.ID, retaken.Attempts, time.Now().Add(time.Hour), "bot webhook code 11232"); err != nil {
		t.Fatalf("mark retry with current attempts: %v", err)
	}
	deliveries, err = notifications.ListNotificationDeliveries(tenantCtx, f.slug, enabled.ID, 20)
	if err != nil {
		t.Fatalf("list deliveries after dispatch: %v", err)
	}
	statuses := map[domain.NotificationDeliveryStatus]int{}
	for _, delivery := range deliveries {
		statuses[delivery.Status]++
	}
	if statuses[domain.NotificationDeliverySent] != 1 || statuses[domain.NotificationDeliveryPending] != 1 {
		t.Fatalf("expected one sent and one retrying delivery, got %v", statuses)
	}
}

// 通道只在本租户的应用下可见：其他租户按 slug 查不到，也改不了。
func TestIntegrationNotificationChannelTenantIsolation(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	var tenantID string
	if err := f.pool.QueryRow(ctx, `select tenant_id from applications where slug = $1`, f.slug).Scan(&tenantID); err != nil {
		t.Fatalf("query tenant: %v", err)
	}
	notifications := NewNotificationRepository(f.pool)
	created, err := notifications.CreateNotificationChannel(domain.WithTenant(context.Background(), tenantID), f.slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "发布群", WebhookURL: "enc:hook", WebhookPreview: "…123456",
		Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	otherTenant := domain.WithTenant(context.Background(), "tnt-someone-else")
	if _, err := notifications.ListNotificationChannels(otherTenant, f.slug); !errors.Is(err, domain.ErrApplicationNotFound) {
		t.Fatalf("expected other tenant to see no application, got %v", err)
	}
	if _, err := notifications.GetNotificationChannel(otherTenant, f.slug, created.ID); !errors.Is(err, domain.ErrApplicationNotFound) {
		t.Fatalf("expected other tenant get rejected, got %v", err)
	}
	if err := notifications.DeleteNotificationChannel(otherTenant, f.slug, created.ID); !errors.Is(err, domain.ErrApplicationNotFound) {
		t.Fatalf("expected other tenant delete rejected, got %v", err)
	}
}

// 通知写不进去时只回滚 savepoint：发布事件照常提交，调用方拿到 ErrNotificationEnqueueFailed。
func TestIntegrationNotificationEnqueueFailureKeepsReleaseEvent(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	var tenantID string
	if err := f.pool.QueryRow(ctx, `select tenant_id from applications where slug = $1`, f.slug).Scan(&tenantID); err != nil {
		t.Fatalf("query tenant: %v", err)
	}
	notifications := NewNotificationRepository(f.pool)
	channel, err := notifications.CreateNotificationChannel(domain.WithTenant(context.Background(), tenantID), f.slug, domain.NotificationChannel{
		Type: domain.NotificationChannelTypeFeishuBot, Name: "发布群", WebhookURL: "enc:hook", WebhookPreview: "…123456",
		Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	buildID, _ := f.build(t, f.feature, "main", "rt-1")
	gray := f.mustRelease(t, buildID, "", 10)
	// 删掉路由后入队查询找不到发布上下文，入队必然失败。
	if _, err := f.pool.Exec(ctx, `delete from release_routes where release_id = $1`, gray.ID); err != nil {
		t.Fatalf("delete route: %v", err)
	}

	err = NewReleaseHealthRepository(f.pool).RecordReleaseHealthEvent(ctx, gray.ID, domain.ReleaseEventHealthUnhealthy, map[string]any{"failureRate": 0.3})
	if !errors.Is(err, domain.ErrNotificationEnqueueFailed) {
		t.Fatalf("expected enqueue failure to be reported, got %v", err)
	}
	var events int
	if err := f.pool.QueryRow(ctx, `select count(*) from release_events where release_id = $1 and kind = 'health_unhealthy'`, gray.ID).Scan(&events); err != nil || events != 1 {
		t.Fatalf("release event must still be committed, got %d err=%v", events, err)
	}
	var deliveries int
	if err := f.pool.QueryRow(ctx, `select count(*) from notification_deliveries where channel_id = $1`, channel.ID).Scan(&deliveries); err != nil || deliveries != 0 {
		t.Fatalf("expected no deliveries after enqueue failure, got %d err=%v", deliveries, err)
	}
}
