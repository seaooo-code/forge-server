package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NotificationRepository 读写通知通道和投递记录，规则见 docs/notifications.md。
// 通道的 WebhookURL 和 Secret 字段在仓储层是 secretbox 密文，加解密由 service 负责。
type NotificationRepository struct {
	pool *pgxpool.Pool
}

func NewNotificationRepository(pool *pgxpool.Pool) *NotificationRepository {
	return &NotificationRepository{pool: pool}
}

const notificationChannelColumns = `
	c.id, c.tenant_id, c.application_id, c.type, c.name, c.webhook_preview, c.events, c.enabled,
	coalesce(c.created_by_user_id, ''), c.created_at, c.updated_at, c.webhook_encrypted, c.secret_encrypted`

func (r *NotificationRepository) ListNotificationChannels(ctx context.Context, applicationSlug string) ([]domain.NotificationChannel, error) {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		select `+notificationChannelColumns+`
		from notification_channels c
		where c.application_id = $1
		order by c.created_at asc, c.id asc
	`, applicationID)
	if err != nil {
		return nil, fmt.Errorf("query notification channels: %w", err)
	}
	defer rows.Close()

	channels := []domain.NotificationChannel{}
	for rows.Next() {
		channel, err := scanNotificationChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate notification channels: %w", err)
	}
	return channels, nil
}

func (r *NotificationRepository) GetNotificationChannel(ctx context.Context, applicationSlug string, id string) (domain.NotificationChannel, error) {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	channel, err := scanNotificationChannel(r.pool.QueryRow(ctx, `
		select `+notificationChannelColumns+`
		from notification_channels c
		where c.id = $1 and c.application_id = $2
	`, id, applicationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelNotFound
	}
	return channel, err
}

// CreateNotificationChannel 在应用所属租户里创建通道。
func (r *NotificationRepository) CreateNotificationChannel(ctx context.Context, applicationSlug string, channel domain.NotificationChannel) (domain.NotificationChannel, error) {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	id := newPrefixedID("notify")
	if _, err := r.pool.Exec(ctx, `
		insert into notification_channels (
			id, tenant_id, application_id, type, name, webhook_encrypted, webhook_preview,
			secret_encrypted, events, enabled, created_by_user_id
		)
		select $1, a.tenant_id, a.id, $3, $4, $5, $6, $7, $8, $9, nullif($10, '')
		from applications a
		where a.id = $2
	`, id, applicationID, string(channel.Type), channel.Name, channel.WebhookURL, channel.WebhookPreview,
		channel.Secret, notificationEventStrings(channel.Events), channel.Enabled, channel.CreatedByUserID); err != nil {
		if isCheckViolation(err) || isForeignKeyViolation(err) {
			return domain.NotificationChannel{}, domain.ErrInvalidNotificationInput
		}
		return domain.NotificationChannel{}, fmt.Errorf("insert notification channel: %w", err)
	}
	return r.GetNotificationChannel(ctx, applicationSlug, id)
}

// UpdateNotificationChannel 整体写回通道的可编辑字段，调用方先读出原值，再决定 Webhook 和 Secret 是否沿用。
func (r *NotificationRepository) UpdateNotificationChannel(ctx context.Context, applicationSlug string, channel domain.NotificationChannel) (domain.NotificationChannel, error) {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	tag, err := r.pool.Exec(ctx, `
		update notification_channels set
			name = $3,
			webhook_encrypted = $4,
			webhook_preview = $5,
			secret_encrypted = $6,
			events = $7,
			enabled = $8,
			updated_at = now()
		where id = $1 and application_id = $2
	`, channel.ID, applicationID, channel.Name, channel.WebhookURL, channel.WebhookPreview, channel.Secret,
		notificationEventStrings(channel.Events), channel.Enabled)
	if err != nil {
		if isCheckViolation(err) {
			return domain.NotificationChannel{}, domain.ErrInvalidNotificationInput
		}
		return domain.NotificationChannel{}, fmt.Errorf("update notification channel: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelNotFound
	}
	return r.GetNotificationChannel(ctx, applicationSlug, channel.ID)
}

func (r *NotificationRepository) DeleteNotificationChannel(ctx context.Context, applicationSlug string, id string) error {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return err
	}
	tag, err := r.pool.Exec(ctx, `delete from notification_channels where id = $1 and application_id = $2`, id, applicationID)
	if err != nil {
		return fmt.Errorf("delete notification channel: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotificationChannelNotFound
	}
	return nil
}

// ListNotificationDeliveries 返回通道最近的投递记录，按时间倒序。
func (r *NotificationRepository) ListNotificationDeliveries(ctx context.Context, applicationSlug string, channelID string, limit int) ([]domain.NotificationDelivery, error) {
	applicationID, err := applicationIDBySlug(ctx, r.pool, applicationSlug)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		select d.id, d.channel_id, coalesce(d.release_event_id, 0), coalesce(d.role_request_id, ''), d.event_type, d.payload, d.status, d.attempts,
			d.next_attempt_at, d.last_error, d.created_at, d.sent_at
		from notification_deliveries d
		join notification_channels c on c.id = d.channel_id
		where d.channel_id = $1 and c.application_id = $2
		order by d.id desc
		limit $3
	`, channelID, applicationID, limit)
	if err != nil {
		return nil, fmt.Errorf("query notification deliveries: %w", err)
	}
	defer rows.Close()

	deliveries := []domain.NotificationDelivery{}
	for rows.Next() {
		delivery, err := scanNotificationDelivery(rows)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate notification deliveries: %w", err)
	}
	return deliveries, nil
}

