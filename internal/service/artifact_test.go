package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"forge-server/internal/domain"
)

const (
	testArtifactBuildID       = "018f4d7a-0a6c-789b-9c12-36a4dfd9c001"
	testArtifactSecondBuildID = "018f4d7a-0a6c-789b-9c12-36a4dfd9c002"
)

func TestArtifactServiceDownloadsManifestFile(t *testing.T) {
	record := testArtifactBuildRecord(testArtifactBuildID, "module-profile")
	repository := &fakeArtifactRepository{downloadRecord: record}
	manifestReader := &fakeServiceArtifactManifestReader{
		manifests: map[string]domain.ArtifactManifest{
			record.ID: {
				Files: []domain.ArtifactManifestFile{
					{
						Path:        "assets/icon.png",
						ObjectKey:   "rn-bundles/seaooo/profile/QA/" + record.ID + "/assets/icon.png",
						ContentType: "image/png",
						SizeBytes:   12,
						SHA256:      "hash",
					},
				},
			},
		},
	}
	objectReader := &fakeArtifactObjectReader{
		object: domain.ArtifactObject{
			Body:          io.NopCloser(strings.NewReader("image-body")),
			ContentLength: 12,
			ETag:          `"etag"`,
		},
	}
	service := NewArtifactService(repository, &fakeArtifactBuildRepository{}, manifestReader, objectReader)

	object, err := service.DownloadArtifactFile(context.Background(), domain.ArtifactDownloadInput{
		ApplicationSlug: "seaooo",
		ModuleID:        "module-profile",
		Environment:     "qa",
		BuildRecordID:   record.ID,
		Path:            "assets/icon.png",
	})
	if err != nil {
		t.Fatalf("download artifact file: %v", err)
	}
	defer object.Body.Close()

	if object.Path != "assets/icon.png" || object.Name != "icon.png" || object.ContentType != "image/png" {
		t.Fatalf("unexpected artifact object metadata: %+v", object)
	}
	if objectReader.lastObjectKey != "rn-bundles/seaooo/profile/QA/"+record.ID+"/assets/icon.png" {
		t.Fatalf("unexpected object key: %q", objectReader.lastObjectKey)
	}
}

func TestArtifactServiceRejectsInvalidDownloadPath(t *testing.T) {
	service := NewArtifactService(&fakeArtifactRepository{}, &fakeArtifactBuildRepository{}, &fakeServiceArtifactManifestReader{}, &fakeArtifactObjectReader{})

	_, err := service.DownloadArtifactFile(context.Background(), domain.ArtifactDownloadInput{
		ApplicationSlug: "seaooo",
		ModuleID:        "module-profile",
		Environment:     "qa",
		BuildRecordID:   testArtifactBuildID,
		Path:            "../secret",
	})
	if !errors.Is(err, domain.ErrInvalidArtifactInput) {
		t.Fatalf("expected invalid artifact input, got %v", err)
	}
}

func TestArtifactServiceDownloadsPlatformRelativePath(t *testing.T) {
	record := testArtifactBuildRecord(testArtifactBuildID, "module-profile")
	objectKey := "rn-bundles/seaooo/profile/QA/" + record.ID + "/android/index.bundle"
	manifestReader := &fakeServiceArtifactManifestReader{
		manifests: map[string]domain.ArtifactManifest{
			record.ID: {Files: []domain.ArtifactManifestFile{
				{Path: "android/index.bundle", ObjectKey: objectKey, ContentType: "application/javascript", SizeBytes: 3},
			}},
		},
	}
	objectReader := &fakeArtifactObjectReader{object: domain.ArtifactObject{Body: io.NopCloser(strings.NewReader("abc"))}}
	service := NewArtifactService(&fakeArtifactRepository{downloadRecord: record}, &fakeArtifactBuildRepository{}, manifestReader, objectReader)

	input := domain.ArtifactDownloadInput{
		ApplicationSlug: "seaooo",
		ModuleID:        "module-profile",
		Environment:     "qa",
		BuildRecordID:   record.ID,
		Platform:        domain.PlatformAndroid,
		Path:            "index.bundle",
	}
	object, err := service.DownloadArtifactFile(context.Background(), input)
	if err != nil {
		t.Fatalf("download platform artifact file: %v", err)
	}
	defer object.Body.Close()
	if objectReader.lastObjectKey != objectKey || object.Path != "index.bundle" || object.Name != "index.bundle" {
		t.Fatalf("unexpected platform download: key=%q object=%+v", objectReader.lastObjectKey, object)
	}

	input.Platform = "windows"
	if _, err := service.DownloadArtifactFile(context.Background(), input); !errors.Is(err, domain.ErrInvalidArtifactInput) {
		t.Fatalf("expected invalid platform to be rejected, got %v", err)
	}
}

