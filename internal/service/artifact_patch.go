package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"forge-server/internal/domain"

	"github.com/gabstv/go-bsdiff/pkg/bsdiff"
	"github.com/gabstv/go-bsdiff/pkg/bspatch"
)

type ArtifactPatchRepository interface {
	ClaimArtifactPatchJob(ctx context.Context, owner string, lease time.Duration) (domain.ArtifactPatchJob, bool, error)
	FinishArtifactPatchJob(ctx context.Context, id int64, owner string, errMessage string) error
	ArtifactPatchKeys(ctx context.Context, targetBuildID string) (map[string]bool, error)
	InsertArtifactPatch(ctx context.Context, patch domain.ArtifactPatch) error
}

type ArtifactObjectWriter interface {
	PutArtifactObject(ctx context.Context, record domain.BuildRecord, objectKey string, body []byte, contentType string) error
}

// ArtifactPatchService 在 worker 里生成差分补丁，规则见 docs/client-protocol.md 第 6 节。
// 一个 worker 进程一次只处理一个任务，同一时间内存里最多有一对文件和它们的后缀数组。
type ArtifactPatchService struct {
	repository   ArtifactPatchRepository
	builds       ArtifactBuildRepository
	manifests    ArtifactManifestReader
	objects      ArtifactObjectReader
	writer       ArtifactObjectWriter
	logger       *slog.Logger
	owner        string
	pollInterval time.Duration
}

func NewArtifactPatchService(repository ArtifactPatchRepository, builds ArtifactBuildRepository, manifests ArtifactManifestReader, objects ArtifactObjectReader, writer ArtifactObjectWriter, logger *slog.Logger, owner string, pollInterval time.Duration) *ArtifactPatchService {
	return &ArtifactPatchService{
		repository: repository, builds: builds, manifests: manifests, objects: objects, writer: writer,
		logger: logger, owner: owner, pollInterval: pollInterval,
	}
}

// Run 循环领取并处理任务，直到 ctx 结束。处理到一半退出的任务在租约过期后由其他 worker 接管。
func (s *ArtifactPatchService) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if s.RunOnce(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(s.pollInterval):
		}
	}
}