// ClaimNotificationDeliveries 领取到期的投递：待发送的，或者租约已过期的 sending。
// 领取时把它标为 sending 并把 next_attempt_at 推到租约结束，多个实例并发领取时用 skip locked 互不重复。
func (r *NotificationRepository) ClaimNotificationDeliveries(ctx context.Context, limit int, lease time.Duration) ([]domain.NotificationDispatchItem, error) {
	rows, err := r.pool.Query(ctx, `
		with claimed as (
			update notification_deliveries d
			set status = 'sending',
				attempts = d.attempts + 1,
				next_attempt_at = now() + make_interval(secs => $2::double precision)
			where d.id in (
				select id
				from notification_deliveries
				where status in ('pending', 'sending') and next_attempt_at <= now()
				order by next_attempt_at asc, id asc
				limit $1
				for update skip locked
			)
			returning d.*
		)
		select cl.id, cl.channel_id, coalesce(cl.release_event_id, 0), coalesce(cl.role_request_id, ''), cl.event_type, cl.payload, cl.status, cl.attempts,
			cl.next_attempt_at, cl.last_error, cl.created_at, cl.sent_at,
			c.id, c.tenant_id, c.application_id, c.type, c.name, c.webhook_preview, c.events, c.enabled,
			coalesce(c.created_by_user_id, ''), c.created_at, c.updated_at, c.webhook_encrypted, c.secret_encrypted
		from claimed cl
		join notification_channels c on c.id = cl.channel_id
		order by cl.id asc
	`, limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claim notification deliveries: %w", err)
	}
	defer rows.Close()

	items := []domain.NotificationDispatchItem{}
	for rows.Next() {
		var item domain.NotificationDispatchItem
		var payload []byte
		var eventType string
		var status string
		var channelType string
		var events []string
		var sentAt *time.Time
		if err := rows.Scan(
			&item.Delivery.ID, &item.Delivery.ChannelID, &item.Delivery.ReleaseEventID, &item.Delivery.RoleRequestID, &eventType, &payload, &status,
			&item.Delivery.Attempts, &item.Delivery.NextAttemptAt, &item.Delivery.LastError, &item.Delivery.CreatedAt, &sentAt,
			&item.Channel.ID, &item.Channel.TenantID, &item.Channel.ApplicationID, &channelType, &item.Channel.Name,
			&item.Channel.WebhookPreview, &events, &item.Channel.Enabled, &item.Channel.CreatedByUserID,
			&item.Channel.CreatedAt, &item.Channel.UpdatedAt, &item.Channel.WebhookURL, &item.Channel.Secret,
		); err != nil {
			return nil, fmt.Errorf("scan claimed notification delivery: %w", err)
		}
		if err := decodeNotificationDelivery(&item.Delivery, payload, eventType, status, sentAt); err != nil {
			return nil, err
		}
		item.Channel.Type = domain.NotificationChannelType(channelType)
		item.Channel.Events = notificationEventsFromStrings(events)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed notification deliveries: %w", err)
	}
	return items, nil
}

// 下面三个标记函数都带领取时的 attempts 做归属校验：领取会把 attempts 加 1，
// 租约过期后被别的实例重新领取，attempts 就变了，旧实例的写回不再生效，返回 ErrNotificationLeaseLost。

