package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

// 审计日志：控制台的写操作由 auditWrites 中间件统一记录，登录、退出、切换租户由处理函数记录。规则见 docs/audit-logs.md。

const (
	// auditResponseCaptureBytes 是为了取新建资源 ID 最多缓存的响应字节数。
	auditResponseCaptureBytes = 64 << 10
	auditRedacted             = "******"
	apiPrefix                 = "/api/v1"
)

// auditRoute 描述一个路由在审计日志里记成什么。id 的写法：
//   - "param:<name>"：取路径参数；
//   - "response:<a.b>"：新建资源没有路径参数，从响应 JSON 里按路径取；
//   - 空：没有资源 ID。
//
// skip 为 true 的是只读的 POST（预览、测试连接、生成随机令牌），不记录。
type auditRoute struct {
	action       string
	resourceType string
	id           string
	skip         bool
}

// auditRoutes 的键是「方法 + 空格 + 去掉 /api/v1 的路由模板」。控制台的每个写操作都要在这里登记，
// TestAuditRoutesCoverWriteRoutes 会检查遗漏。GET 只有登记了才记录（会改动数据的安装回调）。
var auditRoutes = map[string]auditRoute{
	// 应用及其下属配置：资源都记为应用，按应用筛选就能看到它的全部变更。
	"POST /applications":                                           {action: "application.create", resourceType: "application", id: "response:application.slug"},
	"PATCH /applications/:slug":                                    {action: "application.update", resourceType: "application", id: "param:slug"},
	"DELETE /applications/:slug":                                   {action: "application.delete", resourceType: "application", id: "param:slug"},
	"PATCH /applications/:slug/status":                             {action: "application.update_status", resourceType: "application", id: "param:slug"},
	"POST /roles":                                                  {action: "role.create", resourceType: "role", id: "response:key"},
	"PATCH /roles/:key":                                            {action: "role.update", resourceType: "role", id: "param:key"},
	"DELETE /roles/:key":                                           {action: "role.delete", resourceType: "role", id: "param:key"},
	"POST /role-bindings":                                          {action: "role_binding.grant", resourceType: "role_binding", id: "response:id"},
	"DELETE /role-bindings/:id":                                    {action: "role_binding.revoke", resourceType: "role_binding", id: "param:id"},
	"POST /role-requests":                                          {action: "role_request.create", resourceType: "role_request", id: "response:id"},
	"POST /role-requests/:id/approve":                              {action: "role_request.approve", resourceType: "role_request", id: "param:id"},
	"POST /role-requests/:id/reject":                               {action: "role_request.reject", resourceType: "role_request", id: "param:id"},
	"POST /role-requests/:id/cancel":                               {action: "role_request.cancel", resourceType: "role_request", id: "param:id"},
	"POST /applications/:slug/channels":                            {action: "release_channel.create", resourceType: "application", id: "param:slug"},
	"PATCH /applications/:slug/channels/:code":                     {action: "release_channel.update", resourceType: "application", id: "param:slug"},
	"DELETE /applications/:slug/channels/:code":                    {action: "release_channel.delete", resourceType: "application", id: "param:slug"},
	"POST /applications/:slug/notification-channels":               {action: "notification_channel.create", resourceType: "application", id: "param:slug"},
	"PATCH /applications/:slug/notification-channels/:id":          {action: "notification_channel.update", resourceType: "application", id: "param:slug"},
	"DELETE /applications/:slug/notification-channels/:id":         {action: "notification_channel.delete", resourceType: "application", id: "param:slug"},
	"POST /applications/:slug/notification-channels/:id/test":      {action: "notification_channel.test", resourceType: "application", id: "param:slug"},
	"PATCH /applications/:slug/signing":                            {action: "signing.update", resourceType: "application", id: "param:slug"},
	"POST /applications/:slug/signing/keys":                        {action: "signing_key.create", resourceType: "application", id: "param:slug"},
	"DELETE /applications/:slug/signing/keys/:keyId":               {action: "signing_key.delete", resourceType: "application", id: "param:slug"},
	"PUT /applications/:slug/release-health-policies/:environment": {action: "release_health_policy.update", resourceType: "application", id: "param:slug"},
	"POST /artifact-access-tokens":                                 {action: "access_token.create", resourceType: "access_token", id: "response:token.id"},
	"POST /artifact-access-tokens/generate":                        {skip: true},
	"PATCH /artifact-access-tokens/:id":                            {action: "access_token.update", resourceType: "access_token", id: "param:id"},
	"DELETE /artifact-access-tokens/:id":                           {action: "access_token.delete", resourceType: "access_token", id: "param:id"},
	"POST /build-adapters":                                         {action: "build_adapter.create", resourceType: "build_adapter", id: "response:buildAdapter.id"},
	"POST /build-adapters/render-preview":                          {skip: true},
	"PATCH /build-adapters/:id":                                    {action: "build_adapter.update", resourceType: "build_adapter", id: "param:id"},
	"POST /build-adapters/:id/disable":                             {action: "build_adapter.disable", resourceType: "build_adapter", id: "param:id"},
	"POST /build-adapters/:id/enable":                              {action: "build_adapter.enable", resourceType: "build_adapter", id: "param:id"},
	"POST /build-adapters/:id/render-preview":                      {skip: true},
	"POST /builds":                                                 {action: "build.create", resourceType: "build", id: "response:build.id"},
	"POST /builds/:id/cancel":                                      {action: "build.cancel", resourceType: "build", id: "param:id"},
	"POST /builds/:id/retry":                                       {action: "build.retry", resourceType: "build", id: "param:id"},
	"POST /code-source-connections":                                {action: "code_source.create", resourceType: "code_source", id: "response:connection.id"},
	"PATCH /code-source-connections/:id":                           {action: "code_source.update", resourceType: "code_source", id: "param:id"},
	"DELETE /code-source-connections/:id":                          {action: "code_source.delete", resourceType: "code_source", id: "param:id"},
	"POST /code-source-connections/:id/verify":                     {action: "code_source.verify", resourceType: "code_source", id: "param:id"},
	"GET /code-sources/github/install/callback":                    {action: "code_source.github_install", resourceType: "code_source"},
	"POST /environments":                                           {action: "environment.create", resourceType: "environment", id: "response:environment.id"},
	"PUT /environments/order":                                      {action: "environment.reorder", resourceType: "environment"},
	"PATCH /environments/:code":                                    {action: "environment.update", resourceType: "environment", id: "param:code"},
	"POST /feishu/users":                                           {skip: true},
	"POST /me/test-accounts":                                       {action: "test_account.add", resourceType: "user"},
	"DELETE /me/test-accounts/:environment/:userId":                {action: "test_account.remove", resourceType: "user", id: "param:userId"},
	"POST /modules":                                                {action: "module.create", resourceType: "module", id: "response:module.id"},
	"PATCH /modules/:id":                                           {action: "module.update", resourceType: "module", id: "param:id"},
	"DELETE /modules/:id":                                          {action: "module.delete", resourceType: "module", id: "param:id"},
	"PUT /modules/:id/build-variables":                             {action: "build_variable.upsert", resourceType: "module", id: "param:id"},
	"DELETE /modules/:id/build-variables":                          {action: "build_variable.delete", resourceType: "module", id: "param:id"},
	"POST /releases":                                               {action: "release.create", resourceType: "release", id: "response:release.id"},
	"PATCH /releases/:id/gray-percentage":                          {action: "release.update_gray_percentage", resourceType: "release", id: "param:id"},
	"POST /releases/:id/deactivate":                                {action: "release.deactivate", resourceType: "release", id: "param:id"},
	"POST /releases/:id/rollback":                                  {action: "release.rollback", resourceType: "release", id: "param:id"},
	"POST /releases/:id/rollout/advance":                           {action: "release.rollout_advance", resourceType: "release", id: "param:id"},
	"POST /releases/:id/rollout/pause":                             {action: "release.rollout_pause", resourceType: "release", id: "param:id"},
	"POST /releases/:id/rollout/resume":                            {action: "release.rollout_resume", resourceType: "release", id: "param:id"},
	"POST /storage/configurations":                                 {action: "storage.create", resourceType: "storage", id: "response:configuration.id"},
	"POST /storage/configurations/test":                            {skip: true},
	"PATCH /storage/configurations/:id":                            {action: "storage.update", resourceType: "storage", id: "param:id"},
	"DELETE /storage/configurations/:id":                           {action: "storage.delete", resourceType: "storage", id: "param:id"},
	"POST /tenants":                                                {action: "tenant.create", resourceType: "tenant", id: "response:tenant.id"},
	"PATCH /tenants/:id":                                           {action: "tenant.update", resourceType: "tenant", id: "param:id"},
	"POST /test-plans":                                             {action: "test_plan.create", resourceType: "test_plan", id: "response:testPlan.id"},
	"PATCH /test-plans/:id":                                        {action: "test_plan.update", resourceType: "test_plan", id: "param:id"},
	"POST /test-plans/:id/close":                                   {action: "test_plan.close", resourceType: "test_plan", id: "param:id"},
	"POST /test-plans/:id/extend":                                  {action: "test_plan.extend", resourceType: "test_plan", id: "param:id"},
	"POST /test-plans/:id/join":                                    {action: "test_plan.join", resourceType: "test_plan", id: "param:id"},
	"POST /test-plans/:id/leave":                                   {action: "test_plan.leave", resourceType: "test_plan", id: "param:id"},
	"POST /test-plans/:id/members":                                 {action: "test_plan.member_add", resourceType: "test_plan", id: "param:id"},
	"DELETE /test-plans/:id/members/:userId":                       {action: "test_plan.member_remove", resourceType: "test_plan", id: "param:id"},
	"PUT /test-plans/:id/items/:moduleId":                          {action: "test_plan.item_set", resourceType: "test_plan", id: "param:id"},
	"DELETE /test-plans/:id/items/:moduleId":                       {action: "test_plan.item_remove", resourceType: "test_plan", id: "param:id"},
}

