package httpserver

import (
	"context"
	"errors"
	"net/http"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

type NotificationService interface {
	ListNotificationChannels(ctx context.Context, applicationSlug string) ([]domain.NotificationChannel, error)
	CreateNotificationChannel(ctx context.Context, applicationSlug string, input domain.NotificationChannelInput) (domain.NotificationChannel, error)
	UpdateNotificationChannel(ctx context.Context, applicationSlug string, id string, input domain.NotificationChannelInput) (domain.NotificationChannel, error)
	DeleteNotificationChannel(ctx context.Context, applicationSlug string, id string) error
	SendTestNotification(ctx context.Context, applicationSlug string, id string, actorUserID string) (bool, error)
	ListNotificationDeliveries(ctx context.Context, applicationSlug string, channelID string) ([]domain.NotificationDelivery, error)
}

type notificationHandler struct {
	authService AuthorizationService
	service     NotificationService
}

type notificationChannelRequest struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	WebhookURL string   `json:"webhookUrl"`
	Secret     string   `json:"secret"`
	Events     []string `json:"events"`
	Enabled    bool     `json:"enabled"`
}

type notificationChannelResponse struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	WebhookPreview string   `json:"webhookPreview"`
	HasSecret      bool     `json:"hasSecret"`
	Events         []string `json:"events"`
	Enabled        bool     `json:"enabled"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

type notificationChannelsResponse struct {
	Channels []notificationChannelResponse `json:"channels"`
}

type notificationChannelDetailResponse struct {
	Channel notificationChannelResponse `json:"channel"`
}

type notificationDeliveryResponse struct {
	ID        int64   `json:"id"`
	EventType string  `json:"eventType"`
	Status    string  `json:"status"`
	Attempts  int     `json:"attempts"`
	LastError string  `json:"lastError"`
	CreatedAt string  `json:"createdAt"`
	SentAt    *string `json:"sentAt"`
}

type notificationDeliveriesResponse struct {
	Deliveries []notificationDeliveryResponse `json:"deliveries"`
}

type notificationTestResponse struct {
	// Mentioned 表示测试消息里 @ 了发起测试的人。操作人在该租户的飞书应用下没有身份时为 false。
	Mentioned bool `json:"mentioned"`
}

func registerNotificationRoutes(group *echo.Group, service NotificationService, authService AuthorizationService) {
	handler := notificationHandler{authService: authService, service: service}

	group.GET("/applications/:slug/notification-channels", handler.list)
	group.POST("/applications/:slug/notification-channels", handler.create)
	group.PATCH("/applications/:slug/notification-channels/:id", handler.update)
	group.DELETE("/applications/:slug/notification-channels/:id", handler.delete)
	group.POST("/applications/:slug/notification-channels/:id/test", handler.test)
	group.GET("/applications/:slug/notification-channels/:id/deliveries", handler.deliveries)
}

// 查看通道和投递记录与查看应用详情一样，只要求当前租户的登录会话（租户隔离由仓储按会话租户过滤）。
// 新建、修改、删除和测试发送属于应用配置，和修改应用一样要求 application:update。
func (h notificationHandler) authorize(c echo.Context) (string, error) {
	if h.service == nil {
		return "", c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "notification service unavailable"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionApplicationUpdate, domain.AuthorizationResource{ApplicationSlug: c.Param("slug")}); err != nil {
		return "", err
	}
	session, ok := consoleSession(c)
	if !ok || session.User.ID == "" {
		return "", c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	}
	return session.User.ID, nil
}

func (h notificationHandler) list(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "notification service unavailable"})
	}
	channels, err := h.service.ListNotificationChannels(c.Request().Context(), c.Param("slug"))
	if err != nil {
		return notificationErrorResponse(c, err)
	}
	response := notificationChannelsResponse{Channels: make([]notificationChannelResponse, 0, len(channels))}
	for _, channel := range channels {
		response.Channels = append(response.Channels, newNotificationChannelResponse(channel))
	}
	return c.JSON(http.StatusOK, response)
}

func (h notificationHandler) create(c echo.Context) error {
	actor, err := h.authorize(c)
	if err != nil {
		return err
	}
	var request notificationChannelRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid notification channel request"})
	}
	channel, err := h.service.CreateNotificationChannel(c.Request().Context(), c.Param("slug"), domain.NotificationChannelInput{
		Name:        request.Name,
		Type:        domain.NotificationChannelType(request.Type),
		WebhookURL:  request.WebhookURL,
		Secret:      request.Secret,
		Events:      notificationEventsFromRequest(request.Events),
		Enabled:     request.Enabled,
		ActorUserID: actor,
	})
	if err != nil {
		return notificationErrorResponse(c, err)
	}
	return c.JSON(http.StatusCreated, notificationChannelDetailResponse{Channel: newNotificationChannelResponse(channel)})
}

func (h notificationHandler) update(c echo.Context) error {
	if _, err := h.authorize(c); err != nil {
		return err
	}
	var request notificationChannelRequest
	if err := c.Bind(&request); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid notification channel request"})
	}
	channel, err := h.service.UpdateNotificationChannel(c.Request().Context(), c.Param("slug"), c.Param("id"), domain.NotificationChannelInput{
		Name:       request.Name,
		Type:       domain.NotificationChannelType(request.Type),
		WebhookURL: request.WebhookURL,
		Secret:     request.Secret,
		Events:     notificationEventsFromRequest(request.Events),
		Enabled:    request.Enabled,
	})
	if err != nil {
		return notificationErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, notificationChannelDetailResponse{Channel: newNotificationChannelResponse(channel)})
}

func (h notificationHandler) delete(c echo.Context) error {
	if _, err := h.authorize(c); err != nil {
		return err
	}
	if err := h.service.DeleteNotificationChannel(c.Request().Context(), c.Param("slug"), c.Param("id")); err != nil {
		return notificationErrorResponse(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// test 同步发送一条示例消息。发送失败时返回飞书给出的原因，方便核对地址和签名。
func (h notificationHandler) test(c echo.Context) error {
	actor, err := h.authorize(c)
	if err != nil {
		return err
	}
	mentioned, err := h.service.SendTestNotification(c.Request().Context(), c.Param("slug"), c.Param("id"), actor)
	if err != nil {
		if errors.Is(err, domain.ErrNotificationChannelNotFound) || errors.Is(err, domain.ErrApplicationNotFound) ||
			errors.Is(err, domain.ErrFeishuAuthNotConfigured) {
			return notificationErrorResponse(c, err)
		}
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "notification send failed", "message": err.Error()})
	}
	return c.JSON(http.StatusOK, notificationTestResponse{Mentioned: mentioned})
}

func (h notificationHandler) deliveries(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "notification service unavailable"})
	}
	deliveries, err := h.service.ListNotificationDeliveries(c.Request().Context(), c.Param("slug"), c.Param("id"))
	if err != nil {
		return notificationErrorResponse(c, err)
	}
	response := notificationDeliveriesResponse{Deliveries: make([]notificationDeliveryResponse, 0, len(deliveries))}
	for _, delivery := range deliveries {
		item := notificationDeliveryResponse{
			ID:        delivery.ID,
			EventType: string(delivery.EventType),
			Status:    string(delivery.Status),
			Attempts:  delivery.Attempts,
			LastError: delivery.LastError,
			CreatedAt: formatTime(delivery.CreatedAt),
		}
		if delivery.SentAt != nil {
			sentAt := formatTime(*delivery.SentAt)
			item.SentAt = &sentAt
		}
		response.Deliveries = append(response.Deliveries, item)
	}
	return c.JSON(http.StatusOK, response)
}

func newNotificationChannelResponse(channel domain.NotificationChannel) notificationChannelResponse {
	events := make([]string, 0, len(channel.Events))
	for _, event := range channel.Events {
		events = append(events, string(event))
	}
	return notificationChannelResponse{
		ID:             channel.ID,
		Name:           channel.Name,
		Type:           string(channel.Type),
		WebhookPreview: channel.WebhookPreview,
		HasSecret:      channel.Secret != "",
		Events:         events,
		Enabled:        channel.Enabled,
		CreatedAt:      formatTime(channel.CreatedAt),
		UpdatedAt:      formatTime(channel.UpdatedAt),
	}
}

func notificationEventsFromRequest(values []string) []domain.NotificationEvent {
	events := make([]domain.NotificationEvent, 0, len(values))
	for _, value := range values {
		events = append(events, domain.NotificationEvent(value))
	}
	return events
}

func notificationErrorResponse(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidNotificationInput):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid notification channel request"})
	case errors.Is(err, domain.ErrApplicationNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "application not found"})
	case errors.Is(err, domain.ErrNotificationChannelNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "notification channel not found"})
	case errors.Is(err, domain.ErrFeishuAuthNotConfigured):
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "secret box not configured"})
	case errors.Is(err, domain.ErrForbidden):
		return c.JSON(http.StatusForbidden, map[string]string{"error": "forbidden"})
	default:
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}
