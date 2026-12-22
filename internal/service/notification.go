package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"forge-server/internal/domain"
)

const (
	notificationDispatchInterval = 10 * time.Second
	// notificationDispatchBatchSize 控制一次领取的条数：最坏情况下整批都要等满单条超时，
	// 5 × 10 秒远小于 2 分钟租约，不会出现发到一半租约就过期、被别的实例重新领取的情况。
	notificationDispatchBatchSize = 5
)

// NotificationRepository 是通知服务用到的仓储，实现见 postgres.NotificationRepository。
type NotificationRepository interface {
	ListNotificationChannels(ctx context.Context, applicationSlug string) ([]domain.NotificationChannel, error)
	GetNotificationChannel(ctx context.Context, applicationSlug string, id string) (domain.NotificationChannel, error)
	CreateNotificationChannel(ctx context.Context, applicationSlug string, channel domain.NotificationChannel) (domain.NotificationChannel, error)
	UpdateNotificationChannel(ctx context.Context, applicationSlug string, channel domain.NotificationChannel) (domain.NotificationChannel, error)
	DeleteNotificationChannel(ctx context.Context, applicationSlug string, id string) error
	ListNotificationDeliveries(ctx context.Context, applicationSlug string, channelID string, limit int) ([]domain.NotificationDelivery, error)
	ClaimNotificationDeliveries(ctx context.Context, limit int, lease time.Duration) ([]domain.NotificationDispatchItem, error)
	MarkNotificationDeliverySent(ctx context.Context, id int64, attempts int) error
	MarkNotificationDeliveryRetry(ctx context.Context, id int64, attempts int, nextAttemptAt time.Time, lastError string) error
	MarkNotificationDeliveryFailed(ctx context.Context, id int64, attempts int, lastError string) error
	FeishuOpenIDForUser(ctx context.Context, tenantID string, userID string) (string, error)
}

// NotificationSender 发送一条飞书群机器人消息，实现见 feishu.BotSender。
type NotificationSender interface {
	SendBotMessage(ctx context.Context, webhookURL string, secret string, now time.Time, message map[string]any) error
}

// NotificationService 管理应用的通知通道，并在后台把发布健康事件投递到飞书群，规则见 docs/notifications.md。
type NotificationService struct {
	repository NotificationRepository
	secrets    SecretBox
	sender     NotificationSender
	consoleURL string
	logger     *slog.Logger
	now        func() time.Time
}

func NewNotificationService(repository NotificationRepository, secrets SecretBox, sender NotificationSender, consoleURL string, logger *slog.Logger) *NotificationService {
	return &NotificationService{
		repository: repository,
		secrets:    secrets,
		sender:     sender,
		consoleURL: strings.TrimRight(strings.TrimSpace(consoleURL), "/"),
		logger:     logger,
		now:        time.Now,
	}
}

func (s *NotificationService) ListNotificationChannels(ctx context.Context, applicationSlug string) ([]domain.NotificationChannel, error) {
	channels, err := s.repository.ListNotificationChannels(ctx, applicationSlug)
	if err != nil {
		return nil, err
	}
	for i := range channels {
		clearNotificationSecrets(&channels[i])
	}
	return channels, nil
}

func (s *NotificationService) CreateNotificationChannel(ctx context.Context, applicationSlug string, input domain.NotificationChannelInput) (domain.NotificationChannel, error) {
	normalized, err := normalizeNotificationInput(input, true)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	webhookCiphertext, err := s.encrypt(normalized.WebhookURL)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	secretCiphertext, err := s.encrypt(normalized.Secret)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	channel, err := s.repository.CreateNotificationChannel(ctx, applicationSlug, domain.NotificationChannel{
		Type:            normalized.Type,
		Name:            normalized.Name,
		WebhookURL:      webhookCiphertext,
		WebhookPreview:  domain.NotificationWebhookPreview(normalized.WebhookURL),
		Secret:          secretCiphertext,
		Events:          normalized.Events,
		Enabled:         normalized.Enabled,
		CreatedByUserID: normalized.ActorUserID,
	})
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	clearNotificationSecrets(&channel)
	return channel, nil
}