func TestArtifactServiceManifestRequiresPlatformAndRuntimeVersion(t *testing.T) {
	service := NewArtifactService(&fakeArtifactRepository{}, &fakeArtifactBuildRepository{}, &fakeServiceArtifactManifestReader{}, &fakeArtifactObjectReader{})
	for _, input := range []domain.ArtifactManifestInput{
		{ApplicationSlug: "seaooo", Environment: "qa", RuntimeVersion: "1.0.0"},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: "web", RuntimeVersion: "1.0.0"},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0/beta"},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0", Channel: "Beta"},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0", Channel: "1beta"},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0", Client: domain.ClientContext{DeviceID: strings.Repeat("d", 129)}},
		{ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0", Client: domain.ClientContext{AppVersion: "5\n10"}},
	} {
		if _, err := service.GetApplicationManifest(context.Background(), input); !errors.Is(err, domain.ErrInvalidArtifactInput) {
			t.Fatalf("expected invalid artifact input for %+v, got %v", input, err)
		}
	}
}

func TestArtifactServiceManifestResolvesURLsAndMissingModules(t *testing.T) {
	firstRecord := testArtifactBuildRecord(testArtifactBuildID, "module-profile")
	firstRecord.StoragePublicBaseURL = "https://cdn.example.com/assets/"
	firstRecord.Branch = "feature/login"
	firstRecord.CommitSHA = "abc123"
	secondRecord := testArtifactBuildRecord(testArtifactSecondBuildID, "module-home")
	secondRecord.StoragePublicBaseURL = ""
	iosOnlyRecord := testArtifactBuildRecord("018f4d7a-0a6c-789b-9c12-36a4dfd9c003", "module-ios")
	iosOnlyRecord.Platforms = []string{domain.PlatformIOS}
	repository := &fakeArtifactRepository{
		manifestSource: domain.ArtifactManifestSource{
			Application: domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
			Environment: domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
			Modules: []domain.ArtifactModuleReleaseSource{
				{
					ID:              "module-profile",
					Name:            "profile",
					Kind:            domain.ModuleKindFeature,
					TestPlanID:      "018f4d7a-0a6c-789b-9c12-36a4dfd9e001",
					TestPlanName:    "登录改版",
					TestPlanMatches: 1,
					BuildRecordID:   firstRecord.ID,
					HasRuntimeRoute: true,
				},
				{
					ID:              "module-home",
					Name:            "home",
					Kind:            domain.ModuleKindFeature,
					ReleaseID:       "018f4d7a-0a6c-789b-9c12-36a4dfd9d002",
					ReleaseType:     domain.ReleaseTypeFull,
					UpdateMode:      domain.UpdateModeNextLaunch,
					BuildRecordID:   secondRecord.ID,
					HasRuntimeRoute: true,
				},
				{ID: "module-settings", Name: "settings", Kind: domain.ModuleKindFeature},
				{ID: "module-gray-only", Name: "gray-only", Kind: domain.ModuleKindFeature, HasRuntimeRoute: true},
				{
					ID:              "module-ios",
					Name:            "ios",
					Kind:            domain.ModuleKindFeature,
					ReleaseID:       "018f4d7a-0a6c-789b-9c12-36a4dfd9d003",
					ReleaseType:     domain.ReleaseTypeFull,
					BuildRecordID:   iosOnlyRecord.ID,
					HasRuntimeRoute: true,
				},
			},
		},
	}
	buildRepository := &fakeArtifactBuildRepository{
		records: map[string]domain.BuildRecord{
			firstRecord.ID:   firstRecord,
			secondRecord.ID:  secondRecord,
			iosOnlyRecord.ID: iosOnlyRecord,
		},
	}
	firstPrefix := "rn-bundles/seaooo/profile/QA/" + firstRecord.ID
	secondPrefix := "rn-bundles/seaooo/home/QA/" + secondRecord.ID
	manifestReader := &fakeServiceArtifactManifestReader{
		manifests: map[string]domain.ArtifactManifest{
			firstRecord.ID: {
				Files: []domain.ArtifactManifestFile{
					{Path: "forge.json", ObjectKey: firstPrefix + "/forge.json", SizeBytes: 2},
					{Path: "android/assets/icon.png", ObjectKey: firstPrefix + "/android/assets/icon.png", ContentType: "image/png", SizeBytes: 12, SHA256: "hash-1", Digests: map[string]string{"sha256": "hash-1", "md5": "md5-1"}},
					{Path: "ios/assets/icon.png", ObjectKey: firstPrefix + "/ios/assets/icon.png", ContentType: "image/png", SizeBytes: 12, SHA256: "hash-ios"},
				},
			},
			secondRecord.ID: {
				Files: []domain.ArtifactManifestFile{
					{Path: "android/index.bundle", ObjectKey: secondPrefix + "/android/index.bundle", ContentType: "application/javascript", SizeBytes: 24, SHA256: "hash-2"},
				},
			},
		},
	}
	service := NewArtifactService(repository, buildRepository, manifestReader, &fakeArtifactObjectReader{})

	manifest, err := service.GetApplicationManifest(context.Background(), domain.ArtifactManifestInput{
		ApplicationSlug: "seaooo",
		Environment:     "qa",
		Platform:        " android ",
		RuntimeVersion:  "1.0.0",
		Client:          domain.ClientContext{UserID: " 1001 "},
	})
	if err != nil {
		t.Fatalf("get application manifest: %v", err)
	}

	if manifest.UserID != "1001" || manifest.Platform != domain.PlatformAndroid || manifest.RuntimeVersion != "1.0.0" ||
		len(manifest.Modules) != 2 || len(manifest.MissingModules) != 3 {
		t.Fatalf("unexpected manifest shape: %+v", manifest)
	}
	profile := manifest.Modules[0]
	if profile.Branch != "feature/login" || profile.CommitSHA != "abc123" {
		t.Fatalf("expected build branch and commit on module, got %+v", profile)
	}
	if profile.Source != domain.ArtifactSourceTestPlan || profile.TestPlanName != "登录改版" || profile.ReleaseID != "" {
		t.Fatalf("expected module from test plan without release fields, got %+v", profile)
	}
	// 提测单固定立即生效，发布按发布记录的生效方式。
	if profile.UpdateMode != domain.UpdateModeImmediate || manifest.Modules[1].UpdateMode != domain.UpdateModeNextLaunch {
		t.Fatalf("unexpected update modes: %q %q", profile.UpdateMode, manifest.Modules[1].UpdateMode)
	}
	if home := manifest.Modules[1]; home.Source != domain.ArtifactSourceFull || home.TestPlanID != "" {
		t.Fatalf("expected full release module, got %+v", home)
	}
	if len(profile.Files) != 1 || profile.Files[0].Path != "assets/icon.png" || profile.Files[0].SHA256 != "hash-1" {
		t.Fatalf("expected only android files with platform prefix removed, got %+v", profile.Files)
	}
	if digests := profile.Files[0].Digests; len(digests) != 2 || digests["sha256"] != "hash-1" || digests["md5"] != "md5-1" {
		t.Fatalf("expected manifest digests to be passed through, got %+v", digests)
	}
	// 旧清单没有 digests 字段时用 sha256 补齐。
	if digests := manifest.Modules[1].Files[0].Digests; len(digests) != 1 || digests["sha256"] != "hash-2" {
		t.Fatalf("expected legacy manifest digests to fall back to sha256, got %+v", digests)
	}
	if got := profile.Files[0].URL; got != "https://cdn.example.com/assets/"+firstPrefix+"/android/assets/icon.png" {
		t.Fatalf("unexpected public file url: %q", got)
	}
	wantDownloadURL := "/api/v1/artifacts/applications/seaooo/modules/module-home/environments/qa/builds/" + secondRecord.ID + "/file?path=index.bundle&platform=android"
	if got := manifest.Modules[1].Files[0].URL; got != wantDownloadURL {
		t.Fatalf("unexpected fallback file url: %q", got)
	}

	reasons := map[string]string{}
	for _, missing := range manifest.MissingModules {
		reasons[missing.ID] = missing.Reason
	}
	if reasons["module-settings"] != domain.ArtifactMissingReasonNoReleaseForRuntime ||
		reasons["module-gray-only"] != domain.ArtifactMissingReasonReleaseNotFound ||
		reasons["module-ios"] != domain.ArtifactMissingReasonPlatformUnavailable {
		t.Fatalf("unexpected missing module reasons: %+v", reasons)
	}
}

