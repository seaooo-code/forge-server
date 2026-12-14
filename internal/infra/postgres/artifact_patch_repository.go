package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"forge-server/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ArtifactPatchRepository 读写差分补丁任务和补丁，规则见 docs/client-protocol.md 第 6 节。
// 任务由 worker 跨租户领取，查询不按租户过滤；manifest 查询只按已经过租户校验的构建 ID 读。
type ArtifactPatchRepository struct {
	pool *pgxpool.Pool
}

func NewArtifactPatchRepository(pool *pgxpool.Pool) *ArtifactPatchRepository {
	return &ArtifactPatchRepository{pool: pool}
}

// enqueueArtifactPatchJobs 在发布事务里为新构建排队：基线是同一模块、环境、运行时版本下最近几次发布用过的其他构建。
func enqueueArtifactPatchJobs(ctx context.Context, tx pgx.Tx, releaseID string, targetBuildID string, moduleID string, environmentID string, runtimeVersion string) error {
	if _, err := tx.Exec(ctx, `
		insert into artifact_patch_jobs (target_build_id, base_build_id)
		select $2::uuid, base.build_record_id
		from (
			select rr.build_record_id, max(rr.created_at) as last_released_at
			from release_records rr
			join build_records b on b.id = rr.build_record_id
			where rr.module_id = $3
				and rr.environment_id = $4
				and b.runtime_version = $5
				and rr.build_record_id <> $2::uuid
				and rr.id <> $1::uuid
			group by rr.build_record_id
			order by last_released_at desc
			limit $6
		) base
		on conflict (target_build_id, base_build_id) do nothing
	`, releaseID, targetBuildID, moduleID, environmentID, runtimeVersion, domain.ArtifactPatchBaseBuilds); err != nil {
		return fmt.Errorf("enqueue artifact patch jobs: %w", err)
	}
	return nil
}

// ClaimArtifactPatchJob 领取最早的待处理任务，或租约已过期的进行中任务。没有任务时 ok 为 false。
func (r *ArtifactPatchRepository) ClaimArtifactPatchJob(ctx context.Context, owner string, lease time.Duration) (domain.ArtifactPatchJob, bool, error) {
	var job domain.ArtifactPatchJob
	err := r.pool.QueryRow(ctx, `
		update artifact_patch_jobs
		set status = 'running', lease_owner = $1, lease_expires_at = now() + make_interval(secs => $2),
			attempts = attempts + 1, updated_at = now()
		where id = (
			select id from artifact_patch_jobs
			where status = 'pending' or (status = 'running' and lease_expires_at < now())
			order by created_at, id
			limit 1
			for update skip locked
		)
		returning id, target_build_id::text, base_build_id::text, attempts
	`, owner, lease.Seconds()).Scan(&job.ID, &job.TargetBuildID, &job.BaseBuildID, &job.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ArtifactPatchJob{}, false, nil
	}
	if err != nil {
		return domain.ArtifactPatchJob{}, false, fmt.Errorf("claim artifact patch job: %w", err)
	}
	return job, true, nil
}

// FinishArtifactPatchJob 写回任务结果：errMessage 为空表示完成；否则次数用完标记失败，没用完放回队列。
// 只有租约持有人能写回，租约被接管后的写回不生效。
func (r *ArtifactPatchRepository) FinishArtifactPatchJob(ctx context.Context, id int64, owner string, errMessage string) error {
	if _, err := r.pool.Exec(ctx, `
		update artifact_patch_jobs
		set status = case
				when $3 = '' then 'done'
				when attempts >= $4 then 'failed'
				else 'pending'
			end,
			error = $3, lease_owner = '', lease_expires_at = null, updated_at = now()
		where id = $1 and lease_owner = $2 and status = 'running'
	`, id, owner, errMessage, domain.ArtifactPatchMaxAttempts); err != nil {
		return fmt.Errorf("finish artifact patch job: %w", err)
	}
	return nil
}

