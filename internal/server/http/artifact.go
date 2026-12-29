package httpserver

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"forge-server/internal/domain"

	"github.com/labstack/echo/v4"
)

type artifactHandler struct {
	service ArtifactService
}

type artifactManifestResponse struct {
	// ProtocolVersion 是客户端协议版本，见 docs/client-protocol.md。
	ProtocolVersion int                              `json:"protocolVersion"`
	Application     artifactApplicationResponse      `json:"application"`
	Environment     artifactEnvironmentResponse      `json:"environment"`
	Platform        string                           `json:"platform"`
	RuntimeVersion  string                           `json:"runtimeVersion"`
	UserID          string                           `json:"userId"`
	Channel         string                           `json:"channel"`
	Modules         []artifactModuleManifestResponse `json:"modules"`
	MissingModules  []artifactMissingModuleResponse  `json:"missingModules"`
}

type artifactApplicationResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type artifactEnvironmentResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type artifactModuleManifestResponse struct {
	ID             string                         `json:"id"`
	Name           string                         `json:"name"`
	Kind           string                         `json:"kind"`
	ReleaseID      string                         `json:"releaseId"`
	ReleaseType    string                         `json:"releaseType"`
	GrayStrategy   string                         `json:"grayStrategy"`
	GrayPercentage int                            `json:"grayPercentage"`
	Source         string                         `json:"source"`
	UpdateMode     string                         `json:"updateMode"`
	Channel        string                         `json:"channel"`
	Signature      *artifactSignatureResponse     `json:"signature"`
	TestPlan       *artifactTestPlanResponse      `json:"testPlan"`
	BuildRecordID  string                         `json:"buildRecordId"`
	Branch         string                         `json:"branch"`
	CommitSHA      string                         `json:"commitSha"`
	ArtifactKey    string                         `json:"artifactKey"`
	ManifestKey    string                         `json:"manifestKey"`
	Files          []artifactManifestFileResponse `json:"files"`
}

// artifactSignatureResponse 是模块构建的签名，payload 是被签名 JSON 原文的 base64，见 docs/artifact-signing.md 第 5 节。
type artifactSignatureResponse struct {
	Algorithm string `json:"algorithm"`
	KeyID     string `json:"keyId"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

type artifactManifestFileResponse struct {
	Path        string `json:"path"`
	URL         string `json:"url"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
	// Digests 键为算法名（sha256、md5），由 FORGE_ARTIFACT_DIGESTS 决定。
	Digests map[string]string `json:"digests"`
	// Patches 是可用的差分补丁，没有时为空数组，见 docs/client-protocol.md 第 6 节。
	Patches []artifactFilePatchResponse `json:"patches"`
}

type artifactFilePatchResponse struct {
	BaseSHA256 string `json:"baseSha256"`
	URL        string `json:"url"`
	SizeBytes  int64  `json:"sizeBytes"`
	SHA256     string `json:"sha256"`
	Algorithm  string `json:"algorithm"`
}

type artifactTestPlanResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type artifactMissingModuleResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

func registerArtifactRoutes(group *echo.Group, service ArtifactService, tokenService ArtifactAccessTokenService, authService ConsoleAuthService, cookieSecure bool) {
	handler := artifactHandler{service: service}

	group.GET("/artifacts/applications/:applicationSlug/modules/:moduleId/environments/:environment/builds/:buildId/file", handler.downloadFile, requireArtifactAccess(authService, tokenService, cookieSecure))
	group.GET("/artifacts/applications/:applicationSlug/environments/:environment/manifest", handler.manifest, requireArtifactToken(tokenService))
}

func (h artifactHandler) downloadFile(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "artifact service unavailable"})
	}

	object, err := h.service.DownloadArtifactFile(c.Request().Context(), domain.ArtifactDownloadInput{
		ApplicationSlug: c.Param("applicationSlug"),
		ModuleID:        c.Param("moduleId"),
		Environment:     c.Param("environment"),
		BuildRecordID:   c.Param("buildId"),
		Platform:        c.QueryParam("platform"),
		Path:            c.QueryParam("path"),
		PatchBase:       c.QueryParam("patchBase"),
		Range:           c.Request().Header.Get("Range"),
	})
	if err != nil {
		return artifactErrorResponse(c, err)
	}
	defer object.Body.Close()

	// 地址里带构建 ID，同一地址的内容不会变，客户端和中间缓存都可以长期缓存。
	c.Response().Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	c.Response().Header().Set("Accept-Ranges", "bytes")

	contentType := object.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if object.ContentLength > 0 {
		c.Response().Header().Set(echo.HeaderContentLength, strconv.FormatInt(object.ContentLength, 10))
	}
	if object.ETag != "" {
		c.Response().Header().Set("ETag", object.ETag)
	}
	if object.Name != "" {
		c.Response().Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
			"filename": object.Name,
		}))
	}
	status := http.StatusOK
	if object.ContentRange != "" {
		c.Response().Header().Set("Content-Range", object.ContentRange)
		status = http.StatusPartialContent
	}
	return c.Stream(status, contentType, object.Body)
}

