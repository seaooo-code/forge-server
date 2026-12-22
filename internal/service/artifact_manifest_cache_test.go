package service

import (
	"context"
	"errors"
	"testing"

	"forge-server/internal/domain"
)

type countingManifestReader struct {
	calls int
	err   error
}

func (r *countingManifestReader) ReadArtifactManifest(_ context.Context, record domain.BuildRecord) (domain.ArtifactManifest, error) {
	r.calls++
	if r.err != nil {
		return domain.ArtifactManifest{}, r.err
	}
	return domain.ArtifactManifest{ArtifactKey: record.ID}, nil
}

func succeededRecord(id string) domain.BuildRecord {
	return domain.BuildRecord{ID: id, ManifestKey: "rn-bundles/" + id + "/manifest.json", Status: domain.BuildStatusSucceeded}
}

func TestCachedArtifactManifestReaderCachesSucceededBuilds(t *testing.T) {
	inner := &countingManifestReader{}
	reader := NewCachedArtifactManifestReader(inner, 2)
	ctx := context.Background()

	for range 3 {
		manifest, err := reader.ReadArtifactManifest(ctx, succeededRecord("b1"))
		if err != nil || manifest.ArtifactKey != "b1" {
			t.Fatalf("read: %+v %v", manifest, err)
		}
	}
	if inner.calls != 1 {
		t.Fatalf("expected one storage read for repeated reads, got %d", inner.calls)
	}

	// 没成功的构建每次都读，不进缓存。
	running := domain.BuildRecord{ID: "b2", ManifestKey: "k", Status: domain.BuildStatusRunning}
	_, _ = reader.ReadArtifactManifest(ctx, running)
	_, _ = reader.ReadArtifactManifest(ctx, running)
	if inner.calls != 3 {
		t.Fatalf("expected unfinished builds to bypass the cache, got %d calls", inner.calls)
	}
}

func TestCachedArtifactManifestReaderEvictsLeastRecentlyUsed(t *testing.T) {
	inner := &countingManifestReader{}
	reader := NewCachedArtifactManifestReader(inner, 2)
	ctx := context.Background()

	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("a"))
	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("b"))
	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("a")) // a 变成最近使用
	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("c")) // 淘汰 b
	if inner.calls != 3 {
		t.Fatalf("expected 3 storage reads so far, got %d", inner.calls)
	}
	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("a"))
	if inner.calls != 3 {
		t.Fatalf("expected a to stay cached, got %d calls", inner.calls)
	}
	_, _ = reader.ReadArtifactManifest(ctx, succeededRecord("b"))
	if inner.calls != 4 {
		t.Fatalf("expected b to be evicted and read again, got %d calls", inner.calls)
	}
}

func TestCachedArtifactManifestReaderDoesNotCacheErrors(t *testing.T) {
	inner := &countingManifestReader{err: errors.New("storage down")}
	reader := NewCachedArtifactManifestReader(inner, 2)
	ctx := context.Background()
	if _, err := reader.ReadArtifactManifest(ctx, succeededRecord("a")); err == nil {
		t.Fatal("expected the storage error")
	}
	inner.err = nil
	if manifest, err := reader.ReadArtifactManifest(ctx, succeededRecord("a")); err != nil || manifest.ArtifactKey != "a" {
		t.Fatalf("expected a retry after an error to succeed, got %+v %v", manifest, err)
	}
	if inner.calls != 2 {
		t.Fatalf("expected the failed read not to be cached, got %d calls", inner.calls)
	}
}