// RunOnce 领取并处理一个任务，没有任务时返回 false。
func (s *ArtifactPatchService) RunOnce(ctx context.Context) bool {
	job, ok, err := s.repository.ClaimArtifactPatchJob(ctx, s.owner, domain.ArtifactPatchLeaseDuration)
	if err != nil {
		s.logger.ErrorContext(ctx, "claim artifact patch job failed", "error", err)
		return false
	}
	if !ok {
		return false
	}
	jobCtx, cancel := context.WithTimeout(ctx, domain.ArtifactPatchLeaseDuration)
	err = s.process(jobCtx, job)
	cancel()
	message := ""
	if err != nil {
		message = truncateRunes(err.Error(), 500)
		s.logger.WarnContext(ctx, "generate artifact patches failed", "job", job.ID, "target", job.TargetBuildID, "base", job.BaseBuildID, "attempt", job.Attempts, "error", err)
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finishCancel()
	if err := s.repository.FinishArtifactPatchJob(finishCtx, job.ID, s.owner, message); err != nil {
		s.logger.ErrorContext(ctx, "finish artifact patch job failed", "job", job.ID, "error", err)
	}
	return true
}

func (s *ArtifactPatchService) process(ctx context.Context, job domain.ArtifactPatchJob) error {
	target, err := s.builds.GetBuildRecord(ctx, job.TargetBuildID)
	if err != nil {
		return fmt.Errorf("load target build: %w", err)
	}
	base, err := s.builds.GetBuildRecord(ctx, job.BaseBuildID)
	if err != nil {
		return fmt.Errorf("load base build: %w", err)
	}
	if !hasArtifactManifest(target) || !hasArtifactManifest(base) {
		return nil
	}
	targetManifest, err := s.manifests.ReadArtifactManifest(ctx, target)
	if err != nil {
		return fmt.Errorf("read target manifest: %w", err)
	}
	baseManifest, err := s.manifests.ReadArtifactManifest(ctx, base)
	if err != nil {
		return fmt.Errorf("read base manifest: %w", err)
	}
	baseFiles := map[string]domain.ArtifactManifestFile{}
	for _, file := range baseManifest.Files {
		baseFiles[cleanArtifactRelativePath(file.Path)] = file
	}
	done, err := s.repository.ArtifactPatchKeys(ctx, target.ID)
	if err != nil {
		return err
	}
	for _, file := range targetManifest.Files {
		filePath := cleanArtifactRelativePath(file.Path)
		old, ok := baseFiles[filePath]
		if !ok || !isPatchCandidate(file) || !isPatchCandidate(old) || old.SHA256 == file.SHA256 || done[filePath+"\x00"+old.SHA256] {
			continue
		}
		if err := s.generate(ctx, target, base, filePath, old, file); err != nil {
			return fmt.Errorf("%s: %w", filePath, err)
		}
	}
	return nil
}

func (s *ArtifactPatchService) generate(ctx context.Context, target domain.BuildRecord, base domain.BuildRecord, filePath string, old domain.ArtifactManifestFile, file domain.ArtifactManifestFile) error {
	oldBytes, err := s.readVerified(ctx, base, old)
	if err != nil {
		return fmt.Errorf("read base file: %w", err)
	}
	newBytes, err := s.readVerified(ctx, target, file)
	if err != nil {
		return fmt.Errorf("read target file: %w", err)
	}
	patch, err := bsdiff.Bytes(oldBytes, newBytes)
	if err != nil {
		return fmt.Errorf("bsdiff: %w", err)
	}
	// 用 bspatch 合成一遍，确认补丁能还原出目标文件，坏补丁不下发。
	restored, err := bspatch.Bytes(oldBytes, patch)
	if err != nil || !bytes.Equal(restored, newBytes) {
		return fmt.Errorf("verify patch: restored file does not match target (err=%v)", err)
	}
	record := domain.ArtifactPatch{
		TargetBuildID: target.ID,
		FilePath:      filePath,
		BaseSHA256:    old.SHA256,
		TargetSHA256:  file.SHA256,
		Algorithm:     domain.ArtifactPatchAlgorithmBsdiff,
		Status:        domain.ArtifactPatchStatusSkipped,
		SizeBytes:     int64(len(patch)),
		SHA256:        sha256Hex(patch),
	}
	if float64(len(patch)) <= domain.ArtifactPatchMaxRatio*float64(len(newBytes)) {
		record.Status = domain.ArtifactPatchStatusReady
		record.ObjectKey = ArtifactPatchObjectKey(target, filePath, old.SHA256)
		if err := s.writer.PutArtifactObject(ctx, target, record.ObjectKey, patch, "application/octet-stream"); err != nil {
			return fmt.Errorf("upload patch: %w", err)
		}
	}
	return s.repository.InsertArtifactPatch(ctx, record)
}

// readVerified 读出清单里的一个文件并核对 sha256，存储里的文件被替换过时不基于它生成补丁。
func (s *ArtifactPatchService) readVerified(ctx context.Context, record domain.BuildRecord, file domain.ArtifactManifestFile) ([]byte, error) {
	object, err := s.objects.GetArtifactObject(ctx, record, ArtifactObjectKey(record, file))
	if err != nil {
		return nil, err
	}
	defer object.Body.Close()
	body, err := io.ReadAll(io.LimitReader(object.Body, domain.MaxArtifactPatchFileBytes+1))
	if err != nil {
		return nil, err
	}
	if sha256Hex(body) != file.SHA256 {
		return nil, fmt.Errorf("sha256 mismatch for %s", file.Path)
	}
	return body, nil
}

// ArtifactPatchObjectKey 是补丁在目标构建存储里的位置：{artifactKey}/_patches/{文件路径}/{基线 sha256}.bsdiff。
func ArtifactPatchObjectKey(target domain.BuildRecord, filePath string, baseSHA256 string) string {
	return strings.TrimRight(strings.TrimSpace(target.ArtifactKey), "/") + "/_patches/" + filePath + "/" + baseSHA256 + "." + domain.ArtifactPatchAlgorithmBsdiff
}

func hasArtifactManifest(record domain.BuildRecord) bool {
	return record.Status == domain.BuildStatusSucceeded && record.ManifestKey != ""
}

func isPatchCandidate(file domain.ArtifactManifestFile) bool {
	return file.SHA256 != "" && file.SizeBytes >= domain.MinArtifactPatchFileBytes && file.SizeBytes <= domain.MaxArtifactPatchFileBytes
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
