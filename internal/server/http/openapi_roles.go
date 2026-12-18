package httpserver

import (
	"net/http"

	"forge-server/internal/domain"

	"github.com/getkin/kin-openapi/openapi3"
)

func permissionArraySchema(description string) *openapi3.Schema {
	values := []string{}
	for _, permission := range domain.AllPermissions() {
		values = append(values, string(permission))
	}
	schema := openapi3.NewArraySchema()
	schema.Description = description
	schema.Items = schemaValue(enumStringSchema("Permission.", values...))
	return schema
}

// addRolesOpenAPI 注册权限清单、角色、授权和角色申请接口，见 docs/permissions.md。
func addRolesOpenAPI(doc *openapi3.T) {
	schemas := doc.Components.Schemas
	scope := func(description string) *openapi3.Schema {
		return enumStringSchema(description, string(domain.RoleScopeTenant), string(domain.RoleScopeApplication))
	}

	schemas["SessionRole"] = schemaValue(objectSchema("key", "name").
		WithProperty("key", stringSchema("Role key.")).
		WithProperty("name", stringSchema("Role display name.")).
		WithProperty("expiresAt", stringSchema("Expiry time (RFC3339); omitted when permanent.")))
	schemas["RoleUser"] = schemaValue(objectSchema("id", "name", "avatarUrl").
		WithProperty("id", stringSchema("User id.")).
		WithProperty("name", stringSchema("User name.")).
		WithProperty("avatarUrl", stringSchema("Avatar URL.")))
	schemas["PermissionInfo"] = schemaValue(objectSchema("key", "scope", "group", "name", "description").
		WithProperty("key", func() *openapi3.Schema {
			values := make([]string, 0, len(domain.PermissionCatalog))
			for _, info := range domain.PermissionCatalog {
				values = append(values, string(info.Key))
			}
			return enumStringSchema("Permission key, for example release:create.", values...)
		}()).
		WithProperty("scope", scope("tenant: only in tenant roles; application: in both role scopes.")).
		WithProperty("group", stringSchema("Display group.")).
		WithProperty("name", stringSchema("Display name.")).
		WithProperty("description", stringSchema("What the permission allows.")))
	schemas["PermissionsResponse"] = schemaValue(objectSchema("permissions").WithPropertyRef("permissions", arraySchemaRef("PermissionInfo")))
	schemas["Role"] = schemaValue(objectSchema("key", "name", "description", "scope", "builtin", "permissions", "bindingCount", "updatedAt").
		WithProperty("key", stringSchema("Builtin role key (TenantAdmin, ReleaseAdmin, Auditor, Owner, Developer, QA, Release) or custom role id (role-...).")).
		WithProperty("name", stringSchema("Display name.")).
		WithProperty("description", stringSchema("Description.")).
		WithProperty("scope", scope("Role scope. Application permissions in a tenant role apply to every application.")).
		WithProperty("builtin", boolSchema("Builtin roles are defined in code and read only.")).
		WithProperty("permissions", permissionArraySchema("Permissions of the role, in catalog order.")).
		WithProperty("bindingCount", int32Schema("Number of grants in the current tenant, including expired ones.")).
		WithProperty("updatedAt", stringSchema("Last update time of a custom role; empty for builtin roles.")))
	schemas["RolesResponse"] = schemaValue(objectSchema("roles").WithPropertyRef("roles", arraySchemaRef("Role")))
	schemas["RoleRequestBody"] = schemaValue(objectSchema("name", "permissions").
		WithProperty("name", stringSchema("Unique in the tenant, at most 32 characters, different from builtin role names.")).
		WithProperty("description", stringSchema("At most 200 characters.")).
		WithProperty("scope", scope("Required on create; ignored on update (scope cannot change).")).
		WithProperty("permissions", permissionArraySchema("At least one. Application roles accept only application permissions.")))
	schemas["RoleBinding"] = schemaValue(objectSchema("id", "user", "userEmail", "roleKey", "roleName", "roleScope", "applicationId", "applicationSlug", "applicationName", "expiresAt", "expired", "source", "requestId", "grantedBy", "createdAt", "updatedAt").
		WithProperty("id", stringSchema("Grant id.")).
		WithPropertyRef("user", schemaRef("RoleUser")).
		WithProperty("userEmail", stringSchema("User email.")).
		WithProperty("roleKey", stringSchema("Role key.")).
		WithProperty("roleName", stringSchema("Role display name.")).
		WithProperty("roleScope", scope("Role scope.")).
		WithProperty("applicationId", stringSchema("Application id; empty for tenant grants.")).
		WithProperty("applicationSlug", stringSchema("Application slug; empty for tenant grants.")).
		WithProperty("applicationName", stringSchema("Application name; empty for tenant grants.")).
		WithProperty("expiresAt", stringSchema("Expiry time (RFC3339); empty when permanent.")).
		WithProperty("expired", boolSchema("Whether the grant has expired and no longer applies.")).
		WithProperty("source", enumStringSchema("How the grant was created.", string(domain.RoleBindingSourceDirect), string(domain.RoleBindingSourceRequest), string(domain.RoleBindingSourceBootstrap), string(domain.RoleBindingSourceMigration))).
		WithProperty("requestId", stringSchema("Role request id when source is request.")).
		WithProperty("grantedBy", nullableSchemaRef("RoleUser", "Who granted it; null for bootstrap and migrated grants.")).
		WithProperty("createdAt", dateTimeSchema("First grant time.")).
		WithProperty("updatedAt", dateTimeSchema("Last re-grant time.")))
	schemas["RoleBindingsResponse"] = schemaValue(objectSchema("bindings").WithPropertyRef("bindings", arraySchemaRef("RoleBinding")))
	schemas["RoleBindingRequest"] = schemaValue(objectSchema("userId", "roleKey").
		WithProperty("userId", stringSchema("User of the current tenant. Cannot be yourself.")).
		WithProperty("roleKey", stringSchema("Role key.")).
		WithProperty("applicationId", stringSchema("Required for application roles; must be empty for tenant roles.")).
		WithProperty("durationDays", int32Schema("1-365 days from now; 0 or omitted means permanent. Re-granting the same role updates the expiry.")))
	schemas["RoleRequest"] = schemaValue(objectSchema("id", "requester", "roleKey", "roleName", "roleScope", "applicationId", "applicationSlug", "applicationName", "reason", "durationDays", "status", "reviewer", "reviewComment", "reviewedAt", "createdAt").
		WithProperty("id", stringSchema("Request id.")).
		WithPropertyRef("requester", schemaRef("RoleUser")).
		WithProperty("roleKey", stringSchema("Role key.")).
		WithProperty("roleName", stringSchema("Role display name.")).
		WithProperty("roleScope", scope("Role scope.")).
		WithProperty("applicationId", stringSchema("Application id; empty for tenant roles.")).
		WithProperty("applicationSlug", stringSchema("Application slug.")).
		WithProperty("applicationName", stringSchema("Application name.")).
		WithProperty("reason", stringSchema("Why the role is needed.")).
		WithProperty("durationDays", int32Schema("Requested duration in days, counted from approval; 0 means permanent.")).
		WithProperty("status", enumStringSchema("Request status.", string(domain.RoleRequestPending), string(domain.RoleRequestApproved), string(domain.RoleRequestRejected), string(domain.RoleRequestCanceled))).
		WithProperty("reviewer", nullableSchemaRef("RoleUser", "Who approved or rejected it; null while pending or when canceled.")).
		WithProperty("reviewComment", stringSchema("Review comment; required when rejected.")).
		WithProperty("reviewedAt", stringSchema("When it was approved, rejected or canceled (RFC3339); empty while pending.")).
		WithProperty("createdAt", dateTimeSchema("Submit time.")))
	schemas["RoleRequestsResponse"] = schemaValue(objectSchema("requests").WithPropertyRef("requests", arraySchemaRef("RoleRequest")))
	schemas["RoleRequestCreateRequest"] = schemaValue(objectSchema("roleKey", "reason").
		WithProperty("roleKey", stringSchema("Role key.")).
		WithProperty("applicationId", stringSchema("Required for application roles; must be empty for tenant roles.")).
		WithProperty("reason", stringSchema("At most 500 characters.")).
		WithProperty("durationDays", int32Schema("1-365 days counted from approval; 0 or omitted means permanent.")))
	schemas["RoleReviewRequest"] = schemaValue(objectSchema().
		WithProperty("comment", stringSchema("Review comment, at most 500 characters. Required when rejecting.")))

	unauthorized := response(http.StatusUnauthorized, "Console session is required.", schemaRef("ErrorResponse"))
	serverError := response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse"))
	tags := []string{"Roles"}
	doc.Tags = append(doc.Tags, &openapi3.Tag{Name: "Roles", Description: "Permission catalog, roles, role grants and role requests. See docs/permissions.md."})
	pathParam := func(name string, description string) *openapi3.ParameterRef {
		return &openapi3.ParameterRef{Value: openapi3.NewPathParameter(name).WithDescription(description).WithRequired(true).WithSchema(stringSchema(description))}
	}
	roleKey := openapi3.Parameters{pathParam("key", "Custom role id (role-...).")}
	grantID := openapi3.Parameters{pathParam("id", "Grant id.")}
	requestID := openapi3.Parameters{pathParam("id", "Role request id.")}

	doc.Paths.Set("/api/v1/permissions", &openapi3.PathItem{Get: operation("listPermissions", "List the permission catalog", tags, responses(
		response(http.StatusOK, "Permissions in display order.", schemaRef("PermissionsResponse")),
		unauthorized,
	))})

	createRole := operation("createRole", "Create a custom role", tags, responses(
		response(http.StatusCreated, "Created role.", schemaRef("Role")),
		response(http.StatusBadRequest, "error is \"invalid role request\".", schemaRef("ErrorResponse")),
		unauthorized,
		response(http.StatusForbidden, "Requires role:manage.", schemaRef("ErrorResponse")),
		response(http.StatusConflict, "error is \"role name already exists\".", schemaRef("ErrorResponse")),
		serverError,
	))
	createRole.RequestBody = requestBody("Custom role.", schemaRef("RoleRequestBody"))
	doc.Paths.Set("/api/v1/roles", &openapi3.PathItem{
		Get: operation("listRoles", "List builtin and custom roles", tags, responses(
			response(http.StatusOK, "Builtin roles first, then custom roles of the current tenant.", schemaRef("RolesResponse")),
			unauthorized, serverError,
		)),
		Post: createRole,
	})

	updateRole := operation("updateRole", "Update a custom role", tags, responses(
		response(http.StatusOK, "Updated role. New permissions apply to every holder immediately.", schemaRef("Role")),
		response(http.StatusBadRequest, "error is \"invalid role request\" or \"builtin role is read only\".", schemaRef("ErrorResponse")),
		unauthorized,
		response(http.StatusForbidden, "Requires role:manage.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "error is \"role not found\".", schemaRef("ErrorResponse")),
		response(http.StatusConflict, "error is \"role name already exists\".", schemaRef("ErrorResponse")),
		serverError,
	))
	updateRole.Parameters = roleKey
	updateRole.RequestBody = requestBody("Custom role.", schemaRef("RoleRequestBody"))
	deleteRole := operation("deleteRole", "Delete a custom role", tags, responses(
		responseNoBody(http.StatusNoContent, "Deleted."),
		response(http.StatusBadRequest, "error is \"builtin role is read only\".", schemaRef("ErrorResponse")),
		unauthorized,
		response(http.StatusForbidden, "Requires role:manage.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "error is \"role not found\".", schemaRef("ErrorResponse")),
		response(http.StatusConflict, "error is \"role in use\": the role still has grants or pending requests.", schemaRef("ErrorResponse")),
		serverError,
	))
	deleteRole.Parameters = roleKey
	doc.Paths.Set("/api/v1/roles/{key}", &openapi3.PathItem{Patch: updateRole, Delete: deleteRole})

	listBindings := operation("listRoleBindings", "List role grants", tags, responses(
		response(http.StatusOK, "Grants, oldest first, including expired ones.", schemaRef("RoleBindingsResponse")),
		unauthorized, serverError,
	))
	listBindings.Parameters = openapi3.Parameters{
		{Value: openapi3.NewQueryParameter("applicationId").WithDescription("Application grants of this application; omit for tenant grants.").WithSchema(stringSchema("Application id."))},
		{Value: openapi3.NewQueryParameter("userId").WithDescription("Only grants of this user.").WithSchema(stringSchema("User id."))},
	}
	grant := operation("grantRole", "Grant a role", tags, responses(
		response(http.StatusOK, "The grant.", schemaRef("RoleBinding")),
		response(http.StatusBadRequest, "error is \"invalid role binding request\" or \"cannot grant role to yourself\".", schemaRef("ErrorResponse")),
		unauthorized,
		response(http.StatusForbidden, "Tenant roles require role:manage; application roles require application:member:manage on the application.", schemaRef("ErrorResponse")),
		serverError,
	))
	grant.RequestBody = requestBody("Grant.", schemaRef("RoleBindingRequest"))
	doc.Paths.Set("/api/v1/role-bindings", &openapi3.PathItem{Get: listBindings, Post: grant})

	revoke := operation("revokeRoleBinding", "Revoke a role grant", tags, responses(
		responseNoBody(http.StatusNoContent, "Revoked."),
		unauthorized,
		response(http.StatusForbidden, "Same permission as granting; revoking your own grant needs none.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "error is \"role binding not found\".", schemaRef("ErrorResponse")),
		response(http.StatusConflict, "error is \"application must keep a permanent owner\".", schemaRef("ErrorResponse")),
		serverError,
	))
	revoke.Parameters = grantID
	doc.Paths.Set("/api/v1/role-bindings/{id}", &openapi3.PathItem{Delete: revoke})

	listRequests := operation("listRoleRequests", "List role requests", tags, responses(
		response(http.StatusOK, "Latest first, at most 500.", schemaRef("RoleRequestsResponse")),
		response(http.StatusBadRequest, "error is \"invalid role request\".", schemaRef("ErrorResponse")),
		unauthorized, serverError,
	))
	listRequests.Parameters = openapi3.Parameters{
		{Value: openapi3.NewQueryParameter("view").WithDescription("mine (default): my requests; review: requests the current user can approve, pending only unless status is given.").WithSchema(enumStringSchema("View.", "", string(domain.RoleRequestViewMine), string(domain.RoleRequestViewReview)))},
		{Value: openapi3.NewQueryParameter("status").WithDescription("Filter by status.").WithSchema(enumStringSchema("Status.", "", string(domain.RoleRequestPending), string(domain.RoleRequestApproved), string(domain.RoleRequestRejected), string(domain.RoleRequestCanceled)))},
	}
	createRequest := operation("createRoleRequest", "Request a role", tags, responses(
		response(http.StatusCreated, "Submitted request.", schemaRef("RoleRequest")),
		response(http.StatusBadRequest, "error is \"invalid role request\".", schemaRef("ErrorResponse")),
		unauthorized,
		response(http.StatusConflict, "error is \"role request conflict\": a pending request exists, or the role is already granted permanently.", schemaRef("ErrorResponse")),
		serverError,
	))
	createRequest.RequestBody = requestBody("Role request.", schemaRef("RoleRequestCreateRequest"))
	doc.Paths.Set("/api/v1/role-requests", &openapi3.PathItem{Get: listRequests, Post: createRequest})

	review := func(id string, summary string, ok string) *openapi3.Operation {
		op := operation(id, summary, tags, responses(
			response(http.StatusOK, ok, schemaRef("RoleRequest")),
			response(http.StatusBadRequest, "error is \"invalid role request\" (rejecting needs a comment) or \"cannot grant role to yourself\".", schemaRef("ErrorResponse")),
			unauthorized,
			response(http.StatusForbidden, "Same permission as granting the role.", schemaRef("ErrorResponse")),
			response(http.StatusNotFound, "error is \"role request not found\".", schemaRef("ErrorResponse")),
			response(http.StatusConflict, "error is \"role request is not pending\".", schemaRef("ErrorResponse")),
			serverError,
		))
		op.Parameters = requestID
		op.RequestBody = requestBody("Review.", schemaRef("RoleReviewRequest"))
		return op
	}
	doc.Paths.Set("/api/v1/role-requests/{id}/approve", &openapi3.PathItem{Post: review("approveRoleRequest", "Approve a role request", "Approved; the grant is written in the same transaction, expiry counted from now.")})
	doc.Paths.Set("/api/v1/role-requests/{id}/reject", &openapi3.PathItem{Post: review("rejectRoleRequest", "Reject a role request", "Rejected.")})
	cancel := operation("cancelRoleRequest", "Cancel my role request", tags, responses(
		response(http.StatusOK, "Canceled.", schemaRef("RoleRequest")),
		unauthorized,
		response(http.StatusForbidden, "Only the requester can cancel.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "error is \"role request not found\".", schemaRef("ErrorResponse")),
		response(http.StatusConflict, "error is \"role request is not pending\".", schemaRef("ErrorResponse")),
		serverError,
	))
	cancel.Parameters = requestID
	doc.Paths.Set("/api/v1/role-requests/{id}/cancel", &openapi3.PathItem{Post: cancel})
}