type fakeArtifactRepository struct {
	downloadRecord domain.BuildRecord
	manifestSource domain.ArtifactManifestSource
	err            error
}

func (r *fakeArtifactRepository) GetArtifactBuildRecord(context.Context, domain.ArtifactDownloadInput) (domain.BuildRecord, error) {
	if r.err != nil {
		return domain.BuildRecord{}, r.err
	}
	return r.downloadRecord, nil
}

func (r *fakeArtifactRepository) GetArtifactManifestSource(context.Context, domain.ArtifactManifestInput) (domain.ArtifactManifestSource, error) {
	if r.err != nil {
		return domain.ArtifactManifestSource{}, r.err
	}
	return r.manifestSource, nil
}

type fakeArtifactBuildRepository struct {
	records map[string]domain.BuildRecord
	err     error
}

func (r *fakeArtifactBuildRepository) GetBuildRecord(_ context.Context, id string) (domain.BuildRecord, error) {
	if r.err != nil {
		return domain.BuildRecord{}, r.err
	}
	record, ok := r.records[id]
	if !ok {
		return domain.BuildRecord{}, domain.ErrBuildRecordNotFound
	}
	return record, nil
}

type fakeServiceArtifactManifestReader struct {
	manifests map[string]domain.ArtifactManifest
	err       error
}