// ArtifactPatchKeys 返回目标构建已经生成过（含不划算跳过）的「文件路径 + 基线 sha256」。
func (r *ArtifactPatchRepository) ArtifactPatchKeys(ctx context.Context, targetBuildID string) (map[string]bool, error) {
	rows, err := r.pool.Query(ctx, `select file_path, base_sha256 from artifact_patches where target_build_id = $1`, targetBuildID)
	if err != nil {
		return nil, fmt.Errorf("query artifact patch keys: %w", err)
	}
	defer rows.Close()
	keys := map[string]bool{}
	for rows.Next() {
		var filePath, baseSHA256 string
		if err := rows.Scan(&filePath, &baseSHA256); err != nil {
			return nil, fmt.Errorf("scan artifact patch key: %w", err)
		}
		keys[filePath+"\x00"+baseSHA256] = true
	}
	return keys, rows.Err()
}

func (r *ArtifactPatchRepository) InsertArtifactPatch(ctx context.Context, patch domain.ArtifactPatch) error {
	if _, err := r.pool.Exec(ctx, `
		insert into artifact_patches (target_build_id, file_path, base_sha256, target_sha256, algorithm, status, object_key, size_bytes, sha256)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		on conflict (target_build_id, file_path, base_sha256) do nothing
	`, patch.TargetBuildID, patch.FilePath, patch.BaseSHA256, patch.TargetSHA256, patch.Algorithm, patch.Status, patch.ObjectKey, patch.SizeBytes, patch.SHA256); err != nil {
		return fmt.Errorf("insert artifact patch: %w", err)
	}
	return nil
}

// ListReadyArtifactPatches 返回这些目标构建的可用补丁。
func (r *ArtifactPatchRepository) ListReadyArtifactPatches(ctx context.Context, targetBuildIDs []string) ([]domain.ArtifactPatch, error) {
	if len(targetBuildIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, artifactPatchSelectSQL+`
		where target_build_id = any($1::uuid[]) and status = 'ready'
		order by target_build_id, file_path, created_at desc
	`, targetBuildIDs)
	if err != nil {
		return nil, fmt.Errorf("query artifact patches: %w", err)
	}
	defer rows.Close()
	patches := []domain.ArtifactPatch{}
	for rows.Next() {
		patch, err := scanArtifactPatch(rows)
		if err != nil {
			return nil, err
		}
		patches = append(patches, patch)
	}
	return patches, rows.Err()
}

// GetArtifactPatch 读一个可用补丁，不存在或不可用时返回 ErrArtifactNotFound。
func (r *ArtifactPatchRepository) GetArtifactPatch(ctx context.Context, targetBuildID string, filePath string, baseSHA256 string) (domain.ArtifactPatch, error) {
	patch, err := scanArtifactPatch(r.pool.QueryRow(ctx, artifactPatchSelectSQL+`
		where target_build_id = $1 and file_path = $2 and base_sha256 = $3 and status = 'ready'
	`, targetBuildID, filePath, baseSHA256))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ArtifactPatch{}, domain.ErrArtifactNotFound
	}
	return patch, err
}

const artifactPatchSelectSQL = `
	select target_build_id::text, file_path, base_sha256, target_sha256, algorithm, status, object_key, size_bytes, sha256
	from artifact_patches
`

func scanArtifactPatch(row pgx.Row) (domain.ArtifactPatch, error) {
	var patch domain.ArtifactPatch
	if err := row.Scan(&patch.TargetBuildID, &patch.FilePath, &patch.BaseSHA256, &patch.TargetSHA256, &patch.Algorithm,
		&patch.Status, &patch.ObjectKey, &patch.SizeBytes, &patch.SHA256); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ArtifactPatch{}, err
		}
		return domain.ArtifactPatch{}, fmt.Errorf("scan artifact patch: %w", err)
	}
	return patch, nil
}
