package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"forge-server/internal/domain"
)

// 发布时为新构建排队：基线是最近 3 次发布用过的其他构建。领取、租约接管、失败重试到上限、只有租约持有人能写回。
func TestIntegrationArtifactPatchJobs(t *testing.T) {
	f := newChannelFixture(t)
	ctx := integrationCtx()
	builds := make([]string, 5)
	for i := range builds {
		builds[i], _ = f.build(t, f.feature, "main", "rt-1")
		f.mustRelease(t, builds[i], "", 0)
	}
	target := builds[4]
	rows, err := f.pool.Query(ctx, `select base_build_id::text from artifact_patch_jobs where target_build_id = $1`, target)
	if err != nil {
		t.Fatalf("query jobs: %v", err)
	}
	bases := map[string]bool{}
	for rows.Next() {
		var base string
		if err := rows.Scan(&base); err != nil {
			t.Fatalf("scan job: %v", err)
		}
		bases[base] = true
	}
	rows.Close()
	if len(bases) != 3 || !bases[builds[3]] || !bases[builds[2]] || !bases[builds[1]] {
		t.Fatalf("expected the 3 most recently released other builds as bases, got %v", bases)
	}

	// 库里可能留着其他测试排的任务，把这次的任务排到最前面。
	if _, err := f.pool.Exec(ctx, `update artifact_patch_jobs set created_at = '2000-01-01' where target_build_id = $1`, target); err != nil {
		t.Fatalf("reorder jobs: %v", err)
	}
	repository := NewArtifactPatchRepository(f.pool)
	claim := func(owner string) domain.ArtifactPatchJob {
		t.Helper()
		job, ok, err := repository.ClaimArtifactPatchJob(ctx, owner, time.Minute)
		if err != nil || !ok || job.TargetBuildID != target {
			t.Fatalf("claim: %+v ok=%v err=%v", job, ok, err)
		}
		return job
	}
	status := func(id int64) (string, int) {
		t.Helper()
		var value string
		var attempts int
		if err := f.pool.QueryRow(ctx, `select status, attempts from artifact_patch_jobs where id = $1`, id).Scan(&value, &attempts); err != nil {
			t.Fatalf("query job status: %v", err)
		}
		return value, attempts
	}

	first := claim("w1")
	second := claim("w2")
	if first.ID == second.ID {
		t.Fatal("two workers must not claim the same job")
	}
	if err := repository.FinishArtifactPatchJob(ctx, first.ID, "w2", ""); err != nil {
		t.Fatalf("finish by other owner: %v", err)
	}
	if got, _ := status(first.ID); got != "running" {
		t.Fatalf("only the lease owner may finish a job, got %s", got)
	}
	// 失败的任务放回队列，第 3 次失败后标记 failed。
	for attempt := 1; attempt <= domain.ArtifactPatchMaxAttempts; attempt++ {
		if attempt > 1 {
			if job := claim("w1"); job.ID != first.ID || job.Attempts != attempt {
				t.Fatalf("expected retry of job %d attempt %d, got %+v", first.ID, attempt, job)
			}
		}
		if err := repository.FinishArtifactPatchJob(ctx, first.ID, "w1", "boom"); err != nil {
			t.Fatalf("finish with error: %v", err)
		}
	}
	if got, attempts := status(first.ID); got != "failed" || attempts != domain.ArtifactPatchMaxAttempts {
		t.Fatalf("expected failed after %d attempts, got %s %d", domain.ArtifactPatchMaxAttempts, got, attempts)
	}
	third := claim("w1")
	if err := repository.FinishArtifactPatchJob(ctx, third.ID, "w1", ""); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if got, _ := status(third.ID); got != "done" {
		t.Fatalf("expected done, got %s", got)
	}
	// 租约过期的任务可以被其他 worker 接管。
	if _, err := f.pool.Exec(ctx, `update artifact_patch_jobs set lease_expires_at = now() - interval '1 second' where id = $1`, second.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	if job := claim("w3"); job.ID != second.ID || job.Attempts != 2 {
		t.Fatalf("expected takeover of expired job %d, got %+v", second.ID, job)
	}
}

// 补丁记录：重复写入不覆盖，列表和单条读取只返回 ready 的补丁。
func TestIntegrationArtifactPatches(t *testing.T) {
	f := newChannelFixture(t)
	ctx := context.Background()
	target, _ := f.build(t, f.feature, "main", "rt-1")
	repository := NewArtifactPatchRepository(f.pool)
	ready := domain.ArtifactPatch{TargetBuildID: target, FilePath: "android/index.bundle", BaseSHA256: "base-1", TargetSHA256: "t", Algorithm: "bsdiff",
		Status: domain.ArtifactPatchStatusReady, ObjectKey: "k1", SizeBytes: 10, SHA256: "p1"}
	skipped := ready
	skipped.BaseSHA256, skipped.Status, skipped.ObjectKey = "base-2", domain.ArtifactPatchStatusSkipped, ""
	for _, patch := range []domain.ArtifactPatch{ready, skipped} {
		if err := repository.InsertArtifactPatch(ctx, patch); err != nil {
			t.Fatalf("insert patch: %v", err)
		}
	}
	duplicate := ready
	duplicate.ObjectKey = "other"
	if err := repository.InsertArtifactPatch(ctx, duplicate); err != nil {
		t.Fatalf("insert duplicate: %v", err)
	}

	keys, err := repository.ArtifactPatchKeys(ctx, target)
	if err != nil || len(keys) != 2 || !keys["android/index.bundle\x00base-2"] {
		t.Fatalf("expected both patch keys, got %v %v", keys, err)
	}
	patches, err := repository.ListReadyArtifactPatches(ctx, []string{target})
	if err != nil || len(patches) != 1 || patches[0] != ready {
		t.Fatalf("expected only the ready patch, got %+v %v", patches, err)
	}
	if got, err := repository.GetArtifactPatch(ctx, target, "android/index.bundle", "base-1"); err != nil || got.ObjectKey != "k1" {
		t.Fatalf("get ready patch: %+v %v", got, err)
	}
	if _, err := repository.GetArtifactPatch(ctx, target, "android/index.bundle", "base-2"); !errors.Is(err, domain.ErrArtifactNotFound) {
		t.Fatalf("skipped patch must not be served, got %v", err)
	}
}
