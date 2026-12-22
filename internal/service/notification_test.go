package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"forge-server/internal/domain"
)

const testBotURL = "https://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456"

func TestNotificationCreateEncryptsAndHidesWebhook(t *testing.T) {
	repository := newFakeNotificationRepository()
	service := newTestNotificationService(repository, &fakeNotificationSender{})

	channel, err := service.CreateNotificationChannel(context.Background(), "car", domain.NotificationChannelInput{
		Name:        "发布群",
		WebhookURL:  testBotURL,
		Secret:      "sign-secret",
		Events:      []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy, domain.NotificationEventHealthUnhealthy},
		Enabled:     true,
		ActorUserID: "user-1",
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if channel.WebhookURL != "" || channel.Secret != "" {
		t.Fatalf("returned channel must not carry webhook or secret: %+v", channel)
	}
	stored := repository.channels["notify-1"]
	if stored.WebhookURL != "enc:"+testBotURL || stored.Secret != "enc:sign-secret" {
		t.Fatalf("expected encrypted webhook and secret stored, got %+v", stored)
	}
	if stored.WebhookPreview != "…123456" {
		t.Fatalf("expected webhook preview, got %q", stored.WebhookPreview)
	}
	if len(stored.Events) != 1 {
		t.Fatalf("expected duplicate events removed, got %v", stored.Events)
	}
}

func TestNotificationCreateRejectsInvalidInput(t *testing.T) {
	service := newTestNotificationService(newFakeNotificationRepository(), &fakeNotificationSender{})
	valid := domain.NotificationChannelInput{
		Name:       "发布群",
		WebhookURL: testBotURL,
		Events:     []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy},
		Enabled:    true,
	}
	cases := map[string]func(*domain.NotificationChannelInput){
		"not a feishu bot url": func(in *domain.NotificationChannelInput) { in.WebhookURL = "https://example.com/hook/abcdef123456" },
		"http scheme": func(in *domain.NotificationChannelInput) {
			in.WebhookURL = "http://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456"
		},
		"missing webhook":  func(in *domain.NotificationChannelInput) { in.WebhookURL = "" },
		"no events":        func(in *domain.NotificationChannelInput) { in.Events = nil },
		"unknown event":    func(in *domain.NotificationChannelInput) { in.Events = []domain.NotificationEvent{"release.unknown"} },
		"empty name":       func(in *domain.NotificationChannelInput) { in.Name = "  " },
		"unsupported type": func(in *domain.NotificationChannelInput) { in.Type = "email" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := valid
			mutate(&input)
			if _, err := service.CreateNotificationChannel(context.Background(), "car", input); !errors.Is(err, domain.ErrInvalidNotificationInput) {
				t.Fatalf("expected invalid input, got %v", err)
			}
		})
	}
}