func (r *fakeServiceArtifactManifestReader) ReadArtifactManifest(_ context.Context, record domain.BuildRecord) (domain.ArtifactManifest, error) {
	if r.err != nil {
		return domain.ArtifactManifest{}, r.err
	}
	manifest, ok := r.manifests[record.ID]
	if !ok {
		return domain.ArtifactManifest{}, errors.New("missing manifest")
	}
	return manifest, nil
}

type fakeArtifactObjectReader struct {
	object        domain.ArtifactObject
	err           error
	lastObjectKey string
}

func (r *fakeArtifactObjectReader) GetArtifactObject(_ context.Context, _ domain.BuildRecord, objectKey string) (domain.ArtifactObject, error) {
	r.lastObjectKey = objectKey
	if r.err != nil {
		return domain.ArtifactObject{}, r.err
	}
	return r.object, nil
}

func testArtifactBuildRecord(id string, moduleID string) domain.BuildRecord {
	moduleName := strings.TrimPrefix(moduleID, "module-")
	return domain.BuildRecord{
		ID:                       id,
		ApplicationName:          "seaooo",
		ModuleID:                 moduleID,
		ModuleName:               moduleName,
		Environment:              "qa",
		EnvironmentName:          "QA",
		StorageConfigurationID:   "storage-qa",
		StorageConfigurationName: "QA 存储",
		StorageBucket:            "forge-assets",
		StorageEndpoint:          "https://s3.example.com",
		StorageRegion:            "cn-beijing",
		StoragePublicBaseURL:     "https://cdn.example.com/assets",
		StorageAccessKeyID:       "access-key",
		StorageSecretAccessKey:   "secret-key",
		ArtifactKey:              "rn-bundles/seaooo/" + moduleName + "/QA/" + id,
		ManifestKey:              "rn-bundles/seaooo/" + moduleName + "/QA/" + id + "/manifest.json",
		RuntimeVersion:           "1.0.0",
		Platforms:                []string{domain.PlatformAndroid, domain.PlatformIOS},
		Status:                   domain.BuildStatusSucceeded,
		CreatedAt:                time.Date(2026, 6, 18, 10, 0, 0, 0, time.UTC),
		UpdatedAt:                time.Date(2026, 6, 18, 10, 0, 0, 0, time.UTC),
	}
}

