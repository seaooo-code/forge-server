package feishu

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"forge-server/internal/domain"
)

// BotSender 通过飞书群自定义机器人的 Webhook 发送消息，不需要应用凭证。
type BotSender struct {
	httpClient *http.Client
}

func NewBotSender() *BotSender {
	return &BotSender{httpClient: &http.Client{
		Timeout: domain.NotificationSendTimeout,
		// 地址已限定为 open.feishu.cn，不跟随重定向，避免被带到别的地址。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// botResponse 是飞书返回的通用结构，code 为 0 表示成功。
type botResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// SendBotMessage 发送一条消息。secret 非空时按飞书的签名校验规则附加 timestamp 和 sign。
// 飞书返回非 0 的 code 时返回错误，错误里保留 code 和 msg，例如 11232 表示被限流。
func (s *BotSender) SendBotMessage(ctx context.Context, webhookURL string, secret string, now time.Time, message map[string]any) error {
	body := make(map[string]any, len(message)+2)
	for key, value := range message {
		body[key] = value
	}
	if secret != "" {
		timestamp := strconv.FormatInt(now.Unix(), 10)
		body["timestamp"] = timestamp
		body["sign"] = botSignature(timestamp, secret)
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode bot message: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build bot request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := s.httpClient.Do(request)
	if err != nil {
		// url.Error 里带着完整的 Webhook 地址，地址就是凭证，只保留底层原因。
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("send bot message: %w", err)
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	if err != nil {
		return fmt.Errorf("read bot response: %w", err)
	}
	// 飞书没有说明出错时返回什么 HTTP 状态码，先按 JSON 解析：带了非 0 的 code 就以它为准，保留错误码方便排查。
	var result botResponse
	decodeErr := json.Unmarshal(payload, &result)
	if decodeErr == nil && result.Code != 0 {
		return fmt.Errorf("bot webhook code %d: %s", result.Code, result.Msg)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("bot webhook http %d", response.StatusCode)
	}
	if decodeErr != nil {
		return fmt.Errorf("decode bot response: %w", decodeErr)
	}
	return nil
}

// botSignature 按飞书文档计算签名：HMAC-SHA256，密钥是 timestamp + "\n" + secret，消息为空，结果 base64。
func botSignature(timestamp string, secret string) string {
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