func TestNotificationUpdateKeepsWebhookWhenEmpty(t *testing.T) {
	repository := newFakeNotificationRepository()
	service := newTestNotificationService(repository, &fakeNotificationSender{})
	if _, err := service.CreateNotificationChannel(context.Background(), "car", domain.NotificationChannelInput{
		Name: "发布群", WebhookURL: testBotURL, Secret: "sign-secret",
		Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	updated, err := service.UpdateNotificationChannel(context.Background(), "car", "notify-1", domain.NotificationChannelInput{
		Name:    "发布群（改）",
		Events:  []domain.NotificationEvent{domain.NotificationEventReleaseAutoDeactivated},
		Enabled: false,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "发布群（改）" || updated.Enabled || updated.Events[0] != domain.NotificationEventReleaseAutoDeactivated {
		t.Fatalf("expected editable fields updated, got %+v", updated)
	}
	stored := repository.channels["notify-1"]
	if stored.WebhookURL != "enc:"+testBotURL || stored.Secret != "enc:sign-secret" || stored.WebhookPreview != "…123456" {
		t.Fatalf("expected webhook and secret kept, got %+v", stored)
	}
}

func TestNotificationDispatchSendsWithMentionAndMarksSent(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{}
	service := newTestNotificationService(repository, sender)
	repository.queue = []domain.NotificationDispatchItem{testDispatchItem(1, 0, "ou_owner")}

	count, err := service.DispatchDue(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("dispatch: count=%d err=%v", count, err)
	}
	if len(sender.sent) != 1 || sender.sent[0].webhookURL != testBotURL || sender.sent[0].secret != "sign-secret" {
		t.Fatalf("expected one send with decrypted webhook and secret, got %+v", sender.sent)
	}
	message := sender.sent[0].message
	if message["msg_type"] != "post" {
		t.Fatalf("expected post message, got %v", message["msg_type"])
	}
	raw := renderedJSON(t, message)
	if !strings.Contains(raw, `{"tag":"at","user_id":"ou_owner"}`) {
		t.Fatalf("expected owner mention, got %s", raw)
	}
	if !strings.Contains(raw, "https://forge.example.com/apps/car") {
		t.Fatalf("expected console link, got %s", raw)
	}
	if repository.sentIDs[1] != true {
		t.Fatalf("expected delivery marked sent, got %+v", repository.sentIDs)
	}
}

func TestNotificationDispatchWithoutOwnerIdentityOmitsMention(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{}
	service := newTestNotificationService(repository, sender)
	repository.queue = []domain.NotificationDispatchItem{testDispatchItem(1, 0, "")}

	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if strings.Contains(renderedJSON(t, sender.sent[0].message), `"tag":"at"`) {
		t.Fatalf("expected no mention without open id")
	}
}

func TestNotificationRetryBackoffThenGivesUp(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{err: errors.New("bot webhook code 11232: frequency limited")}
	service := newTestNotificationService(repository, sender)
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }

	repository.queue = []domain.NotificationDispatchItem{testDispatchItem(1, 1, "")}
	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	retry := repository.retries[1]
	if !retry.at.Equal(now.Add(domain.NotificationDeliveryRetryDelay(1))) || !strings.Contains(retry.reason, "11232") {
		t.Fatalf("expected retry after backoff with reason, got %+v", retry)
	}

	repository.queue = []domain.NotificationDispatchItem{testDispatchItem(2, domain.NotificationMaxAttempts, "")}
	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if repository.failedIDs[2] == "" {
		t.Fatalf("expected delivery failed after max attempts")
	}
}

func TestNotificationDisabledChannelFailsWithoutSending(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{}
	service := newTestNotificationService(repository, sender)
	item := testDispatchItem(1, 0, "")
	item.Channel.Enabled = false
	repository.queue = []domain.NotificationDispatchItem{item}

	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if len(sender.sent) != 0 || repository.failedIDs[1] == "" {
		t.Fatalf("expected disabled channel to fail without send, sent=%d failed=%v", len(sender.sent), repository.failedIDs)
	}
}

func TestNotificationTestSendReturnsSenderError(t *testing.T) {
	repository := newFakeNotificationRepository()
	service := newTestNotificationService(repository, &fakeNotificationSender{err: errors.New("bot webhook code 19021: sign match fail")})
	if _, err := service.CreateNotificationChannel(context.Background(), "car", domain.NotificationChannelInput{
		Name: "发布群", WebhookURL: testBotURL, Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err := service.SendTestNotification(context.Background(), "car", "notify-1", "user-owner")
	if err == nil || !strings.Contains(err.Error(), "19021") {
		t.Fatalf("expected feishu reason returned, got %v", err)
	}
}

// 测试消息 @ 发起测试的人，链接指向真实应用；操作人在该租户没有飞书身份时不带 @，并如实返回。
func TestNotificationTestSendMentionsActor(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{}
	service := newTestNotificationService(repository, sender)
	if _, err := service.CreateNotificationChannel(context.Background(), "car", domain.NotificationChannelInput{
		Name: "发布群", WebhookURL: testBotURL, Events: []domain.NotificationEvent{domain.NotificationEventHealthUnhealthy}, Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	mentioned, err := service.SendTestNotification(context.Background(), "car", "notify-1", "user-owner")
	if err != nil || !mentioned {
		t.Fatalf("expected mention of the actor, got mentioned=%v err=%v", mentioned, err)
	}
	raw := renderedJSON(t, sender.sent[0].message)
	if !strings.Contains(raw, `{"tag":"at","user_id":"ou_owner"}`) || !strings.Contains(raw, "https://forge.example.com/apps/car") {
		t.Fatalf("expected actor mention and real application link, got %s", raw)
	}
	if strings.Contains(raw, "notification-test") {
		t.Fatalf("test message must not link to a fake application: %s", raw)
	}

	mentioned, err = service.SendTestNotification(context.Background(), "car", "notify-1", "user-without-identity")
	if err != nil || mentioned {
		t.Fatalf("expected no mention without identity, got mentioned=%v err=%v", mentioned, err)
	}
}

// 剩余租约不够一次发送超时就不发也不写回，等租约过期后由下一次领取处理，避免重复发送。
func TestNotificationDispatchSkipsWhenLeaseTooShort(t *testing.T) {
	repository := newFakeNotificationRepository()
	sender := &fakeNotificationSender{}
	service := newTestNotificationService(repository, sender)
	item := testDispatchItem(1, 1, "")
	item.Delivery.NextAttemptAt = service.now().Add(domain.NotificationSendTimeout / 2)
	repository.queue = []domain.NotificationDispatchItem{item}

	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if len(sender.sent) != 0 || repository.sentIDs[1] || repository.failedIDs[1] != "" {
		t.Fatalf("expected nothing sent or written back, sent=%d", len(sender.sent))
	}
}

// 写回带上领取时的 attempts，租约被接管后的写回失败只记日志，不影响其他投递。
func TestNotificationDispatchWritesBackClaimedAttempts(t *testing.T) {
	repository := newFakeNotificationRepository()
	service := newTestNotificationService(repository, &fakeNotificationSender{})
	repository.queue = []domain.NotificationDispatchItem{testDispatchItem(1, 3, ""), testDispatchItem(2, 1, "")}
	repository.leaseLost = map[int64]bool{1: true}

	if _, err := service.DispatchDue(context.Background()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if repository.markedAttempts[1] != 3 || repository.markedAttempts[2] != 1 {
		t.Fatalf("expected write back with claimed attempts, got %v", repository.markedAttempts)
	}
	if repository.sentIDs[1] || !repository.sentIDs[2] {
		t.Fatalf("expected lost lease to be discarded and the other delivery sent, got %v", repository.sentIDs)
	}
}

func TestNotificationHandlingNoteMatchesRelease(t *testing.T) {
	cases := map[string]struct {
		event   domain.NotificationEvent
		payload map[string]any
		want    string
	}{
		"gray will be auto stopped": {domain.NotificationEventHealthUnhealthy, map[string]any{"releaseType": "gray", "autoStop": true}, "系统会自动停用"},
		"gray without auto stop":    {domain.NotificationEventHealthUnhealthy, map[string]any{"releaseType": "gray", "autoStop": false}, "手动停用"},
		"full is only flagged":      {domain.NotificationEventHealthUnhealthy, map[string]any{"releaseType": "full", "autoStop": false}, "回滚到上一个全量"},
		"auto deactivated":          {domain.NotificationEventReleaseAutoDeactivated, map[string]any{"releaseType": "gray"}, "已自动停用"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := handlingNote(tc.event, tc.payload); !strings.Contains(got, tc.want) {
				t.Fatalf("handlingNote = %q, want it to contain %q", got, tc.want)
			}
		})
	}
	// 会被自动停用的灰度不能再建议手动停用。
	if strings.Contains(handlingNote(domain.NotificationEventHealthUnhealthy, map[string]any{"releaseType": "gray", "autoStop": true}), "手动停用") {
		t.Fatal("auto stopped gray must not suggest manual deactivation")
	}
}

func newTestNotificationService(repository *fakeNotificationRepository, sender *fakeNotificationSender) *NotificationService {
	service := NewNotificationService(repository, fakeSecretBox{}, sender, "https://forge.example.com", slog.New(slog.NewTextHandler(io.Discard, nil)))
	service.now = func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }
	return service
}

// testDispatchItem 构造一条待发送的投递。ownerUserID 对应的用户是否在 fakeNotificationRepository 里有飞书身份，
// 由调用方决定：有身份时 @ 负责人，没有时不 @。
func testDispatchItem(id int64, attempts int, ownerOpenID string) domain.NotificationDispatchItem {
	ownerUserID := "user-nobody"
	if ownerOpenID != "" {
		ownerUserID = "user-owner"
	}
	return domain.NotificationDispatchItem{
		Delivery: domain.NotificationDelivery{
			ID:        id,
			ChannelID: "notify-1",
			EventType: domain.NotificationEventHealthUnhealthy,
			Attempts:  attempts,
			// 领取返回的 NextAttemptAt 是租约结束时间，测试时钟固定在 10:00。
			NextAttemptAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC).Add(domain.NotificationLeaseDuration),
			Payload: map[string]any{
				"applicationName": "小米汽车",
				"applicationSlug": "car",
				"moduleName":      "首页",
				"environment":     "prod",
				"runtimeVersion":  "725",
				"buildNumber":     42,
				"releaseType":     "gray",
				"failureRate":     0.12,
				"failedUsers":     12,
				"launchedUsers":   88,
				"maxFailureRate":  0.05,
				"ownerUserId":     ownerUserID,
			},
		},
		Channel: domain.NotificationChannel{
			ID:             "notify-1",
			TenantID:       "tenant-1",
			ApplicationID:  "app-1",
			Type:           domain.NotificationChannelTypeFeishuBot,
			Name:           "发布群",
			WebhookPreview: "…123456",
			Enabled:        true,
			WebhookURL:     "enc:" + testBotURL,
			Secret:         "enc:sign-secret",
		},
	}
}

// renderedJSON 返回消息的 JSON，测试里直接按飞书的线上格式做子串断言。
func renderedJSON(t *testing.T, message map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(message)
	if err != nil {
		t.Fatalf("encode message: %v", err)
	}
	return string(raw)
}

type fakeNotificationRepository struct {
	channels       map[string]domain.NotificationChannel
	queue          []domain.NotificationDispatchItem
	sentIDs        map[int64]bool
	retries        map[int64]fakeRetry
	failedIDs      map[int64]string
	owners         map[string]string
	leaseLost      map[int64]bool
	markedAttempts map[int64]int
	nextID         int
}

type fakeRetry struct {
	at     time.Time
	reason string
}

func newFakeNotificationRepository() *fakeNotificationRepository {
	return &fakeNotificationRepository{
		channels:       map[string]domain.NotificationChannel{},
		sentIDs:        map[int64]bool{},
		retries:        map[int64]fakeRetry{},
		failedIDs:      map[int64]string{},
		owners:         map[string]string{"user-owner": "ou_owner"},
		markedAttempts: map[int64]int{},
	}
}

func (r *fakeNotificationRepository) ListNotificationChannels(context.Context, string) ([]domain.NotificationChannel, error) {
	return nil, nil
}

func (r *fakeNotificationRepository) GetNotificationChannel(_ context.Context, _ string, id string) (domain.NotificationChannel, error) {
	channel, ok := r.channels[id]
	if !ok {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelNotFound
	}
	return channel, nil
}

func (r *fakeNotificationRepository) CreateNotificationChannel(_ context.Context, _ string, channel domain.NotificationChannel) (domain.NotificationChannel, error) {
	r.nextID++
	channel.ID = fmt.Sprintf("notify-%d", r.nextID)
	r.channels[channel.ID] = channel
	return channel, nil
}

func (r *fakeNotificationRepository) UpdateNotificationChannel(_ context.Context, _ string, channel domain.NotificationChannel) (domain.NotificationChannel, error) {
	if _, ok := r.channels[channel.ID]; !ok {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelNotFound
	}
	r.channels[channel.ID] = channel
	return channel, nil
}

func (r *fakeNotificationRepository) DeleteNotificationChannel(context.Context, string, string) error {
	return nil
}

func (r *fakeNotificationRepository) ListNotificationDeliveries(context.Context, string, string, int) ([]domain.NotificationDelivery, error) {
	return nil, nil
}

func (r *fakeNotificationRepository) ClaimNotificationDeliveries(context.Context, int, time.Duration) ([]domain.NotificationDispatchItem, error) {
	items := r.queue
	r.queue = nil
	return items, nil
}

func (r *fakeNotificationRepository) mark(id int64, attempts int) error {
	r.markedAttempts[id] = attempts
	if r.leaseLost[id] {
		return domain.ErrNotificationLeaseLost
	}
	return nil
}

func (r *fakeNotificationRepository) MarkNotificationDeliverySent(_ context.Context, id int64, attempts int) error {
	if err := r.mark(id, attempts); err != nil {
		return err
	}
	r.sentIDs[id] = true
	return nil
}

func (r *fakeNotificationRepository) MarkNotificationDeliveryRetry(_ context.Context, id int64, attempts int, at time.Time, reason string) error {
	if err := r.mark(id, attempts); err != nil {
		return err
	}
	r.retries[id] = fakeRetry{at: at, reason: reason}
	return nil
}

func (r *fakeNotificationRepository) MarkNotificationDeliveryFailed(_ context.Context, id int64, attempts int, reason string) error {
	if err := r.mark(id, attempts); err != nil {
		return err
	}
	r.failedIDs[id] = reason
	return nil
}

func (r *fakeNotificationRepository) FeishuOpenIDForUser(_ context.Context, _ string, userID string) (string, error) {
	return r.owners[userID], nil
}

type fakeNotificationSender struct {
	sent []fakeSend
	err  error
}

type fakeSend struct {
	webhookURL string
	secret     string
	message    map[string]any
}

func (s *fakeNotificationSender) SendBotMessage(_ context.Context, webhookURL string, secret string, _ time.Time, message map[string]any) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, fakeSend{webhookURL: webhookURL, secret: secret, message: message})
	return nil
}

// 没配控制台地址时测试消息不带链接，提示里要说明原因，不能写「链接指向当前应用」。
func TestNotificationTestMessageExplainsMissingLink(t *testing.T) {
	delivery := sampleNotificationDelivery(domain.NotificationChannel{ID: "notify-1"}, "car")

	withoutURL := renderedJSON(t, renderFeishuMessage(delivery, "", "", true))
	if strings.Contains(withoutURL, "链接指向当前应用") || !strings.Contains(withoutURL, "FORGE_CONSOLE_URL") || strings.Contains(withoutURL, `"tag":"a"`) {
		t.Fatalf("expected no link and an explanation, got %s", withoutURL)
	}
	withURL := renderedJSON(t, renderFeishuMessage(delivery, "", "https://forge.example.com", true))
	if !strings.Contains(withURL, "链接指向当前应用") || !strings.Contains(withURL, "https://forge.example.com/apps/car") {
		t.Fatalf("expected link and matching note, got %s", withURL)
	}
}

// 角色申请消息写明谁申请了哪个应用的什么角色、理由和期限，@ 负责人，并链接到待审批页面。
func TestRenderRoleRequestMessage(t *testing.T) {
	delivery := domain.NotificationDelivery{
		EventType: domain.NotificationEventRoleRequestCreated,
		Payload: map[string]any{
			"applicationName": "小米汽车", "applicationSlug": "micar", "requesterName": "张三",
			"roleName": "发布", "reason": "负责 12 月版本上线", "durationDays": float64(7),
		},
	}
	got := renderedJSON(t, renderFeishuMessage(delivery, "ou_owner", "https://forge.example.com", false))
	for _, want := range []string{"权限申请待审批", "张三 申请「发布」角色", "小米汽车（micar）", "期限：7 天", "负责 12 月版本上线", `"user_id":"ou_owner"`, "https://forge.example.com/access-requests"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in message: %s", want, got)
		}
	}
}
