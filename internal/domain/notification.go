package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidNotificationInput    = errors.New("invalid notification channel request")
	ErrNotificationChannelNotFound = errors.New("notification channel not found")
	// ErrNotificationEnqueueFailed 表示发布事件（以及随它的停用）已经提交，只是通知投递没写进去。
	// 调用方应记日志后继续，不能因此认为事件或停用失败：通知是次要功能，不能拖垮自动停用。
	ErrNotificationEnqueueFailed = errors.New("notification enqueue failed")
	// ErrNotificationLeaseLost 表示投递的租约已过期并被别的实例重新领取，本次结果不再写回。
	ErrNotificationLeaseLost = errors.New("notification delivery lease lost")
)

// NotificationChannelType 是通知通道的类型。第一期只有飞书群自定义机器人。
type NotificationChannelType string

const NotificationChannelTypeFeishuBot NotificationChannelType = "feishu_bot"

// NotificationEvent 是可以订阅的事件，见 docs/notifications.md。
type NotificationEvent string

const (
	NotificationEventHealthUnhealthy        NotificationEvent = "release.health_unhealthy"
	NotificationEventReleaseAutoDeactivated NotificationEvent = "release.auto_deactivated"
	// NotificationEventRoleRequestCreated：有人申请这个应用的应用级角色，@ 应用负责人去审批。
	NotificationEventRoleRequestCreated NotificationEvent = "role_request.created"
)

// NotificationDeliveryStatus 是投递记录的状态。sending 带租约，租约过期后可以被其他实例重新领取。
type NotificationDeliveryStatus string

const (
	NotificationDeliveryPending NotificationDeliveryStatus = "pending"
	NotificationDeliverySending NotificationDeliveryStatus = "sending"
	NotificationDeliverySent    NotificationDeliveryStatus = "sent"
	NotificationDeliveryFailed  NotificationDeliveryStatus = "failed"
)

const (
	// NotificationMaxAttempts 是投递的最大尝试次数，超过后标为 failed。
	NotificationMaxAttempts = 6
	// NotificationSendTimeout 是单条消息的 HTTP 超时。
	NotificationSendTimeout = 10 * time.Second
	// NotificationLeaseDuration 是 sending 状态的租约时长，进程在发送中途挂掉后，其他实例在这之后可以重新领取。
	// 租约要明显长于「一批条数 × 单条超时」，dispatcher 发送前还会检查剩余租约，不够一次超时就不发，留给下次领取。
	NotificationLeaseDuration   = 2 * time.Minute
	MaxNotificationNameLength   = 64
	MaxNotificationSecretLength = 128
)

// notificationBotURLPattern 只允许飞书群自定义机器人的地址，避免配置成任意地址后被当作出站代理。
var notificationBotURLPattern = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[A-Za-z0-9-]{8,128}$`)

// IsValidFeishuBotWebhookURL 校验飞书群自定义机器人的 Webhook 地址。
func IsValidFeishuBotWebhookURL(value string) bool {
	return notificationBotURLPattern.MatchString(value)
}

// NotificationWebhookPreview 返回 Webhook 地址的末 6 位，供界面识别是哪一个机器人，不足以拼出地址。
func NotificationWebhookPreview(webhookURL string) string {
	trimmed := strings.TrimSpace(webhookURL)
	if len(trimmed) <= 6 {
		return "******"
	}
	return "…" + trimmed[len(trimmed)-6:]
}

// IsValidNotificationEvent 只接受已支持的事件。
func IsValidNotificationEvent(event NotificationEvent) bool {
	switch event {
	case NotificationEventHealthUnhealthy, NotificationEventReleaseAutoDeactivated, NotificationEventRoleRequestCreated:
		return true
	default:
		return false
	}
}

// NotificationChannel 是应用的一个通知通道。WebhookURL 和 Secret 只在服务端内部使用，接口不返回。
type NotificationChannel struct {
	ID              string
	TenantID        string
	ApplicationID   string
	Type            NotificationChannelType
	Name            string
	WebhookPreview  string
	Events          []NotificationEvent
	Enabled         bool
	CreatedByUserID string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	// 以下字段只在 service 与 dispatcher 之间传递，接口和列表不返回。
	WebhookURL string
	Secret     string
}

// NotificationChannelInput 是新建或修改通道的输入。WebhookURL、Secret 为空表示修改时沿用原值。
type NotificationChannelInput struct {
	Name        string
	Type        NotificationChannelType
	WebhookURL  string
	Secret      string
	Events      []NotificationEvent
	Enabled     bool
	ActorUserID string
}

// NotificationDelivery 是一条投递记录，Payload 是事件快照，消息在发送时渲染。
type NotificationDelivery struct {
	ID        int64
	ChannelID string
	// ReleaseEventID 和 RoleRequestID 恰好有一个非零：投递要么来自发布事件，要么来自角色申请。
	ReleaseEventID int64
	RoleRequestID  string
	EventType      NotificationEvent
	Payload        map[string]any
	Status         NotificationDeliveryStatus
	Attempts       int
	NextAttemptAt  time.Time
	LastError      string
	CreatedAt      time.Time
	SentAt         *time.Time
}

// NotificationDispatchItem 是领取到的一条投递，连同它的通道配置（仍是密文）。
type NotificationDispatchItem struct {
	Delivery NotificationDelivery
	Channel  NotificationChannel
}

// NotificationDeliveryRetryDelay 返回第 attempts 次失败后的退避时间。
func NotificationDeliveryRetryDelay(attempts int) time.Duration {
	delays := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour}
	if attempts <= 0 {
		return delays[0]
	}
	if attempts > len(delays) {
		return delays[len(delays)-1]
	}
	return delays[attempts-1]
}