// UpdateNotificationChannel 修改名称、事件和启用状态。Webhook 和密钥留空表示沿用原值。
func (s *NotificationService) UpdateNotificationChannel(ctx context.Context, applicationSlug string, id string, input domain.NotificationChannelInput) (domain.NotificationChannel, error) {
	normalized, err := normalizeNotificationInput(input, false)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	existing, err := s.repository.GetNotificationChannel(ctx, applicationSlug, id)
	if err != nil {
		return domain.NotificationChannel{}, err
	}

	channel := existing
	channel.Name = normalized.Name
	channel.Events = normalized.Events
	channel.Enabled = normalized.Enabled
	if normalized.WebhookURL != "" {
		ciphertext, err := s.encrypt(normalized.WebhookURL)
		if err != nil {
			return domain.NotificationChannel{}, err
		}
		channel.WebhookURL = ciphertext
		channel.WebhookPreview = domain.NotificationWebhookPreview(normalized.WebhookURL)
	}
	if normalized.Secret != "" {
		ciphertext, err := s.encrypt(normalized.Secret)
		if err != nil {
			return domain.NotificationChannel{}, err
		}
		channel.Secret = ciphertext
	}

	updated, err := s.repository.UpdateNotificationChannel(ctx, applicationSlug, channel)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	clearNotificationSecrets(&updated)
	return updated, nil
}

func (s *NotificationService) DeleteNotificationChannel(ctx context.Context, applicationSlug string, id string) error {
	return s.repository.DeleteNotificationChannel(ctx, applicationSlug, strings.TrimSpace(id))
}

func (s *NotificationService) ListNotificationDeliveries(ctx context.Context, applicationSlug string, channelID string) ([]domain.NotificationDelivery, error) {
	return s.repository.ListNotificationDeliveries(ctx, applicationSlug, strings.TrimSpace(channelID), 20)
}

// SendTestNotification 同步发送一条示例消息，不写投递记录，发送失败时返回飞书的错误。
// 消息会 @ 发起测试的人，用来确认 @ 能不能生效；返回值表示消息里是否带了 @。
// 操作人在通道所属租户的飞书应用下没有身份（例如 SuperAdmin 进入其他租户）时不带 @。
func (s *NotificationService) SendTestNotification(ctx context.Context, applicationSlug string, id string, actorUserID string) (bool, error) {
	applicationSlug = strings.TrimSpace(applicationSlug)
	channel, err := s.repository.GetNotificationChannel(ctx, applicationSlug, strings.TrimSpace(id))
	if err != nil {
		return false, err
	}
	webhookURL, secret, err := s.openChannelSecrets(channel)
	if err != nil {
		return false, err
	}
	openID := ""
	if actorUserID = strings.TrimSpace(actorUserID); actorUserID != "" {
		openID, err = s.repository.FeishuOpenIDForUser(ctx, channel.TenantID, actorUserID)
		if err != nil {
			return false, err
		}
	}
	message := renderFeishuMessage(sampleNotificationDelivery(channel, applicationSlug), openID, s.consoleURL, true)
	if err := s.sender.SendBotMessage(ctx, webhookURL, secret, s.now(), message); err != nil {
		return false, err
	}
	return openID != "", nil
}

// Run 按固定间隔投递到期的通知，直到 ctx 结束。多个 API 实例可以同时运行，领取时互不重复。
func (s *NotificationService) Run(ctx context.Context) {
	ticker := time.NewTicker(notificationDispatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.DispatchDue(ctx); err != nil {
				s.logger.ErrorContext(ctx, "dispatch notifications failed", "error", err)
			}
		}
	}
}

// DispatchDue 领取并发送一批到期的投递，返回处理的条数。单条失败只影响它自己，不中断整批。
func (s *NotificationService) DispatchDue(ctx context.Context) (int, error) {
	items, err := s.repository.ClaimNotificationDeliveries(ctx, notificationDispatchBatchSize, domain.NotificationLeaseDuration)
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		s.dispatch(ctx, item)
	}
	return len(items), nil
}

