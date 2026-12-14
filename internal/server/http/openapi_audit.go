package httpserver

import (
	"net/http"

	"forge-server/internal/domain"

	"github.com/getkin/kin-openapi/openapi3"
)

// addAuditOpenAPI 注册审计日志的查询接口和组件，见 docs/audit-logs.md。
func addAuditOpenAPI(doc *openapi3.T) {
	schemas := doc.Components.Schemas
	params := openapi3.NewObjectSchema().WithAdditionalProperties(stringSchema("Path parameter value."))
	params.Description = "Path parameters of the request, for example {\"id\": \"...\"}."
	request := openapi3.NewObjectSchema().WithAnyAdditionalProperties()
	request.Description = "Request body as submitted, with secret fields replaced by ******. Empty strings are kept to show a secret was left unchanged. {\"_truncated\": true, \"bytes\": n} when the body exceeded 16 KiB; null when there was no JSON body."
	request.Nullable = true
	schemas["AuditLog"] = schemaValue(objectSchema("id", "actorUserId", "actorName", "action", "resourceType", "resourceId", "method", "path", "route", "params", "request", "status", "success", "requestId", "ip", "userAgent", "createdAt").
		WithProperty("id", int64Schema("Audit log id.")).
		WithProperty("actorUserId", stringSchema("Console user who made the request.")).
		WithProperty("actorName", stringSchema("User name at the time of the request.")).
		WithProperty("action", stringSchema("What was done, for example storage.update, release.create, "+domain.AuditActionLogin+", "+domain.AuditActionSwitchTenant+". Unregistered write routes are recorded as \"<method> <route>\".")).
		WithProperty("resourceType", stringSchema("Type of the resource, for example application, storage, release. Sub-resources of an application (members, channels, notification channels, signing, health policies) are recorded as application.")).
		WithProperty("resourceId", stringSchema("Id, slug or code of the resource; empty when unknown, for example a failed create.")).
		WithProperty("method", stringSchema("HTTP method.")).
		WithProperty("path", stringSchema("Request path.")).
		WithProperty("route", stringSchema("Route template without /api/v1, for example /storage/configurations/:id.")).
		WithProperty("params", params).
		WithProperty("request", request).
		WithProperty("status", int32Schema("HTTP status code of the response.")).
		WithProperty("success", boolSchema("Whether status is below 400. Failed attempts, such as permission denied, are recorded too.")).
		WithProperty("requestId", stringSchema("X-Request-Id of the request, for matching server logs.")).
		WithProperty("ip", stringSchema("Client IP as seen through the proxy (X-Forwarded-For).")).
		WithProperty("userAgent", stringSchema("User agent.")).
		WithProperty("createdAt", dateTimeSchema("Time of the request.")))
	schemas["AuditLogsResponse"] = schemaValue(objectSchema("logs", "pagination").
		WithPropertyRef("logs", arraySchemaRef("AuditLog")).
		WithPropertyRef("pagination", schemaRef("Pagination")))
	schemas["AuditLogDetailResponse"] = schemaValue(objectSchema("log").WithPropertyRef("log", schemaRef("AuditLog")))

	forbidden := response(http.StatusForbidden, "Only SuperAdmin, TenantAdmin and Auditor can view audit logs (audit:view).", schemaRef("ErrorResponse"))
	unauthorized := response(http.StatusUnauthorized, "Console session is required.", schemaRef("ErrorResponse"))
	list := operation("listAuditLogs", "List audit logs of the current tenant", []string{"Audit"}, responses(
		response(http.StatusOK, "Latest first. Retained for 365 days.", schemaRef("AuditLogsResponse")),
		response(http.StatusBadRequest, "error is \"invalid audit log filter\".", schemaRef("ErrorResponse")),
		unauthorized, forbidden,
		response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
	))
	list.Parameters = append(openapi3.Parameters{
		{Value: openapi3.NewQueryParameter("action").WithDescription("Filter by action.").WithSchema(stringSchema("Action."))},
		{Value: openapi3.NewQueryParameter("resourceType").WithDescription("Filter by resource type.").WithSchema(stringSchema("Resource type."))},
		{Value: openapi3.NewQueryParameter("resourceId").WithDescription("Filter by resource id; combine with resourceType.").WithSchema(stringSchema("Resource id."))},
		{Value: openapi3.NewQueryParameter("actorUserId").WithDescription("Filter by user.").WithSchema(stringSchema("User id."))},
		{Value: openapi3.NewQueryParameter("result").WithDescription("success: status below 400; failure: 400 and above.").WithSchema(enumStringSchema("Result filter.", "", domain.AuditResultSuccess, domain.AuditResultFailure))},
	}, paginationParameters()...)
	doc.Paths.Set("/api/v1/audit-logs", &openapi3.PathItem{Get: list})

	get := operation("getAuditLog", "Get an audit log", []string{"Audit"}, responses(
		response(http.StatusOK, "Audit log.", schemaRef("AuditLogDetailResponse")),
		unauthorized, forbidden,
		response(http.StatusNotFound, "error is \"audit log not found\"; logs of other tenants are not found either.", schemaRef("ErrorResponse")),
		response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
	))
	get.Parameters = openapi3.Parameters{{Value: openapi3.NewPathParameter("id").WithDescription("Audit log id.").WithRequired(true).WithSchema(int64Schema("Audit log id."))}}
	doc.Paths.Set("/api/v1/audit-logs/{id}", &openapi3.PathItem{Get: get})
}