// Feature 构建要求的能力高于本次请求拿到的 Common 构建时，Feature 模块移到 missingModules；兼容的模块照常返回。
func TestArtifactServiceManifestDropsFeatureIncompatibleWithCommon(t *testing.T) {
	common := testArtifactBuildRecord("018f4d7a-0a6c-789b-9c12-36a4dfd9c101", "module-common")
	common.ProvidedCapabilities = domain.Capabilities{"commonApi": 2}
	compatible := testArtifactBuildRecord("018f4d7a-0a6c-789b-9c12-36a4dfd9c102", "module-home")
	compatible.RequiredCapabilities = domain.Capabilities{"commonApi": 2}
	tooNew := testArtifactBuildRecord("018f4d7a-0a6c-789b-9c12-36a4dfd9c103", "module-profile")
	tooNew.RequiredCapabilities = domain.Capabilities{"commonApi": 3}
	otherCommonFeature := testArtifactBuildRecord("018f4d7a-0a6c-789b-9c12-36a4dfd9c104", "module-other")
	otherCommonFeature.RequiredCapabilities = domain.Capabilities{"commonApi": 9}

	records := map[string]domain.BuildRecord{}
	manifests := map[string]domain.ArtifactManifest{}
	sources := []domain.ArtifactModuleReleaseSource{}
	for _, item := range []struct {
		record domain.BuildRecord
		kind   domain.ModuleKind
		common string
	}{
		{common, domain.ModuleKindCommon, ""},
		{compatible, domain.ModuleKindFeature, "module-common"},
		{tooNew, domain.ModuleKindFeature, "module-common"},
		// 所属 Common 模块没有解析出构建（不在本次清单里）时不处理，客户端会整组回退。
		{otherCommonFeature, domain.ModuleKindFeature, "module-missing-common"},
	} {
		records[item.record.ID] = item.record
		manifests[item.record.ID] = domain.ArtifactManifest{Files: []domain.ArtifactManifestFile{
			{Path: "android/index.bundle", ObjectKey: item.record.ArtifactKey + "/android/index.bundle", SizeBytes: 1, SHA256: "hash"},
		}}
		sources = append(sources, domain.ArtifactModuleReleaseSource{
			ID: item.record.ModuleID, Name: item.record.ModuleName, Kind: item.kind, CommonModuleID: item.common,
			ReleaseID: "release-" + item.record.ModuleID, ReleaseType: domain.ReleaseTypeFull, BuildRecordID: item.record.ID, HasRuntimeRoute: true,
		})
	}
	service := NewArtifactService(
		&fakeArtifactRepository{manifestSource: domain.ArtifactManifestSource{
			Application: domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
			Environment: domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
			Modules:     sources,
		}},
		&fakeArtifactBuildRepository{records: records},
		&fakeServiceArtifactManifestReader{manifests: manifests},
		&fakeArtifactObjectReader{},
	)

	manifest, err := service.GetApplicationManifest(context.Background(), domain.ArtifactManifestInput{
		ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0",
	})
	if err != nil {
		t.Fatalf("get application manifest: %v", err)
	}
	got := []string{}
	for _, module := range manifest.Modules {
		got = append(got, module.ID)
	}
	if strings.Join(got, ",") != "module-common,module-home,module-other" {
		t.Fatalf("unexpected modules: %v", got)
	}
	if len(manifest.MissingModules) != 1 || manifest.MissingModules[0].ID != "module-profile" ||
		manifest.MissingModules[0].Reason != domain.ArtifactMissingReasonCommonIncompatible {
		t.Fatalf("expected profile to be dropped as common_incompatible, got %+v", manifest.MissingModules)
	}
}