func (s *NotificationService) dispatch(ctx context.Context, item domain.NotificationDispatchItem) {
	delivery := item.Delivery
	// 领取返回的 NextAttemptAt 是租约结束时间。剩余租约不够一次超时就不发：
	// 发出去之后租约可能已经过期、被别的实例重新领取，同一条消息会发两遍。不写回，等租约过期后重新领取。
	if !s.now().Add(domain.NotificationSendTimeout).Before(delivery.NextAttemptAt) {
		s.logger.WarnContext(ctx, "notification lease too short, leaving for next claim", "delivery", delivery.ID)
		return
	}
	if !item.Channel.Enabled {
		s.markFailed(ctx, delivery, "通道已停用，未发送")
		return
	}
	webhookURL, secret, err := s.openChannelSecrets(item.Channel)
	if err != nil {
		// 密文解不开说明配置或密钥出了问题，重试也没用，直接标为失败。
		s.markFailed(ctx, delivery, "无法解密通道配置："+err.Error())
		return
	}

	openID := ""
	if ownerUserID, _ := delivery.Payload["ownerUserId"].(string); ownerUserID != "" {
		openID, err = s.repository.FeishuOpenIDForUser(ctx, item.Channel.TenantID, ownerUserID)
		if err != nil {
			s.logger.WarnContext(ctx, "resolve owner open id failed, sending without mention", "delivery", delivery.ID, "error", err)
		}
	}

	message := renderFeishuMessage(delivery, openID, s.consoleURL, false)
	if err := s.sender.SendBotMessage(ctx, webhookURL, secret, s.now(), message); err != nil {
		s.markRetry(ctx, delivery, err)
		return
	}
	s.logMarkError(ctx, delivery, "sent", s.repository.MarkNotificationDeliverySent(ctx, delivery.ID, delivery.Attempts))
}

func (s *NotificationService) markRetry(ctx context.Context, delivery domain.NotificationDelivery, sendErr error) {
	if delivery.Attempts >= domain.NotificationMaxAttempts {
		s.logger.WarnContext(ctx, "notification delivery gave up", "delivery", delivery.ID, "attempts", delivery.Attempts, "error", sendErr)
		s.markFailed(ctx, delivery, sendErr.Error())
		return
	}
	next := s.now().Add(domain.NotificationDeliveryRetryDelay(delivery.Attempts))
	s.logMarkError(ctx, delivery, "retry", s.repository.MarkNotificationDeliveryRetry(ctx, delivery.ID, delivery.Attempts, next, sendErr.Error()))
}

func (s *NotificationService) markFailed(ctx context.Context, delivery domain.NotificationDelivery, reason string) {
	s.logMarkError(ctx, delivery, "failed", s.repository.MarkNotificationDeliveryFailed(ctx, delivery.ID, delivery.Attempts, reason))
}

// logMarkError 记录写回失败。租约已被别的实例接管时，结果以新的那次为准，只记警告。
func (s *NotificationService) logMarkError(ctx context.Context, delivery domain.NotificationDelivery, action string, err error) {
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrNotificationLeaseLost):
		s.logger.WarnContext(ctx, "notification delivery lease lost, result discarded", "delivery", delivery.ID, "action", action)
	default:
		s.logger.ErrorContext(ctx, "mark notification delivery failed", "delivery", delivery.ID, "action", action, "error", err)
	}
}

func (s *NotificationService) openChannelSecrets(channel domain.NotificationChannel) (string, string, error) {
	if s.secrets == nil {
		return "", "", domain.ErrFeishuAuthNotConfigured
	}
	webhookURL, err := s.secrets.Decrypt(channel.WebhookURL)
	if err != nil {
		return "", "", fmt.Errorf("decrypt webhook: %w", err)
	}
	secret := ""
	if channel.Secret != "" {
		secret, err = s.secrets.Decrypt(channel.Secret)
		if err != nil {
			return "", "", fmt.Errorf("decrypt secret: %w", err)
		}
	}
	return webhookURL, secret, nil
}

func (s *NotificationService) encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if s.secrets == nil {
		return "", domain.ErrFeishuAuthNotConfigured
	}
	return s.secrets.Encrypt(plaintext)
}

func clearNotificationSecrets(channel *domain.NotificationChannel) {
	channel.WebhookURL = ""
	channel.Secret = ""
}