// MarkNotificationDeliverySent 标记投递成功。
func (r *NotificationRepository) MarkNotificationDeliverySent(ctx context.Context, id int64, attempts int) error {
	return r.markClaimedDelivery(ctx, "sent", `
		update notification_deliveries
		set status = 'sent', sent_at = now(), last_error = ''
		where id = $1 and attempts = $2 and status = 'sending'
	`, id, attempts)
}

// MarkNotificationDeliveryRetry 标记投递失败，等待下一次尝试。
func (r *NotificationRepository) MarkNotificationDeliveryRetry(ctx context.Context, id int64, attempts int, nextAttemptAt time.Time, lastError string) error {
	return r.markClaimedDelivery(ctx, "retry", `
		update notification_deliveries
		set status = 'pending', next_attempt_at = $3, last_error = $4
		where id = $1 and attempts = $2 and status = 'sending'
	`, id, attempts, nextAttemptAt, lastError)
}

// MarkNotificationDeliveryFailed 标记投递最终失败，不再尝试。
func (r *NotificationRepository) MarkNotificationDeliveryFailed(ctx context.Context, id int64, attempts int, lastError string) error {
	return r.markClaimedDelivery(ctx, "failed", `
		update notification_deliveries
		set status = 'failed', last_error = $3
		where id = $1 and attempts = $2 and status = 'sending'
	`, id, attempts, lastError)
}

func (r *NotificationRepository) markClaimedDelivery(ctx context.Context, action string, sql string, args ...any) error {
	tag, err := r.pool.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("mark notification delivery %s: %w", action, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotificationLeaseLost
	}
	return nil
}

// FeishuOpenIDForUser 返回用户在租户飞书应用下的 open_id。open_id 按应用隔离，所以只取租户登录应用下的身份。
// 没有身份时返回空字符串，消息里就只显示名字不 @。
func (r *NotificationRepository) FeishuOpenIDForUser(ctx context.Context, tenantID string, userID string) (string, error) {
	var openID string
	err := r.pool.QueryRow(ctx, `
		select i.subject
		from user_identities i
		join tenant_feishu_apps f on f.app_id = i.issuer and f.tenant_id = $1
		where i.provider = 'feishu' and i.user_id = $2
		limit 1
	`, tenantID, userID).Scan(&openID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("query feishu open id: %w", err)
	}
	return openID, nil
}

// enqueueReleaseNotificationsSafely 在发布事件所在事务的 savepoint 里写投递记录。
// 写入失败只回滚到 savepoint，事件和停用照常提交；返回的错误由调用方在提交后包成 ErrNotificationEnqueueFailed。
// 通知是次要功能，不能因为它让自动停用失败：停用失败后下一次判定会看到状态已是 unhealthy，不会再重试停用。
func enqueueReleaseNotificationsSafely(ctx context.Context, tx pgx.Tx, releaseID string, releaseEventID int64, kind domain.ReleaseEventKind, detail map[string]any) error {
	event, ok := notificationEventForRelease(kind, detail)
	if !ok {
		return nil
	}
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin notification savepoint: %w", err)
	}
	if err := enqueueReleaseNotifications(ctx, savepoint, releaseID, releaseEventID, event, detail); err != nil {
		_ = savepoint.Rollback(ctx)
		return err
	}
	if err := savepoint.Commit(ctx); err != nil {
		return fmt.Errorf("release notification savepoint: %w", err)
	}
	return nil
}