type fakeRangeArtifactObjectReader struct {
	fakeArtifactObjectReader
	lastRange string
}

func (r *fakeRangeArtifactObjectReader) GetArtifactObjectRange(_ context.Context, _ domain.BuildRecord, objectKey string, rangeHeader string) (domain.ArtifactObject, error) {
	r.lastObjectKey = objectKey
	r.lastRange = rangeHeader
	return domain.ArtifactObject{Body: io.NopCloser(strings.NewReader("body")), ContentLength: 4, ContentRange: "bytes 8-11/12"}, nil
}

// 合法的单区间 Range 交给对象读取器按区间读；多区间等不支持的格式按整文件返回。
func TestArtifactServiceDownloadRange(t *testing.T) {
	record := testArtifactBuildRecord(testArtifactBuildID, "module-profile")
	manifestReader := &fakeServiceArtifactManifestReader{manifests: map[string]domain.ArtifactManifest{
		record.ID: {Files: []domain.ArtifactManifestFile{{Path: "assets/icon.png", ObjectKey: "k/assets/icon.png", SizeBytes: 12}}},
	}}
	input := domain.ArtifactDownloadInput{ApplicationSlug: "seaooo", ModuleID: "module-profile", Environment: "qa", BuildRecordID: record.ID, Path: "assets/icon.png"}

	for _, tc := range []struct {
		rangeHeader string
		wantRange   string
	}{
		{"bytes=8-", "bytes=8-"},
		{"bytes=0-3", "bytes=0-3"},
		{"bytes=-4", "bytes=-4"},
		{"bytes=0-1,4-5", ""},
		{"items=0-1", ""},
	} {
		objects := &fakeRangeArtifactObjectReader{fakeArtifactObjectReader: fakeArtifactObjectReader{object: domain.ArtifactObject{Body: io.NopCloser(strings.NewReader("whole")), ContentLength: 12}}}
		service := NewArtifactService(&fakeArtifactRepository{downloadRecord: record}, &fakeArtifactBuildRepository{}, manifestReader, objects)
		input.Range = tc.rangeHeader
		object, err := service.DownloadArtifactFile(context.Background(), input)
		if err != nil {
			t.Fatalf("%s: %v", tc.rangeHeader, err)
		}
		object.Body.Close()
		if objects.lastRange != tc.wantRange {
			t.Fatalf("%s: expected range %q passed to storage, got %q", tc.rangeHeader, tc.wantRange, objects.lastRange)
		}
		if (tc.wantRange != "") != (object.ContentRange != "") {
			t.Fatalf("%s: unexpected content range %q", tc.rangeHeader, object.ContentRange)
		}
	}
}
