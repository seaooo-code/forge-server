package service

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forge-server/internal/domain"

	"github.com/gabstv/go-bsdiff/pkg/bspatch"
)

const (
	patchTargetBuildID = "018f4d7a-0a6c-789b-9c12-36a4dfd9f001"
	patchBaseBuildID   = "018f4d7a-0a6c-789b-9c12-36a4dfd9f002"
)

type fakeArtifactPatchRepository struct {
	jobs     []domain.ArtifactPatchJob
	finished map[int64]string
	keys     map[string]bool
	inserted []domain.ArtifactPatch
}

func (r *fakeArtifactPatchRepository) ClaimArtifactPatchJob(context.Context, string, time.Duration) (domain.ArtifactPatchJob, bool, error) {
	if len(r.jobs) == 0 {
		return domain.ArtifactPatchJob{}, false, nil
	}
	job := r.jobs[0]
	r.jobs = r.jobs[1:]
	return job, true, nil
}

func (r *fakeArtifactPatchRepository) FinishArtifactPatchJob(_ context.Context, id int64, _ string, errMessage string) error {
	if r.finished == nil {
		r.finished = map[int64]string{}
	}
	r.finished[id] = errMessage
	return nil
}

func (r *fakeArtifactPatchRepository) ArtifactPatchKeys(context.Context, string) (map[string]bool, error) {
	if r.keys == nil {
		return map[string]bool{}, nil
	}
	return r.keys, nil
}

func (r *fakeArtifactPatchRepository) InsertArtifactPatch(_ context.Context, patch domain.ArtifactPatch) error {
	r.inserted = append(r.inserted, patch)
	return nil
}

// fakeArtifactObjectStore 按对象 key 读写内存里的文件。
type fakeArtifactObjectStore struct {
	objects map[string][]byte
	written map[string][]byte
}

func (s *fakeArtifactObjectStore) GetArtifactObject(_ context.Context, _ domain.BuildRecord, objectKey string) (domain.ArtifactObject, error) {
	body, ok := s.objects[objectKey]
	if !ok {
		return domain.ArtifactObject{}, domain.ErrArtifactNotFound
	}
	return domain.ArtifactObject{Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}, nil
}

func (s *fakeArtifactObjectStore) PutArtifactObject(_ context.Context, _ domain.BuildRecord, objectKey string, body []byte, _ string) error {
	if s.written == nil {
		s.written = map[string][]byte{}
	}
	s.written[objectKey] = body
	return nil
}

type patchFixture struct {
	repository *fakeArtifactPatchRepository
	store      *fakeArtifactObjectStore
	manifests  map[string]domain.ArtifactManifest
	target     domain.BuildRecord
	base       domain.BuildRecord
}

func newPatchFixture() *patchFixture {
	f := &patchFixture{
		repository: &fakeArtifactPatchRepository{jobs: []domain.ArtifactPatchJob{{ID: 1, TargetBuildID: patchTargetBuildID, BaseBuildID: patchBaseBuildID, Attempts: 1}}},
		store:      &fakeArtifactObjectStore{objects: map[string][]byte{}},
		manifests:  map[string]domain.ArtifactManifest{},
		target:     testArtifactBuildRecord(patchTargetBuildID, "module-home"),
		base:       testArtifactBuildRecord(patchBaseBuildID, "module-home"),
	}
	return f
}

// addFile 把文件写进构建的清单和对象存储。
func (f *patchFixture) addFile(record domain.BuildRecord, filePath string, body []byte) {
	key := record.ArtifactKey + "/" + filePath
	f.store.objects[key] = body
	manifest := f.manifests[record.ID]
	manifest.Files = append(manifest.Files, domain.ArtifactManifestFile{Path: filePath, ObjectKey: key, SizeBytes: int64(len(body)), SHA256: sha256Hex(body)})
	f.manifests[record.ID] = manifest
}