// enqueueReleaseNotifications 为订阅了该事件的启用中通道插入投递记录。
// 快照里带上发布、模块、环境、构建等上下文，发送时不再回查发布记录。
func enqueueReleaseNotifications(ctx context.Context, tx pgx.Tx, releaseID string, releaseEventID int64, event domain.NotificationEvent, detail map[string]any) error {
	var (
		applicationID, applicationSlug, applicationName string
		moduleID, moduleName, ownerUserID, tenantID     string
		environmentCode, environmentName, channel       string
		releaseType, runtimeVersion                     string
		buildNumber                                     int64
	)
	err := tx.QueryRow(ctx, `
		select a.id, a.slug, a.name, m.id, m.name, m.owner_user_id, m.tenant_id,
			e.code, e.name, rr.channel, rr.release_type, route.runtime_version, coalesce(br.number, 0)
		from release_records rr
		join modules m on m.id = rr.module_id
		join applications a on a.id = m.application_id
		join environments e on e.id = rr.environment_id
		join release_routes route on route.release_id = rr.id
		left join build_records br on br.id = rr.build_record_id
		where rr.id = $1
		limit 1
	`, releaseID).Scan(&applicationID, &applicationSlug, &applicationName, &moduleID, &moduleName, &ownerUserID, &tenantID,
		&environmentCode, &environmentName, &channel, &releaseType, &runtimeVersion, &buildNumber)
	if err != nil {
		return fmt.Errorf("query release for notification: %w", err)
	}

	payload := map[string]any{
		"applicationId":   applicationID,
		"applicationName": applicationName,
		"applicationSlug": applicationSlug,
		"moduleId":        moduleID,
		"moduleName":      moduleName,
		"ownerUserId":     ownerUserID,
		"environment":     environmentCode,
		"environmentName": environmentName,
		"channel":         channel,
		"releaseId":       releaseID,
		"releaseType":     releaseType,
		"runtimeVersion":  runtimeVersion,
		"buildNumber":     buildNumber,
	}
	for key, value := range detail {
		payload[key] = value
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode notification payload: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		insert into notification_deliveries (channel_id, release_event_id, event_type, payload, status, next_attempt_at)
		select c.id, $1, $2, $3, 'pending', now()
		from notification_channels c
		where c.application_id = $4 and c.enabled and $2::text = any(c.events)
		on conflict (channel_id, release_event_id) do nothing
	`, releaseEventID, string(event), raw, applicationID); err != nil {
		return fmt.Errorf("enqueue notification deliveries: %w", err)
	}
	return nil
}

// notificationEventForRelease 把发布事件映射成可订阅的通知事件。第一期只有健康不健康和自动停用。
func notificationEventForRelease(kind domain.ReleaseEventKind, detail map[string]any) (domain.NotificationEvent, bool) {
	switch kind {
	case domain.ReleaseEventHealthUnhealthy:
		return domain.NotificationEventHealthUnhealthy, true
	case domain.ReleaseEventDeactivated:
		if auto, ok := detail["auto"].(bool); ok && auto {
			return domain.NotificationEventReleaseAutoDeactivated, true
		}
	}
	return "", false
}

func notificationEventStrings(events []domain.NotificationEvent) []string {
	values := make([]string, 0, len(events))
	for _, event := range events {
		values = append(values, string(event))
	}
	return values
}

func notificationEventsFromStrings(values []string) []domain.NotificationEvent {
	events := make([]domain.NotificationEvent, 0, len(values))
	for _, value := range values {
		events = append(events, domain.NotificationEvent(value))
	}
	return events
}

func scanNotificationChannel(row pgx.Row) (domain.NotificationChannel, error) {
	var channel domain.NotificationChannel
	var channelType string
	var events []string
	if err := row.Scan(
		&channel.ID, &channel.TenantID, &channel.ApplicationID, &channelType, &channel.Name, &channel.WebhookPreview,
		&events, &channel.Enabled, &channel.CreatedByUserID, &channel.CreatedAt, &channel.UpdatedAt,
		&channel.WebhookURL, &channel.Secret,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.NotificationChannel{}, domain.ErrNotificationChannelNotFound
		}
		return domain.NotificationChannel{}, fmt.Errorf("scan notification channel: %w", err)
	}
	channel.Type = domain.NotificationChannelType(channelType)
	channel.Events = notificationEventsFromStrings(events)
	return channel, nil
}

func scanNotificationDelivery(row pgx.Row) (domain.NotificationDelivery, error) {
	var delivery domain.NotificationDelivery
	var eventType, status string
	var payload []byte
	var sentAt *time.Time
	if err := row.Scan(
		&delivery.ID, &delivery.ChannelID, &delivery.ReleaseEventID, &delivery.RoleRequestID, &eventType, &payload, &status,
		&delivery.Attempts, &delivery.NextAttemptAt, &delivery.LastError, &delivery.CreatedAt, &sentAt,
	); err != nil {
		return domain.NotificationDelivery{}, fmt.Errorf("scan notification delivery: %w", err)
	}
	if err := decodeNotificationDelivery(&delivery, payload, eventType, status, sentAt); err != nil {
		return domain.NotificationDelivery{}, err
	}
	return delivery, nil
}

func decodeNotificationDelivery(delivery *domain.NotificationDelivery, payload []byte, eventType string, status string, sentAt *time.Time) error {
	if err := json.Unmarshal(payload, &delivery.Payload); err != nil {
		return fmt.Errorf("decode notification payload: %w", err)
	}
	delivery.EventType = domain.NotificationEvent(eventType)
	delivery.Status = domain.NotificationDeliveryStatus(status)
	delivery.SentAt = sentAt
	return nil
}