// sensitiveAuditKeys 里的片段出现在字段名里（不区分大小写）时，字符串值替换成 ******。
var sensitiveAuditKeys = []string{"secret", "token", "password", "privatekey", "private_key", "webhook", "credential", "apikey", "api_key", "cipher", "pem"}

func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// auditWrites 记录控制台会话发起的写操作，包括失败的（例如没有权限）。必须挂在 requireConsoleSession 之后。
func auditWrites(service AuditService) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if service == nil {
				return next(c)
			}
			request := c.Request()
			route, mapped := auditRoutes[request.Method+" "+strings.TrimPrefix(c.Path(), apiPrefix)]
			if route.skip || !mapped && !isWriteMethod(request.Method) {
				return next(c)
			}

			body := readAuditRequestBody(request)
			var capture *auditResponseCapture
			if strings.HasPrefix(route.id, "response:") {
				capture = &auditResponseCapture{ResponseWriter: c.Response().Writer}
				c.Response().Writer = capture
			}
			err := next(c)

			session, ok := consoleSession(c)
			if !ok {
				return err
			}
			log := newAuditLog(c, session, auditStatus(c, err))
			if mapped {
				log.Action, log.ResourceType, log.ResourceID = route.action, route.resourceType, auditResourceID(c, route.id, capture)
			} else {
				// 没登记的写操作照样记录，动作写成方法和路由，提醒补登记。
				log.Action = strings.ToLower(request.Method) + " " + strings.TrimPrefix(c.Path(), apiPrefix)
			}
			log.Request = redactAuditRequest(body)
			service.Record(request.Context(), log)
			return err
		}
	}
}

