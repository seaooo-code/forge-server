package domain

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MinLocalPasswordLength = 12
	MaxLocalPasswordLength = 128
	MaxLocalUsernameLength = 64
)

var localUsernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)

// PlatformSetupInput 是首次初始化所需的租户和本地管理员信息。
type PlatformSetupInput struct {
	TenantID      string
	TenantName    string
	AdminUsername string
	AdminName     string
	AdminEmail    string
	AdminPassword string
}

// LocalAccountUpdateInput 是本地身份修改自身登录信息时提交的字段。
type LocalAccountUpdateInput struct {
	CurrentPassword string
	Username        string
	NewPassword     string
}

// NormalizeLocalUsername 让本地用户名大小写不敏感。
func NormalizeLocalUsername(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func IsValidLocalUsername(value string) bool {
	return localUsernamePattern.MatchString(NormalizeLocalUsername(value))
}

func IsValidLocalPassword(value string) bool {
	length := utf8.RuneCountInString(value)
	return length >= MinLocalPasswordLength && length <= MaxLocalPasswordLength
}
