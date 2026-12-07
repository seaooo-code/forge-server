package feishu

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBotSenderSignsWhenSecretSet(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &received); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer server.Close()

	now := time.Unix(1765100000, 0)
	message := map[string]any{"msg_type": "text", "content": map[string]any{"text": "hi"}}
	if err := NewBotSender().SendBotMessage(context.Background(), server.URL, "sign-secret", now, message); err != nil {
		t.Fatalf("send: %v", err)
	}
	if received["timestamp"] != "1765100000" {
		t.Fatalf("expected timestamp in seconds, got %v", received["timestamp"])
	}
	if received["sign"] != botSignature("1765100000", "sign-secret") || received["sign"] == "" {
		t.Fatalf("expected signature, got %v", received["sign"])
	}
	if received["msg_type"] != "text" {
		t.Fatalf("expected message fields kept, got %v", received)
	}
}

func TestBotSenderOmitsSignatureWithoutSecret(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &received)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()

	if err := NewBotSender().SendBotMessage(context.Background(), server.URL, "", time.Now(), map[string]any{"msg_type": "text"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, ok := received["sign"]; ok {
		t.Fatalf("expected no signature without secret, got %v", received)
	}
}

func TestBotSenderReturnsFeishuCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":11232,"msg":"frequency limited"}`))
	}))
	defer server.Close()

	err := NewBotSender().SendBotMessage(context.Background(), server.URL, "", time.Now(), map[string]any{"msg_type": "text"})
	if err == nil || !strings.Contains(err.Error(), "11232") {
		t.Fatalf("expected feishu code in error, got %v", err)
	}
}

func TestBotSenderErrorDoesNotLeakWebhookToken(t *testing.T) {
	// 连接被拒绝时 http.Client 的错误会带上完整地址，地址里的 token 不能出现在错误信息里。
	webhook := "http://127.0.0.1:1/open-apis/bot/v2/hook/secret-token-value"
	err := NewBotSender().SendBotMessage(context.Background(), webhook, "", time.Now(), map[string]any{"msg_type": "text"})
	if err == nil {
		t.Fatal("expected connection error")
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("error leaks webhook token: %v", err)
	}
}

func TestBotSenderKeepsFeishuCodeOnNonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":9499,"msg":"Bad Request"}`))
	}))
	defer server.Close()

	err := NewBotSender().SendBotMessage(context.Background(), server.URL, "", time.Now(), map[string]any{"msg_type": "text"})
	if err == nil || !strings.Contains(err.Error(), "9499") {
		t.Fatalf("expected feishu code on non-200 response, got %v", err)
	}
}

func TestBotSenderDoesNotFollowRedirects(t *testing.T) {
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected = true
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	err := NewBotSender().SendBotMessage(context.Background(), server.URL, "", time.Now(), map[string]any{"msg_type": "text"})
	if err == nil || redirected {
		t.Fatalf("expected redirect to be refused, err=%v redirected=%v", err, redirected)
	}
}
