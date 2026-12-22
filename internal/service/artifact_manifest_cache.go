package service

import (
	"container/list"
	"context"
	"sync"

	"forge-server/internal/domain"
)

// DefaultArtifactManifestCacheSize 是进程内缓存的产物清单条数上限。单份清单通常几十到几百 KB，
// 512 条约占几十 MB；超过上限时淘汰最久没用到的。
const DefaultArtifactManifestCacheSize = 512

// CachedArtifactManifestReader 在进程内缓存已成功构建的产物清单。
//
// 构建成功后清单内容不再变化（产物按构建 ID 分目录，没有覆盖写入），所以按构建 ID 和清单 key 缓存，
// 不需要失效逻辑。拉包和下载都要读清单，缓存后省掉每次对对象存储的往返（staging 实测每份约 30 ms）。
// 没有成功的构建不缓存，避免读到构建过程中的中间状态。
type CachedArtifactManifestReader struct {
	inner   ArtifactManifestReader
	limit   int
	mu      sync.Mutex
	order   *list.List
	entries map[string]*list.Element
}

type cachedArtifactManifest struct {
	key      string
	manifest domain.ArtifactManifest
}

func NewCachedArtifactManifestReader(inner ArtifactManifestReader, limit int) *CachedArtifactManifestReader {
	if limit <= 0 {
		limit = DefaultArtifactManifestCacheSize
	}
	return &CachedArtifactManifestReader{
		inner:   inner,
		limit:   limit,
		order:   list.New(),
		entries: map[string]*list.Element{},
	}
}

func (r *CachedArtifactManifestReader) ReadArtifactManifest(ctx context.Context, record domain.BuildRecord) (domain.ArtifactManifest, error) {
	if record.Status != domain.BuildStatusSucceeded || record.ID == "" || record.ManifestKey == "" {
		return r.inner.ReadArtifactManifest(ctx, record)
	}
	key := record.ID + "\x00" + record.ManifestKey

	r.mu.Lock()
	if element, ok := r.entries[key]; ok {
		r.order.MoveToFront(element)
		manifest := element.Value.(cachedArtifactManifest).manifest
		r.mu.Unlock()
		return manifest, nil
	}
	r.mu.Unlock()

	manifest, err := r.inner.ReadArtifactManifest(ctx, record)
	if err != nil {
		return domain.ArtifactManifest{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if element, ok := r.entries[key]; ok {
		// 并发请求同时没命中时，以先写入的为准。
		r.order.MoveToFront(element)
		return element.Value.(cachedArtifactManifest).manifest, nil
	}
	r.entries[key] = r.order.PushFront(cachedArtifactManifest{key: key, manifest: manifest})
	for r.order.Len() > r.limit {
		oldest := r.order.Back()
		r.order.Remove(oldest)
		delete(r.entries, oldest.Value.(cachedArtifactManifest).key)
	}
	return manifest, nil
}