func (f *patchFixture) service() *ArtifactPatchService {
	return NewArtifactPatchService(f.repository,
		&fakeArtifactBuildRepository{records: map[string]domain.BuildRecord{f.target.ID: f.target, f.base.ID: f.base}},
		&fakeServiceArtifactManifestReader{manifests: f.manifests}, f.store, f.store,
		slog.New(slog.NewTextHandler(io.Discard, nil)), "worker-1", time.Second)
}

func randomBytes(seed int64, size int) []byte {
	body := make([]byte, size)
	rand.New(rand.NewSource(seed)).Read(body)
	return body
}

// 只为够大、内容变了、基线里有同路径文件的文件生成补丁；补丁能用 bspatch 还原出目标文件。
// 补丁超过目标文件一半时记为 skipped，不上传。
func TestArtifactPatchServiceGeneratesPatches(t *testing.T) {
	f := newPatchFixture()
	oldBundle := randomBytes(1, 400<<10)
	newBundle := append(append([]byte{}, oldBundle[:200<<10]...), append([]byte("console.log('fix');"), oldBundle[200<<10:]...)...)
	f.addFile(f.base, "android/index.android.bundle", oldBundle)
	f.addFile(f.target, "android/index.android.bundle", newBundle)
	// 内容完全不同：补丁不划算。
	f.addFile(f.base, "android/assets/big.png", randomBytes(2, 200<<10))
	f.addFile(f.target, "android/assets/big.png", randomBytes(3, 200<<10))
	// 没变、太小、基线里没有的文件都跳过。
	same := randomBytes(4, 200<<10)
	f.addFile(f.base, "android/assets/same.png", same)
	f.addFile(f.target, "android/assets/same.png", same)
	f.addFile(f.base, "android/small.json", []byte(`{"v":1}`))
	f.addFile(f.target, "android/small.json", []byte(`{"v":2}`))
	f.addFile(f.target, "android/new.bundle", randomBytes(5, 200<<10))

	if !f.service().RunOnce(context.Background()) {
		t.Fatal("expected a job to be processed")
	}
	if message := f.repository.finished[1]; message != "" {
		t.Fatalf("job failed: %s", message)
	}
	if len(f.repository.inserted) != 2 {
		t.Fatalf("expected 2 patch records, got %+v", f.repository.inserted)
	}
	ready, skipped := f.repository.inserted[0], f.repository.inserted[1]
	if ready.FilePath != "android/index.android.bundle" || ready.Status != domain.ArtifactPatchStatusReady ||
		ready.BaseSHA256 != sha256Hex(oldBundle) || ready.TargetSHA256 != sha256Hex(newBundle) ||
		ready.ObjectKey != f.target.ArtifactKey+"/_patches/android/index.android.bundle/"+sha256Hex(oldBundle)+".bsdiff" {
		t.Fatalf("unexpected ready patch: %+v", ready)
	}
	patch := f.store.written[ready.ObjectKey]
	if int64(len(patch)) != ready.SizeBytes || sha256Hex(patch) != ready.SHA256 || len(patch) > len(newBundle)/10 {
		t.Fatalf("unexpected patch body: %d bytes, record %+v", len(patch), ready)
	}
	restored, err := bspatch.Bytes(oldBundle, patch)
	if err != nil || !bytes.Equal(restored, newBundle) {
		t.Fatalf("patch must restore the target file: %v", err)
	}
	if skipped.FilePath != "android/assets/big.png" || skipped.Status != domain.ArtifactPatchStatusSkipped || skipped.ObjectKey != "" || len(f.store.written) != 1 {
		t.Fatalf("expected the oversized patch to be skipped without upload, got %+v", skipped)
	}
	assertSystemBspatchRestores(t, oldBundle, patch, newBundle)

	// 没有任务时 RunOnce 返回 false。
	if f.service().RunOnce(context.Background()) {
		t.Fatal("expected no more jobs")
	}
}

