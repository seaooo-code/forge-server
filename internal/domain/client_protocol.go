package domain

import (
	"strings"
	"unicode"
)

// 客户端协议 v1，规则见 docs/client-protocol.md。

// ClientProtocolVersion 是 manifest 响应里的 protocolVersion。只在出现客户端必须理解才能正确使用的变化时加一；
// 新增字段不加版本，客户端按协议约定忽略不认识的字段。
const ClientProtocolVersion = 1

// UpdateMode 是客户端拿到新包后的生效方式。
type UpdateMode string

const (
	// UpdateModeNextLaunch：后台下载，下次冷启动生效，当前会话不受影响。
	UpdateModeNextLaunch UpdateMode = "next_launch"
	// UpdateModeImmediate：下载校验完成后立即重新加载 RN，用于提测和紧急修复。
	UpdateModeImmediate UpdateMode = "immediate"
)

func IsValidUpdateMode(mode UpdateMode) bool {
	return mode == UpdateModeNextLaunch || mode == UpdateModeImmediate
}

// 客户端上下文字段的长度上限。
const (
	MaxClientUserIDLength     = 128
	MaxClientDeviceIDLength   = 128
	MaxClientAppVersionLength = 64
	MaxClientOSVersionLength  = 64
)

// ClientContext 是 manifest 请求和启动上报共同携带的客户端信息。
type ClientContext struct {
	// UserID 是登录账号，用于匹配提测单成员和比例灰度分桶，未登录时为空。
	UserID string
	// DeviceID 是客户端安装时生成并持久化的随机 ID，没有 UserID 时用它做比例灰度分桶和用户去重。
	DeviceID   string
	AppVersion string
	OSVersion  string
}

// Normalize 去掉首尾空白，任一字段超长或含控制字符时返回 false。
func (c ClientContext) Normalize() (ClientContext, bool) {
	normalized := ClientContext{
		UserID:     strings.TrimSpace(c.UserID),
		DeviceID:   strings.TrimSpace(c.DeviceID),
		AppVersion: strings.TrimSpace(c.AppVersion),
		OSVersion:  strings.TrimSpace(c.OSVersion),
	}
	for _, field := range []struct {
		value string
		max   int
	}{
		{normalized.UserID, MaxClientUserIDLength},
		{normalized.DeviceID, MaxClientDeviceIDLength},
		{normalized.AppVersion, MaxClientAppVersionLength},
		{normalized.OSVersion, MaxClientOSVersionLength},
	} {
		if len(field.value) > field.max || strings.IndexFunc(field.value, unicode.IsControl) >= 0 {
			return ClientContext{}, false
		}
	}
	return normalized, true
}

// SubjectKey 是比例灰度分桶和健康统计去重用的标识：有 UserID 用 UserID，否则用 DeviceID，都没有时为空。
// DeviceID 加前缀，避免和某个 UserID 恰好相同。
func (c ClientContext) SubjectKey() string {
	if c.UserID != "" {
		return c.UserID
	}
	if c.DeviceID != "" {
		return "device:" + c.DeviceID
	}
	return ""
}