func (h artifactHandler) manifest(c echo.Context) error {
	if h.service == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "artifact service unavailable"})
	}

	manifest, err := h.service.GetApplicationManifest(c.Request().Context(), domain.ArtifactManifestInput{
		ApplicationSlug: c.Param("applicationSlug"),
		Environment:     c.Param("environment"),
		Platform:        c.QueryParam("platform"),
		RuntimeVersion:  c.QueryParam("runtimeVersion"),
		Client: domain.ClientContext{
			UserID:     c.QueryParam("userId"),
			DeviceID:   c.QueryParam("deviceId"),
			AppVersion: c.QueryParam("appVersion"),
			OSVersion:  c.QueryParam("osVersion"),
		},
		Channel: c.QueryParam("channel"),
	})
	if err != nil {
		return artifactErrorResponse(c, err)
	}

	body, err := json.Marshal(newArtifactManifestResponse(manifest))
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
	// 客户端冷启动和回到前台都会拉清单，内容没变时用 304 省掉响应体。
	// ETag 取响应体哈希，platform、runtimeVersion、userId、channel 都在响应体里，不同请求的 ETag 自然不同。
	// deviceId 不在响应体里，它只影响分桶，分桶结果不同响应体就不同。
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	c.Response().Header().Set("ETag", etag)
	c.Response().Header().Set("Cache-Control", "no-cache")
	if etagMatches(c.Request().Header.Get("If-None-Match"), etag) {
		return c.NoContent(http.StatusNotModified)
	}
	return c.JSONBlob(http.StatusOK, body)
}

// etagMatches 按 RFC 9110 的 If-None-Match 规则做弱比较：支持 *、逗号分隔的多个值和 W/ 前缀。
func etagMatches(ifNoneMatch string, etag string) bool {
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}

func artifactErrorResponse(c echo.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidArtifactInput):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid artifact request"})
	case errors.Is(err, domain.ErrArtifactNotFound),
		errors.Is(err, domain.ErrApplicationNotFound),
		errors.Is(err, domain.ErrEnvironmentNotFound),
		errors.Is(err, domain.ErrBuildRecordNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "artifact not found"})
	default:
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}

func newArtifactManifestResponse(manifest domain.ArtifactApplicationManifest) artifactManifestResponse {
	return artifactManifestResponse{
		ProtocolVersion: domain.ClientProtocolVersion,
		Application: artifactApplicationResponse{
			ID:   manifest.Application.ID,
			Name: manifest.Application.Name,
			Slug: manifest.Application.Slug,
		},
		Environment: artifactEnvironmentResponse{
			ID:   manifest.Environment.ID,
			Name: manifest.Environment.Name,
		},
		Platform:       manifest.Platform,
		RuntimeVersion: manifest.RuntimeVersion,
		UserID:         manifest.UserID,
		Channel:        manifest.Channel,
		Modules:        newArtifactModuleManifestResponses(manifest.Modules),
		MissingModules: newArtifactMissingModuleResponses(manifest.MissingModules),
	}
}

func newArtifactModuleManifestResponses(modules []domain.ArtifactModuleManifest) []artifactModuleManifestResponse {
	responses := make([]artifactModuleManifestResponse, 0, len(modules))
	for _, module := range modules {
		var testPlan *artifactTestPlanResponse
		if module.TestPlanID != "" {
			testPlan = &artifactTestPlanResponse{ID: module.TestPlanID, Name: module.TestPlanName}
		}
		var signature *artifactSignatureResponse
		if module.Signature.Signature != "" {
			signature = &artifactSignatureResponse{
				Algorithm: domain.ArtifactSigningAlgorithm,
				KeyID:     module.Signature.KeyID,
				Payload:   base64.StdEncoding.EncodeToString([]byte(module.Signature.Payload)),
				Signature: module.Signature.Signature,
			}
		}
		responses = append(responses, artifactModuleManifestResponse{
			ID:             module.ID,
			Name:           module.Name,
			Kind:           string(module.Kind),
			ReleaseID:      module.ReleaseID,
			ReleaseType:    string(module.ReleaseType),
			GrayStrategy:   string(module.GrayStrategy),
			GrayPercentage: module.GrayPercentage,
			Source:         string(module.Source),
			UpdateMode:     string(module.UpdateMode),
			Channel:        module.Channel,
			Signature:      signature,
			TestPlan:       testPlan,
			BuildRecordID:  module.BuildRecordID,
			Branch:         module.Branch,
			CommitSHA:      module.CommitSHA,
			ArtifactKey:    module.ArtifactKey,
			ManifestKey:    module.ManifestKey,
			Files:          newArtifactManifestFileResponses(module.Files),
		})
	}
	return responses
}

func newArtifactManifestFileResponses(files []domain.ArtifactManifestResolvedFile) []artifactManifestFileResponse {
	responses := make([]artifactManifestFileResponse, 0, len(files))
	for _, file := range files {
		digests := file.Digests
		if digests == nil {
			digests = map[string]string{}
		}
		patches := make([]artifactFilePatchResponse, 0, len(file.Patches))
		for _, patch := range file.Patches {
			patches = append(patches, artifactFilePatchResponse{
				BaseSHA256: patch.BaseSHA256, URL: patch.URL, SizeBytes: patch.SizeBytes, SHA256: patch.SHA256, Algorithm: patch.Algorithm,
			})
		}
		responses = append(responses, artifactManifestFileResponse{
			Path:        file.Path,
			URL:         file.URL,
			ContentType: file.ContentType,
			SizeBytes:   file.SizeBytes,
			SHA256:      file.SHA256,
			Digests:     digests,
			Patches:     patches,
		})
	}
	return responses
}

func newArtifactMissingModuleResponses(modules []domain.ArtifactMissingModule) []artifactMissingModuleResponse {
	responses := make([]artifactMissingModuleResponse, 0, len(modules))
	for _, module := range modules {
		responses = append(responses, artifactMissingModuleResponse{
			ID:     module.ID,
			Name:   module.Name,
			Kind:   string(module.Kind),
			Reason: module.Reason,
		})
	}
	return responses
}
