package httpserver

import (
	"net/http"

	"forge-server/internal/domain"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v4"
)

func registerOpenAPIRoutes(e *echo.Echo) {
	e.GET("/openapi.json", func(c echo.Context) error {
		return c.JSON(http.StatusOK, openAPIDocument())
	})
}

func openAPIDocument() *openapi3.T {
	doc := baseOpenAPIDocument()
	addTestPlanOpenAPI(doc)
	addReleaseOperationsOpenAPI(doc)
	addReleaseChannelsOpenAPI(doc)
	addArtifactSigningOpenAPI(doc)
	addReleaseHealthOpenAPI(doc)
	addAuditOpenAPI(doc)
	addRolesOpenAPI(doc)
	return doc
}

func baseOpenAPIDocument() *openapi3.T {
	return &openapi3.T{
		OpenAPI: "3.0.3",
		Info: &openapi3.Info{
			Title:       "forge-server API",
			Description: "RN Bundle platform backend API.",
			Version:     "0.1.0",
		},
		Servers: openapi3.Servers{
			{
				URL:         "/",
				Description: "Current host",
			},
		},
		Tags: openapi3.Tags{
			{
				Name:        "System",
				Description: "Service health and diagnostics.",
			},
			{
				Name:        "Dashboard",
				Description: "Forge console dashboard aggregation.",
			},
			{
				Name:        "Environments",
				Description: "Runtime environment management.",
			},
			{
				Name:        "Applications",
				Description: "Host application management.",
			},
			{
				Name:        "Modules",
				Description: "RN module repository binding management.",
			},
			{
				Name:        "Builds",
				Description: "RN JS bundle build record management.",
			},
			{
				Name:        "Audit",
				Description: "Audit logs of console write operations, logins and tenant switches.",
			},
			{
				Name:        "BuildAdapters",
				Description: "Platform managed build adapters: reusable Dockerfile templates, helper files and parameter definitions.",
			},
			{
				Name:        "Artifacts",
				Description: "RN JS bundle artifact download and application manifest APIs.",
			},
			{
				Name:        "AccessTokens",
				Description: "Artifact access token management.",
			},
			{
				Name:        "Releases",
				Description: "RN JS bundle release routing and artifact resolution.",
			},
			{
				Name:        "CodeSources",
				Description: "Code source connections (GitHub App installations, GitLab access tokens) and repository discovery.",
			},
			{
				Name:        "Webhooks",
				Description: "Code source provider webhook receivers. No console session; verified by each provider.",
			},
			{
				Name:        "Storage",
				Description: "S3-compatible storage configuration management.",
			},
			{
				Name:        "Auth",
				Description: "Authentication integrations.",
			},
			{
				Name:        "Feishu",
				Description: "Feishu contact integrations.",
			},
			{
				Name:        "Tenants",
				Description: "Isolated tenants and their Feishu login apps. SuperAdmin only.",
			},
			{
				Name:        "Users",
				Description: "Users of the current tenant.",
			},
			{
				Name:        "Notifications",
				Description: "Application notification channels (Feishu group bots) and their deliveries.",
			},
		},
		Paths: openapi3.NewPaths(
			openapi3.WithPath("/healthz", &openapi3.PathItem{
				Get: operation("getHealth", "Health check", []string{"System"}, responses(
					response(http.StatusOK, "Service is alive.", schemaRef("HealthResponse")),
				)),
			}),
			openapi3.WithPath("/readyz", &openapi3.PathItem{
				Get: operation("getReadiness", "Readiness check", []string{"System"}, responses(
					response(http.StatusOK, "Service dependencies are ready.", schemaRef("ReadinessResponse")),
					response(http.StatusServiceUnavailable, "One or more dependencies are unavailable.", schemaRef("ReadinessResponse")),
				)),
			}),
			openapi3.WithPath("/metrics", &openapi3.PathItem{
				Get: operation("getMetrics", "Build queue metrics in Prometheus text format", []string{"System"}, responses(
					openapi3.WithStatus(http.StatusOK, &openapi3.ResponseRef{Value: openapi3.NewResponse().
						WithDescription("Prometheus text exposition: forge_build_queue_waiting, forge_build_queue_oldest_wait_seconds, forge_build_running, forge_build_workers_active.").
						WithContent(openapi3.NewContentWithSchema(openapi3.NewStringSchema(), []string{"text/plain"}))}),
					responseNoBody(http.StatusUnauthorized, "FORGE_METRICS_TOKEN is configured and the bearer token is missing or wrong."),
					responseNoBody(http.StatusServiceUnavailable, "Queue stats could not be read."),
				)),
			}),
			openapi3.WithPath("/api/v1/ping", &openapi3.PathItem{
				Get: operation("ping", "API smoke check", []string{"System"}, responses(
					response(http.StatusOK, "API is reachable.", schemaRef("PingResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/enums", &openapi3.PathItem{
				Get: operation("listEnums", "List global enum options", []string{"System"}, responses(
					response(http.StatusOK, "Global enum options.", schemaRef("EnumsResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/dashboard", &openapi3.PathItem{
				Get: operation("getDashboard", "Get console dashboard snapshot", []string{"Dashboard"}, responses(
					response(http.StatusOK, "Dashboard snapshot.", schemaRef("DashboardResponse")),
					response(http.StatusUnauthorized, "Console session is required.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					response(http.StatusServiceUnavailable, "Dashboard service is unavailable.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/environments", &openapi3.PathItem{
				Get: operation("listEnvironments", "List environments", []string{"Environments"}, responses(
					response(http.StatusOK, "Environment list.", schemaRef("EnvironmentsResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
				Post: func() *openapi3.Operation {
					op := operation("createEnvironment", "Create environment", []string{"Environments"}, responses(
						response(http.StatusCreated, "Environment created.", schemaRef("EnvironmentDetailResponse")),
						response(http.StatusBadRequest, "Invalid environment request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage environments.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Environment creation payload.", schemaRef("EnvironmentCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/environments/order", &openapi3.PathItem{
				Put: func() *openapi3.Operation {
					op := operation("reorderEnvironments", "Reorder environments", []string{"Environments"}, responses(
						response(http.StatusOK, "Environment list in the new order.", schemaRef("EnvironmentsResponse")),
						response(http.StatusBadRequest, "Invalid environment request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage environments.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "error is \"environment order outdated\": codes is not exactly the current set of environments.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Environment order payload.", schemaRef("EnvironmentOrderRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/environments/{code}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getEnvironmentDetail", "Get environment detail", []string{"Environments"}, responses(
						response(http.StatusOK, "Environment detail.", schemaRef("EnvironmentDetailResponse")),
						response(http.StatusNotFound, "Environment not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = environmentCodeParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateEnvironment", "Update environment", []string{"Environments"}, responses(
						response(http.StatusOK, "Environment updated.", schemaRef("EnvironmentDetailResponse")),
						response(http.StatusBadRequest, "Invalid environment request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage environments.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Environment not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = environmentCodeParameters()
					op.RequestBody = requestBody("Environment update payload.", schemaRef("EnvironmentUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listApplications", "List applications", []string{"Applications"}, responses(
						response(http.StatusOK, "Application list.", schemaRef("ApplicationsResponse")),
						response(http.StatusBadRequest, "Invalid application list filter.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationListParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createApplication", "Create application", []string{"Applications"}, responses(
						response(http.StatusCreated, "Application created.", schemaRef("ApplicationDetailResponse")),
						response(http.StatusBadRequest, "Invalid application request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create applications.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Application slug already exists.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Application create payload.", schemaRef("ApplicationCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/options", &openapi3.PathItem{
				Get: operation("getApplicationOptions", "Get application form options", []string{"Applications"}, responses(
					response(http.StatusOK, "Application form options.", schemaRef("ApplicationOptions")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getApplicationDetail", "Get application detail", []string{"Applications"}, responses(
						response(http.StatusOK, "Application detail.", schemaRef("ApplicationDetailResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationSlugParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateApplication", "Update application", []string{"Applications"}, responses(
						response(http.StatusOK, "Application updated.", schemaRef("ApplicationDetailResponse")),
						response(http.StatusBadRequest, "Invalid application request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot update this application.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationSlugParameters()
					op.RequestBody = requestBody("Application update payload. Slug is immutable.", schemaRef("ApplicationUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteApplication", "Delete application", []string{"Applications"}, responses(
						responseNoBody(http.StatusNoContent, "Application was deleted."),
						response(http.StatusForbidden, "Current user cannot delete this application.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Application is referenced by modules.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationSlugParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/status", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateApplicationStatus", "Update application status", []string{"Applications"}, responses(
						response(http.StatusOK, "Application status updated.", schemaRef("ApplicationDetailResponse")),
						response(http.StatusBadRequest, "Invalid application status request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot update this application status.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationSlugParameters()
					op.RequestBody = requestBody("Application status update payload.", schemaRef("ApplicationStatusUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/delete-check", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("checkApplicationDelete", "Check application delete dependencies", []string{"Applications"}, responses(
						response(http.StatusOK, "Application delete dependency check.", schemaRef("ApplicationDeleteCheck")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = applicationSlugParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listModules", "List modules", []string{"Modules"}, responses(
						response(http.StatusOK, "Module list.", schemaRef("ModulesResponse")),
						response(http.StatusBadRequest, "Invalid module list filter.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleListParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createModule", "Create module", []string{"Modules"}, responses(
						response(http.StatusCreated, "Module created.", schemaRef("ModuleDetailResponse")),
						response(http.StatusBadRequest, "Invalid module request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create modules for this application.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Module id or repository already exists.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Module create payload.", schemaRef("ModuleCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules/{id}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getModule", "Get module detail", []string{"Modules"}, responses(
						response(http.StatusOK, "Module detail.", schemaRef("ModuleDetailResponse")),
						response(http.StatusNotFound, "Module not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleIDParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateModule", "Update module", []string{"Modules"}, responses(
						response(http.StatusOK, "Module updated.", schemaRef("ModuleDetailResponse")),
						response(http.StatusBadRequest, "Invalid module request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot update this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Module repository already exists.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleIDParameters()
					op.RequestBody = requestBody("Module update payload. Module id is immutable.", schemaRef("ModuleUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteModule", "Delete module", []string{"Modules"}, responses(
						responseNoBody(http.StatusNoContent, "Module was deleted."),
						response(http.StatusForbidden, "Current user cannot delete this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Module is referenced.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules/{id}/branches", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("searchModuleBranches", "Search branches of the module repository", []string{"Modules"}, responses(
						response(http.StatusOK, "Matched branch names, at most 50.", schemaRef("ModuleBranchesResponse")),
						response(http.StatusBadRequest, "Code source connection is inactive or request is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create builds for this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module or code source connection not found.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Code source provider request failed.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(moduleIDParameters(), &openapi3.ParameterRef{
						Value: openapi3.NewQueryParameter("query").
							WithDescription("Branch name keyword. Empty lists branches in provider order.").
							WithSchema(stringSchema("Branch name keyword.")),
					})
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules/{id}/branch-commit", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getModuleBranchCommit", "Get the latest commit of a module repository branch", []string{"Modules"}, responses(
						response(http.StatusOK, "Latest commit of the branch.", schemaRef("ModuleBranchCommitResponse")),
						response(http.StatusBadRequest, "Branch is empty, code source connection is inactive or request is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create builds for this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module, code source connection or branch not found.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Code source provider request failed.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(moduleIDParameters(), &openapi3.ParameterRef{
						Value: openapi3.NewQueryParameter("branch").
							WithDescription("Branch name.").
							WithRequired(true).
							WithSchema(stringSchema("Branch name.")),
					})
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules/{id}/compare", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("compareModuleCommits", "Compare two commits of the module repository", []string{"Modules"}, responses(
						response(http.StatusOK, "Direction and differing commits of to relative to from.", schemaRef("ModuleCommitComparisonResponse")),
						response(http.StatusBadRequest, "from or to is empty, code source connection is inactive or request is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module, code source connection or commit not found.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Code source provider request failed.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(moduleIDParameters(),
						&openapi3.ParameterRef{Value: openapi3.NewQueryParameter("from").
							WithDescription("Base commit SHA, usually the build currently online.").
							WithRequired(true).
							WithSchema(stringSchema("Base commit SHA."))},
						&openapi3.ParameterRef{Value: openapi3.NewQueryParameter("to").
							WithDescription("Target commit SHA, usually the build to release.").
							WithRequired(true).
							WithSchema(stringSchema("Target commit SHA."))},
					)
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/modules/{id}/build-variables", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listModuleBuildVariables", "List module build variables", []string{"Modules"}, responses(
						response(http.StatusOK, "Module build variables. Secret values are masked as ******.", schemaRef("BuildVariablesResponse")),
						response(http.StatusForbidden, "Current user cannot manage this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleIDParameters()
					return op
				}(),
				Put: func() *openapi3.Operation {
					op := operation("upsertModuleBuildVariable", "Create or update a module build variable", []string{"Modules"}, responses(
						response(http.StatusOK, "Build variable saved. Secret values are masked as ******.", schemaRef("BuildVariableDetailResponse")),
						response(http.StatusBadRequest, "Invalid build variable request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module or environment not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = moduleIDParameters()
					op.RequestBody = requestBody("Build variable payload. Upserts by key and environmentCode.", schemaRef("BuildVariableUpsertRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteModuleBuildVariable", "Delete a module build variable", []string{"Modules"}, responses(
						responseNoBody(http.StatusNoContent, "Build variable deleted."),
						response(http.StatusBadRequest, "Invalid build variable request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module or build variable not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(moduleIDParameters(), buildVariableDeleteParameters()...)
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/builds", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listBuildRecords", "List RN JS bundle build records", []string{"Builds"}, responses(
						response(http.StatusOK, "Build record list.", schemaRef("BuildRecordsResponse")),
						response(http.StatusBadRequest, "Invalid build filter.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildListParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createBuildRecord", "Create RN JS bundle build record", []string{"Builds"}, responses(
						response(http.StatusCreated, "Build record created.", schemaRef("BuildRecordDetailResponse")),
						response(http.StatusBadRequest, "Invalid build request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create builds for this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module or environment not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Build creation payload.", schemaRef("BuildRecordCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/builds/{id}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getBuildRecord", "Get RN JS bundle build record detail", []string{"Builds"}, responses(
						response(http.StatusOK, "Build record detail.", schemaRef("BuildRecordDetailResponse")),
						response(http.StatusNotFound, "Build record not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildRecordIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/builds/{id}/cancel", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("cancelBuildRecord", "Cancel a pending or running build", []string{"Builds"}, responses(
						response(http.StatusOK, "Build canceled. A running build is stopped by its worker within about 10 seconds; gitlab_ci builds also cancel the GitLab pipeline.", schemaRef("BuildRecordDetailResponse")),
						response(http.StatusForbidden, "Current user cannot create builds for this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build record not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "error is \"build not cancelable\": the build already finished.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildRecordIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/builds/{id}/retry", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("retryBuildRecord", "Retry a failed or canceled build", []string{"Builds"}, responses(
						response(http.StatusCreated, "New manual build of the same module, environment and branch at the branch's latest commit, with retryOfBuildId set.", schemaRef("BuildRecordDetailResponse")),
						response(http.StatusBadRequest, "Invalid build request, or the module's build adapter is disabled.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create builds for this module.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build record not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "error is \"build not retryable\": only failed or canceled builds can be retried.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildRecordIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/builds/{id}/logs", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listBuildLogs", "List build log chunks", []string{"Builds"}, responses(
						response(http.StatusOK, "Build log chunks after afterSeq.", schemaRef("BuildLogsResponse")),
						response(http.StatusBadRequest, "Invalid afterSeq.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build record not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(buildRecordIDParameters(), buildLogParameters()...)
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/artifacts/applications/{applicationSlug}/modules/{moduleId}/environments/{environment}/builds/{buildId}/file", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("downloadArtifactFile", "Download a single build artifact file", []string{"Artifacts"}, responses(
						responseNoBody(http.StatusOK, "Artifact file stream. Sent with Accept-Ranges: bytes and Cache-Control: private, max-age=31536000, immutable, because the URL contains the build id and its content never changes."),
						responseNoBody(http.StatusPartialContent, "Part of the file, returned when the request has a single bytes Range header (bytes=0-99, bytes=100- or bytes=-500); Content-Range tells which part. Use it to resume an interrupted download. Multiple ranges are not supported and get the whole file."),
						response(http.StatusBadRequest, "Invalid artifact request.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Console session or artifact token is required.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Artifact not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = append(artifactDownloadParameters(), &openapi3.ParameterRef{Value: openapi3.NewHeaderParameter("Range").
						WithDescription("Optional single bytes range to resume a download, for example bytes=1048576-.").
						WithSchema(stringSchema("HTTP Range header."))})
					op.Security = artifactAccessSecurityRequirements()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/artifacts/applications/{applicationSlug}/environments/{environment}/manifest", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getApplicationArtifactManifest", "Get application module artifact manifest", []string{"Artifacts"}, responses(
						openapi3.WithStatus(http.StatusOK, &openapi3.ResponseRef{Value: func() *openapi3.Response {
							value := openapi3.NewResponse().
								WithDescription("Application module artifact manifest. The ETag header is a hash of the response body; send it back in If-None-Match on the next request.").
								WithJSONSchemaRef(schemaRef("ArtifactManifestResponse"))
							value.Headers = openapi3.Headers{
								"ETag": {Value: &openapi3.Header{Parameter: openapi3.Parameter{
									Description: "Manifest version tag, a hash of the response body.",
									Schema:      schemaValue(stringSchema("Manifest ETag.")),
								}}},
							}
							return value
						}()}),
						responseNoBody(http.StatusNotModified, "Manifest unchanged since the ETag sent in If-None-Match. The response has no body."),
						response(http.StatusBadRequest, "Invalid artifact manifest request, including missing or invalid platform or runtimeVersion.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Artifact token is required.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Application environment manifest not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = artifactManifestParameters()
					op.Security = artifactTokenSecurityRequirements()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/releases", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listReleases", "List RN JS bundle releases", []string{"Releases"}, responses(
						response(http.StatusOK, "Release list.", schemaRef("ReleasesResponse")),
						response(http.StatusBadRequest, "Invalid release filter.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = releaseListParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createRelease", "Create RN JS bundle release", []string{"Releases"}, responses(
						response(http.StatusCreated, "Release created and route activated. Within the same module, environment, channel and runtimeVersion, a full release replaces the current full release and ends the active percentage gray release; a percentage release replaces the previous one.", schemaRef("ReleaseDetailResponse")),
						response(http.StatusBadRequest, "Invalid release request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot create releases for this build.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Conflict. error is \"release build unsigned\" when the application requires signed releases and the build is not signed, \"release already active\" when the build is already active for the same target, or \"release capability conflict\" with conflicts when a Common and a Feature build that clients could receive together would not be compatible.", schemaRef("ReleaseConflictErrorResponse")),
						response(http.StatusNotFound, "Build record not found, or error is \"release channel not found\" when channel is not registered for the application.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Release creation payload.", schemaRef("ReleaseCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/releases/{id}/gray-percentage", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateReleaseGrayPercentage", "Update percentage gray release", []string{"Releases"}, responses(
						response(http.StatusOK, "Release gray percentage updated.", schemaRef("ReleaseDetailResponse")),
						response(http.StatusBadRequest, "Invalid release request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot update this release.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Release not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewPathParameter("id").
								WithDescription("Release UUID.").
								WithRequired(true).
								WithSchema(stringSchema("Release UUID.")),
						},
					}
					op.RequestBody = requestBody("Gray percentage update payload.", schemaRef("ReleaseGrayPercentageUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/releases/resolve", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("resolveReleaseRoute", "Resolve active release route", []string{"Releases"}, responses(
						response(http.StatusOK, "Resolved release route.", schemaRef("ReleaseResolveResponse")),
						response(http.StatusBadRequest, "Invalid release resolve request.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Release route not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = releaseResolveParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-sources", &openapi3.PathItem{
				Get: operation("listCodeSources", "List code source apps (GitHub App status)", []string{"CodeSources"}, responses(
					response(http.StatusOK, "Code source app list.", schemaRef("CodeSourcesResponse")),
					response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/code-sources/github/manifest", &openapi3.PathItem{
				Get: operation("getCodeSourceAppManifest", "Get GitHub App manifest creation payload", []string{"CodeSources"}, codeSourceResponses(
					response(http.StatusOK, "GitHub App manifest creation payload.", schemaRef("CodeSourceAppManifest")),
				)),
			}),
			openapi3.WithPath("/api/v1/code-sources/github/manifest/callback", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("completeCodeSourceAppManifest", "Complete GitHub App manifest callback", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusFound, "Redirects to GitHub App installation URL.", nil),
					))
					op.Parameters = codeSourceManifestCallbackParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listBuildAdapters", "List build adapters", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Build adapter list with referencing module counts.", schemaRef("BuildAdaptersResponse")),
						response(http.StatusBadRequest, "Invalid status filter.", schemaRef("BuildAdapterErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage modules in any application.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewQueryParameter("status").
								WithDescription("Status filter.").
								WithSchema(enumStringSchema("Build adapter status.", "active", "disabled")),
						},
					}
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createBuildAdapter", "Create build adapter", []string{"BuildAdapters"}, responses(
						response(http.StatusCreated, "Build adapter created with version 1.", schemaRef("BuildAdapterDetailResponse")),
						response(http.StatusBadRequest, "Invalid build adapter. Template errors include the template name and line.", schemaRef("BuildAdapterErrorResponse")),
						response(http.StatusForbidden, "Only TenantAdmin or SuperAdmin can manage build adapters.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Build adapter create payload.", schemaRef("BuildAdapterCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters/render-preview", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("previewBuildAdapterDraft", "Render an unsaved build adapter draft with sample context or a module, without building", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Render result. Invalid drafts, template errors and parameter errors return ok=false with error details.", schemaRef("BuildAdapterRenderPreviewResponse")),
						response(http.StatusBadRequest, "Invalid request body.", schemaRef("BuildAdapterErrorResponse")),
						response(http.StatusForbidden, "Only TenantAdmin or SuperAdmin can preview drafts.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Module not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Draft render preview payload.", schemaRef("BuildAdapterDraftRenderPreviewRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters/{id}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getBuildAdapter", "Get build adapter", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Build adapter detail.", schemaRef("BuildAdapterDetailResponse")),
						response(http.StatusForbidden, "Current user cannot manage modules in any application.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build adapter not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildAdapterIDParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateBuildAdapter", "Update build adapter. Each update increments version", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Build adapter updated.", schemaRef("BuildAdapterDetailResponse")),
						response(http.StatusBadRequest, "Invalid build adapter. Template errors include the template name and line.", schemaRef("BuildAdapterErrorResponse")),
						response(http.StatusForbidden, "Only TenantAdmin or SuperAdmin can manage build adapters.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build adapter not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Build adapter was modified concurrently.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildAdapterIDParameters()
					op.RequestBody = requestBody("Build adapter update payload. Omitted fields are unchanged; files and parameters replace the whole value.", schemaRef("BuildAdapterUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters/{id}/disable", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("disableBuildAdapter", "Disable build adapter. Referencing modules cannot start new builds", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Build adapter disabled.", schemaRef("BuildAdapterDetailResponse")),
						response(http.StatusForbidden, "Only TenantAdmin or SuperAdmin can manage build adapters.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build adapter not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildAdapterIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters/{id}/enable", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("enableBuildAdapter", "Enable build adapter", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Build adapter enabled.", schemaRef("BuildAdapterDetailResponse")),
						response(http.StatusForbidden, "Only TenantAdmin or SuperAdmin can manage build adapters.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build adapter not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildAdapterIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/build-adapters/{id}/render-preview", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("previewBuildAdapter", "Render build adapter with sample context or a module, without building", []string{"BuildAdapters"}, responses(
						response(http.StatusOK, "Render result. Template and parameter errors return ok=false with error details.", schemaRef("BuildAdapterRenderPreviewResponse")),
						response(http.StatusBadRequest, "Invalid request body.", schemaRef("BuildAdapterErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage modules in any application.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Build adapter or module not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = buildAdapterIDParameters()
					op.RequestBody = requestBody("Render preview payload. Both fields are optional.", schemaRef("BuildAdapterRenderPreviewRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-sources/github/install-url", &openapi3.PathItem{
				Get: operation("getCodeSourceInstallURL", "Get GitHub App installation URL", []string{"CodeSources"}, codeSourceResponses(
					response(http.StatusOK, "GitHub App installation URL.", schemaRef("CodeSourceInstallURL")),
				)),
			}),
			openapi3.WithPath("/api/v1/code-sources/github/install/callback", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("completeCodeSourceInstallation", "Complete GitHub App installation callback and upsert the installation connection", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusFound, "Installation connection saved and redirects to console.", nil),
					))
					op.Parameters = codeSourceInstallCallbackParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-source-connections", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listCodeSourceConnections", "List code source connections", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Code source connection list. Deleted connections are excluded.", schemaRef("CodeSourceConnectionsResponse")),
					))
					op.Parameters = codeSourceConnectionListParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createCodeSourceConnection", "Create a token based code source connection (GitLab)", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusCreated, "Connection verified and created.", schemaRef("CodeSourceConnectionDetailResponse")),
						response(http.StatusConflict, "Connection already exists.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Code source connection create payload.", schemaRef("CodeSourceConnectionCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-source-connections/{id}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getCodeSourceConnection", "Get code source connection", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Code source connection detail.", schemaRef("CodeSourceConnectionDetailResponse")),
					))
					op.Parameters = codeSourceConnectionIDParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateCodeSourceConnection", "Update code source connection name, credential or status", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Code source connection updated.", schemaRef("CodeSourceConnectionDetailResponse")),
					))
					op.Parameters = codeSourceConnectionIDParameters()
					op.RequestBody = requestBody("Code source connection update payload. Omitted fields are unchanged.", schemaRef("CodeSourceConnectionUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteCodeSourceConnection", "Delete code source connection", []string{"CodeSources"}, codeSourceResponses(
						responseNoBody(http.StatusNoContent, "Connection was deleted."),
						response(http.StatusConflict, "Connection is referenced by modules.", schemaRef("ErrorResponse")),
					))
					op.Parameters = codeSourceConnectionIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-source-connections/{id}/verify", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("verifyCodeSourceConnection", "Verify code source connection credential", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Connection verified.", schemaRef("CodeSourceConnectionDetailResponse")),
					))
					op.Parameters = codeSourceConnectionIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-source-connections/{id}/repositories", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("searchCodeSourceRepositories", "Search repositories accessible by a connection and refresh the repository cache", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Repository search result.", schemaRef("CodeSourceRepositorySearchResponse")),
					))
					op.Parameters = codeSourceRepositorySearchParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/code-source-connections/{id}/webhook", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getCodeSourceConnectionWebhook", "Get webhook configuration of a connection", []string{"CodeSources"}, codeSourceResponses(
						response(http.StatusOK, "Webhook path and secret.", schemaRef("CodeSourceConnectionWebhook")),
					))
					op.Parameters = codeSourceConnectionIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/webhooks/github/{tenantId}", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("receiveGitHubWebhook", "Receive GitHub App webhook", []string{"Webhooks"}, webhookResponses())
					op.Description = "Each tenant has its own GitHub App; all installations of that App share this URL. Verified with X-Hub-Signature-256 (HMAC-SHA256 of the tenant's App webhook secret); only push events are processed."
					op.Parameters = append(openapi3.Parameters{
						{
							Value: openapi3.NewPathParameter("tenantId").
								WithDescription("Tenant that owns the GitHub App.").
								WithSchema(stringSchema("Tenant id.")),
						},
					}, webhookHeaderParameters("X-Hub-Signature-256", "X-GitHub-Event", "X-GitHub-Delivery")...)
					op.RequestBody = requestBody("Raw GitHub webhook payload.", schemaValue(openapi3.NewObjectSchema()))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/webhooks/gitlab/{connectionId}", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("receiveGitLabWebhook", "Receive GitLab project webhook", []string{"Webhooks"}, webhookResponses())
					op.Description = "Configured per GitLab project. Verified with X-Gitlab-Token against the connection webhook secret; only Push Hook branch pushes are processed."
					op.Parameters = append(openapi3.Parameters{
						{
							Value: openapi3.NewPathParameter("connectionId").
								WithDescription("Code source connection id.").
								WithSchema(stringSchema("Code source connection id.")),
						},
					}, webhookHeaderParameters("X-Gitlab-Token", "X-Gitlab-Event", "X-Gitlab-Event-UUID")...)
					op.RequestBody = requestBody("Raw GitLab webhook payload.", schemaValue(openapi3.NewObjectSchema()))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/artifact-access-tokens", &openapi3.PathItem{
				Get: operation("listArtifactAccessTokens", "List artifact access tokens", []string{"AccessTokens"}, responses(
					response(http.StatusOK, "Artifact access token list.", schemaRef("ArtifactAccessTokensResponse")),
					response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
				Post: func() *openapi3.Operation {
					op := operation("createArtifactAccessToken", "Create artifact access token", []string{"AccessTokens"}, responses(
						response(http.StatusCreated, "Artifact access token created.", schemaRef("ArtifactAccessTokenDetailResponse")),
						response(http.StatusBadRequest, "Invalid artifact access token request.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage artifact access tokens.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Artifact access token already exists.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Artifact access token create payload.", schemaRef("ArtifactAccessTokenCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/artifact-access-tokens/generate", &openapi3.PathItem{
				Post: operation("generateArtifactAccessToken", "Generate artifact access token", []string{"AccessTokens"}, responses(
					response(http.StatusOK, "One-time generated artifact access token.", schemaRef("ArtifactAccessTokenGenerateResponse")),
					response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
					response(http.StatusForbidden, "Current user cannot manage artifact access tokens.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/artifact-access-tokens/{id}", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateArtifactAccessToken", "Update artifact access token", []string{"AccessTokens"}, responses(
						response(http.StatusOK, "Artifact access token updated.", schemaRef("ArtifactAccessTokenDetailResponse")),
						response(http.StatusBadRequest, "Invalid artifact access token request.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage artifact access tokens.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Artifact access token not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = artifactAccessTokenIDParameters()
					op.RequestBody = requestBody("Artifact access token update payload.", schemaRef("ArtifactAccessTokenUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteArtifactAccessToken", "Delete artifact access token", []string{"AccessTokens"}, responses(
						responseNoBody(http.StatusNoContent, "Artifact access token deleted."),
						response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage artifact access tokens.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Artifact access token not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = artifactAccessTokenIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/storage/configurations", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listStorageConfigurations", "List storage configurations", []string{"Storage"}, responses(
						response(http.StatusOK, "Storage configuration list.", schemaRef("StorageConfigurationsResponse")),
						response(http.StatusBadRequest, "Invalid pagination.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = paginationParameters()
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createStorageConfiguration", "Create storage configuration", []string{"Storage"}, responses(
						response(http.StatusCreated, "Storage configuration created.", schemaRef("StorageConfigurationDetailResponse")),
						response(http.StatusBadRequest, "Invalid storage configuration request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage storage configurations.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Storage configuration create payload.", schemaRef("StorageConfigurationCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/storage/configurations/test", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("testStorageConfiguration", "Test storage configuration connectivity", []string{"Storage"}, responses(
						response(http.StatusOK, "Storage configuration test passed.", schemaRef("StorageConfigurationTestResponse")),
						response(http.StatusBadRequest, "Invalid storage configuration request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage storage configurations.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Storage connectivity test failed; detail explains the reason without secrets.", schemaRef("StorageConfigurationTestFailedResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Storage configuration test payload.", schemaRef("StorageConfigurationTestRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/storage/configurations/{id}", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("getStorageConfiguration", "Get storage configuration", []string{"Storage"}, responses(
						response(http.StatusOK, "Storage configuration detail.", schemaRef("StorageConfigurationDetailResponse")),
						response(http.StatusNotFound, "Storage configuration not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = storageConfigurationIDParameters()
					return op
				}(),
				Patch: func() *openapi3.Operation {
					op := operation("updateStorageConfiguration", "Update storage configuration", []string{"Storage"}, responses(
						response(http.StatusOK, "Storage configuration updated.", schemaRef("StorageConfigurationDetailResponse")),
						response(http.StatusBadRequest, "Invalid storage configuration request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Current user cannot manage storage configurations.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Storage configuration not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = storageConfigurationIDParameters()
					op.RequestBody = requestBody("Storage configuration update payload. Empty secret fields keep current credentials.", schemaRef("StorageConfigurationUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteStorageConfiguration", "Delete storage configuration", []string{"Storage"}, responses(
						response(http.StatusOK, "Storage configuration deleted.", schemaRef("StorageConfigurationDetailResponse")),
						response(http.StatusForbidden, "Current user cannot manage storage configurations.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Storage configuration is referenced by environments.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Storage configuration not found.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = storageConfigurationIDParameters()
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/tenants", &openapi3.PathItem{
				Get: operation("listLoginTenants", "List tenants selectable on the login page", []string{"Auth"}, responses(
					response(http.StatusOK, "Active tenants and their available identity providers, without credentials.", schemaRef("LoginTenantsResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					response(http.StatusServiceUnavailable, "Authentication is unavailable.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/auth/local/login", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("loginLocalUser", "Log in with a local account", []string{"Auth"}, responses(
						response(http.StatusOK, "Local user authenticated.", schemaRef("AuthSessionResponse")),
						response(http.StatusUnauthorized, "Username or password is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusTooManyRequests, "Too many login attempts.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Local authentication is unavailable.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Local account credentials.", schemaRef("LocalLoginRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/local/account", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateLocalAccount", "Update the current local account", []string{"Auth"}, responses(
						response(http.StatusOK, "Local username or password updated; the current session is rotated and other sessions are revoked.", schemaRef("AuthSessionResponse")),
						response(http.StatusBadRequest, "Username or new password is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "The current password or session is invalid.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "The session is not local, or the username is already used in this tenant.", schemaRef("ErrorResponse")),
						response(http.StatusTooManyRequests, "Too many account update attempts.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Local authentication is unavailable.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Current password and desired local account fields. Empty newPassword keeps the current password.", schemaRef("LocalAccountUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/feishu/authorize", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("authorizeFeishu", "Redirect to Feishu OAuth authorization page", []string{"Auth"}, responses(
						responseNoBody(http.StatusFound, "Redirect to Feishu authorization page."),
						response(http.StatusBadRequest, "Invalid redirect URL, or several tenants are active and none was selected.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Tenant not found or disabled.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Feishu auth is not configured.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Feishu authorization URL could not be created.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewQueryParameter("tenant").
								WithDescription("Tenant id. Optional when exactly one tenant is active.").
								WithSchema(stringSchema("Tenant id.")),
						},
						{
							Value: openapi3.NewQueryParameter("redirect").
								WithDescription("Callback URL built by the console: {origin}/login/feishu/callback. Must be whitelisted in the Feishu app.").
								WithRequired(true).
								WithSchema(stringSchema("Callback URL.")),
						},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/setup/status", &openapi3.PathItem{
				Get: operation("getSetupStatus", "Whether the platform still needs its local administrator", []string{"Auth"}, responses(
					response(http.StatusOK, "Setup status.", schemaRef("SetupStatusResponse")),
					response(http.StatusTooManyRequests, "Too many requests.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/setup/tenant", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("setupFirstTenant", "Create the first tenant and local administrator", []string{"Auth"}, responses(
						response(http.StatusCreated, "First tenant and local SuperAdmin created.", schemaRef("TenantDetailResponse")),
						response(http.StatusBadRequest, "Invalid setup request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Setup token is wrong.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Platform already has a tenant; setup is closed.", schemaRef("ErrorResponse")),
						response(http.StatusTooManyRequests, "Too many requests.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("First tenant and local administrator with setup token.", schemaRef("SetupTenantRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/tenants", &openapi3.PathItem{
				Get: operation("listTenants", "List tenants", []string{"Tenants"}, responses(
					response(http.StatusOK, "Tenants. Feishu app secrets are never returned.", schemaRef("TenantsResponse")),
					response(http.StatusForbidden, "Only SuperAdmin can manage tenants.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
				Post: func() *openapi3.Operation {
					op := operation("createTenant", "Create tenant with an optional Feishu identity adapter", []string{"Tenants"}, responses(
						response(http.StatusCreated, "Tenant created.", schemaRef("TenantDetailResponse")),
						response(http.StatusBadRequest, "Invalid tenant request.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Only SuperAdmin can manage tenants.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "Tenant id or Feishu app id already exists.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Tenant creation payload.", schemaRef("TenantCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/tenants/{id}", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateTenant", "Update tenant", []string{"Tenants"}, responses(
						response(http.StatusOK, "Tenant updated. Disabling a tenant signs out its sessions.", schemaRef("TenantDetailResponse")),
						response(http.StatusBadRequest, "Invalid tenant request, including an attempt to change feishuAppId.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Only SuperAdmin can manage tenants.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Tenant not found.", schemaRef("ErrorResponse")),
						response(http.StatusConflict, "The last active tenant cannot be disabled.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewPathParameter("id").
								WithDescription("Tenant id.").
								WithSchema(stringSchema("Tenant id.")),
						},
					}
					op.RequestBody = requestBody("Tenant update payload. Empty feishuAppSecret keeps the stored secret.", schemaRef("TenantUpdateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/feishu/callback", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("completeFeishuAuthorization", "Complete Feishu OAuth authorization", []string{"Auth"}, responses(
						response(http.StatusOK, "Feishu user authorized.", schemaRef("AuthSessionResponse")),
						response(http.StatusBadRequest, "Invalid authorization callback.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Feishu authorization failed.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Feishu auth is not configured.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewQueryParameter("code").
								WithDescription("Feishu OAuth authorization code.").
								WithSchema(stringSchema("Authorization code.")),
						},
						{
							Value: openapi3.NewQueryParameter("state").
								WithDescription("OAuth state returned by Feishu.").
								WithSchema(stringSchema("OAuth state.")),
						},
						{
							Value: openapi3.NewQueryParameter("error").
								WithDescription("Authorization error returned by Feishu when user denies consent.").
								WithSchema(stringSchema("Authorization error.")),
						},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/session", &openapi3.PathItem{
				Get: operation("getAuthSession", "Get the current authentication session", []string{"Auth"}, responses(
					response(http.StatusOK, "Current auth session.", schemaRef("AuthSessionResponse")),
					response(http.StatusUnauthorized, "Session is missing or expired.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/auth/session/tenant", &openapi3.PathItem{
				Put: func() *openapi3.Operation {
					op := operation("switchAuthSessionTenant", "Switch the tenant of the current session", []string{"Auth"}, responses(
						response(http.StatusOK, "Session after switching.", schemaRef("AuthSessionResponse")),
						response(http.StatusBadRequest, "Invalid request.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Session is missing or expired.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Only SuperAdmin can switch to a tenant other than the home tenant.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Tenant not found or disabled.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("Target tenant.", schemaRef("SwitchTenantRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/auth/logout", &openapi3.PathItem{
				Post: operation("logoutAuthSession", "Logout current auth session", []string{"Auth"}, responses(
					responseNoBody(http.StatusNoContent, "Current auth session was removed."),
					response(http.StatusServiceUnavailable, "Authentication is unavailable.", schemaRef("ErrorResponse")),
					response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
				)),
			}),
			openapi3.WithPath("/api/v1/feishu/users/search", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("searchFeishuUsers", "Search the Feishu directory with the current user's access token", []string{"Feishu"}, responses(
						response(http.StatusOK, "Feishu user search result.", schemaRef("FeishuUserSearchResponse")),
						response(http.StatusBadRequest, "Invalid search request.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Session is missing or expired.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Only available in the user's home tenant.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Feishu API request failed.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Feishu integration is not configured.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewQueryParameter("query").
								WithDescription("Search keyword, such as name, email, mobile or user id.").
								WithSchema(stringSchema("Search keyword.")),
						},
						{
							Value: openapi3.NewQueryParameter("page_size").
								WithDescription("Result size, min 1, max 200, default 20.").
								WithSchema(int32Schema("Page size.")),
						},
						{
							Value: openapi3.NewQueryParameter("page_token").
								WithDescription("Pagination token returned by the previous search response.").
								WithSchema(stringSchema("Page token.")),
						},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/notification-channels", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listNotificationChannels", "List notification channels of an application", []string{"Notifications"}, responses(
						response(http.StatusOK, "Notification channels. Webhook URLs and secrets are never returned.", schemaRef("NotificationChannelsResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
					}
					return op
				}(),
				Post: func() *openapi3.Operation {
					op := operation("createNotificationChannel", "Create a Feishu group bot notification channel", []string{"Notifications"}, responses(
						response(http.StatusCreated, "Channel created.", schemaRef("NotificationChannelDetailResponse")),
						response(http.StatusBadRequest, "Invalid channel request, including a webhook URL that is not a Feishu bot URL.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Application not found.", schemaRef("ErrorResponse")),
						response(http.StatusServiceUnavailable, "Secret box is not configured.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
					}
					op.RequestBody = requestBody("Channel payload.", schemaRef("NotificationChannelCreateRequest"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/notification-channels/{id}", &openapi3.PathItem{
				Patch: func() *openapi3.Operation {
					op := operation("updateNotificationChannel", "Update a notification channel. Empty webhookUrl or secret keeps the stored value.", []string{"Notifications"}, responses(
						response(http.StatusOK, "Channel updated.", schemaRef("NotificationChannelDetailResponse")),
						response(http.StatusBadRequest, "Invalid channel request.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Channel not found.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
						{Value: openapi3.NewPathParameter("id").WithRequired(true).WithSchema(stringSchema("id."))},
					}
					op.RequestBody = requestBody("Channel payload.", schemaRef("NotificationChannelUpdateRequest"))
					return op
				}(),
				Delete: func() *openapi3.Operation {
					op := operation("deleteNotificationChannel", "Delete a notification channel", []string{"Notifications"}, responses(
						responseNoBody(http.StatusNoContent, "Channel deleted."),
						response(http.StatusNotFound, "Channel not found.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
						{Value: openapi3.NewPathParameter("id").WithRequired(true).WithSchema(stringSchema("id."))},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/notification-channels/{id}/test", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("testNotificationChannel", "Send a sample message to the channel synchronously, mentioning the current user", []string{"Notifications"}, responses(
						response(http.StatusOK, "Sample message delivered.", schemaRef("NotificationTestResponse")),
						response(http.StatusForbidden, "Only users who can update the application can test channels.", schemaRef("ErrorResponse")),
						response(http.StatusBadGateway, "Feishu rejected the message; message carries the reason.", schemaRef("ErrorResponse")),
						response(http.StatusNotFound, "Channel not found.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
						{Value: openapi3.NewPathParameter("id").WithRequired(true).WithSchema(stringSchema("id."))},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/applications/{slug}/notification-channels/{id}/deliveries", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("listNotificationDeliveries", "List the most recent deliveries of a channel", []string{"Notifications"}, responses(
						response(http.StatusOK, "Recent deliveries, newest first.", schemaRef("NotificationDeliveriesResponse")),
						response(http.StatusNotFound, "Channel not found.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{Value: openapi3.NewPathParameter("slug").WithRequired(true).WithSchema(stringSchema("slug."))},
						{Value: openapi3.NewPathParameter("id").WithRequired(true).WithSchema(stringSchema("id."))},
					}
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/feishu/users", &openapi3.PathItem{
				Post: func() *openapi3.Operation {
					op := operation("resolveFeishuUser", "Create or update the current tenant's user for a Feishu directory search result", []string{"Feishu"}, responses(
						response(http.StatusOK, "Forge user for the selected person.", schemaRef("UserDetailResponse")),
						response(http.StatusBadRequest, "Invalid Feishu user.", schemaRef("ErrorResponse")),
						response(http.StatusUnauthorized, "Session is missing or expired.", schemaRef("ErrorResponse")),
						response(http.StatusForbidden, "Only available in the user's home tenant.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.RequestBody = requestBody("One item of a Feishu directory search result.", schemaRef("FeishuUserSearchItem"))
					return op
				}(),
			}),
			openapi3.WithPath("/api/v1/users", &openapi3.PathItem{
				Get: func() *openapi3.Operation {
					op := operation("searchUsers", "Search users of the current tenant", []string{"Users"}, responses(
						response(http.StatusOK, "Matching users.", schemaRef("UsersResponse")),
						response(http.StatusBadRequest, "Invalid search request.", schemaRef("ErrorResponse")),
						response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
					))
					op.Parameters = openapi3.Parameters{
						{
							Value: openapi3.NewQueryParameter("query").
								WithDescription("Name or email keyword. Empty returns the first users by name.").
								WithSchema(stringSchema("Search keyword.")),
						},
						{
							Value: openapi3.NewQueryParameter("limit").
								WithDescription("Result size, min 1, max 50, default 20.").
								WithSchema(int32Schema("Limit.")),
						},
					}
					return op
				}(),
			}),
		),
		Components: &openapi3.Components{
			SecuritySchemes: openapi3.SecuritySchemes{
				"ConsoleSession": {Value: &openapi3.SecurityScheme{
					Type:        "apiKey",
					In:          "cookie",
					Name:        consoleSessionCookieName,
					Description: "Forge console session cookie.",
				}},
				"ArtifactBearer": {Value: &openapi3.SecurityScheme{
					Type:         "http",
					Scheme:       "bearer",
					BearerFormat: "artifact-token",
					Description:  "Artifact access token managed by the platform.",
				}},
			},
			Schemas: openapi3.Schemas{
				"ErrorResponse":                         schemaValue(errorResponseSchema()),
				"HealthResponse":                        schemaValue(healthResponseSchema()),
				"ReadinessResponse":                     schemaValue(readinessResponseSchema()),
				"PingResponse":                          schemaValue(pingResponseSchema()),
				"EnumOption":                            schemaValue(enumOptionSchema()),
				"EnumsResponse":                         schemaValue(enumsResponseSchema()),
				"DashboardResponse":                     schemaValue(dashboardResponseSchema()),
				"DashboardMetric":                       schemaValue(dashboardMetricSchema()),
				"DashboardBuildTrendPoint":              schemaValue(dashboardBuildTrendPointSchema()),
				"DashboardBuildRecord":                  schemaValue(dashboardBuildRecordSchema()),
				"DashboardReleaseRecord":                schemaValue(dashboardReleaseRecordSchema()),
				"DashboardResourceStatus":               schemaValue(dashboardResourceStatusSchema()),
				"Environment":                           schemaValue(environmentSchema()),
				"EnvironmentCreateRequest":              schemaValue(environmentCreateRequestSchema()),
				"EnvironmentUpdateRequest":              schemaValue(environmentCreateRequestSchema()),
				"EnvironmentOrderRequest":               schemaValue(environmentOrderRequestSchema()),
				"EnvironmentsResponse":                  schemaValue(environmentsResponseSchema()),
				"EnvironmentDetailResponse":             schemaValue(environmentDetailResponseSchema()),
				"Pagination":                            schemaValue(paginationSchema()),
				"Application":                           schemaValue(applicationSchema()),
				"ApplicationOption":                     schemaValue(applicationOptionSchema()),
				"ApplicationOptions":                    schemaValue(applicationOptionsSchema()),
				"ApplicationSummary":                    schemaValue(applicationSummarySchema()),
				"ApplicationMetric":                     schemaValue(applicationMetricSchema()),
				"ApplicationEnvironment":                schemaValue(applicationEnvironmentSchema()),
				"ApplicationModule":                     schemaValue(applicationModuleSchema()),
				"ApplicationClientIntegration":          schemaValue(applicationClientIntegrationSchema()),
				"ApplicationClientIntegrationEndpoint":  schemaValue(applicationClientIntegrationEndpointSchema()),
				"ApplicationClientIntegrationField":     schemaValue(applicationClientIntegrationFieldSchema()),
				"ApplicationDetail":                     schemaValue(applicationDetailSchema()),
				"ApplicationsResponse":                  schemaValue(applicationsResponseSchema()),
				"ApplicationDetailResponse":             schemaValue(applicationDetailResponseSchema()),
				"ApplicationCreateRequest":              schemaValue(applicationRequestSchema(true)),
				"ApplicationUpdateRequest":              schemaValue(applicationRequestSchema(false)),
				"ApplicationStatusUpdateRequest":        schemaValue(applicationStatusUpdateRequestSchema()),
				"ApplicationEnvironmentRequest":         schemaValue(applicationEnvironmentRequestSchema()),
				"ApplicationDeleteCheck":                schemaValue(applicationDeleteCheckSchema()),
				"ApplicationDeleteDependency":           schemaValue(applicationDeleteDependencySchema()),
				"Module":                                schemaValue(moduleSchema()),
				"ModuleSummary":                         schemaValue(moduleSummarySchema()),
				"ModulesResponse":                       schemaValue(modulesResponseSchema()),
				"ModuleDetailResponse":                  schemaValue(moduleDetailResponseSchema()),
				"ModuleRepositoryRequest":               schemaValue(moduleRepositoryRequestSchema()),
				"ModuleBuildConfig":                     schemaValue(moduleBuildConfigSchema()),
				"ModuleCreateRequest":                   schemaValue(moduleRequestSchema(true)),
				"ModuleUpdateRequest":                   schemaValue(moduleRequestSchema(false)),
				"BuildRecord":                           schemaValue(buildRecordSchema()),
				"BuildAdapter":                          schemaValue(buildAdapterSchema()),
				"BuildAdapterParameter":                 schemaValue(buildAdapterParameterSchema()),
				"BuildAdaptersResponse":                 schemaValue(buildAdaptersResponseSchema()),
				"BuildAdapterDetailResponse":            schemaValue(buildAdapterDetailResponseSchema()),
				"BuildAdapterCreateRequest":             schemaValue(buildAdapterRequestSchema(true)),
				"BuildAdapterUpdateRequest":             schemaValue(buildAdapterRequestSchema(false).WithProperty("expectedVersion", int32Schema("Version the editor loaded. When set and different from the current version, the update is rejected with 409."))),
				"BuildAdapterErrorResponse":             schemaValue(buildAdapterErrorResponseSchema()),
				"BuildAdapterRenderPreviewRequest":      schemaValue(buildAdapterRenderPreviewRequestSchema()),
				"BuildAdapterDraftRenderPreviewRequest": schemaValue(buildAdapterDraftRenderPreviewRequestSchema()),
				"BuildAdapterRenderPreviewResponse":     schemaValue(buildAdapterRenderPreviewResponseSchema()),
				"BuildAdapterRenderError":               schemaValue(buildAdapterRenderErrorSchema()),
				"UserSummary":                           schemaValue(userSummarySchema()),
				"BuildDependency":                       schemaValue(buildDependencySchema()),
				"BuildArtifactTree":                     schemaValue(buildArtifactTreeSchema()),
				"BuildArtifactTreeNode":                 schemaValue(buildArtifactTreeNodeSchema()),
				"BuildRecordCreateRequest":              schemaValue(buildRecordCreateRequestSchema()),
				"BuildRecordDetailResponse":             schemaValue(buildRecordDetailResponseSchema()),
				"BuildRecordSummary":                    schemaValue(buildRecordSummarySchema()),
				"BuildRecordsResponse":                  schemaValue(buildRecordsResponseSchema()),
				"BuildLogChunk":                         schemaValue(buildLogChunkSchema()),
				"BuildLogsResponse":                     schemaValue(buildLogsResponseSchema()),
				"BuildVariable":                         schemaValue(buildVariableSchema()),
				"BuildVariablesResponse":                schemaValue(buildVariablesResponseSchema()),
				"BuildVariableDetailResponse":           schemaValue(buildVariableDetailResponseSchema()),
				"BuildVariableUpsertRequest":            schemaValue(buildVariableUpsertRequestSchema()),
				"ArtifactManifestResponse":              schemaValue(artifactManifestResponseSchema()),
				"ArtifactManifestApplication":           schemaValue(artifactManifestApplicationSchema()),
				"ArtifactManifestEnvironment":           schemaValue(artifactManifestEnvironmentSchema()),
				"ArtifactManifestModule":                schemaValue(artifactManifestModuleSchema()),
				"ArtifactManifestFile":                  schemaValue(artifactManifestFileSchema()),
				"ArtifactFilePatch":                     schemaValue(artifactFilePatchSchema()),
				"ArtifactMissingModule":                 schemaValue(artifactMissingModuleSchema()),
				"ReleaseRecord":                         schemaValue(releaseRecordSchema()),
				"ReleaseBuild": schemaValue(objectSchema("number", "branch", "commitSha", "commitTitle", "commitAuthorName", "committedAt", "repositoryWebUrl").
					WithProperty("number", int64Schema("Build number within the module; 0 when the build was deleted.")).
					WithProperty("branch", stringSchema("Branch of the build.")).
					WithProperty("commitSha", stringSchema("Commit SHA of the build.")).
					WithProperty("commitTitle", stringSchema("First line of the commit message; empty for older builds.")).
					WithProperty("commitAuthorName", stringSchema("Commit author name; empty for older builds.")).
					WithProperty("committedAt", stringSchema("Commit time in RFC3339; empty when unknown.")).
					WithProperty("repositoryWebUrl", stringSchema("Module repository web URL for building commit links."))),
				"ReleaseRecordSummary":               schemaValue(releaseRecordSummarySchema()),
				"ReleaseRoute":                       schemaValue(releaseRouteSchema()),
				"ReleaseCreateRequest":               schemaValue(releaseCreateRequestSchema()),
				"ReleaseGrayPercentageUpdateRequest": schemaValue(releaseGrayPercentageUpdateRequestSchema()),
				"ReleaseDetailResponse":              schemaValue(releaseDetailResponseSchema()),
				"ReleaseResolveResponse":             schemaValue(releaseResolveResponseSchema()),
				"ReleasesResponse":                   schemaValue(releasesResponseSchema()),
				"CodeSourceApp":                      schemaValue(codeSourceAppSchema()),
				"CodeSourceAppManifest":              schemaValue(codeSourceAppManifestSchema()),
				"CodeSourceInstallURL":               schemaValue(codeSourceInstallURLSchema()),
				"CodeSourceConnection":               schemaValue(codeSourceConnectionSchema()),
				"CodeSourceConnectionsResponse":      schemaValue(codeSourceConnectionsResponseSchema()),
				"CodeSourceConnectionDetailResponse": schemaValue(codeSourceConnectionDetailResponseSchema()),
				"CodeSourceConnectionCreateRequest":  schemaValue(codeSourceConnectionCreateRequestSchema()),
				"CodeSourceConnectionUpdateRequest":  schemaValue(codeSourceConnectionUpdateRequestSchema()),
				"CodeSourceConnectionWebhook":        schemaValue(codeSourceConnectionWebhookSchema()),
				"CodeSourceRepository":               schemaValue(codeSourceRepositorySchema()),
				"CodeSourceRepositorySearchResponse": schemaValue(codeSourceRepositorySearchResponseSchema()),
				"ModuleBranchesResponse": schemaValue(objectSchema("branches").
					WithProperty("branches", stringArraySchema("Matched branch names."))),
				"BranchCommit": schemaValue(objectSchema("authorName", "branch", "committedAt", "sha", "title", "webUrl").
					WithProperty("authorName", stringSchema("Commit author name.")).
					WithProperty("branch", stringSchema("Branch name; empty for commits in a comparison.")).
					WithProperty("committedAt", stringSchema("Commit time in RFC3339, or empty when unknown.")).
					WithProperty("sha", stringSchema("Full commit SHA.")).
					WithProperty("title", stringSchema("First line of the commit message.")).
					WithProperty("webUrl", stringSchema("Commit page on the code source, or empty when unknown."))),
				"ModuleBranchCommitResponse": schemaValue(objectSchema("commit").
					WithPropertyRef("commit", schemaRef("BranchCommit"))),
				"CommitComparison": schemaValue(objectSchema("status", "commits", "totalCommits", "totalExact", "behindBy", "behindCommits", "behindExact", "webUrl").
					WithProperty("status", enumStringSchema("ahead: to is after from, commits are new in to. behind: to is before from (rollback), commits are in from but not in to. diverged: both sides have their own commits, commits are new in to and behindBy counts the other side. identical: same commit.", "ahead", "behind", "diverged", "identical")).
					WithPropertyRef("commits", arraySchemaRef("BranchCommit")).
					WithProperty("totalCommits", int64Schema("Number of differing commits; commits holds at most the newest 50.")).
					WithProperty("totalExact", boolSchema("False when there were too many commits to count and totalCommits is a lower bound.")).
					WithProperty("behindBy", int64Schema("For diverged, number of commits only in from.")).
					WithPropertyRef("behindCommits", arraySchemaRef("BranchCommit")).
					WithProperty("behindExact", boolSchema("For diverged, false when behindBy is a lower bound.")).
					WithProperty("webUrl", stringSchema("Compare page on the code source, or empty when unknown."))),
				"ModuleCommitComparisonResponse": schemaValue(objectSchema("comparison").
					WithPropertyRef("comparison", schemaRef("CommitComparison"))),
				"CodeSourcesResponse":                    schemaValue(codeSourcesResponseSchema()),
				"ArtifactAccessToken":                    schemaValue(artifactAccessTokenSchema()),
				"ArtifactAccessTokensResponse":           schemaValue(artifactAccessTokensResponseSchema()),
				"ArtifactAccessTokenDetailResponse":      schemaValue(artifactAccessTokenDetailResponseSchema()),
				"ArtifactAccessTokenGenerateResponse":    schemaValue(artifactAccessTokenGenerateResponseSchema()),
				"ArtifactAccessTokenCreateRequest":       schemaValue(artifactAccessTokenCreateRequestSchema()),
				"ArtifactAccessTokenUpdateRequest":       schemaValue(artifactAccessTokenUpdateRequestSchema()),
				"StorageConfiguration":                   schemaValue(storageConfigurationSchema()),
				"StorageConfigurationsResponse":          schemaValue(storageConfigurationsResponseSchema()),
				"StorageConfigurationDetailResponse":     schemaValue(storageConfigurationDetailResponseSchema()),
				"StorageConfigurationCreateRequest":      schemaValue(storageConfigurationRequestSchema(true)),
				"StorageConfigurationUpdateRequest":      schemaValue(storageConfigurationRequestSchema(false)),
				"StorageConfigurationTestRequest":        schemaValue(storageConfigurationTestRequestSchema()),
				"StorageConfigurationTestResponse":       schemaValue(storageConfigurationTestResponseSchema()),
				"StorageConfigurationTestFailedResponse": schemaValue(objectSchema("error").WithProperty("error", stringSchema("Error message.")).WithProperty("detail", stringSchema("Human readable failure reason, e.g. HTTP status and S3 error code. Never contains credentials."))),
				"AuthSessionResponse":                    schemaValue(authSessionResponseSchema()),
				"TenantSummary":                          schemaValue(tenantSummarySchema()),
				"LoginTenant":                            schemaValue(loginTenantSchema()),
				"LoginTenantsResponse":                   schemaValue(loginTenantsResponseSchema()),
				"LocalLoginRequest":                      schemaValue(localLoginRequestSchema()),
				"LocalAccountUpdateRequest":              schemaValue(localAccountUpdateRequestSchema()),
				"SwitchTenantRequest":                    schemaValue(objectSchema("tenantId").WithProperty("tenantId", stringSchema("Target tenant id."))),
				"Tenant":                                 schemaValue(tenantSchema()),
				"TenantsResponse":                        schemaValue(tenantsResponseSchema()),
				"TenantDetailResponse":                   schemaValue(tenantDetailResponseSchema()),
				"TenantCreateRequest":                    schemaValue(tenantRequestSchema(true)),
				"TenantUpdateRequest":                    schemaValue(tenantRequestSchema(false)),
				"SetupStatusResponse":                    schemaValue(setupStatusResponseSchema()),
				"SetupTenantRequest":                     schemaValue(setupTenantRequestSchema()),
				"SessionToken":                           schemaValue(sessionTokenSchema()),
				"SessionIdentity":                        schemaValue(sessionIdentitySchema()),
				"User":                                   schemaValue(userSchema()),
				"UserDetailResponse":                     schemaValue(objectSchema("user").WithPropertyRef("user", schemaRef("User"))),
				"UsersResponse":                          schemaValue(objectSchema("users").WithPropertyRef("users", arraySchemaRef("User"))),
				"NotificationChannel":                    schemaValue(notificationChannelSchema()),
				"NotificationChannelsResponse":           schemaValue(objectSchema("channels").WithPropertyRef("channels", arraySchemaRef("NotificationChannel"))),
				"NotificationChannelDetailResponse":      schemaValue(objectSchema("channel").WithPropertyRef("channel", schemaRef("NotificationChannel"))),
				"NotificationChannelCreateRequest":       schemaValue(notificationChannelRequestSchema(true)),
				"NotificationChannelUpdateRequest":       schemaValue(notificationChannelRequestSchema(false)),
				"NotificationDelivery":                   schemaValue(notificationDeliverySchema()),
				"NotificationTestResponse":               schemaValue(objectSchema("mentioned").WithProperty("mentioned", boolSchema("Whether the sample message mentioned the current user. False when the user has no Feishu identity under the channel tenant's app."))),
				"NotificationDeliveriesResponse":         schemaValue(objectSchema("deliveries").WithPropertyRef("deliveries", arraySchemaRef("NotificationDelivery"))),
				"FeishuUserSearchItem":                   schemaValue(feishuUserSearchItemSchema()),
				"FeishuUserSearchResponse":               schemaValue(feishuUserSearchResponseSchema()),
			},
		},
	}
}

func operation(id string, summary string, tags []string, responses *openapi3.Responses) *openapi3.Operation {
	return &openapi3.Operation{
		OperationID: id,
		Summary:     summary,
		Tags:        tags,
		Responses:   responses,
	}
}

func artifactAccessSecurityRequirements() *openapi3.SecurityRequirements {
	requirements := openapi3.SecurityRequirements{
		openapi3.SecurityRequirement{"ConsoleSession": []string{}},
		openapi3.SecurityRequirement{"ArtifactBearer": []string{}},
	}
	return &requirements
}

func artifactTokenSecurityRequirements() *openapi3.SecurityRequirements {
	requirements := openapi3.SecurityRequirements{
		openapi3.SecurityRequirement{"ArtifactBearer": []string{}},
	}
	return &requirements
}

func responses(items ...openapi3.NewResponsesOption) *openapi3.Responses {
	return openapi3.NewResponses(items...)
}

func response(status int, description string, schema *openapi3.SchemaRef) openapi3.NewResponsesOption {
	return openapi3.WithStatus(status, &openapi3.ResponseRef{
		Value: openapi3.NewResponse().
			WithDescription(description).
			WithJSONSchemaRef(schema),
	})
}

func responseNoBody(status int, description string) openapi3.NewResponsesOption {
	return openapi3.WithStatus(status, &openapi3.ResponseRef{
		Value: openapi3.NewResponse().WithDescription(description),
	})
}

func requestBody(description string, schema *openapi3.SchemaRef) *openapi3.RequestBodyRef {
	return &openapi3.RequestBodyRef{
		Value: openapi3.NewRequestBody().
			WithDescription(description).
			WithRequired(true).
			WithJSONSchemaRef(schema),
	}
}

func schemaRef(name string) *openapi3.SchemaRef {
	return openapi3.NewSchemaRef("#/components/schemas/"+name, nil)
}

// nullableSchemaRef 用 allOf 包一层 $ref，OpenAPI 3.0 下 $ref 旁的 nullable 会被忽略。
func nullableSchemaRef(name string, description string) *openapi3.Schema {
	schema := &openapi3.Schema{AllOf: openapi3.SchemaRefs{schemaRef(name)}, Description: description}
	return schema.WithNullable()
}

func schemaValue(schema *openapi3.Schema) *openapi3.SchemaRef {
	return openapi3.NewSchemaRef("", schema)
}

func errorResponseSchema() *openapi3.Schema {
	return objectSchema("error").
		WithProperty("error", stringSchema("Error message.")).
		WithProperty("feishuCode", int32Schema("Feishu API error code.")).
		WithProperty("feishuEndpoint", stringSchema("Feishu API endpoint.")).
		WithProperty("feishuMsg", stringSchema("Feishu API error message."))
}

func healthResponseSchema() *openapi3.Schema {
	return objectSchema("status").
		WithProperty("status", stringSchema("Health status."))
}

func readinessResponseSchema() *openapi3.Schema {
	return objectSchema("status").
		WithProperty("status", stringSchema("Readiness status.")).
		WithProperty("checks", openapi3.NewObjectSchema().
			WithAdditionalProperties(stringSchema("Dependency check result.")))
}

func pingResponseSchema() *openapi3.Schema {
	return objectSchema("app", "env", "status").
		WithProperty("app", stringSchema("Application name.")).
		WithProperty("env", stringSchema("Runtime environment.")).
		WithProperty("status", stringSchema("API status."))
}

func enumOptionSchema() *openapi3.Schema {
	return objectSchema("label", "value").
		WithProperty("label", stringSchema("Display label.")).
		WithProperty("value", stringSchema("Enum value."))
}

func enumsResponseSchema() *openapi3.Schema {
	return objectSchema("applicationStatuses", "moduleKinds", "platforms").
		WithPropertyRef("applicationStatuses", arraySchemaRef("EnumOption")).
		WithPropertyRef("moduleKinds", arraySchemaRef("EnumOption")).
		WithPropertyRef("platforms", arraySchemaRef("EnumOption"))
}

func dashboardResponseSchema() *openapi3.Schema {
	return objectSchema("metrics", "buildTrend", "builds", "releases", "resources", "updatedAt").
		WithPropertyRef("metrics", arraySchemaRef("DashboardMetric")).
		WithPropertyRef("buildTrend", arraySchemaRef("DashboardBuildTrendPoint")).
		WithPropertyRef("builds", arraySchemaRef("DashboardBuildRecord")).
		WithPropertyRef("releases", arraySchemaRef("DashboardReleaseRecord")).
		WithPropertyRef("resources", arraySchemaRef("DashboardResourceStatus")).
		WithProperty("updatedAt", dateTimeSchema("Dashboard snapshot update time."))
}

func dashboardMetricSchema() *openapi3.Schema {
	return objectSchema("description", "id", "label", "value", "trend", "trendTone", "icon", "iconTone", "sparkline").
		WithProperty("description", stringSchema("Metric description.")).
		WithProperty("id", stringSchema("Metric id.")).
		WithProperty("label", stringSchema("Metric display label.")).
		WithProperty("value", stringSchema("Metric display value.")).
		WithProperty("trend", stringSchema("Metric secondary trend label.")).
		WithProperty("trendTone", enumStringSchema("Metric trend tone.", "positive", "negative", "neutral")).
		WithProperty("icon", enumStringSchema("Metric icon name.", "accessToken", "app", "build", "codeSource", "environment", "module", "release", "storage")).
		WithProperty("iconTone", enumStringSchema("Metric icon tone.", "amber", "blue", "cyan", "emerald", "indigo", "red", "slate", "violet")).
		WithProperty("sparkline", intArraySchema("Metric sparkline values."))
}

func dashboardBuildTrendPointSchema() *openapi3.Schema {
	return objectSchema("date", "buildCount", "successCount").
		WithProperty("date", stringSchema("Trend point date label.")).
		WithProperty("buildCount", int32Schema("Build count.")).
		WithProperty("successCount", int32Schema("Succeeded build count."))
}

func dashboardBuildRecordSchema() *openapi3.Schema {
	return objectSchema("application", "duration", "environment", "id", "module", "operator", "startedAt", "status").
		WithProperty("application", stringSchema("Application display name.")).
		WithProperty("duration", stringSchema("Build duration display label.")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("id", stringSchema("Build record id.")).
		WithProperty("module", stringSchema("Module display name.")).
		WithProperty("operator", stringSchema("Worker or operator label.")).
		WithProperty("startedAt", stringSchema("Build start display time.")).
		WithProperty("status", enumStringSchema("Dashboard build status.", "canceled", "failed", "queued", "running", "success"))
}

func dashboardReleaseRecordSchema() *openapi3.Schema {
	return objectSchema("application", "id", "environment", "gray", "module", "status", "updatedAt").
		WithProperty("application", stringSchema("Application display name.")).
		WithProperty("id", stringSchema("Release record id.")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("gray", stringSchema("Release gray display label.")).
		WithProperty("module", stringSchema("Module display name.")).
		WithProperty("status", enumStringSchema("Release status.", "active", "inactive")).
		WithProperty("updatedAt", stringSchema("Release update display time."))
}

func dashboardResourceStatusSchema() *openapi3.Schema {
	return objectSchema("description", "href", "id", "label", "status", "statusLabel", "value").
		WithProperty("description", stringSchema("Resource description.")).
		WithProperty("href", stringSchema("Console route path.")).
		WithProperty("id", stringSchema("Resource id.")).
		WithProperty("label", stringSchema("Resource display label.")).
		WithProperty("status", enumStringSchema("Resource status tone.", "attention", "healthy", "neutral")).
		WithProperty("statusLabel", stringSchema("Resource status label.")).
		WithProperty("value", stringSchema("Resource count display value."))
}

func environmentSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"name",
		"status",
		"tone",
		"icon",
		"description",
		"storageConfigurationId",
		"storageConfigurationName",
		"allowTestPlans",
		"defaultUpdateMode",
		"protected",
		"updatedAt",
	).
		WithProperty("id", stringSchema("Environment id.")).
		WithProperty("name", stringSchema("Environment display name.")).
		WithProperty("status", enumStringSchema("Environment status.", "healthy", "gray")).
		WithProperty("tone", enumStringSchema("UI tone.", domain.EnvironmentTones...)).
		WithProperty("icon", enumStringSchema("Built-in environment stage preset.", "development", "integration", "test", "acceptance", "preview", "staging", "production", "sandbox")).
		WithProperty("description", stringSchema("Environment description.")).
		WithProperty("storageConfigurationId", stringSchema("Linked storage configuration id.")).
		WithProperty("storageConfigurationName", stringSchema("Linked storage configuration display name.")).
		WithProperty("allowTestPlans", boolSchema("Whether test plans in this environment take effect in client manifest resolution. Defaults to false.")).
		WithProperty("defaultUpdateMode", enumStringSchema("Update mode of new releases that do not specify one. See docs/client-protocol.md.", string(domain.UpdateModeNextLaunch), string(domain.UpdateModeImmediate))).
		WithProperty("protected", boolSchema("Whether releasing, deactivating and rolling back in this environment also requires release:protected. See docs/permissions.md.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time."))
}

func environmentCreateRequestSchema() *openapi3.Schema {
	return objectSchema("code", "name", "status", "tone", "storageConfigurationId").
		WithProperty("code", stringSchema("Environment id.")).
		WithProperty("name", stringSchema("Environment display name.")).
		WithProperty("status", enumStringSchema("Environment status code.", "healthy", "gray")).
		WithProperty("tone", enumStringSchema("UI tone.", domain.EnvironmentTones...)).
		WithProperty("icon", enumStringSchema("Built-in environment stage preset. Defaults to development.", "", "development", "integration", "test", "acceptance", "preview", "staging", "production", "sandbox")).
		WithProperty("description", stringSchema("Environment description.")).
		WithProperty("storageConfigurationId", stringSchema("Linked storage configuration id.")).
		WithProperty("allowTestPlans", boolSchema("Whether test plans in this environment take effect in client manifest resolution. Defaults to false.")).
		WithProperty("defaultUpdateMode", enumStringSchema("Update mode of new releases that do not specify one. Defaults to next_launch.", "", string(domain.UpdateModeNextLaunch), string(domain.UpdateModeImmediate))).
		WithProperty("protected", boolSchema("Whether the environment is protected. Defaults to true when omitted."))
}

func environmentOrderRequestSchema() *openapi3.Schema {
	return objectSchema("codes").
		WithProperty("codes", stringArraySchema("Ids of all environments of the tenant in display order, without duplicates."))
}

func environmentDetailSchema() *openapi3.Schema {
	return environmentSchema()
}

func environmentsResponseSchema() *openapi3.Schema {
	return objectSchema("environments").
		WithPropertyRef("environments", arraySchemaRef("Environment"))
}

func environmentDetailResponseSchema() *openapi3.Schema {
	return objectSchema("environment").
		WithPropertyRef("environment", schemaRef("Environment"))
}

func environmentCodeParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("code").
				WithDescription("Environment id.").
				WithSchema(stringSchema("Environment id.")),
		},
	}
}

func applicationSlugParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("slug").
				WithDescription("Immutable application slug.").
				WithSchema(stringSchema("Application slug.")),
		},
	}
}

func storageConfigurationIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Storage configuration id.").
				WithSchema(stringSchema("Storage configuration id.")),
		},
	}
}

func artifactAccessTokenIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Artifact access token id.").
				WithSchema(stringSchema("Artifact access token id.")),
		},
	}
}

func moduleIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Module id.").
				WithSchema(stringSchema("Module id.")),
		},
	}
}

func buildRecordIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Build record UUID.").
				WithSchema(stringSchema("Build record UUID.")),
		},
	}
}

func artifactDownloadParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("applicationSlug").
				WithDescription("Application slug.").
				WithSchema(stringSchema("Application slug.")),
		},
		{
			Value: openapi3.NewPathParameter("moduleId").
				WithDescription("Module id.").
				WithSchema(stringSchema("Module id.")),
		},
		{
			Value: openapi3.NewPathParameter("environment").
				WithDescription("Environment code.").
				WithSchema(stringSchema("Environment code.")),
		},
		{
			Value: openapi3.NewPathParameter("buildId").
				WithDescription("Build record UUID.").
				WithSchema(stringSchema("Build record UUID.")),
		},
		{
			Value: openapi3.NewQueryParameter("platform").
				WithDescription("Optional platform. When present, path is relative to the platform directory, as returned by the application manifest.").
				WithSchema(enumStringSchema("Artifact platform.", domain.BuildPlatforms...)),
		},
		{
			Value: openapi3.NewQueryParameter("path").
				WithDescription("Artifact file relative path. Relative to the artifact root, or to the platform directory when platform is present.").
				WithRequired(true).
				WithSchema(stringSchema("Artifact file relative path.")),
		},
		{
			Value: openapi3.NewQueryParameter("patchBase").
				WithDescription("Optional base file SHA-256. When present, downloads the differential patch of this file against that base instead of the file itself. Use the url from the manifest file's patches instead of building it.").
				WithSchema(stringSchema("Base file SHA-256, 64 lowercase hex characters.")),
		},
	}
}

func artifactManifestParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("applicationSlug").
				WithDescription("Application slug.").
				WithSchema(stringSchema("Application slug.")),
		},
		{
			Value: openapi3.NewPathParameter("environment").
				WithDescription("Environment code.").
				WithSchema(stringSchema("Environment code.")),
		},
		{
			Value: openapi3.NewQueryParameter("platform").
				WithDescription("Client platform. Only files under the {platform}/ directory are returned, with the platform prefix removed.").
				WithRequired(true).
				WithSchema(enumStringSchema("Client platform.", domain.BuildPlatforms...)),
		},
		{
			Value: openapi3.NewQueryParameter("runtimeVersion").
				WithDescription("Client runtimeVersion. Only routes with exactly this runtimeVersion are matched. 1-64 characters of [A-Za-z0-9._-].").
				WithRequired(true).
				WithSchema(stringSchema("Client runtimeVersion.")),
		},
		{
			Value: openapi3.NewQueryParameter("userId").
				WithDescription("Optional client user id, for example the signed-in account id, at most 128 characters. Each module resolves in order: an active test plan this user is a member of, then percentage gray bucketed by userId (or deviceId when userId is empty), then the full release.").
				WithSchema(stringSchema("Client user id.")),
		},
		{
			Value: openapi3.NewQueryParameter("deviceId").
				WithDescription("Optional random id generated by the client on install and persisted, at most 128 characters. Used for percentage gray bucketing when userId is empty. Without userId and deviceId only full releases are returned. See docs/client-protocol.md.").
				WithSchema(stringSchema("Client device id.")),
		},
		{
			Value: openapi3.NewQueryParameter("appVersion").
				WithDescription("Optional native app version, at most 64 characters. Reserved for targeting; currently only validated.").
				WithSchema(stringSchema("Native app version.")),
		},
		{
			Value: openapi3.NewQueryParameter("osVersion").
				WithDescription("Optional OS version, at most 64 characters. Reserved for targeting; currently only validated.").
				WithSchema(stringSchema("OS version.")),
		},
		{
			Value: openapi3.NewQueryParameter("channel").
				WithDescription("Optional release channel code baked into the client, for example beta. Each module first resolves the channel's percentage gray and full release, then falls back to the default channel. Unregistered channels resolve as the default channel. Lowercase letter first, then lowercase letters, digits and hyphens, at most 32 characters.").
				WithSchema(stringSchema("Release channel code.")),
		},
		{
			Value: openapi3.NewHeaderParameter("If-None-Match").
				WithDescription("Optional ETag from the previous manifest response. When it still matches, the server returns 304 with no body.").
				WithSchema(stringSchema("Previous manifest ETag.")),
		},
	}
}

func codeSourceManifestCallbackParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("code").
				WithDescription("Temporary GitHub App manifest code returned by GitHub.").
				WithSchema(stringSchema("GitHub App manifest code.")),
		},
		{
			Value: openapi3.NewQueryParameter("state").
				WithDescription("State returned by GitHub. Must match the state cookie set when the manifest was requested.").
				WithSchema(stringSchema("Manifest flow state.")),
		},
	}
}

func codeSourceInstallCallbackParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("installation_id").
				WithDescription("GitHub App installation id returned by setup URL.").
				WithSchema(int64Schema("GitHub App installation id.")),
		},
		{
			Value: openapi3.NewQueryParameter("setup_action").
				WithDescription("GitHub setup action, such as install or update.").
				WithSchema(enumStringSchema("GitHub setup action.", "install", "update")),
		},
		{
			Value: openapi3.NewQueryParameter("state").
				WithDescription("Opaque setup state returned by GitHub when present.").
				WithSchema(stringSchema("Setup state.")),
		},
	}
}

func codeSourceConnectionIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Code source connection id.").
				WithSchema(stringSchema("Code source connection id.")),
		},
	}
}

func codeSourceConnectionListParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("provider").
				WithDescription("Code source provider filter.").
				WithSchema(enumStringSchema("Code source provider.", "github", "gitlab")),
		},
		{
			Value: openapi3.NewQueryParameter("status").
				WithDescription("Connection status filter.").
				WithSchema(enumStringSchema("Connection status.", "active", "disabled")),
		},
	}
}

func codeSourceRepositorySearchParameters() openapi3.Parameters {
	return append(codeSourceConnectionIDParameters(),
		&openapi3.ParameterRef{
			Value: openapi3.NewQueryParameter("query").
				WithDescription("Repository search keyword.").
				WithSchema(stringSchema("Repository search keyword.")),
		},
		&openapi3.ParameterRef{
			Value: openapi3.NewQueryParameter("page").
				WithDescription("Page number, min 1, default 1.").
				WithSchema(int32Schema("Page number.")),
		},
		&openapi3.ParameterRef{
			Value: openapi3.NewQueryParameter("pageSize").
				WithDescription("Result size, min 1, max 100, default 20.").
				WithSchema(int32Schema("Page size.")),
		},
	)
}

func webhookHeaderParameters(names ...string) openapi3.Parameters {
	parameters := make(openapi3.Parameters, 0, len(names))
	for _, name := range names {
		parameters = append(parameters, &openapi3.ParameterRef{
			Value: openapi3.NewHeaderParameter(name).
				WithDescription("Provider webhook header " + name + ".").
				WithSchema(stringSchema(name)),
		})
	}
	return parameters
}

// codeSourceResponses 为代码源接口补齐公共错误响应。
func codeSourceResponses(items ...openapi3.NewResponsesOption) *openapi3.Responses {
	return responses(append(items,
		response(http.StatusBadRequest, "Invalid code source request or credential.", schemaRef("ErrorResponse")),
		response(http.StatusUnauthorized, "Authentication is required.", schemaRef("ErrorResponse")),
		response(http.StatusForbidden, "Current user cannot manage or use code source connections.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "Code source connection, repository or installation not found.", schemaRef("ErrorResponse")),
		response(http.StatusServiceUnavailable, "Code source auth is not configured.", schemaRef("ErrorResponse")),
		response(http.StatusBadGateway, "Code source provider request failed.", schemaRef("ErrorResponse")),
		response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
	)...)
}

func webhookResponses() *openapi3.Responses {
	return responses(
		responseNoBody(http.StatusAccepted, "Push event matched at least one module auto build rule. Builds were created, or skipped because the same commit already has a pending, running or succeeded build."),
		responseNoBody(http.StatusNoContent, "Event ignored (not a branch push, branch deleted, tag push, connection disabled, or no module auto build rule matched)."),
		response(http.StatusBadRequest, "Invalid webhook payload.", schemaRef("ErrorResponse")),
		response(http.StatusUnauthorized, "Webhook signature or secret is invalid.", schemaRef("ErrorResponse")),
		response(http.StatusNotFound, "Code source connection not found.", schemaRef("ErrorResponse")),
		response(http.StatusRequestEntityTooLarge, "Webhook payload too large.", schemaRef("ErrorResponse")),
		response(http.StatusServiceUnavailable, "Webhook secret is not configured.", schemaRef("ErrorResponse")),
		response(http.StatusInternalServerError, "Server error.", schemaRef("ErrorResponse")),
	)
}

func applicationListParameters() openapi3.Parameters {
	parameters := openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("platform").
				WithDescription("Platform filter. Matches a supported platform token, such as iOS or Android.").
				WithSchema(stringSchema("Platform filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("status").
				WithDescription("Application status filter.").
				WithSchema(enumStringSchema("Application status code.", "running", "maintenance", "offline")),
		},
		{
			Value: openapi3.NewQueryParameter("owner").
				WithDescription("Owner user id filter.").
				WithSchema(stringSchema("Owner user id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("keyword").
				WithDescription("Fuzzy application name keyword.").
				WithSchema(stringSchema("Application name keyword.")),
		},
	}
	return append(parameters, paginationParameters()...)
}

func moduleListParameters() openapi3.Parameters {
	parameters := openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("applicationId").
				WithDescription("Linked application id filter.").
				WithSchema(stringSchema("Application id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("kind").
				WithDescription("Module kind filter.").
				WithSchema(enumStringSchema("Module kind.", "Common", "Feature")),
		},
		{
			Value: openapi3.NewQueryParameter("owner").
				WithDescription("Owner user id filter.").
				WithSchema(stringSchema("Owner user id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("keyword").
				WithDescription("Fuzzy module keyword.").
				WithSchema(stringSchema("Module keyword.")),
		},
	}
	return append(parameters, paginationParameters()...)
}

func buildListParameters() openapi3.Parameters {
	parameters := openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("applicationId").
				WithDescription("Linked application id filter.").
				WithSchema(stringSchema("Application id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("status").
				WithDescription("Build status filter.").
				WithSchema(enumStringSchema("Build status filter.", "pending", "running", "succeeded", "failed", "canceled")),
		},
		{
			Value: openapi3.NewQueryParameter("moduleId").
				WithDescription("Module id filter.").
				WithSchema(stringSchema("Module id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("environment").
				WithDescription("Environment code filter.").
				WithSchema(stringSchema("Environment code filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("triggerType").
				WithDescription("Build trigger type filter.").
				WithSchema(enumStringSchema("Build trigger type filter.", "manual", "webhook")),
		},
	}
	return append(parameters, paginationParameters()...)
}

func releaseListParameters() openapi3.Parameters {
	parameters := openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("applicationId").
				WithDescription("Linked application id filter.").
				WithSchema(stringSchema("Application id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("moduleId").
				WithDescription("Module id filter.").
				WithSchema(stringSchema("Module id filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("environment").
				WithDescription("Environment code filter.").
				WithSchema(stringSchema("Environment code filter.")),
		},
		{
			Value: openapi3.NewQueryParameter("status").
				WithDescription("Release status filter.").
				WithSchema(enumStringSchema("Release status filter.", "active", "inactive")),
		},
		{
			Value: openapi3.NewQueryParameter("releaseType").
				WithDescription("Release type filter.").
				WithSchema(enumStringSchema("Release type filter.", "full", "gray")),
		},
		{
			Value: openapi3.NewQueryParameter("channel").
				WithDescription("Release channel filter. Omit to list all channels; pass an empty value to list only the default channel.").
				WithSchema(stringSchema("Release channel filter.")),
		},
	}
	return append(parameters, paginationParameters()...)
}

func paginationParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("page").
				WithDescription("One-based page number. Defaults to 1.").
				WithSchema(int32Schema("Page number.")),
		},
		{
			Value: openapi3.NewQueryParameter("pageSize").
				WithDescription("Rows per page, from 1 to 100. Defaults to 20.").
				WithSchema(int32Schema("Page size.")),
		},
	}
}

func releaseResolveParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("moduleId").
				WithDescription("Module id.").
				WithRequired(true).
				WithSchema(stringSchema("Module id.")),
		},
		{
			Value: openapi3.NewQueryParameter("environment").
				WithDescription("Environment code.").
				WithRequired(true).
				WithSchema(stringSchema("Environment code.")),
		},
		{
			Value: openapi3.NewQueryParameter("runtimeVersion").
				WithDescription("Optional runtimeVersion. When present only routes of this runtimeVersion are resolved, otherwise the newest matching route of any runtimeVersion wins.").
				WithSchema(stringSchema("Route runtimeVersion.")),
		},
		{
			Value: openapi3.NewQueryParameter("userId").
				WithDescription("Optional user id for percentage gray bucketing.").
				WithSchema(stringSchema("User id for percentage gray bucketing.")),
		},
		{
			Value: openapi3.NewQueryParameter("channel").
				WithDescription("Optional release channel. Routes of this channel are preferred, then the default channel.").
				WithSchema(stringSchema("Release channel code.")),
		},
	}
}

func applicationSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"name",
		"slug",
		"platform",
		"ownerUserId",
		"owner",
		"ownerEmail",
		"ownerAvatarUrl",
		"moduleCount",
		"environmentCount",
		"createdAt",
		"status",
	).
		WithProperty("id", stringSchema("Application id.")).
		WithProperty("name", stringSchema("Application display name.")).
		WithProperty("slug", stringSchema("Application immutable slug.")).
		WithProperty("platform", stringSchema("Supported platforms.")).
		WithProperty("ownerUserId", stringSchema("Application owner user id.")).
		WithProperty("owner", stringSchema("Application owner account.")).
		WithProperty("ownerEmail", stringSchema("Application owner email.")).
		WithProperty("ownerAvatarUrl", stringSchema("Application owner avatar url.")).
		WithProperty("moduleCount", int32Schema("Module count.")).
		WithProperty("environmentCount", int32Schema("Enabled environment count.")).
		WithProperty("createdAt", stringSchema("Application creation date.")).
		WithProperty("status", enumStringSchema("Application status.", "running", "maintenance", "offline"))
}

func applicationOptionSchema() *openapi3.Schema {
	return objectSchema("label", "value").
		WithProperty("label", stringSchema("Display label.")).
		WithProperty("value", stringSchema("Option value."))
}

func applicationOptionsSchema() *openapi3.Schema {
	return objectSchema("applicationStatuses", "environments", "owners", "platforms").
		WithPropertyRef("applicationStatuses", arraySchemaRef("ApplicationOption")).
		WithPropertyRef("environments", arraySchemaRef("ApplicationOption")).
		WithPropertyRef("owners", arraySchemaRef("ApplicationOption")).
		WithPropertyRef("platforms", arraySchemaRef("ApplicationOption"))
}

func applicationSummarySchema() *openapi3.Schema {
	return objectSchema("total", "running", "maintenance", "offline").
		WithProperty("total", int32Schema("Total applications.")).
		WithProperty("running", int32Schema("Running applications.")).
		WithProperty("maintenance", int32Schema("Applications under maintenance.")).
		WithProperty("offline", int32Schema("Offline applications."))
}

func applicationMetricSchema() *openapi3.Schema {
	return objectSchema("id", "label", "value", "detail", "tone").
		WithProperty("id", stringSchema("Metric id.")).
		WithProperty("label", stringSchema("Metric label.")).
		WithProperty("value", stringSchema("Metric value.")).
		WithProperty("detail", stringSchema("Metric detail.")).
		WithProperty("tone", enumStringSchema("Metric tone.", "amber", "blue", "emerald", "rose", "slate"))
}

func applicationEnvironmentSchema() *openapi3.Schema {
	return objectSchema("id", "environment", "traffic", "updatedAt", "status").
		WithProperty("id", stringSchema("Environment binding id.")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("traffic", stringSchema("Traffic label.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time.")).
		WithProperty("status", enumStringSchema("Environment binding status.", "healthy", "gray", "maintenance"))
}

func applicationModuleSchema() *openapi3.Schema {
	return objectSchema("id", "name", "kind", "repository", "owner").
		WithProperty("commonModuleId", stringSchema("Common module id for feature modules.")).
		WithProperty("commonModuleName", stringSchema("Common module name for feature modules.")).
		WithProperty("id", stringSchema("Module id.")).
		WithProperty("name", stringSchema("Module name.")).
		WithProperty("kind", enumStringSchema("Module kind.", "Common", "Feature")).
		WithProperty("repository", stringSchema("Module repository.")).
		WithProperty("owner", stringSchema("Module owner."))
}

func applicationClientIntegrationSchema() *openapi3.Schema {
	return objectSchema("endpoint").
		WithPropertyRef("endpoint", schemaRef("ApplicationClientIntegrationEndpoint"))
}

func applicationClientIntegrationEndpointSchema() *openapi3.Schema {
	return objectSchema("baseUrl", "path", "method", "requestFields", "responseFields").
		WithProperty("baseUrl", stringSchema("Manifest API base URL for clients.")).
		WithProperty("path", stringSchema("Manifest API path.")).
		WithProperty("method", stringSchema("Manifest API HTTP method.")).
		WithProperty("description", stringSchema("Manifest API endpoint description.")).
		WithProperty("exampleUrl", stringSchema("Example manifest request URL.")).
		WithPropertyRef("requestFields", arraySchemaRef("ApplicationClientIntegrationField")).
		WithPropertyRef("responseFields", arraySchemaRef("ApplicationClientIntegrationField"))
}

func applicationClientIntegrationFieldSchema() *openapi3.Schema {
	return objectSchema("name", "description", "required", "type", "example").
		WithProperty("name", stringSchema("Field name.")).
		WithProperty("description", stringSchema("Field description.")).
		WithProperty("required", boolSchema("Whether the field is required.")).
		WithProperty("type", stringSchema("Field value type.")).
		WithProperty("example", stringSchema("Field example value."))
}

func applicationDetailSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"appKey",
		"slug",
		"name",
		"description",
		"ownerUserId",
		"owner",
		"ownerEmail",
		"ownerAvatarUrl",
		"metrics",
		"environments",
		"modules",
		"members",
		"clientIntegration",
	).
		WithProperty("id", stringSchema("Application id.")).
		WithProperty("appKey", stringSchema("Application key.")).
		WithProperty("slug", stringSchema("Application slug.")).
		WithProperty("name", stringSchema("Application name.")).
		WithProperty("description", stringSchema("Application description.")).
		WithProperty("ownerUserId", stringSchema("Application owner user id.")).
		WithProperty("owner", stringSchema("Application owner account.")).
		WithProperty("ownerEmail", stringSchema("Application owner email.")).
		WithProperty("ownerAvatarUrl", stringSchema("Application owner avatar url.")).
		WithPropertyRef("metrics", arraySchemaRef("ApplicationMetric")).
		WithPropertyRef("environments", arraySchemaRef("ApplicationEnvironment")).
		WithPropertyRef("modules", arraySchemaRef("ApplicationModule")).
		WithPropertyRef("members", arraySchemaRef("RoleBinding")).
		WithPropertyRef("clientIntegration", schemaRef("ApplicationClientIntegration"))
}

func applicationsResponseSchema() *openapi3.Schema {
	return objectSchema("applications", "pagination", "summary").
		WithPropertyRef("applications", arraySchemaRef("Application")).
		WithPropertyRef("pagination", schemaRef("Pagination")).
		WithPropertyRef("summary", schemaRef("ApplicationSummary"))
}

func applicationDetailResponseSchema() *openapi3.Schema {
	return objectSchema("application", "detail").
		WithPropertyRef("application", schemaRef("Application")).
		WithPropertyRef("detail", schemaRef("ApplicationDetail"))
}

func applicationRequestSchema(includeSlug bool) *openapi3.Schema {
	required := []string{
		"name",
		"platform",
		"ownerUserId",
		"description",
		"environments",
	}
	if includeSlug {
		required = append([]string{"slug"}, required...)
	}

	schema := objectSchema(required...).
		WithProperty("name", stringSchema("Application display name.")).
		WithProperty("platform", stringSchema("Supported platforms.")).
		WithProperty("ownerUserId", stringSchema("Owner user id of the current tenant. Resolve Feishu search results with POST /api/v1/feishu/users first.")).
		WithProperty("description", stringSchema("Application description.")).
		WithProperty("status", enumStringSchema("Application status code.", "running", "maintenance", "offline")).
		WithPropertyRef("environments", arraySchemaRef("ApplicationEnvironmentRequest"))
	if includeSlug {
		schema.WithProperty("slug", stringSchema("Immutable application slug."))
	}
	return schema
}

func applicationStatusUpdateRequestSchema() *openapi3.Schema {
	return objectSchema("status").
		WithProperty("status", enumStringSchema("Application status code.", "running", "maintenance", "offline"))
}

func applicationDeleteCheckSchema() *openapi3.Schema {
	return objectSchema("deletable", "dependencies", "message").
		WithProperty("deletable", boolSchema("Whether application can be deleted.")).
		WithPropertyRef("dependencies", arraySchemaRef("ApplicationDeleteDependency")).
		WithProperty("message", stringSchema("Delete check message."))
}

func applicationDeleteDependencySchema() *openapi3.Schema {
	return objectSchema("id", "name", "type").
		WithProperty("id", stringSchema("Dependency id.")).
		WithProperty("name", stringSchema("Dependency display name.")).
		WithProperty("type", stringSchema("Dependency type.")).
		WithProperty("description", stringSchema("Dependency description."))
}

func applicationEnvironmentRequestSchema() *openapi3.Schema {
	return objectSchema("environment").
		WithProperty("environment", stringSchema("Environment code."))
}

func modulesResponseSchema() *openapi3.Schema {
	return objectSchema("modules", "pagination", "summary").
		WithPropertyRef("modules", arraySchemaRef("Module")).
		WithPropertyRef("pagination", schemaRef("Pagination")).
		WithPropertyRef("summary", schemaRef("ModuleSummary"))
}

func moduleDetailResponseSchema() *openapi3.Schema {
	return objectSchema("module").
		WithPropertyRef("module", schemaRef("Module"))
}

func moduleSummarySchema() *openapi3.Schema {
	return objectSchema("total", "common", "feature").
		WithProperty("total", int32Schema("Module count.")).
		WithProperty("common", int32Schema("Common module count.")).
		WithProperty("feature", int32Schema("Feature module count."))
}

func moduleSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"name",
		"description",
		"kind",
		"applicationId",
		"applicationName",
		"ownerUserId",
		"owner",
		"codeSourceConnectionId",
		"repositoryProvider",
		"repositoryId",
		"repositoryFullName",
		"repository",
		"buildConfig",
	).
		WithPropertyRef("buildConfig", schemaRef("ModuleBuildConfig")).
		WithProperty("codeSourceConnectionId", stringSchema("Code source connection id.")).
		WithProperty("codeSourceConnectionName", stringSchema("Code source connection display name.")).
		WithProperty("applicationId", stringSchema("Linked application id.")).
		WithProperty("applicationName", stringSchema("Linked application name.")).
		WithProperty("applicationSlug", stringSchema("Linked application slug.")).
		WithProperty("createdAt", dateTimeSchema("Module creation time.")).
		WithProperty("defaultBranch", stringSchema("Repository default branch.")).
		WithProperty("description", stringSchema("Optional module description.")).
		WithProperty("id", stringSchema("Module id.")).
		WithProperty("kind", enumStringSchema("Module kind.", "Common", "Feature")).
		WithProperty("commonModuleId", stringSchema("Common module id for feature modules.")).
		WithProperty("commonModuleName", stringSchema("Common module name for feature modules.")).
		WithProperty("name", stringSchema("Module display name.")).
		WithProperty("owner", stringSchema("Module owner.")).
		WithProperty("ownerAvatarUrl", stringSchema("Module owner avatar url.")).
		WithProperty("ownerEmail", stringSchema("Module owner email.")).
		WithProperty("ownerUserId", stringSchema("Module owner user id.")).
		WithProperty("repository", stringSchema("Repository display full name.")).
		WithProperty("repositoryCloneUrl", stringSchema("Repository HTTPS clone URL.")).
		WithProperty("repositoryFullName", stringSchema("Repository full name.")).
		WithProperty("repositoryId", stringSchema("Provider repository id (external repository id).")).
		WithProperty("repositoryProvider", enumStringSchema("Repository provider, decided by the connection.", "github", "gitlab")).
		WithProperty("repositoryWebUrl", stringSchema("Repository web URL.")).
		WithProperty("updatedAt", dateTimeSchema("Module update time."))
}

func moduleRequestSchema(includeID bool) *openapi3.Schema {
	required := []string{
		"name",
		"kind",
		"applicationId",
		"ownerUserId",
		"repository",
	}
	if includeID {
		required = append([]string{"id"}, required...)
	}
	schema := objectSchema(required...).
		WithProperty("applicationId", stringSchema("Linked application id.")).
		WithProperty("commonModuleId", stringSchema("Required for Feature modules. Must point to a Common module of the same application.")).
		WithProperty("description", stringSchema("Optional module description.")).
		WithProperty("kind", enumStringSchema("Module kind.", "Common", "Feature")).
		WithProperty("name", stringSchema("Module display name.")).
		WithProperty("ownerUserId", stringSchema("Module owner user id of the current tenant.")).
		WithPropertyRef("repository", schemaRef("ModuleRepositoryRequest")).
		WithPropertyRef("buildConfig", schemaRef("ModuleBuildConfig"))
	if includeID {
		schema.WithProperty("id", stringSchema("Immutable module id."))
		buildVariables := arraySchemaRef("BuildVariableUpsertRequest")
		buildVariables.Value.Description = "Optional build variables created together with the module in one transaction, at most 100. Same rules as the build variable upsert API; a key may appear only once per environmentCode."
		schema.WithPropertyRef("buildVariables", buildVariables)
	}
	return schema
}

func moduleRepositoryRequestSchema() *openapi3.Schema {
	return objectSchema("connectionId", "externalRepositoryId").
		WithProperty("connectionId", stringSchema("Code source connection id.")).
		WithProperty("externalRepositoryId", stringSchema("Repository id returned by the connection repository search. Repository name and URLs are taken from the server side repository cache."))
}

func moduleBuildConfigSchema() *openapi3.Schema {
	return objectSchema().
		WithProperty("buildMode", enumStringSchema("Build mode. dockerfile uses the repository Dockerfile (default); adapter uses a platform build adapter; gitlab_ci hands the build to the repository's GitLab CI pipeline (GitLab connections only).", "dockerfile", "adapter", "gitlab_ci")).
		WithProperty("buildAdapterId", stringSchema("Build adapter id. Required in adapter mode and must be empty in dockerfile mode. A newly selected adapter must be active.")).
		WithProperty("buildAdapterName", stringSchema("Build adapter display name. Read only.")).
		WithProperty("buildAdapterParams", stringMapSchema("Build adapter parameter values keyed by parameter key. Validated against the adapter parameter definitions: required parameters need a value and undeclared keys are rejected. Must be empty in dockerfile mode. Do not put secrets here; use build variables.")).
		WithProperty("autoBuildBranches", stringArraySchema("Branch globs that trigger builds on push. Empty disables automatic builds.")).
		WithProperty("autoBuildEnvironment", stringSchema("Environment code for automatic builds. Required when autoBuildBranches is not empty.")).
		WithProperty("buildContext", stringSchema("Docker build context relative to the repository root, default \".\".")).
		WithProperty("dockerfilePath", stringSchema("Dockerfile path relative to the repository root. Defaults to FORGE_WORKER_DOCKERFILE. Only used in dockerfile mode.")).
		WithProperty("ciJob", stringSchema("Name of the CI job that produces the build artifacts. Required in gitlab_ci mode and must be empty in other modes.")).
		WithProperty("ciArtifactPath", stringSchema("Relative path of the artifact root inside the job artifacts, default \"dist\". Only used in gitlab_ci mode."))
}

func buildRecordCreateRequestSchema() *openapi3.Schema {
	return objectSchema("moduleId", "environment").
		WithProperty("branch", stringSchema("Git branch to build. Defaults to the module default branch when omitted.")).
		WithProperty("moduleId", stringSchema("Module id to build.")).
		WithProperty("environment", stringSchema("Environment code whose storage configuration receives artifacts. Console builds are always manual."))
}

func buildRecordDetailResponseSchema() *openapi3.Schema {
	return objectSchema("build").
		WithPropertyRef("build", schemaRef("BuildRecord"))
}

func buildRecordsResponseSchema() *openapi3.Schema {
	return objectSchema("builds", "pagination", "summary").
		WithPropertyRef("builds", arraySchemaRef("BuildRecord")).
		WithPropertyRef("pagination", schemaRef("Pagination")).
		WithPropertyRef("summary", schemaRef("BuildRecordSummary"))
}

func buildRecordSummarySchema() *openapi3.Schema {
	return objectSchema("canceled", "failed", "pending", "running", "succeeded", "total").
		WithProperty("canceled", int32Schema("Canceled build count.")).
		WithProperty("failed", int32Schema("Failed build count.")).
		WithProperty("pending", int32Schema("Pending build count.")).
		WithProperty("running", int32Schema("Running build count.")).
		WithProperty("succeeded", int32Schema("Succeeded build count.")).
		WithProperty("total", int32Schema("Total build count."))
}

func buildRecordSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"number",
		"applicationId",
		"applicationName",
		"environmentProtected",
		"moduleId",
		"moduleName",
		"environment",
		"environmentName",
		"branch",
		"status",
		"triggerType",
		"repositoryProvider",
		"repositoryId",
		"repositoryFullName",
		"codeSourceConnectionId",
		"commitSha",
		"commitTitle",
		"commitAuthorName",
		"committedAt",
		"runtimeVersion",
		"signingKeyId",
		"providedCapabilities",
		"requiredCapabilities",
		"platforms",
		"storageConfigurationId",
		"storageConfigurationName",
		"queuedAt",
		"createdAt",
		"createdBy",
		"dependencyBuilds",
		"retryOfBuildId",
		"retryOfBuildNumber",
		"updatedAt",
	).
		WithProperty("applicationId", stringSchema("Application id, for matching session applicationPermissions.")).
		WithProperty("applicationName", stringSchema("Application display name used in artifact object keys.")).
		WithProperty("environmentProtected", boolSchema("Current protected flag of the environment; releasing this build there also requires release:protected.")).
		WithPropertyRef("artifactTree", schemaRef("BuildArtifactTree")).
		WithProperty("createdBy", nullableSchemaRef("UserSummary", "Build creator. Manual builds record the console user; webhook builds record the code source connection creator. Null for historical builds or deleted users.")).
		WithProperty("artifactKey", stringSchema("S3 object key root produced by the worker.")).
		WithProperty("artifactUrl", stringSchema("Public artifact base URL when storage configuration provides one.")).
		WithProperty("branch", stringSchema("Git branch selected for this build record.")).
		WithProperty("codeSourceConnectionId", stringSchema("Code source connection id of the module repository.")).
		WithProperty("commitSha", stringSchema("Commit built by this record. Webhook builds record the pushed commit; manual builds fill it after checkout.")).
		WithProperty("commitTitle", stringSchema("First line of the commit message, filled when the build succeeds. Empty for older builds or when the code source lookup failed.")).
		WithProperty("commitAuthorName", stringSchema("Commit author name, filled together with commitTitle.")).
		WithProperty("committedAt", stringSchema("Commit time in RFC3339, filled together with commitTitle; empty when unknown.")).
		WithProperty("createdAt", dateTimeSchema("Build record creation time.")).
		WithProperty("defaultBranch", stringSchema("Repository branch used by the worker when configured on the module.")).
		WithPropertyRef("dependencyBuilds", arraySchemaRef("BuildDependency")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("environmentName", stringSchema("Environment display name used in artifact object keys.")).
		WithProperty("errorMessage", stringSchema("Build failure message. For canceled builds, who canceled it.")).
		WithProperty("finishedAt", dateTimeSchema("Build finish time.")).
		WithProperty("id", stringSchema("Build record UUID.")).
		WithProperty("number", int64Schema("Build number, increasing within the module.")).
		WithProperty("buildAdapterId", stringSchema("Build adapter used by an adapter build. Empty for Dockerfile builds or before rendering.")).
		WithProperty("buildAdapterVersion", int32Schema("Build adapter version used by an adapter build.").WithNullable()).
		WithProperty("renderedDockerfileSha256", stringSchema("SHA-256 of the rendered Dockerfile for adapter builds. Empty for Dockerfile builds.")).
		WithProperty("ciPipelineId", int64Schema("GitLab pipeline id created for a gitlab_ci build. 0 for other builds or before the pipeline is created.")).
		WithProperty("ciPipelineUrl", stringSchema("Web URL of the GitLab pipeline created for a gitlab_ci build. Empty for other builds.")).
		WithProperty("manifestKey", stringSchema("S3 object key of the artifact manifest.")).
		WithProperty("signingKeyId", stringSchema("Key id of the signing key that signed this build's file list; empty when the build is not signed.")).
		WithProperty("fileCount", int32Schema("Uploaded artifact file count.")).
		WithProperty("totalSizeBytes", int64Schema("Total uploaded artifact file size in bytes.")).
		WithProperty("moduleId", stringSchema("Module id.")).
		WithProperty("moduleName", stringSchema("Module display name.")).
		WithProperty("queuedAt", dateTimeSchema("Build queue time.")).
		WithProperty("repositoryFullName", stringSchema("Repository full name.")).
		WithProperty("platforms", stringArraySchema("Platform directories produced by the build: android, ios, harmonyos.")).
		WithProperty("repositoryId", stringSchema("Provider repository id (external repository id).")).
		WithProperty("repositoryProvider", enumStringSchema("Repository provider.", "github", "gitlab")).
		WithProperty("repositoryWebUrl", stringSchema("Repository web URL.")).
		WithProperty("runtimeVersion", stringSchema("runtimeVersion from forge.json. Empty until the build succeeds.")).
		WithProperty("providedCapabilities", capabilitiesSchema("Capability levels this build provides (forge.json provides). Empty when not declared.")).
		WithProperty("requiredCapabilities", capabilitiesSchema("Minimum capability levels this build requires from its Common module (forge.json requires). Empty when not declared.")).
		WithProperty("startedAt", dateTimeSchema("Build start time.")).
		WithProperty("status", enumStringSchema("Build status. Builds of the same module, environment and branch run one at a time; later ones stay pending until earlier ones finish.", "pending", "running", "succeeded", "failed", "canceled")).
		WithProperty("retryOfBuildId", stringSchema("Build this one retries. Empty when it is not a retry or the source build was deleted.")).
		WithProperty("retryOfBuildNumber", int64Schema("Number of the build this one retries. 0 when retryOfBuildId is empty.")).
		WithProperty("storageConfigurationId", stringSchema("Storage configuration id bound to the environment at queue time.")).
		WithProperty("storageConfigurationName", stringSchema("Storage configuration display name.")).
		WithProperty("triggerId", stringSchema("Trigger source id, such as the webhook delivery id. Empty for manual builds.")).
		WithProperty("triggerType", enumStringSchema("Build trigger type.", "manual", "webhook")).
		WithProperty("updatedAt", dateTimeSchema("Build record update time.")).
		WithProperty("workerId", stringSchema("Worker id that claimed the build."))
}

func buildDependencySchema() *openapi3.Schema {
	schema := objectSchema("moduleId", "moduleName", "runtimeVersion", "buildRecordId", "buildNumber").
		WithProperty("moduleId", stringSchema("Dependency module id.")).
		WithProperty("moduleName", stringSchema("Dependency module display name. Empty when the module no longer exists.")).
		WithProperty("runtimeVersion", stringSchema("runtimeVersion of the dependency build.")).
		WithProperty("buildRecordId", stringSchema("Dependency build record UUID.")).
		WithProperty("buildNumber", int64Schema("Dependency build number. 0 when the build record no longer exists."))
	schema.Description = "Dependency build injected into the build context under .forge/deps/. Feature modules inject the active default route builds of their Common module in the same environment."
	return schema
}

func userSummarySchema() *openapi3.Schema {
	return objectSchema("id", "name", "avatarUrl").
		WithProperty("id", stringSchema("User id.")).
		WithProperty("name", stringSchema("User name.")).
		WithProperty("avatarUrl", stringSchema("Avatar URL. Empty when the user has no avatar."))
}

func buildArtifactTreeSchema() *openapi3.Schema {
	return objectSchema("fileCount", "totalSizeBytes", "nodes").
		WithProperty("fileCount", int32Schema("Uploaded artifact file count.")).
		WithProperty("totalSizeBytes", int64Schema("Total uploaded artifact file size in bytes.")).
		WithPropertyRef("nodes", arraySchemaRef("BuildArtifactTreeNode"))
}

func buildArtifactTreeNodeSchema() *openapi3.Schema {
	children := openapi3.NewArraySchema()
	children.Items = schemaRef("BuildArtifactTreeNode")
	return objectSchema("name", "path", "type", "sizeBytes").
		WithProperty("children", children).
		WithProperty("contentType", stringSchema("File content type.")).
		WithProperty("name", stringSchema("File or directory name.")).
		WithProperty("objectKey", stringSchema("S3 object key for file nodes.")).
		WithProperty("path", stringSchema("Relative artifact path.")).
		WithProperty("sha256", stringSchema("File SHA-256 digest.")).
		WithProperty("sizeBytes", int64Schema("File size or aggregated directory size in bytes.")).
		WithProperty("type", enumStringSchema("Artifact tree node type.", "directory", "file"))
}

func artifactManifestResponseSchema() *openapi3.Schema {
	return objectSchema("protocolVersion", "application", "environment", "platform", "runtimeVersion", "userId", "channel", "modules", "missingModules").
		WithProperty("protocolVersion", int32Schema("Client protocol version, currently 1. Raised only for changes clients must understand; new fields do not raise it and clients must ignore unknown fields. See docs/client-protocol.md.")).
		WithPropertyRef("application", schemaRef("ArtifactManifestApplication")).
		WithPropertyRef("environment", schemaRef("ArtifactManifestEnvironment")).
		WithProperty("platform", enumStringSchema("Requested platform.", domain.BuildPlatforms...)).
		WithProperty("runtimeVersion", stringSchema("Requested runtimeVersion.")).
		WithProperty("userId", stringSchema("Requested client user id, empty when not provided.")).
		WithProperty("channel", stringSchema("Channel actually used for resolution. Empty when no channel was requested or the requested channel is not registered for the application, in which case only the default channel is used.")).
		WithPropertyRef("modules", arraySchemaRef("ArtifactManifestModule")).
		WithPropertyRef("missingModules", arraySchemaRef("ArtifactMissingModule"))
}

func artifactManifestApplicationSchema() *openapi3.Schema {
	return objectSchema("id", "name", "slug").
		WithProperty("id", stringSchema("Application id.")).
		WithProperty("name", stringSchema("Application display name.")).
		WithProperty("slug", stringSchema("Application slug."))
}

func artifactManifestEnvironmentSchema() *openapi3.Schema {
	return objectSchema("id", "name").
		WithProperty("id", stringSchema("Environment code.")).
		WithProperty("name", stringSchema("Environment display name."))
}

func artifactManifestModuleSchema() *openapi3.Schema {
	return objectSchema("id", "name", "kind", "releaseId", "releaseType", "source", "updateMode", "channel", "signature", "testPlan", "buildRecordId", "branch", "commitSha", "artifactKey", "manifestKey", "files").
		WithProperty("id", stringSchema("Module id.")).
		WithProperty("name", stringSchema("Module display name.")).
		WithProperty("kind", enumStringSchema("Module kind.", "Common", "Feature")).
		WithProperty("releaseId", stringSchema("Matched release UUID. Empty when the module came from a test plan.")).
		WithProperty("releaseType", enumStringSchema("Matched release type. Empty when the module came from a test plan.", "", "full", "gray")).
		WithProperty("grayStrategy", enumStringSchema("Matched gray strategy.", "", "percentage")).
		WithProperty("grayPercentage", int32Schema("Matched percentage gray value.")).
		WithProperty("source", enumStringSchema("Which rule matched this module.", string(domain.ArtifactSourceTestPlan), string(domain.ArtifactSourcePercentage), string(domain.ArtifactSourceFull))).
		WithProperty("updateMode", enumStringSchema("How the client applies this module once downloaded and verified. next_launch: on the next cold start; immediate: reload right away. Test plans are always immediate.", string(domain.UpdateModeNextLaunch), string(domain.UpdateModeImmediate))).
		WithProperty("channel", stringSchema("Channel of the matched release. Empty when the release belongs to the default channel or the module came from a test plan.")).
		WithProperty("signature", nullableSchemaRef("ArtifactSignature", "Signature of the matched build's file list, or null when the build is not signed. See docs/artifact-signing.md.")).
		WithProperty("testPlan", nullableSchemaRef("TestPlanRef", "Matched test plan when source is testPlan, otherwise null.")).
		WithProperty("buildRecordId", stringSchema("Matched build record UUID.")).
		WithProperty("branch", stringSchema("Branch of the matched build.")).
		WithProperty("commitSha", stringSchema("Commit SHA of the matched build.")).
		WithProperty("artifactKey", stringSchema("Artifact object key root.")).
		WithProperty("manifestKey", stringSchema("Artifact manifest object key.")).
		WithPropertyRef("files", arraySchemaRef("ArtifactManifestFile"))
}

func artifactManifestFileSchema() *openapi3.Schema {
	digests := openapi3.NewObjectSchema().WithAdditionalProperties(stringSchema("Hex digest."))
	digests.Description = "File digests keyed by algorithm (sha256, md5), configured by FORGE_ARTIFACT_DIGESTS on the worker. Manifests generated before digests existed fall back to {sha256}."
	return objectSchema("path", "url", "contentType", "sizeBytes", "sha256", "digests", "patches").
		WithProperty("path", stringSchema("File path relative to the requested platform directory (platform prefix removed).")).
		WithProperty("url", stringSchema("Download URL. Uses public base URL when configured, otherwise the artifact download API with platform and path.")).
		WithProperty("contentType", stringSchema("File content type.")).
		WithProperty("sizeBytes", int64Schema("File size in bytes.")).
		WithProperty("sha256", stringSchema("File SHA-256 digest. Kept for compatibility; prefer digests.")).
		WithProperty("digests", digests).
		WithPropertyRef("patches", arraySchemaRef("ArtifactFilePatch"))
}

func artifactFilePatchSchema() *openapi3.Schema {
	return objectSchema("baseSha256", "url", "sizeBytes", "sha256", "algorithm").
		WithProperty("baseSha256", stringSchema("SHA-256 of the base file this patch applies to. Use the patch only when the local file at the same path has exactly this digest.")).
		WithProperty("url", stringSchema("Patch download URL, same rules as the file url.")).
		WithProperty("sizeBytes", int64Schema("Patch size in bytes.")).
		WithProperty("sha256", stringSchema("Patch SHA-256, to verify the downloaded patch before applying it.")).
		WithProperty("algorithm", enumStringSchema("Patch format. bsdiff is standard BSDIFF40 with bzip2, compatible with the reference bspatch. Verify the patched file against the file's sha256; on any failure download the full file.", domain.ArtifactPatchAlgorithmBsdiff))
}

func artifactMissingModuleSchema() *openapi3.Schema {
	return objectSchema("id", "name", "kind", "reason").
		WithProperty("id", stringSchema("Module id.")).
		WithProperty("name", stringSchema("Module display name.")).
		WithProperty("kind", enumStringSchema("Module kind.", "Common", "Feature")).
		WithProperty("reason", enumStringSchema(
			"Why this module is absent from the manifest modules list. no_release_for_runtime: no active route under the requested runtimeVersion; release not found: routes exist under the runtimeVersion but none matched; platform_unavailable: the matched build does not contain the requested platform; common_incompatible: the Feature build requires higher capability levels than the Common build served in this response (fall back to the bundled package).",
			domain.ArtifactMissingReasonNoReleaseForRuntime,
			domain.ArtifactMissingReasonReleaseNotFound,
			domain.ArtifactMissingReasonPlatformUnavailable,
			domain.ArtifactMissingReasonBuildNotFound,
			domain.ArtifactMissingReasonArtifactUnavailable,
			domain.ArtifactMissingReasonCommonIncompatible,
		))
}

func releaseCreateRequestSchema() *openapi3.Schema {
	return objectSchema("buildRecordId", "releaseType").
		WithProperty("buildRecordId", stringSchema("Succeeded build record UUID to release.")).
		WithProperty("channel", stringSchema("Optional release channel code registered for the application. Empty or omitted releases to the default channel. A release only replaces releases of the same channel and runtimeVersion.")).
		WithProperty("releaseType", enumStringSchema("Release type. full updates the default route, gray updates the percentage gray route.", "full", "gray")).
		WithProperty("grayStrategy", enumStringSchema("Gray strategy. Required for gray releases; only percentage is supported. Targeted gray was replaced by test plans.", "", "percentage")).
		WithProperty("grayPercentage", int32Schema("Initial percentage for percentage gray releases. Create supports 0 to 99.")).
		WithProperty("updateMode", enumStringSchema("How clients apply this release. Empty or omitted uses the environment's defaultUpdateMode. Rollbacks are always immediate.", "", string(domain.UpdateModeNextLaunch), string(domain.UpdateModeImmediate))).
		WithProperty("description", stringSchema("Release description.")).
		WithPropertyRef("rollout", schemaRef("ReleaseRolloutRequest"))
}

func releaseGrayPercentageUpdateRequestSchema() *openapi3.Schema {
	return objectSchema("grayPercentage").
		WithProperty("grayPercentage", int32Schema("Updated percentage gray value. 100 promotes this release to full."))
}

func releaseDetailResponseSchema() *openapi3.Schema {
	return objectSchema("release", "route").
		WithPropertyRef("release", schemaRef("ReleaseRecord")).
		WithPropertyRef("route", schemaRef("ReleaseRoute"))
}

func releasesResponseSchema() *openapi3.Schema {
	return objectSchema("releases", "pagination", "summary").
		WithPropertyRef("releases", arraySchemaRef("ReleaseRecord")).
		WithPropertyRef("pagination", schemaRef("Pagination")).
		WithPropertyRef("summary", schemaRef("ReleaseRecordSummary"))
}

func releaseRecordSummarySchema() *openapi3.Schema {
	return objectSchema("active", "inactive", "total").
		WithProperty("active", int32Schema("Active release count.")).
		WithProperty("inactive", int32Schema("Inactive release count.")).
		WithProperty("total", int32Schema("Total release count."))
}

func releaseResolveResponseSchema() *openapi3.Schema {
	return objectSchema("route").
		WithPropertyRef("route", schemaRef("ReleaseRoute"))
}

func releaseRecordSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"applicationId",
		"environmentProtected",
		"moduleId",
		"moduleName",
		"environment",
		"environmentName",
		"buildRecordId",
		"build",
		"channel",
		"releaseType",
		"runtimeVersion",
		"updateMode",
		"status",
		"healthStatus",
		"rollout",
		"artifactKey",
		"createdByUserId",
		"createdAt",
		"updatedAt",
	).
		WithProperty("rollout", nullableSchemaRef("ReleaseRollout", "Staged rollout plan of a percentage gray release; null when the release has none. See docs/release-rollouts.md.")).
		WithProperty("applicationId", stringSchema("Application id, for matching session applicationPermissions.")).
		WithProperty("applicationName", stringSchema("Application display name.")).
		WithProperty("environmentProtected", boolSchema("Current protected flag of the environment; deactivating, rolling back or changing this release there also requires release:protected.")).
		WithProperty("healthStatus", enumStringSchema("Latest health judgment; empty when never judged (policy off). See docs/release-health.md.", "", "no_reports", "insufficient_data", "healthy", "unhealthy")).
		WithProperty("artifactKey", stringSchema("Released artifact object key root.")).
		WithProperty("artifactUrl", stringSchema("Released artifact public URL.")).
		WithProperty("buildRecordId", stringSchema("Build record UUID used by this release.")).
		WithPropertyRef("build", schemaRef("ReleaseBuild")).
		WithProperty("channel", stringSchema("Release channel code; empty string is the default channel.")).
		WithProperty("createdAt", dateTimeSchema("Release creation time.")).
		WithProperty("createdBy", stringSchema("Release creator display name.")).
		WithProperty("createdByUserId", stringSchema("Release creator user id.")).
		WithProperty("description", stringSchema("Release description.")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("environmentName", stringSchema("Environment display name.")).
		WithProperty("id", stringSchema("Release UUID.")).
		WithProperty("moduleId", stringSchema("Module id.")).
		WithProperty("moduleName", stringSchema("Module display name.")).
		WithProperty("releaseType", enumStringSchema("Release type.", "full", "gray")).
		WithProperty("runtimeVersion", stringSchema("runtimeVersion of the release route. A release only replaces releases of the same runtimeVersion.")).
		WithProperty("grayStrategy", enumStringSchema("Gray strategy. Historical releases may still show targeted, which was replaced by test plans.", "", "targeted", "percentage")).
		WithProperty("grayPercentage", int32Schema("Percentage gray value.")).
		WithProperty("updateMode", enumStringSchema("How clients apply this release. See docs/client-protocol.md.", string(domain.UpdateModeNextLaunch), string(domain.UpdateModeImmediate))).
		WithProperty("expiresAt", stringSchema("Expiration time of historical targeted gray releases, or empty otherwise.")).
		WithProperty("status", enumStringSchema("Release status.", "active", "inactive")).
		WithProperty("updatedAt", dateTimeSchema("Release update time."))
}

func releaseRouteSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"moduleId",
		"moduleName",
		"environment",
		"environmentName",
		"releaseId",
		"buildRecordId",
		"channel",
		"runtimeVersion",
		"routeType",
		"status",
		"artifactKey",
		"createdByUserId",
		"createdAt",
		"updatedAt",
	).
		WithProperty("applicationName", stringSchema("Application display name.")).
		WithProperty("artifactKey", stringSchema("Resolved artifact object key root.")).
		WithProperty("artifactUrl", stringSchema("Resolved artifact public URL.")).
		WithProperty("buildRecordId", stringSchema("Build record UUID used by this route.")).
		WithProperty("channel", stringSchema("Release channel code; empty string is the default channel.")).
		WithProperty("createdAt", dateTimeSchema("Route creation time.")).
		WithProperty("createdBy", stringSchema("Route creator display name.")).
		WithProperty("createdByUserId", stringSchema("Route creator user id.")).
		WithProperty("environment", stringSchema("Environment code.")).
		WithProperty("environmentName", stringSchema("Environment display name.")).
		WithProperty("id", stringSchema("Release route id.")).
		WithProperty("moduleId", stringSchema("Module id.")).
		WithProperty("moduleName", stringSchema("Module display name.")).
		WithProperty("releaseId", stringSchema("Release UUID.")).
		WithProperty("routeType", enumStringSchema("Route type. Historical routes may still show identifier.", "default", "identifier", "percentage")).
		WithProperty("runtimeVersion", stringSchema("runtimeVersion copied from the build record. Routes are isolated per runtimeVersion.")).
		WithProperty("grayStrategy", enumStringSchema("Gray strategy. Historical releases may still show targeted.", "", "targeted", "percentage")).
		WithProperty("grayPercentage", int32Schema("Percentage gray value.")).
		WithProperty("status", enumStringSchema("Release route status.", "active", "inactive")).
		WithProperty("updatedAt", dateTimeSchema("Route update time."))
}

func codeSourcesResponseSchema() *openapi3.Schema {
	return objectSchema("apps").
		WithPropertyRef("apps", arraySchemaRef("CodeSourceApp"))
}

func codeSourceAppSchema() *openapi3.Schema {
	return objectSchema("configurationStatus", "connectionCount", "description", "id", "name", "provider", "status").
		WithProperty("configurationStatus", enumStringSchema("Code source app configuration status.", "configured", "notConfigured")).
		WithProperty("connectionCount", int32Schema("Active installation connection count.")).
		WithProperty("description", stringSchema("Code source app description.")).
		WithProperty("id", enumStringSchema("Code source app id.", "github")).
		WithProperty("installedAt", dateTimeSchema("Installation time.")).
		WithProperty("name", stringSchema("Code source app display name.")).
		WithProperty("provider", enumStringSchema("Code source provider.", "github")).
		WithProperty("status", enumStringSchema("Code source app installation status.", "installed", "notInstalled"))
}

func codeSourceAppManifestSchema() *openapi3.Schema {
	return objectSchema("actionUrl", "manifest").
		WithProperty("actionUrl", stringSchema("GitHub App manifest creation endpoint.")).
		WithProperty("manifest", stringSchema("Serialized GitHub App manifest payload."))
}

func codeSourceInstallURLSchema() *openapi3.Schema {
	return objectSchema("url").
		WithProperty("url", stringSchema("Code source provider installation URL."))
}

func codeSourceRepositorySearchResponseSchema() *openapi3.Schema {
	return objectSchema("repositories", "hasMore", "page", "pageSize").
		WithPropertyRef("repositories", arraySchemaRef("CodeSourceRepository")).
		WithProperty("hasMore", boolSchema("Whether more repositories are available.")).
		WithProperty("page", int32Schema("Effective page number.")).
		WithProperty("pageSize", int32Schema("Effective page size."))
}

func codeSourceRepositorySchema() *openapi3.Schema {
	return objectSchema("connectionId", "externalRepositoryId", "fullName", "private").
		WithProperty("cloneUrl", stringSchema("HTTPS clone URL.")).
		WithProperty("connectionId", stringSchema("Code source connection id.")).
		WithProperty("defaultBranch", stringSchema("Default branch name.")).
		WithProperty("description", stringSchema("Repository description.")).
		WithProperty("externalRepositoryId", stringSchema("Provider repository id (GitHub repository id, GitLab project id).")).
		WithProperty("fullName", stringSchema("Repository full name, such as owner/name or group/subgroup/project.")).
		WithProperty("lastSyncedAt", dateTimeSchema("Repository cache sync time.")).
		WithProperty("private", boolSchema("Whether repository is private.")).
		WithProperty("webUrl", stringSchema("Repository web URL."))
}

func codeSourceConnectionSchema() *openapi3.Schema {
	return objectSchema("id", "provider", "name", "webBaseUrl", "apiBaseUrl", "status", "createdByUserId", "createdAt", "updatedAt").
		WithProperty("apiBaseUrl", stringSchema("Provider API base URL.")).
		WithProperty("createdAt", dateTimeSchema("Connection creation time.")).
		WithProperty("createdBy", stringSchema("Creator display name.")).
		WithProperty("createdByUserId", stringSchema("Creator platform user id.")).
		WithProperty("credentialExpiresAt", stringSchema("Credential expiration time, or empty when unknown or never expires.")).
		WithProperty("credentialPreview", stringSchema("Masked credential preview. Credential itself is never returned.")).
		WithProperty("externalAccount", stringSchema("GitHub installation account or GitLab token user.")).
		WithProperty("externalId", stringSchema("Provider level id, such as GitHub installation id. Empty for GitLab.")).
		WithProperty("id", stringSchema("Connection id.")).
		WithProperty("lastVerifiedAt", stringSchema("Last successful verification time, or empty.")).
		WithProperty("name", stringSchema("Connection display name.")).
		WithProperty("provider", enumStringSchema("Code source provider.", "github", "gitlab")).
		WithProperty("status", enumStringSchema("Connection status.", "active", "disabled")).
		WithProperty("updatedAt", dateTimeSchema("Connection update time.")).
		WithProperty("webBaseUrl", stringSchema("Provider web base URL, such as https://github.com or the GitLab instance URL."))
}

func codeSourceConnectionsResponseSchema() *openapi3.Schema {
	return objectSchema("connections").
		WithPropertyRef("connections", arraySchemaRef("CodeSourceConnection"))
}

func codeSourceConnectionDetailResponseSchema() *openapi3.Schema {
	return objectSchema("connection").
		WithPropertyRef("connection", schemaRef("CodeSourceConnection"))
}

func codeSourceConnectionCreateRequestSchema() *openapi3.Schema {
	return objectSchema("provider", "name", "webBaseUrl", "credential").
		WithProperty("apiBaseUrl", stringSchema("Provider API base URL. Defaults to webBaseUrl.")).
		WithProperty("credential", stringSchema("Access token, such as a GitLab group or project access token with read_api and read_repository scopes.")).
		WithProperty("name", stringSchema("Connection display name.")).
		WithProperty("provider", enumStringSchema("Code source provider. GitHub connections are created by the App installation callback.", "github", "gitlab")).
		WithProperty("webBaseUrl", stringSchema("Provider web base URL, such as https://gitlab.example.com."))
}

func codeSourceConnectionUpdateRequestSchema() *openapi3.Schema {
	return objectSchema().
		WithProperty("credential", stringSchema("New access token. The connection is re-verified when provided.")).
		WithProperty("name", stringSchema("Connection display name.")).
		WithProperty("status", enumStringSchema("Connection status.", "active", "disabled"))
}

func codeSourceConnectionWebhookSchema() *openapi3.Schema {
	return objectSchema("provider", "path", "secret").
		WithProperty("path", stringSchema("Webhook path on forge-server, prefix it with the public API origin.")).
		WithProperty("provider", enumStringSchema("Code source provider.", "github", "gitlab")).
		WithProperty("secret", stringSchema("Webhook secret token. Empty when the provider receives webhooks at App level (GitHub)."))
}

func artifactAccessTokenSchema() *openapi3.Schema {
	return objectSchema("id", "name", "tokenPreview", "status", "createdBy", "createdAt", "lastUsedAt", "expiresAt").
		WithProperty("id", stringSchema("Artifact access token id.")).
		WithProperty("name", stringSchema("Artifact access token display name.")).
		WithProperty("tokenPreview", stringSchema("Masked token preview.")).
		WithProperty("status", enumStringSchema("Artifact access token status.", "active", "disabled")).
		WithProperty("createdBy", stringSchema("Creator display name.")).
		WithProperty("createdAt", dateTimeSchema("Creation time.")).
		WithProperty("lastUsedAt", stringSchema("Last usage time, or empty when never used.")).
		WithProperty("expiresAt", stringSchema("Expiration time, or empty when token does not expire."))
}

func artifactAccessTokensResponseSchema() *openapi3.Schema {
	return objectSchema("tokens").
		WithPropertyRef("tokens", arraySchemaRef("ArtifactAccessToken"))
}

func artifactAccessTokenDetailResponseSchema() *openapi3.Schema {
	return objectSchema("token").
		WithPropertyRef("token", schemaRef("ArtifactAccessToken"))
}

func artifactAccessTokenGenerateResponseSchema() *openapi3.Schema {
	return objectSchema("plainToken").
		WithProperty("plainToken", stringSchema("One-time generated plain token."))
}

func artifactAccessTokenCreateRequestSchema() *openapi3.Schema {
	return objectSchema("name", "token").
		WithProperty("name", stringSchema("Artifact access token display name.")).
		WithProperty("token", stringSchema("Generated artifact access token value.")).
		WithProperty("expiresAt", dateTimeSchema("Optional token expiration time."))
}

func artifactAccessTokenUpdateRequestSchema() *openapi3.Schema {
	return objectSchema("status").
		WithProperty("status", enumStringSchema("Artifact access token status.", "active", "disabled"))
}

func storageConfigurationSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"name",
		"adapter",
		"bucket",
		"endpoint",
		"forcePathStyle",
		"lastVerifiedAt",
		"ownerUserId",
		"owner",
		"ownerEmail",
		"ownerAvatarUrl",
		"publicBaseUrl",
		"region",
		"status",
	).
		WithProperty("id", stringSchema("Storage configuration id.")).
		WithProperty("name", stringSchema("Storage configuration display name.")).
		WithProperty("adapter", enumStringSchema("Storage adapter.", "S3")).
		WithProperty("bucket", stringSchema("S3-compatible bucket name.")).
		WithProperty("endpoint", stringSchema("S3-compatible endpoint.")).
		WithProperty("forcePathStyle", boolSchema("Use path-style addressing (endpoint/bucket) instead of virtual-hosted style (bucket.endpoint). Enable for services without per-bucket subdomains, such as MinIO or FDS internal endpoints. Defaults to false.")).
		WithProperty("lastVerifiedAt", stringSchema("Last verification display time.")).
		WithProperty("ownerUserId", stringSchema("Configuration owner user id.")).
		WithProperty("owner", stringSchema("Configuration owner.")).
		WithProperty("ownerEmail", stringSchema("Configuration owner email.")).
		WithProperty("ownerAvatarUrl", stringSchema("Configuration owner avatar url.")).
		WithProperty("publicBaseUrl", stringSchema("Public base URL for object distribution.")).
		WithProperty("region", stringSchema("Provider region.")).
		WithProperty("status", enumStringSchema("Storage status.", "healthy", "error", "disabled"))
}

func storageConfigurationsResponseSchema() *openapi3.Schema {
	return objectSchema("configurations", "pagination").
		WithPropertyRef("configurations", arraySchemaRef("StorageConfiguration")).
		WithPropertyRef("pagination", schemaRef("Pagination"))
}

func paginationSchema() *openapi3.Schema {
	return objectSchema("page", "pageSize", "total").
		WithProperty("page", int32Schema("One-based page number.")).
		WithProperty("pageSize", int32Schema("Rows per page.")).
		WithProperty("total", int32Schema("Total rows matching the filters."))
}

func storageConfigurationDetailResponseSchema() *openapi3.Schema {
	return objectSchema("configuration").
		WithPropertyRef("configuration", schemaRef("StorageConfiguration"))
}

func storageConfigurationRequestSchema(requireCredentials bool) *openapi3.Schema {
	required := []string{"name", "adapter", "bucket", "endpoint", "region", "ownerUserId"}
	credentialNote := " Leave both credentials empty to keep the stored pair."
	if requireCredentials {
		required = append(required, "accessKeyId", "secretAccessKey")
		credentialNote = ""
	}

	return objectSchema(required...).
		WithProperty("name", stringSchema("Storage configuration display name.")).
		WithProperty("adapter", enumStringSchema("Storage adapter.", "S3")).
		WithProperty("bucket", stringSchema("S3-compatible bucket name.")).
		WithProperty("endpoint", stringSchema("S3-compatible endpoint.")).
		WithProperty("forcePathStyle", boolSchema("Use path-style addressing (endpoint/bucket) instead of virtual-hosted style (bucket.endpoint). Enable for services without per-bucket subdomains, such as MinIO or FDS internal endpoints. Defaults to false.")).
		WithProperty("ownerUserId", stringSchema("Configuration owner user id of the current tenant.")).
		WithProperty("publicBaseUrl", stringSchema("Public base URL for object distribution.")).
		WithProperty("region", stringSchema("Provider region.")).
		WithProperty("status", enumStringSchema("Storage status.", "healthy", "error", "disabled")).
		WithProperty("accessKeyId", stringSchema("Access key id. Not returned by read APIs."+credentialNote)).
		WithProperty("secretAccessKey", stringSchema("Secret access key. Not returned by read APIs."+credentialNote))
}

func storageConfigurationTestRequestSchema() *openapi3.Schema {
	return objectSchema("name", "adapter", "bucket", "endpoint", "region", "ownerUserId").
		WithProperty("id", stringSchema("Existing storage configuration id. When set and both credentials are empty, the stored pair is used.")).
		WithProperty("name", stringSchema("Storage configuration display name.")).
		WithProperty("adapter", enumStringSchema("Storage adapter.", "S3")).
		WithProperty("bucket", stringSchema("S3-compatible bucket name.")).
		WithProperty("endpoint", stringSchema("S3-compatible endpoint.")).
		WithProperty("forcePathStyle", boolSchema("Use path-style addressing (endpoint/bucket) instead of virtual-hosted style (bucket.endpoint). Enable for services without per-bucket subdomains, such as MinIO or FDS internal endpoints. Defaults to false.")).
		WithProperty("ownerUserId", stringSchema("Configuration owner user id of the current tenant.")).
		WithProperty("publicBaseUrl", stringSchema("Public base URL for object distribution.")).
		WithProperty("region", stringSchema("Provider region.")).
		WithProperty("status", enumStringSchema("Storage status.", "healthy", "error", "disabled")).
		WithProperty("accessKeyId", stringSchema("Access key id. Required unless id is set and both credentials are empty.")).
		WithProperty("secretAccessKey", stringSchema("Secret access key. Required unless id is set and both credentials are empty."))
}

func storageConfigurationTestResponseSchema() *openapi3.Schema {
	return objectSchema("ok", "testedAt").
		WithProperty("ok", boolSchema("Whether the connectivity test passed.")).
		WithProperty("testedAt", dateTimeSchema("Test completion time."))
}

func tenantSummarySchema() *openapi3.Schema {
	return objectSchema("id", "name").
		WithProperty("id", stringSchema("Tenant id.")).
		WithProperty("name", stringSchema("Tenant display name."))
}

func loginTenantsResponseSchema() *openapi3.Schema {
	return objectSchema("tenants").
		WithPropertyRef("tenants", arraySchemaRef("LoginTenant"))
}

func loginTenantSchema() *openapi3.Schema {
	return objectSchema("id", "name", "authProviders").
		WithProperty("id", stringSchema("Tenant id.")).
		WithProperty("name", stringSchema("Tenant display name.")).
		WithProperty("authProviders", identityProviderArraySchema("Available identity providers."))
}

func localLoginRequestSchema() *openapi3.Schema {
	return objectSchema("tenantId", "username", "password").
		WithProperty("tenantId", stringSchema("Tenant id selected on the login page.")).
		WithProperty("username", stringSchema("Local username; matching is case-insensitive.")).
		WithProperty("password", stringSchema("Local password."))
}

func localAccountUpdateRequestSchema() *openapi3.Schema {
	return objectSchema("currentPassword", "username").
		WithProperty("currentPassword", stringSchema("Current local password used to authorize this change.")).
		WithProperty("username", stringSchema("Desired local username: 3-64 lowercase letters, digits, dot, underscore or dash.")).
		WithProperty("newPassword", stringSchema("Optional new password, 12-128 characters. Empty keeps the current password."))
}

func tenantSchema() *openapi3.Schema {
	return objectSchema("id", "name", "feishuAppId", "authProviders", "status", "sortOrder", "createdAt", "updatedAt").
		WithProperty("id", stringSchema("Tenant id, lowercase letters, digits and dashes.")).
		WithProperty("name", stringSchema("Tenant display name shown on the login page.")).
		WithProperty("feishuAppId", stringSchema("Optional Feishu app id (cli_...). Once configured, it cannot be changed.")).
		WithProperty("authProviders", identityProviderArraySchema("Configured identity providers.")).
		WithProperty("status", enumStringSchema("Tenant status.", string(domain.TenantStatusActive), string(domain.TenantStatusDisabled))).
		WithProperty("sortOrder", int32Schema("Order on the login page, ascending.")).
		WithProperty("createdAt", dateTimeSchema("Creation time.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time."))
}

func tenantsResponseSchema() *openapi3.Schema {
	return objectSchema("tenants").
		WithPropertyRef("tenants", arraySchemaRef("Tenant"))
}

func tenantDetailResponseSchema() *openapi3.Schema {
	return objectSchema("tenant").
		WithPropertyRef("tenant", schemaRef("Tenant"))
}

func tenantRequestSchema(create bool) *openapi3.Schema {
	required := []string{"name", "status"}
	if create {
		required = append(required, "id")
	}
	return objectSchema(required...).
		WithProperty("id", stringSchema("Tenant id. Only used on create.")).
		WithProperty("name", stringSchema("Tenant display name.")).
		WithProperty("feishuAppId", stringSchema("Optional Feishu app id. Required together with feishuAppSecret when first configuring the adapter; cannot be changed later.")).
		WithProperty("feishuAppSecret", stringSchema("Optional Feishu app secret, stored encrypted. Empty on update keeps the stored secret.")).
		WithProperty("status", enumStringSchema("Tenant status.", string(domain.TenantStatusActive), string(domain.TenantStatusDisabled))).
		WithProperty("sortOrder", int32Schema("Order on the login page, ascending."))
}

func setupStatusResponseSchema() *openapi3.Schema {
	return objectSchema("setupRequired").
		WithProperty("setupRequired", boolSchema("True when no tenant exists yet."))
}

func setupTenantRequestSchema() *openapi3.Schema {
	return objectSchema("token", "id", "name", "adminUsername", "adminName", "adminPassword").
		WithProperty("token", stringSchema("Setup token printed in the server log at startup.")).
		WithProperty("id", stringSchema("Tenant id, lowercase letters, digits and dashes.")).
		WithProperty("name", stringSchema("Tenant display name.")).
		WithProperty("adminUsername", stringSchema("Local administrator username: 3-64 lowercase letters, digits, dot, underscore or dash.")).
		WithProperty("adminName", stringSchema("Local administrator display name.")).
		WithProperty("adminEmail", stringSchema("Optional local administrator email.")).
		WithProperty("adminPassword", stringSchema("Local administrator password, 12-128 characters."))
}

func authSessionResponseSchema() *openapi3.Schema {
	applicationPermissions := openapi3.NewObjectSchema().WithAdditionalProperties(permissionArraySchema("Permissions granted by application roles in this application."))
	applicationPermissions.Description = "Permissions granted by application roles, keyed by application id. Tenant roles are not repeated here."
	return objectSchema("platformAdmin", "roles", "permissions", "applicationPermissions", "user", "identity", "homeTenant", "activeTenant", "token").
		WithProperty("platformAdmin", boolSchema("Whether the user is SuperAdmin: every permission in every tenant, plus tenant:manage.")).
		WithPropertyRef("roles", arraySchemaRef("SessionRole")).
		WithProperty("permissions", permissionArraySchema("Permissions in the current tenant from tenant roles. Application permissions here apply to every application. All permissions for SuperAdmin.")).
		WithProperty("applicationPermissions", applicationPermissions).
		WithPropertyRef("user", schemaRef("User")).
		WithPropertyRef("identity", schemaRef("SessionIdentity")).
		WithPropertyRef("homeTenant", schemaRef("TenantSummary")).
		WithPropertyRef("activeTenant", schemaRef("TenantSummary")).
		WithPropertyRef("token", schemaRef("SessionToken"))
}

func sessionIdentitySchema() *openapi3.Schema {
	return objectSchema("provider").
		WithProperty("provider", enumStringSchema("Identity provider used for this session.", string(domain.IdentityProviderLocal), string(domain.IdentityProviderFeishu))).
		WithProperty("username", stringSchema("Local username. Empty for non-local identities."))
}

func userSchema() *openapi3.Schema {
	return objectSchema("id", "name", "email", "avatarUrl").
		WithProperty("id", stringSchema("Forge user id.")).
		WithProperty("name", stringSchema("User name.")).
		WithProperty("email", stringSchema("User email.")).
		WithProperty("avatarUrl", stringSchema("Avatar URL."))
}

func sessionTokenSchema() *openapi3.Schema {
	return objectSchema("expiresIn", "tokenType", "hasRefreshToken").
		WithProperty("expiresIn", int32Schema("Authentication session lifetime in seconds.")).
		WithProperty("refreshTokenExpiresIn", int32Schema("Login provider refresh token lifetime in seconds.")).
		WithProperty("tokenType", stringSchema("Token type.")).
		WithProperty("scope", stringSchema("Granted scopes.")).
		WithProperty("hasRefreshToken", boolSchema("Whether a refresh token was returned."))
}

func feishuUserSearchItemSchema() *openapi3.Schema {
	return objectSchema("openId", "name").
		WithProperty("unionId", stringSchema("Feishu union_id.")).
		WithProperty("openId", stringSchema("Feishu open_id.")).
		WithProperty("userId", stringSchema("Feishu user_id.")).
		WithProperty("name", stringSchema("User name.")).
		WithProperty("enName", stringSchema("User English name.")).
		WithProperty("avatarUrl", stringSchema("Avatar URL.")).
		WithProperty("email", stringSchema("User email."))
}

func feishuUserSearchResponseSchema() *openapi3.Schema {
	return objectSchema("users", "hasMore", "pageToken").
		WithPropertyRef("users", arraySchemaRef("FeishuUserSearchItem")).
		WithProperty("hasMore", boolSchema("Whether more users are available.")).
		WithProperty("pageToken", stringSchema("Token for the next page."))
}

func notificationEventSchema() *openapi3.Schema {
	return enumStringSchema("Subscribed event. role_request.created fires when someone requests an application-scoped role of this application.", string(domain.NotificationEventHealthUnhealthy), string(domain.NotificationEventReleaseAutoDeactivated), string(domain.NotificationEventRoleRequestCreated))
}

func notificationChannelSchema() *openapi3.Schema {
	return objectSchema("id", "name", "type", "webhookPreview", "hasSecret", "events", "enabled", "createdAt", "updatedAt").
		WithProperty("id", stringSchema("Channel id.")).
		WithProperty("name", stringSchema("Display name.")).
		WithProperty("type", enumStringSchema("Channel type.", string(domain.NotificationChannelTypeFeishuBot))).
		WithProperty("webhookPreview", stringSchema("Last characters of the webhook URL, enough to tell bots apart. The full URL is never returned.")).
		WithProperty("hasSecret", boolSchema("Whether a signing secret is stored.")).
		WithProperty("events", func() *openapi3.Schema {
			schema := stringArraySchema("Subscribed events.")
			schema.Items = schemaValue(notificationEventSchema())
			return schema
		}()).
		WithProperty("enabled", boolSchema("Disabled channels receive nothing.")).
		WithProperty("createdAt", dateTimeSchema("Creation time.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time."))
}

func notificationChannelRequestSchema(create bool) *openapi3.Schema {
	required := []string{"name", "events", "enabled"}
	if create {
		required = append(required, "type", "webhookUrl")
	}
	return objectSchema(required...).
		WithProperty("name", stringSchema("Display name, at most 64 characters.")).
		WithProperty("type", enumStringSchema("Channel type. Only feishu_bot is supported.", string(domain.NotificationChannelTypeFeishuBot))).
		WithProperty("webhookUrl", stringSchema("Feishu group bot webhook, https://open.feishu.cn/open-apis/bot/v2/hook/<token>. Empty on update keeps the stored URL.")).
		WithProperty("secret", stringSchema("Signing secret of the bot, if signature verification is enabled. Empty on update keeps the stored secret.")).
		WithProperty("events", func() *openapi3.Schema {
			schema := stringArraySchema("Events to notify. At least one.")
			schema.Items = schemaValue(notificationEventSchema())
			return schema
		}()).
		WithProperty("enabled", boolSchema("Whether the channel receives notifications."))
}

func notificationDeliverySchema() *openapi3.Schema {
	return objectSchema("id", "eventType", "status", "attempts", "lastError", "createdAt").
		WithProperty("id", int32Schema("Delivery id.")).
		WithProperty("eventType", notificationEventSchema()).
		WithProperty("status", enumStringSchema("Delivery status. sending means claimed by a dispatcher; it returns to pending when its lease expires.", "pending", "sending", "sent", "failed")).
		WithProperty("attempts", int32Schema("Attempts so far, at most six.")).
		WithProperty("lastError", stringSchema("Reason of the last failure, empty when sent.")).
		WithProperty("createdAt", dateTimeSchema("Creation time.")).
		WithProperty("sentAt", dateTimeSchema("Time the message was delivered, if it was."))
}

func objectSchema(required ...string) *openapi3.Schema {
	return openapi3.NewObjectSchema().WithRequired(required)
}

func stringSchema(description string) *openapi3.Schema {
	schema := openapi3.NewStringSchema()
	schema.Description = description
	return schema
}

func enumStringSchema(description string, values ...string) *openapi3.Schema {
	enumValues := make([]any, 0, len(values))
	for _, value := range values {
		enumValues = append(enumValues, value)
	}
	return stringSchema(description).WithEnum(enumValues...)
}

func dateTimeSchema(description string) *openapi3.Schema {
	schema := openapi3.NewDateTimeSchema()
	schema.Description = description
	return schema
}

func int32Schema(description string) *openapi3.Schema {
	schema := openapi3.NewInt32Schema()
	schema.Description = description
	return schema
}

func int64Schema(description string) *openapi3.Schema {
	schema := openapi3.NewInt64Schema()
	schema.Description = description
	return schema
}

func boolSchema(description string) *openapi3.Schema {
	schema := openapi3.NewBoolSchema()
	schema.Description = description
	return schema
}

func stringArraySchema(description string) *openapi3.Schema {
	schema := openapi3.NewArraySchema()
	schema.Description = description
	schema.Items = schemaValue(stringSchema(""))
	return schema
}

func identityProviderArraySchema(description string) *openapi3.Schema {
	schema := openapi3.NewArraySchema()
	schema.Description = description
	schema.Items = schemaValue(enumStringSchema("Identity provider.", string(domain.IdentityProviderLocal), string(domain.IdentityProviderFeishu)))
	return schema
}

func intArraySchema(description string) *openapi3.Schema {
	schema := openapi3.NewArraySchema()
	schema.Description = description
	schema.Items = schemaValue(int32Schema(""))
	return schema
}

func stringMapSchema(description string) *openapi3.Schema {
	schema := openapi3.NewObjectSchema().WithAdditionalProperties(stringSchema(""))
	schema.Description = description
	return schema
}

func arraySchemaRef(itemSchema string) *openapi3.SchemaRef {
	schema := openapi3.NewArraySchema()
	schema.Items = schemaRef(itemSchema)
	return schemaValue(schema)
}

func buildLogParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("afterSeq").
				WithDescription("Return chunks with seq greater than this value. Omit to read from the beginning.").
				WithSchema(int32Schema("Last seq the client already has.")),
		},
	}
}

func buildVariableDeleteParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewQueryParameter("key").
				WithDescription("Build variable key.").
				WithRequired(true).
				WithSchema(stringSchema("Build variable key.")),
		},
		{
			Value: openapi3.NewQueryParameter("environmentCode").
				WithDescription("Environment code. Omit or leave empty for the variable shared by all environments.").
				WithSchema(stringSchema("Environment code.")),
		},
	}
}

func buildLogChunkSchema() *openapi3.Schema {
	return objectSchema("seq", "content").
		WithProperty("seq", int32Schema("Chunk sequence number, increasing within one build.")).
		WithProperty("content", stringSchema("Redacted git and docker output."))
}

func buildLogsResponseSchema() *openapi3.Schema {
	return objectSchema("chunks", "finished").
		WithPropertyRef("chunks", arraySchemaRef("BuildLogChunk")).
		WithProperty("finished", boolSchema("True when the build has finished and no more chunks remain after this page."))
}

func buildVariableSchema() *openapi3.Schema {
	return objectSchema("key", "environmentCode", "value", "isSecret", "updatedBy", "updatedByUserId", "updatedAt").
		WithProperty("key", stringSchema("Variable key, matching ^[A-Z][A-Z0-9_]{0,63}$.")).
		WithProperty("environmentCode", stringSchema("Environment code. Empty means the variable applies to all environments.")).
		WithProperty("value", stringSchema("Plain value for normal variables; ****** for secrets.")).
		WithProperty("isSecret", boolSchema("Secrets are passed to docker build via BuildKit --secret and never returned.")).
		WithProperty("updatedBy", stringSchema("Display name of the last updater.")).
		WithProperty("updatedByUserId", stringSchema("User id of the last updater.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time."))
}

func buildVariablesResponseSchema() *openapi3.Schema {
	return objectSchema("variables").
		WithPropertyRef("variables", arraySchemaRef("BuildVariable"))
}

func buildVariableDetailResponseSchema() *openapi3.Schema {
	return objectSchema("variable").
		WithPropertyRef("variable", schemaRef("BuildVariable"))
}

func buildVariableUpsertRequestSchema() *openapi3.Schema {
	return objectSchema("key", "value").
		WithProperty("key", stringSchema("Variable key, matching ^[A-Z][A-Z0-9_]{0,63}$. The FORGE_ prefix is reserved.")).
		WithProperty("environmentCode", stringSchema("Environment code. Empty means the variable applies to all environments.")).
		WithProperty("value", stringSchema("Plain value. Required and non-empty for secrets.")).
		WithProperty("isSecret", boolSchema("Store as a secret build variable."))
}

func buildAdapterIDParameters() openapi3.Parameters {
	return openapi3.Parameters{
		{
			Value: openapi3.NewPathParameter("id").
				WithDescription("Build adapter id.").
				WithSchema(stringSchema("Build adapter id.")),
		},
	}
}

func buildAdapterParameterSchema() *openapi3.Schema {
	return objectSchema("key", "label", "description", "required", "default").
		WithProperty("key", stringSchema("Parameter key, matching ^[a-zA-Z][a-zA-Z0-9_]{0,63}$. Referenced in templates as .Params.<key>.")).
		WithProperty("label", stringSchema("Display label. Defaults to the key.")).
		WithProperty("description", stringSchema("Parameter description.")).
		WithProperty("required", boolSchema("Whether modules must provide a non-empty value (or the default is non-empty).")).
		WithProperty("default", stringSchema("Default value used when the module leaves the parameter empty."))
}

func buildAdapterSchema() *openapi3.Schema {
	return objectSchema(
		"id",
		"name",
		"description",
		"dockerfileTemplate",
		"files",
		"parameters",
		"version",
		"status",
		"moduleCount",
		"createdByUserId",
		"createdBy",
		"updatedByUserId",
		"updatedBy",
		"createdAt",
		"updatedAt",
	).
		WithProperty("id", stringSchema("Build adapter id.")).
		WithProperty("name", stringSchema("Build adapter display name.")).
		WithProperty("description", stringSchema("Build adapter description.")).
		WithProperty("dockerfileTemplate", stringSchema("Dockerfile template using Go text/template syntax.")).
		WithProperty("files", stringMapSchema("Helper file templates keyed by path relative to the .forge/ directory of the build context.")).
		WithPropertyRef("parameters", arraySchemaRef("BuildAdapterParameter")).
		WithProperty("version", int32Schema("Version, incremented by every update.")).
		WithProperty("status", enumStringSchema("Build adapter status. Disabled adapters cannot be selected and referencing modules cannot start new builds.", "active", "disabled")).
		WithProperty("moduleCount", int32Schema("Number of modules referencing this adapter.")).
		WithProperty("createdByUserId", stringSchema("Creator user id.")).
		WithProperty("createdBy", nullableSchemaRef("UserSummary", "Creator.")).
		WithProperty("updatedByUserId", stringSchema("Last updater user id.")).
		WithProperty("updatedBy", nullableSchemaRef("UserSummary", "Last updater.")).
		WithProperty("createdAt", dateTimeSchema("Creation time.")).
		WithProperty("updatedAt", dateTimeSchema("Last update time."))
}

func buildAdaptersResponseSchema() *openapi3.Schema {
	return objectSchema("buildAdapters").
		WithPropertyRef("buildAdapters", arraySchemaRef("BuildAdapter"))
}

func buildAdapterDetailResponseSchema() *openapi3.Schema {
	return objectSchema("buildAdapter").
		WithPropertyRef("buildAdapter", schemaRef("BuildAdapter"))
}

func buildAdapterRequestSchema(create bool) *openapi3.Schema {
	required := []string{}
	if create {
		required = []string{"name", "dockerfileTemplate"}
	}
	return objectSchema(required...).
		WithProperty("name", stringSchema("Display name, at most 100 characters.")).
		WithProperty("description", stringSchema("Description, at most 2000 characters.")).
		WithProperty("dockerfileTemplate", stringSchema("Dockerfile template, at most 64 KiB. Only default, quote, join, lower, upper, trim, replace and the and/or/not/eq/ne/lt/le/gt/ge builtins are allowed; define/template/block are rejected and range only accepts context fields or variables.")).
		WithProperty("files", stringMapSchema("Helper file templates, at most 20 files of 64 KiB each. Keys are clean relative paths without .. and are written under .forge/ of the build context. Replaces all files when provided.")).
		WithPropertyRef("parameters", arraySchemaRef("BuildAdapterParameter"))
}

func buildAdapterErrorResponseSchema() *openapi3.Schema {
	return objectSchema("error").
		WithProperty("error", stringSchema("Error message.")).
		WithProperty("template", stringSchema("Template that failed: Dockerfile or a helper file path.")).
		WithProperty("line", int32Schema("1-based template line of the error."))
}

func buildAdapterRenderPreviewRequestSchema() *openapi3.Schema {
	return objectSchema().
		WithProperty("moduleId", stringSchema("Module used for the render context. Omit to use a sample context.")).
		WithProperty("params", stringMapSchema("Parameter values. Omit to use the parameters saved on the module (when it references this adapter)."))
}

func buildAdapterRenderErrorSchema() *openapi3.Schema {
	return objectSchema("message", "template", "line").
		WithProperty("message", stringSchema("Error message.")).
		WithProperty("template", stringSchema("Template that failed: Dockerfile or a helper file path. Empty for parameter errors.")).
		WithProperty("line", int32Schema("1-based template line. 0 when unknown."))
}

func buildAdapterRenderPreviewResponseSchema() *openapi3.Schema {
	return objectSchema("ok", "dockerfile", "dockerfileSha256", "files", "error").
		WithProperty("ok", boolSchema("Whether rendering succeeded.")).
		WithProperty("dockerfile", stringSchema("Rendered Dockerfile.")).
		WithProperty("dockerfileSha256", stringSchema("SHA-256 of the rendered Dockerfile.")).
		WithProperty("files", stringMapSchema("Rendered helper files keyed by path relative to .forge/.")).
		WithProperty("error", nullableSchemaRef("BuildAdapterRenderError", "Render or parameter error. Null on success."))
}

func buildAdapterDraftRenderPreviewRequestSchema() *openapi3.Schema {
	return objectSchema("dockerfileTemplate").
		WithProperty("dockerfileTemplate", stringSchema("Draft Dockerfile template. Validated with the same rules as saving.")).
		WithProperty("files", stringMapSchema("Draft helper file templates keyed by path relative to .forge/.")).
		WithPropertyRef("parameters", arraySchemaRef("BuildAdapterParameter")).
		WithProperty("moduleId", stringSchema("Module used for the render context. Omit to use a sample context.")).
		WithProperty("params", stringMapSchema("Parameter values, validated strictly against the draft parameters. Omit to use the parameters saved on the module; keys not declared in the draft are ignored."))
}

// capabilitiesSchema 是 forge.json 能力声明的 schema：键为能力名，值为非负整数等级。
func capabilitiesSchema(description string) *openapi3.Schema {
	schema := openapi3.NewObjectSchema().WithAdditionalProperties(openapi3.NewInt64Schema().WithMin(0))
	schema.Description = description
	return schema
}