func normalizeNotificationInput(input domain.NotificationChannelInput, requireWebhook bool) (domain.NotificationChannelInput, error) {
	normalized := domain.NotificationChannelInput{
		Name:        strings.TrimSpace(input.Name),
		Type:        input.Type,
		WebhookURL:  strings.TrimSpace(input.WebhookURL),
		Secret:      strings.TrimSpace(input.Secret),
		Enabled:     input.Enabled,
		ActorUserID: strings.TrimSpace(input.ActorUserID),
	}
	if normalized.Type == "" {
		normalized.Type = domain.NotificationChannelTypeFeishuBot
	}
	if normalized.Type != domain.NotificationChannelTypeFeishuBot ||
		normalized.Name == "" ||
		utf8.RuneCountInString(normalized.Name) > domain.MaxNotificationNameLength ||
		utf8.RuneCountInString(normalized.Secret) > domain.MaxNotificationSecretLength {
		return domain.NotificationChannelInput{}, domain.ErrInvalidNotificationInput
	}
	if requireWebhook && normalized.WebhookURL == "" {
		return domain.NotificationChannelInput{}, domain.ErrInvalidNotificationInput
	}
	if normalized.WebhookURL != "" && !domain.IsValidFeishuBotWebhookURL(normalized.WebhookURL) {
		return domain.NotificationChannelInput{}, domain.ErrInvalidNotificationInput
	}

	seen := map[domain.NotificationEvent]bool{}
	for _, event := range input.Events {
		if !domain.IsValidNotificationEvent(event) {
			return domain.NotificationChannelInput{}, domain.ErrInvalidNotificationInput
		}
		if !seen[event] {
			seen[event] = true
			normalized.Events = append(normalized.Events, event)
		}
	}
	if len(normalized.Events) == 0 {
		return domain.NotificationChannelInput{}, domain.ErrInvalidNotificationInput
	}
	return normalized, nil
}

// sampleNotificationDelivery 构造测试消息的快照。应用用真实的 slug，消息里的链接能直接打开；其余数据是示例。
func sampleNotificationDelivery(channel domain.NotificationChannel, applicationSlug string) domain.NotificationDelivery {
	return domain.NotificationDelivery{
		ChannelID: channel.ID,
		EventType: domain.NotificationEventHealthUnhealthy,
		Payload: map[string]any{
			"applicationSlug": applicationSlug,
			"moduleName":      "示例模块",
			"environment":     "示例环境",
			"runtimeVersion":  "0.0.0",
			"buildNumber":     0,
			"releaseType":     "gray",
			"autoStop":        true,
			"failureRate":     0.12,
			"failedUsers":     12,
			"launchedUsers":   88,
			"maxFailureRate":  0.05,
		},
	}
}

// renderFeishuMessage 把快照渲染成富文本消息。openID 非空时 @ 负责人；test 为 true 时标题带「测试」。
func renderFeishuMessage(delivery domain.NotificationDelivery, openID string, consoleURL string, test bool) map[string]any {
	if delivery.EventType == domain.NotificationEventRoleRequestCreated {
		return renderRoleRequestMessage(delivery.Payload, openID, consoleURL)
	}
	payload := delivery.Payload
	title := "发布健康告警"
	if delivery.EventType == domain.NotificationEventReleaseAutoDeactivated {
		title = "灰度已自动停用"
	}
	if test {
		title = "【测试】" + title
	}

	applicationName, _ := payload["applicationName"].(string)
	applicationSlug, _ := payload["applicationSlug"].(string)
	moduleName, _ := payload["moduleName"].(string)
	runtimeVersion, _ := payload["runtimeVersion"].(string)
	buildNumber := intValue(payload["buildNumber"])

	applicationLine := "应用：" + applicationSlug
	if applicationName != "" {
		applicationLine = fmt.Sprintf("应用：%s（%s）", applicationName, applicationSlug)
	}
	lines := [][]map[string]any{
		{text(applicationLine)},
		{text(fmt.Sprintf("模块：%s  环境：%s  运行时版本：%s  构建：#%d", moduleName, environmentLabel(payload), runtimeVersion, buildNumber))},
		{text(rateSummary(payload))},
		{text("处理：" + handlingNote(delivery.EventType, payload))},
	}
	if test {
		// 没配控制台地址时消息不带链接，提示里说清楚原因，不要让人以为链接丢了。
		note := "这是一条测试消息，数据是示例。服务端没有配置 FORGE_CONSOLE_URL，正式告警不带应用链接。"
		if consoleURL != "" && applicationSlug != "" {
			note = "这是一条测试消息，数据是示例，链接指向当前应用。"
		}
		lines = append(lines, []map[string]any{text(note)})
	}
	if openID != "" {
		label := "负责人："
		if test {
			// 测试消息 @ 发起测试的人，用来确认 @ 能生效。
			label = "测试 @："
		}
		lines = append(lines, []map[string]any{
			{"tag": "text", "text": label},
			{"tag": "at", "user_id": openID},
		})
	}
	if consoleURL != "" && applicationSlug != "" {
		lines = append(lines, []map[string]any{
			{"tag": "a", "text": "打开应用", "href": consoleURL + "/apps/" + applicationSlug},
		})
	}

	return map[string]any{
		"msg_type": "post",
		"content": map[string]any{
			"post": map[string]any{
				"zh_cn": map[string]any{
					"title":   title,
					"content": lines,
				},
			},
		},
	}
}

