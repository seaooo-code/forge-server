package postgres

import (
	"fmt"
	"testing"

	"forge-server/internal/domain"
)

// 发布的生效方式：不指定时取环境默认值，指定时按指定值，manifest 来源带出命中发布的生效方式。
func TestIntegrationReleaseUpdateMode(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	if _, err := f.pool.Exec(ctx, `update environments set default_update_mode = 'immediate' where code = $1`, f.environment); err != nil {
		t.Fatalf("set environment default: %v", err)
	}
	first, _ := f.build(t, f.feature, "main", "rt-1")
	defaulted := f.mustRelease(t, first, "", 0)
	if defaulted.UpdateMode != domain.UpdateModeImmediate {
		t.Fatalf("release without update mode must use environment default, got %q", defaulted.UpdateMode)
	}

	second, _ := f.build(t, f.feature, "main", "rt-1")
	explicit, _, err := f.releases.CreateRelease(ctx, domain.ReleaseCreateInput{
		BuildRecordID: second, ReleaseType: domain.ReleaseTypeFull, UpdateMode: domain.UpdateModeNextLaunch, CreatedByUserID: f.userID,
	})
	if err != nil {
		t.Fatalf("create release with update mode: %v", err)
	}
	if explicit.UpdateMode != domain.UpdateModeNextLaunch {
		t.Fatalf("explicit update mode must win, got %q", explicit.UpdateMode)
	}
	for _, module := range f.manifest(t, "", "").Modules {
		if module.ID == f.feature && module.UpdateMode != domain.UpdateModeNextLaunch {
			t.Fatalf("manifest source must carry the release update mode, got %q", module.UpdateMode)
		}
	}
}

// 比例灰度没有 userId 时按 deviceId 分桶：同一设备结果稳定，一部分设备命中；userId 优先于 deviceId；两者都没有时不命中灰度。
func TestIntegrationPercentageGrayBucketsByDevice(t *testing.T) {
	f := newChannelFixture(t)
	full, _ := f.build(t, f.feature, "main", "rt-1")
	f.mustRelease(t, full, "", 0)
	grayBuild, _ := f.build(t, f.feature, "main", "rt-1")
	f.mustRelease(t, grayBuild, "", 50)

	resolve := func(client domain.ClientContext) string {
		t.Helper()
		source, err := f.artifacts.GetArtifactManifestSource(integrationCtx(), domain.ArtifactManifestInput{
			ApplicationSlug: f.slug, Environment: f.environment, Platform: domain.PlatformAndroid, RuntimeVersion: "rt-1", Client: client,
		})
		if err != nil {
			t.Fatalf("manifest source: %v", err)
		}
		for _, module := range source.Modules {
			if module.ID == f.feature {
				return module.BuildRecordID
			}
		}
		t.Fatalf("feature module missing from manifest source")
		return ""
	}

	if got := resolve(domain.ClientContext{}); got != full {
		t.Fatalf("anonymous client must get the full release, got %s", got)
	}
	hits := 0
	for i := range 40 {
		device := domain.ClientContext{DeviceID: fmt.Sprintf("device-%d", i)}
		got := resolve(device)
		if got != resolve(device) {
			t.Fatalf("bucketing must be stable for %s", device.DeviceID)
		}
		if got == grayBuild {
			hits++
		}
	}
	if hits == 0 || hits == 40 {
		t.Fatalf("expected some but not all devices in a 50%% gray, got %d of 40", hits)
	}
	// 带 userId 时按 userId 分桶，换设备不影响结果。
	for i := range 10 {
		user := fmt.Sprintf("user-%d", i)
		if resolve(domain.ClientContext{UserID: user, DeviceID: "a"}) != resolve(domain.ClientContext{UserID: user, DeviceID: "b"}) {
			t.Fatalf("userId must take precedence over deviceId for %s", user)
		}
	}
}