// 已生成过的文件不重复生成；存储里的文件和清单 sha256 对不上时任务失败，不基于它生成补丁。
func TestArtifactPatchServiceSkipsDoneAndRejectsTamperedFiles(t *testing.T) {
	f := newPatchFixture()
	oldBundle := randomBytes(1, 300<<10)
	newBundle := append(append([]byte{}, oldBundle...), []byte("tail")...)
	f.addFile(f.base, "android/index.android.bundle", oldBundle)
	f.addFile(f.target, "android/index.android.bundle", newBundle)
	f.repository.keys = map[string]bool{"android/index.android.bundle\x00" + sha256Hex(oldBundle): true}
	f.service().RunOnce(context.Background())
	if len(f.repository.inserted) != 0 || f.repository.finished[1] != "" {
		t.Fatalf("expected nothing generated for a done file, got %+v %q", f.repository.inserted, f.repository.finished[1])
	}

	f = newPatchFixture()
	f.addFile(f.base, "android/index.android.bundle", oldBundle)
	f.addFile(f.target, "android/index.android.bundle", newBundle)
	f.store.objects[f.base.ArtifactKey+"/android/index.android.bundle"] = randomBytes(9, 300<<10)
	f.service().RunOnce(context.Background())
	if message := f.repository.finished[1]; !strings.Contains(message, "sha256 mismatch") || len(f.repository.inserted) != 0 {
		t.Fatalf("expected sha256 mismatch failure, got %q %+v", message, f.repository.inserted)
	}
}