// handlingNote 按事件、发布类型和是否会自动停用给出处理说明，避免告诉用户"手动停用"一条马上会被自动停掉的灰度。
func handlingNote(event domain.NotificationEvent, payload map[string]any) string {
	if event == domain.NotificationEventReleaseAutoDeactivated {
		return "比例灰度已自动停用，命中灰度的用户回到全量版本。修复后请重新发布。"
	}
	releaseType, _ := payload["releaseType"].(string)
	autoStop, _ := payload["autoStop"].(bool)
	switch {
	case releaseType == string(domain.ReleaseTypeFull):
		return "全量发布只标记、不自动处理。请查看发布详情，必要时回滚到上一个全量版本。"
	case autoStop:
		return "系统会自动停用这条比例灰度，停用后另发一条通知。"
	default:
		return "这条灰度没有开启自动停用。请查看发布详情，必要时手动停用。"
	}
}

func environmentLabel(payload map[string]any) string {
	code, _ := payload["environment"].(string)
	name, _ := payload["environmentName"].(string)
	if name == "" || name == code {
		return code
	}
	return fmt.Sprintf("%s（%s）", name, code)
}

func rateSummary(payload map[string]any) string {
	failureRate := floatValue(payload["failureRate"])
	failed := intValue(payload["failedUsers"])
	launched := intValue(payload["launchedUsers"])
	maxRate := floatValue(payload["maxFailureRate"])
	summary := fmt.Sprintf("启动失败率 %.1f%%（失败 %d 人，上报 %d 人），阈值 %.1f%%", failureRate*100, failed, launched+failed, maxRate*100)
	if baseline, ok := payload["baselineFailureRate"]; ok {
		summary += fmt.Sprintf("，全量基线 %.1f%%", floatValue(baseline)*100)
	}
	return summary
}

func text(value string) map[string]any {
	return map[string]any{"tag": "text", "text": value}
}

func intValue(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case int64:
		return int(typed)
	}
	return 0
}

func floatValue(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	}
	return 0
}

// renderRoleRequestMessage 渲染「有人申请应用级角色」的消息，@ 应用负责人，链接到控制台的「待我审批」。
func renderRoleRequestMessage(payload map[string]any, openID string, consoleURL string) map[string]any {
	applicationName, _ := payload["applicationName"].(string)
	applicationSlug, _ := payload["applicationSlug"].(string)
	requesterName, _ := payload["requesterName"].(string)
	roleName, _ := payload["roleName"].(string)
	reason, _ := payload["reason"].(string)
	duration := "永久"
	if days := intValue(payload["durationDays"]); days > 0 {
		duration = fmt.Sprintf("%d 天", days)
	}
	applicationLine := "应用：" + applicationSlug
	if applicationName != "" {
		applicationLine = fmt.Sprintf("应用：%s（%s）", applicationName, applicationSlug)
	}
	lines := [][]map[string]any{
		{text(fmt.Sprintf("%s 申请「%s」角色", requesterName, roleName))},
		{text(applicationLine)},
		{text("期限：" + duration)},
		{text("理由：" + reason)},
	}
	if openID != "" {
		lines = append(lines, []map[string]any{{"tag": "text", "text": "负责人："}, {"tag": "at", "user_id": openID}})
	}
	if consoleURL != "" {
		lines = append(lines, []map[string]any{{"tag": "a", "text": "去审批", "href": consoleURL + "/access-requests"}})
	}
	return map[string]any{
		"msg_type": "post",
		"content": map[string]any{
			"post": map[string]any{"zh_cn": map[string]any{"title": "权限申请待审批", "content": lines}},
		},
	}
}