// recordAuthAudit 记录登录、退出、切换租户。这些请求不在控制台会话的路由组里，由处理函数在成功后调用。
func recordAuthAudit(c echo.Context, service AuditService, action string, session domain.ConsoleSession, status int) {
	if service == nil || session.ActiveTenant.ID == "" {
		return
	}
	log := newAuditLog(c, session, status)
	log.Action, log.ResourceType, log.ResourceID = action, "user", session.User.ID
	service.Record(c.Request().Context(), log)
}

func newAuditLog(c echo.Context, session domain.ConsoleSession, status int) domain.AuditLog {
	request := c.Request()
	params := map[string]string{}
	for i, name := range c.ParamNames() {
		if i < len(c.ParamValues()) {
			params[name] = c.ParamValues()[i]
		}
	}
	return domain.AuditLog{
		TenantID:    session.ActiveTenant.ID,
		ActorUserID: session.User.ID,
		ActorName:   session.User.Name,
		Method:      request.Method,
		Path:        request.URL.Path,
		Route:       strings.TrimPrefix(c.Path(), apiPrefix),
		Params:      params,
		Status:      status,
		RequestID:   c.Response().Header().Get(echo.HeaderXRequestID),
		IP:          c.RealIP(),
		UserAgent:   request.UserAgent(),
	}
}

