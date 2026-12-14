package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"forge-server/internal/domain"
)

// 客户端接口（拉 manifest、下载产物、启动上报）按拉包令牌所属租户过滤。两个租户用同一个环境编码时互不干扰，
// 一个租户的令牌按 slug 访问另一个租户的应用只会得到「不存在」。
func TestIntegrationClientRequestsStayInTokenTenant(t *testing.T) {
	a := newChannelFixture(t)
	b := newChannelFixture(t)
	sharedCode := fmt.Sprintf("prod-%d", time.Now().UnixNano())
	for _, f := range []*channelFixture{a, b} {
		if _, err := f.pool.Exec(integrationCtx(), `update environments set code = $2 where code = $1`, f.environment, sharedCode); err != nil {
			t.Fatalf("rename environment to shared code: %v", err)
		}
		f.environment = sharedCode
	}

	buildA, _ := a.build(t, a.common, "main", "rt-1")
	buildB, _ := b.build(t, b.common, "main", "rt-1")
	a.mustRelease(t, buildA, "", 0)
	b.mustRelease(t, buildB, "", 0)

	tenantA, tenantB := moduleTenantCtx(t, a.pool, a.common), moduleTenantCtx(t, b.pool, b.common)
	manifestInput := func(slug string) domain.ArtifactManifestInput {
		return domain.ArtifactManifestInput{
			ApplicationSlug: slug,
			Environment:     sharedCode,
			Platform:        domain.PlatformAndroid,
			RuntimeVersion:  "rt-1",
			Client:          domain.ClientContext{UserID: "1001"},
		}
	}

	// 环境编码相同，各自只解析到本租户的环境和发布。
	for _, tc := range []struct {
		name  string
		f     *channelFixture
		build string
	}{{"tenant a", a, buildA}, {"tenant b", b, buildB}} {
		source, err := tc.f.artifacts.GetArtifactManifestSource(moduleTenantCtx(t, tc.f.pool, tc.f.common), manifestInput(tc.f.slug))
		if err != nil {
			t.Fatalf("%s manifest: %v", tc.name, err)
		}
		// 清单列出本应用的全部模块，没有发布的 Feature 模块为空；不能出现另一个租户的模块或构建。
		builds := map[string]string{}
		for _, module := range source.Modules {
			builds[module.ID] = module.BuildRecordID
		}
		if len(builds) != 2 || builds[tc.f.common] != tc.build || builds[tc.f.feature] != "" {
			t.Fatalf("%s manifest must only contain its own modules and release, got %+v", tc.name, source.Modules)
		}
	}

	// 租户 A 的令牌访问租户 B 的应用：manifest、下载、启动上报都当作不存在。
	if _, err := a.artifacts.GetArtifactManifestSource(tenantA, manifestInput(b.slug)); !errors.Is(err, domain.ErrArtifactNotFound) {
		t.Fatalf("cross-tenant manifest must be not found, got %v", err)
	}
	download := domain.ArtifactDownloadInput{ApplicationSlug: b.slug, ModuleID: b.common, Environment: sharedCode, BuildRecordID: buildB}
	if _, err := a.artifacts.GetArtifactBuildRecord(tenantA, download); !errors.Is(err, domain.ErrArtifactNotFound) {
		t.Fatalf("cross-tenant download must be not found, got %v", err)
	}
	if record, err := b.artifacts.GetArtifactBuildRecord(tenantB, download); err != nil || record.ID != buildB {
		t.Fatalf("own download: record=%s err=%v", record.ID, err)
	}
	health := NewReleaseHealthRepository(a.pool)
	if _, err := health.ApplicationIDForEnvironment(tenantA, b.slug, sharedCode); !errors.Is(err, domain.ErrArtifactNotFound) {
		t.Fatalf("cross-tenant launch report must be not found, got %v", err)
	}
	if id, err := health.ApplicationIDForEnvironment(tenantA, a.slug, sharedCode); err != nil || id != a.application {
		t.Fatalf("own launch report: id=%s err=%v", id, err)
	}
}

// 令牌查找在确定租户之前，用系统范围按哈希查；查到的令牌带着它的租户，客户端请求随后只在这个租户里查询。
func TestIntegrationArtifactTokenCarriesItsTenant(t *testing.T) {
	pool := newIntegrationPool(t)
	tenantID, userID := newIntegrationTenant(t, pool)
	tokens := NewArtifactAccessTokenRepository(pool)
	hash := fmt.Sprintf("hash-%d", time.Now().UnixNano())

	created, err := tokens.CreateArtifactAccessToken(domain.WithTenant(integrationCtx(), tenantID), domain.ArtifactAccessTokenStoredInput{
		Name:            "client",
		TokenHash:       hash,
		TokenPreview:    "…abcd",
		Status:          domain.ArtifactAccessTokenStatusActive,
		CreatedByUserID: userID,
	})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	found, err := tokens.FindArtifactAccessTokenByHash(integrationCtx(), hash)
	if err != nil || found.ID != created.ID || found.TenantID != tenantID {
		t.Fatalf("expected token of tenant %s, got %+v err=%v", tenantID, found, err)
	}

	// 其他租户的令牌列表里看不到它。
	otherTenant, _ := newIntegrationTenant(t, pool)
	list, err := tokens.ListArtifactAccessTokens(domain.WithTenant(integrationCtx(), otherTenant))
	if err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	for _, token := range list {
		if token.ID == created.ID {
			t.Fatalf("token of tenant %s leaked into tenant %s", tenantID, otherTenant)
		}
	}
}
