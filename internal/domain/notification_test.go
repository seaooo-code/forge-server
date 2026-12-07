package domain

import (
	"testing"
	"time"
)

func TestIsValidFeishuBotWebhookURL(t *testing.T) {
	for value, want := range map[string]bool{
		"https://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456":     true,
		"https://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456/":    false,
		"https://open.feishu.cn/open-apis/bot/v2/hook/short":            false,
		"http://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456":      false,
		"https://evil.example.com/open-apis/bot/v2/hook/abcdef123456":   false,
		"https://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456?x=1": false,
		"": false,
	} {
		if got := IsValidFeishuBotWebhookURL(value); got != want {
			t.Fatalf("IsValidFeishuBotWebhookURL(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestNotificationWebhookPreviewHidesToken(t *testing.T) {
	if got := NotificationWebhookPreview("https://open.feishu.cn/open-apis/bot/v2/hook/abcdef123456"); got != "…123456" {
		t.Fatalf("unexpected preview %q", got)
	}
}

func TestNotificationDeliveryRetryDelayGrowsThenCaps(t *testing.T) {
	want := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 3 * time.Hour}
	for attempts, delay := range want {
		if got := NotificationDeliveryRetryDelay(attempts + 1); got != delay {
			t.Fatalf("attempt %d: delay %v, want %v", attempts+1, got, delay)
		}
	}
}

func TestIsValidNotificationEventOnlyPhaseOneEvents(t *testing.T) {
	if !IsValidNotificationEvent(NotificationEventHealthUnhealthy) || !IsValidNotificationEvent(NotificationEventReleaseAutoDeactivated) {
		t.Fatal("expected phase one events valid")
	}
	if IsValidNotificationEvent("release.created") {
		t.Fatal("expected unsupported event rejected")
	}
}