// auditStatus 返回响应状态码。处理函数返回错误、还没写出响应时，状态码由 Echo 的错误处理决定。
func auditStatus(c echo.Context, err error) int {
	if c.Response().Committed {
		return c.Response().Status
	}
	var httpErr *echo.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Code
	}
	if err != nil {
		return http.StatusInternalServerError
	}
	return c.Response().Status
}

// readAuditRequestBody 读出请求体并放回去，处理函数照常读取。
func readAuditRequestBody(request *http.Request) []byte {
	if request.Body == nil || request.Body == http.NoBody {
		return nil
	}
	body, err := io.ReadAll(request.Body)
	_ = request.Body.Close()
	request.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	return body
}

// redactAuditRequest 把请求体转成要保存的 JSON：敏感字段的字符串值换成 ******（空字符串保留，用来区分「没改」），
// 密钥类构建变量的 value 也脱敏；太大时只记 {"_truncated": true}；不是 JSON 时返回 nil。
func redactAuditRequest(body []byte) json.RawMessage {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if len(body) > domain.MaxAuditRequestBytes {
		return json.RawMessage(`{"_truncated":true,"bytes":` + strconv.Itoa(len(body)) + `}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil
	}
	redacted, err := json.Marshal(redactAuditValue(value))
	if err != nil {
		return nil
	}
	return redacted
}

func redactAuditValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		isSecret, _ := typed["isSecret"].(bool)
		for key, item := range typed {
			if isSensitiveAuditKey(key) || isSecret && key == "value" {
				typed[key] = redactAuditLeaf(item)
				continue
			}
			typed[key] = redactAuditValue(item)
		}
		return typed
	case []any:
		for i, item := range typed {
			typed[i] = redactAuditValue(item)
		}
		return typed
	default:
		return value
	}
}

// redactAuditLeaf 脱敏一个敏感字段的值：非空字符串和嵌套结构都替换掉，布尔和数字（例如 isSecret）保留。
func redactAuditLeaf(value any) any {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return typed
		}
		return auditRedacted
	case map[string]any, []any:
		return auditRedacted
	default:
		return value
	}
}

func isSensitiveAuditKey(key string) bool {
	lower := strings.ToLower(key)
	for _, fragment := range sensitiveAuditKeys {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}

// auditResourceID 按登记的写法取资源 ID。
func auditResourceID(c echo.Context, spec string, capture *auditResponseCapture) string {
	switch {
	case strings.HasPrefix(spec, "param:"):
		return c.Param(strings.TrimPrefix(spec, "param:"))
	case strings.HasPrefix(spec, "response:") && capture != nil:
		var value any
		if err := json.Unmarshal(capture.body.Bytes(), &value); err != nil {
			return ""
		}
		for _, segment := range strings.Split(strings.TrimPrefix(spec, "response:"), ".") {
			object, ok := value.(map[string]any)
			if !ok {
				return ""
			}
			value = object[segment]
		}
		id, _ := value.(string)
		return id
	}
	return ""
}

// auditResponseCapture 在写出响应的同时缓存前 auditResponseCaptureBytes 字节，用来取新建资源的 ID。
type auditResponseCapture struct {
	http.ResponseWriter
	body bytes.Buffer
}

func (w *auditResponseCapture) Write(data []byte) (int, error) {
	if remaining := auditResponseCaptureBytes - w.body.Len(); remaining > 0 {
		w.body.Write(data[:min(len(data), remaining)])
	}
	return w.ResponseWriter.Write(data)
}

func (w *auditResponseCapture) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *auditResponseCapture) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// 查询接口。

type auditLogResponse struct {
	ID           int64             `json:"id"`
	ActorUserID  string            `json:"actorUserId"`
	ActorName    string            `json:"actorName"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resourceType"`
	ResourceID   string            `json:"resourceId"`
	Method       string            `json:"method"`
	Path         string            `json:"path"`
	Route        string            `json:"route"`
	Params       map[string]string `json:"params"`
	Request      json.RawMessage   `json:"request"`
	Status       int               `json:"status"`
	Success      bool              `json:"success"`
	RequestID    string            `json:"requestId"`
	IP           string            `json:"ip"`
	UserAgent    string            `json:"userAgent"`
	CreatedAt    string            `json:"createdAt"`
}

type auditLogsResponse struct {
	Logs       []auditLogResponse `json:"logs"`
	Pagination paginationResponse `json:"pagination"`
}

type auditLogDetailResponse struct {
	Log auditLogResponse `json:"log"`
}

type auditHandler struct {
	authService AuthorizationService
	service     AuditService
}

func registerAuditRoutes(group *echo.Group, service AuditService, authService AuthorizationService) {
	handler := auditHandler{authService: authService, service: service}
	group.GET("/audit-logs", handler.list)
	group.GET("/audit-logs/:id", handler.get)
}

func (h auditHandler) list(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "audit service unavailable"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionAuditView, domain.AuthorizationResource{}); err != nil {
		return err
	}
	pagination, ok := requestPagination(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid audit log filter"})
	}
	logs, total, err := h.service.ListAuditLogs(c.Request().Context(), domain.AuditLogFilters{
		Action:       c.QueryParam("action"),
		ResourceType: c.QueryParam("resourceType"),
		ResourceID:   c.QueryParam("resourceId"),
		ActorUserID:  c.QueryParam("actorUserId"),
		Result:       c.QueryParam("result"),
		Pagination:   pagination,
	})
	if err != nil {
		return auditErrorResponse(c, err)
	}
	responses := make([]auditLogResponse, 0, len(logs))
	for _, log := range logs {
		responses = append(responses, newAuditLogResponse(log))
	}
	return c.JSON(http.StatusOK, auditLogsResponse{Logs: responses, Pagination: newPaginationResponse(pagination, total)})
}

func (h auditHandler) get(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "audit service unavailable"})
	}
	if err := authorizeCurrentUser(c, h.authService, domain.PermissionAuditView, domain.AuthorizationResource{}); err != nil {
		return err
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "audit log not found"})
	}
	log, err := h.service.GetAuditLog(c.Request().Context(), id)
	if err != nil {
		return auditErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, auditLogDetailResponse{Log: newAuditLogResponse(log)})
}

func auditErrorResponse(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidAuditLogFilter):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid audit log filter"})
	case errors.Is(err, domain.ErrAuditLogNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "audit log not found"})
	default:
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}

func newAuditLogResponse(log domain.AuditLog) auditLogResponse {
	request := log.Request
	if len(request) == 0 {
		request = json.RawMessage("null")
	}
	params := log.Params
	if params == nil {
		params = map[string]string{}
	}
	return auditLogResponse{
		ID:           log.ID,
		ActorUserID:  log.ActorUserID,
		ActorName:    log.ActorName,
		Action:       log.Action,
		ResourceType: log.ResourceType,
		ResourceID:   log.ResourceID,
		Method:       log.Method,
		Path:         log.Path,
		Route:        log.Route,
		Params:       params,
		Request:      request,
		Status:       log.Status,
		Success:      log.Succeeded(),
		RequestID:    log.RequestID,
		IP:           log.IP,
		UserAgent:    log.UserAgent,
		CreatedAt:    formatTime(log.CreatedAt),
	}
}