// assertSystemBspatchRestores 用系统自带的 bspatch（C 实现）合成补丁，确认格式是标准 BSDIFF40。没有 bspatch 时跳过。
func assertSystemBspatchRestores(t *testing.T, oldBody []byte, patch []byte, want []byte) {
	t.Helper()
	tool, err := exec.LookPath("bspatch")
	if err != nil {
		t.Log("bspatch not installed, skip system compatibility check")
		return
	}
	dir := t.TempDir()
	oldPath, newPath, patchPath := filepath.Join(dir, "old"), filepath.Join(dir, "new"), filepath.Join(dir, "patch")
	if err := os.WriteFile(oldPath, oldBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(patchPath, patch, 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(tool, oldPath, newPath, patchPath).CombinedOutput(); err != nil {
		t.Fatalf("system bspatch failed: %v %s", err, output)
	}
	got, err := os.ReadFile(newPath)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("system bspatch output differs from target: %v", err)
	}
}

type fakeArtifactPatchStore struct {
	patches []domain.ArtifactPatch
}

func (s *fakeArtifactPatchStore) ListReadyArtifactPatches(_ context.Context, ids []string) ([]domain.ArtifactPatch, error) {
	patches := []domain.ArtifactPatch{}
	for _, patch := range s.patches {
		for _, id := range ids {
			if patch.TargetBuildID == id {
				patches = append(patches, patch)
			}
		}
	}
	return patches, nil
}

func (s *fakeArtifactPatchStore) GetArtifactPatch(_ context.Context, id string, filePath string, base string) (domain.ArtifactPatch, error) {
	for _, patch := range s.patches {
		if patch.TargetBuildID == id && patch.FilePath == filePath && patch.BaseSHA256 == base {
			return patch, nil
		}
	}
	return domain.ArtifactPatch{}, domain.ErrArtifactNotFound
}

// manifest 文件项带上目标 sha256 一致的补丁：没有公开地址时走下载接口加 patchBase，有公开地址时直接用对象地址；
// 下载接口带 patchBase 时读补丁对象。
func TestArtifactServiceManifestAttachesAndServesPatches(t *testing.T) {
	record := testArtifactBuildRecord(testArtifactBuildID, "module-home")
	record.StoragePublicBaseURL = ""
	base := strings.Repeat("a", 64)
	patchKey := record.ArtifactKey + "/_patches/android/index.bundle/" + base + ".bsdiff"
	store := &fakeArtifactPatchStore{patches: []domain.ArtifactPatch{
		{TargetBuildID: record.ID, FilePath: "android/index.bundle", BaseSHA256: base, TargetSHA256: "hash-new", Algorithm: "bsdiff", Status: "ready", ObjectKey: patchKey, SizeBytes: 42, SHA256: "patch-hash"},
		// 目标 sha256 和清单对不上的补丁不下发。
		{TargetBuildID: record.ID, FilePath: "android/index.bundle", BaseSHA256: strings.Repeat("b", 64), TargetSHA256: "stale", Algorithm: "bsdiff", Status: "ready", ObjectKey: "x"},
	}}
	manifestReader := &fakeServiceArtifactManifestReader{manifests: map[string]domain.ArtifactManifest{record.ID: {Files: []domain.ArtifactManifestFile{
		{Path: "android/index.bundle", ObjectKey: record.ArtifactKey + "/android/index.bundle", SizeBytes: 300 << 10, SHA256: "hash-new"},
	}}}}
	repository := &fakeArtifactRepository{downloadRecord: record, manifestSource: domain.ArtifactManifestSource{
		Application: domain.ArtifactApplication{ID: "app-seaooo", Name: "seaooo", Slug: "seaooo"},
		Environment: domain.ArtifactEnvironment{ID: "qa", Name: "QA"},
		Modules:     []domain.ArtifactModuleReleaseSource{{ID: "module-home", Name: "home", Kind: domain.ModuleKindCommon, ReleaseID: "r", ReleaseType: domain.ReleaseTypeFull, UpdateMode: domain.UpdateModeNextLaunch, BuildRecordID: record.ID, HasRuntimeRoute: true}},
	}}
	objectReader := &fakeArtifactObjectReader{object: domain.ArtifactObject{Body: io.NopCloser(strings.NewReader("patch"))}}
	service := NewArtifactService(repository, &fakeArtifactBuildRepository{records: map[string]domain.BuildRecord{record.ID: record}}, manifestReader, objectReader).WithPatches(store)

	manifest, err := service.GetApplicationManifest(context.Background(), domain.ArtifactManifestInput{
		ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0",
	})
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	patches := manifest.Modules[0].Files[0].Patches
	if len(patches) != 1 || patches[0].BaseSHA256 != base || patches[0].SizeBytes != 42 || patches[0].SHA256 != "patch-hash" ||
		!strings.HasSuffix(patches[0].URL, "/file?path=index.bundle&platform=android&patchBase="+base) {
		t.Fatalf("unexpected patches: %+v", patches)
	}

	object, err := service.DownloadArtifactFile(context.Background(), domain.ArtifactDownloadInput{
		ApplicationSlug: "seaooo", ModuleID: "module-home", Environment: "qa", BuildRecordID: record.ID,
		Platform: domain.PlatformAndroid, Path: "index.bundle", PatchBase: base,
	})
	if err != nil {
		t.Fatalf("download patch: %v", err)
	}
	object.Body.Close()
	if objectReader.lastObjectKey != patchKey || object.Name != "index.bundle.bsdiff" || object.ContentType != "application/octet-stream" {
		t.Fatalf("unexpected patch download: key=%q %+v", objectReader.lastObjectKey, object)
	}
	if _, err := service.DownloadArtifactFile(context.Background(), domain.ArtifactDownloadInput{
		ApplicationSlug: "seaooo", ModuleID: "module-home", Environment: "qa", BuildRecordID: record.ID,
		Platform: domain.PlatformAndroid, Path: "index.bundle", PatchBase: "not-a-sha",
	}); err != domain.ErrInvalidArtifactInput {
		t.Fatalf("expected invalid patchBase to be rejected, got %v", err)
	}

	// 配置了公开地址时补丁直接用对象存储地址。
	record.StoragePublicBaseURL = "https://cdn.example.com/assets"
	service = NewArtifactService(repository, &fakeArtifactBuildRepository{records: map[string]domain.BuildRecord{record.ID: record}}, manifestReader, objectReader).WithPatches(store)
	manifest, err = service.GetApplicationManifest(context.Background(), domain.ArtifactManifestInput{
		ApplicationSlug: "seaooo", Environment: "qa", Platform: domain.PlatformAndroid, RuntimeVersion: "1.0.0",
	})
	if err != nil || manifest.Modules[0].Files[0].Patches[0].URL != "https://cdn.example.com/assets/"+patchKey {
		t.Fatalf("expected public patch URL, got %+v %v", manifest.Modules[0].Files, err)
	}
}
