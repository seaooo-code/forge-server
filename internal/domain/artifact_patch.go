package domain

import "time"

// 差分补丁，规则见 docs/client-protocol.md 第 6 节。

// ArtifactPatchAlgorithmBsdiff 是补丁格式：标准 BSDIFF40（bzip2 压缩），客户端可以直接用 bspatch 的 C 实现。
const ArtifactPatchAlgorithmBsdiff = "bsdiff"

const (
	// MinArtifactPatchFileBytes 以下的文件不生成补丁，完整下载已经足够快。
	MinArtifactPatchFileBytes = 128 << 10
	// MaxArtifactPatchFileBytes 以上的文件不生成补丁：bsdiff 的后缀数组约占文件大小 16 倍内存。
	MaxArtifactPatchFileBytes = 16 << 20
	// ArtifactPatchMaxRatio：补丁超过目标文件这个比例时不下发，省下的流量不值得客户端多一步合成。
	ArtifactPatchMaxRatio = 0.5
	// ArtifactPatchBaseBuilds 是每次发布最多为多少个此前发布过的构建生成补丁。
	ArtifactPatchBaseBuilds = 3
	// ArtifactPatchMaxAttempts 是一个任务最多尝试几次，之后标记失败，客户端照常下载完整文件。
	ArtifactPatchMaxAttempts = 3
	// ArtifactPatchLeaseDuration 是 worker 领取任务后的租约，超时未完成由其他 worker 接管。
	ArtifactPatchLeaseDuration = 15 * time.Minute
)

const (
	ArtifactPatchStatusReady   = "ready"
	ArtifactPatchStatusSkipped = "skipped"
)

// ArtifactPatchJob 是一个「目标构建 × 基线构建」的补丁生成任务。
type ArtifactPatchJob struct {
	ID            int64
	TargetBuildID string
	BaseBuildID   string
	Attempts      int
}

// ArtifactPatch 是目标构建里一个文件相对某个基线文件的补丁。FilePath 是构建清单里带平台前缀的完整路径。
type ArtifactPatch struct {
	TargetBuildID string
	FilePath      string
	BaseSHA256    string
	TargetSHA256  string
	Algorithm     string
	Status        string
	ObjectKey     string
	SizeBytes     int64
	SHA256        string
}

// ArtifactFilePatch 是 manifest 文件项里下发给客户端的一个补丁。
type ArtifactFilePatch struct {
	BaseSHA256 string
	URL        string
	SizeBytes  int64
	SHA256     string
	Algorithm  string
}
