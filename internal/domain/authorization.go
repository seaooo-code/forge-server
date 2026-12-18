package domain

import (
	"errors"
	"slices"
	"time"
)

// 权限与角色的规则见 docs/permissions.md。

var (
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound 表示鉴权时资源不存在，或者属于其他租户。
	ErrNotFound = errors.New("not found")
)

// Permission 是最小授权单位。权限清单由代码定义，界面只能把权限组合成角色。
type Permission string

const (
	// 租户权限，只能放进租户级角色。
	PermissionApplicationCreate  Permission = "application:create"
	PermissionEnvironmentManage  Permission = "environment:manage"
	PermissionStorageManage      Permission = "storage:manage"
	PermissionCodeSourceManage   Permission = "code_source:manage"
	PermissionBuildAdapterManage Permission = "build_adapter:manage"
	PermissionAccessTokenManage  Permission = "access_token:manage"
	PermissionAuditView          Permission = "audit:view"
	PermissionRoleManage         Permission = "role:manage"

	// 应用权限，两种角色都能放；放在租户级角色里时对租户内所有应用生效。
	PermissionApplicationUpdate       Permission = "application:update"
	PermissionApplicationStatus       Permission = "application:status"
	PermissionApplicationDelete       Permission = "application:delete"
	PermissionApplicationMemberManage Permission = "application:member:manage"
	PermissionModuleCreate            Permission = "module:create"
	PermissionModuleUpdate            Permission = "module:update"
	PermissionModuleDelete            Permission = "module:delete"
	PermissionBuildCreate             Permission = "build:create"
	PermissionReleaseCreate           Permission = "release:create"
	PermissionReleaseRollback         Permission = "release:rollback"
	// PermissionReleaseProtected 表示可以在受保护环境执行发布、回滚，必须和对应权限同时具备。
	PermissionReleaseProtected Permission = "release:protected"
	PermissionTestPlanManage   Permission = "test_plan:manage"

	// PermissionTenantManage 是平台权限，只有 SuperAdmin 具备，不出现在任何角色里：租户配置决定谁能登录平台。
	PermissionTenantManage Permission = "tenant:manage"

	// 以下两个是派生检查，不是独立权限：具备对应的 manage 权限，或在任一应用能新建、编辑模块即可。
	PermissionCodeSourceUse   Permission = "code_source:use"
	PermissionBuildAdapterUse Permission = "build_adapter:use"
)

// RoleScope 是角色的生效范围。
type RoleScope string

const (
	RoleScopeTenant      RoleScope = "tenant"
	RoleScopeApplication RoleScope = "application"
)

func IsValidRoleScope(scope RoleScope) bool {
	return scope == RoleScopeTenant || scope == RoleScopeApplication
}

// PermissionInfo 是权限清单里的一项，Scope 表示它是租户权限还是应用权限。
type PermissionInfo struct {
	Key         Permission
	Scope       RoleScope
	Group       string
	Name        string
	Description string
}

// PermissionCatalog 是全部可以放进角色的权限，顺序即界面展示顺序。
var PermissionCatalog = []PermissionInfo{
	{PermissionApplicationCreate, RoleScopeTenant, "平台", "新建应用", "在租户内新建应用"},
	{PermissionEnvironmentManage, RoleScopeTenant, "平台", "管理环境", "新增、编辑环境，包括受保护环境标记"},
	{PermissionStorageManage, RoleScopeTenant, "平台", "管理存储", "管理存储配置"},
	{PermissionCodeSourceManage, RoleScopeTenant, "平台", "管理代码源", "管理代码源连接和 GitHub App"},
	{PermissionBuildAdapterManage, RoleScopeTenant, "平台", "管理构建适配器", "新增、编辑、停用构建适配器"},
	{PermissionAccessTokenManage, RoleScopeTenant, "平台", "管理访问令牌", "管理制品访问令牌"},
	{PermissionAuditView, RoleScopeTenant, "平台", "查看审计日志", "查看当前租户的审计日志"},
	{PermissionRoleManage, RoleScopeTenant, "平台", "管理角色", "管理自定义角色，授予、收回租户级角色，审批租户级角色申请"},
	{PermissionApplicationUpdate, RoleScopeApplication, "应用", "编辑应用", "编辑应用、发布渠道、通知通道、签名和发布健康策略"},
	{PermissionApplicationStatus, RoleScopeApplication, "应用", "启停应用", "启用、停用应用"},
	{PermissionApplicationDelete, RoleScopeApplication, "应用", "删除应用", "删除应用"},
	{PermissionApplicationMemberManage, RoleScopeApplication, "应用", "管理成员", "授予、收回应用级角色，审批该应用的角色申请"},
	{PermissionModuleCreate, RoleScopeApplication, "模块", "新建模块", "在应用下新建模块"},
	{PermissionModuleUpdate, RoleScopeApplication, "模块", "编辑模块", "编辑模块和构建变量"},
	{PermissionModuleDelete, RoleScopeApplication, "模块", "删除模块", "删除模块"},
	{PermissionBuildCreate, RoleScopeApplication, "构建", "构建", "发起、取消、重试构建"},
	{PermissionReleaseCreate, RoleScopeApplication, "发布", "发布", "发布、调整灰度比例、暂停或推进放量"},
	{PermissionReleaseRollback, RoleScopeApplication, "发布", "停用与回滚", "停用发布、回滚"},
	{PermissionReleaseProtected, RoleScopeApplication, "发布", "受保护环境", "在受保护环境执行发布、停用与回滚，需要同时具备对应权限"},
	{PermissionTestPlanManage, RoleScopeApplication, "提测", "管理提测单", "新建、编辑、关闭提测单，管理条目和成员"},
}

// PermissionScope 返回权限所属范围；不在清单里的权限返回 false。
func PermissionScope(permission Permission) (RoleScope, bool) {
	for _, info := range PermissionCatalog {
		if info.Key == permission {
			return info.Scope, true
		}
	}
	return "", false
}

// AllPermissions 返回清单里的全部权限，SuperAdmin 的会话使用。
func AllPermissions() []Permission {
	permissions := make([]Permission, 0, len(PermissionCatalog)+1)
	for _, info := range PermissionCatalog {
		permissions = append(permissions, info.Key)
	}
	return append(permissions, PermissionTenantManage)
}

// 内置角色的键。自定义角色的键是 custom_roles.id（role- 前缀），不会和这些冲突。
const (
	RoleTenantAdmin  = "TenantAdmin"
	RoleReleaseAdmin = "ReleaseAdmin"
	RoleAuditor      = "Auditor"
	RoleOwner        = "Owner"
	RoleDeveloper    = "Developer"
	RoleQA           = "QA"
	RoleRelease      = "Release"
)

// Role 是一个角色。内置角色的权限由代码定义，跟随版本更新。
type Role struct {
	Key          string
	Name         string
	Description  string
	Scope        RoleScope
	Builtin      bool
	Permissions  []Permission
	BindingCount int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func permissionsOfScope(scope RoleScope, except ...Permission) []Permission {
	permissions := []Permission{}
	for _, info := range PermissionCatalog {
		if info.Scope == scope && !slices.Contains(except, info.Key) {
			permissions = append(permissions, info.Key)
		}
	}
	return permissions
}

var developerPermissions = []Permission{PermissionBuildCreate, PermissionTestPlanManage, PermissionReleaseCreate, PermissionReleaseRollback}

// BuiltinRoles 是内置角色，顺序即界面展示顺序。
var BuiltinRoles = []Role{
	{
		Key: RoleTenantAdmin, Name: "租户管理员", Scope: RoleScopeTenant, Builtin: true,
		Description: "管理租户的平台配置、应用和成员；默认没有发布权限",
		Permissions: append(permissionsOfScope(RoleScopeTenant),
			permissionsOfScope(RoleScopeApplication, PermissionReleaseCreate, PermissionReleaseRollback, PermissionReleaseProtected)...),
	},
	{
		Key: RoleReleaseAdmin, Name: "发布管理员", Scope: RoleScopeTenant, Builtin: true,
		Description: "在所有应用、所有环境构建和发布",
		Permissions: []Permission{PermissionBuildCreate, PermissionReleaseCreate, PermissionReleaseRollback, PermissionReleaseProtected},
	},
	{
		Key: RoleAuditor, Name: "审计员", Scope: RoleScopeTenant, Builtin: true,
		Description: "只能查看审计日志",
		Permissions: []Permission{PermissionAuditView},
	},
	{
		Key: RoleOwner, Name: "负责人", Scope: RoleScopeApplication, Builtin: true,
		Description: "管理应用的配置、成员、模块，在所有环境构建和发布",
		Permissions: permissionsOfScope(RoleScopeApplication, PermissionApplicationDelete),
	},
	{
		Key: RoleDeveloper, Name: "开发", Scope: RoleScopeApplication, Builtin: true,
		Description: "构建、管理提测单，在非受保护环境发布",
		Permissions: developerPermissions,
	},
	{
		Key: RoleQA, Name: "测试", Scope: RoleScopeApplication, Builtin: true,
		Description: "构建、管理提测单，在非受保护环境发布",
		Permissions: developerPermissions,
	},
	{
		Key: RoleRelease, Name: "发布", Scope: RoleScopeApplication, Builtin: true,
		Description: "在所有环境发布、停用和回滚",
		Permissions: []Permission{PermissionReleaseCreate, PermissionReleaseRollback, PermissionReleaseProtected},
	},
}

// BuiltinRole 按键查找内置角色。
func BuiltinRole(key string) (Role, bool) {
	for _, role := range BuiltinRoles {
		if role.Key == key {
			return role, true
		}
	}
	return Role{}, false
}

var (
	ErrRoleNotFound = errors.New("role not found")
	// ErrInvalidRoleInput 表示角色名称、范围或权限不合法，例如应用级角色里放了租户权限。
	ErrInvalidRoleInput = errors.New("invalid role input")
	// ErrRoleNameConflict 表示租户内已有同名角色。
	ErrRoleNameConflict = errors.New("role name conflict")
	// ErrRoleInUse 表示自定义角色还有授权或待审批申请，不能删除。
	ErrRoleInUse = errors.New("role in use")
	// ErrBuiltinRoleReadOnly 表示试图编辑或删除内置角色。
	ErrBuiltinRoleReadOnly = errors.New("builtin role is read only")
)

const (
	MaxRoleNameLength        = 32
	MaxRoleDescriptionLength = 200
	// MaxRoleGrantDays 是授权和申请可选的最长天数，0 表示永久。
	MaxRoleGrantDays = 365
	// MaxRoleRequestReasonLength 是申请理由和审批意见的最大长度。
	MaxRoleRequestReasonLength = 500
)

// RoleInput 是新建或编辑自定义角色的输入。编辑时 Scope 不能修改，忽略传入值。
type RoleInput struct {
	Name        string
	Description string
	Scope       RoleScope
	Permissions []Permission
}

// RoleBindingSource 是授权的来源。
type RoleBindingSource string

const (
	RoleBindingSourceDirect    RoleBindingSource = "direct"
	RoleBindingSourceRequest   RoleBindingSource = "request"
	RoleBindingSourceBootstrap RoleBindingSource = "bootstrap"
	RoleBindingSourceMigration RoleBindingSource = "migration"
)

// RoleBinding 是一条授权：用户在租户内（ApplicationID 为空）或某个应用内拥有某个角色。
type RoleBinding struct {
	ID              string
	User            UserSummary
	UserEmail       string
	RoleKey         string
	RoleName        string
	RoleScope       RoleScope
	ApplicationID   string
	ApplicationSlug string
	ApplicationName string
	ExpiresAt       *time.Time
	Source          RoleBindingSource
	RequestID       string
	GrantedBy       *UserSummary
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Active 表示授权在 now 时刻仍然有效。
func (b RoleBinding) Active(now time.Time) bool {
	return b.ExpiresAt == nil || b.ExpiresAt.After(now)
}

var (
	ErrRoleBindingNotFound = errors.New("role binding not found")
	// ErrInvalidRoleBindingInput 表示用户、角色、应用或期限不合法，例如应用级角色没有选应用。
	ErrInvalidRoleBindingInput = errors.New("invalid role binding input")
	// ErrSelfGrant 表示给自己授权或审批自己的申请。
	ErrSelfGrant = errors.New("cannot grant role to yourself")
	// ErrLastOwner 表示要收回应用最后一条永久负责人授权。
	ErrLastOwner = errors.New("application must keep a permanent owner")
)

// RoleBindingInput 是直接授予角色的输入。DurationDays 为 0 表示永久。
type RoleBindingInput struct {
	UserID        string
	RoleKey       string
	ApplicationID string
	DurationDays  int
}

// RoleGrant 是写入一条授权所需的全部字段，由 service 校验后交给仓储。
type RoleGrant struct {
	TenantID        string
	UserID          string
	RoleKey         string
	ApplicationID   string
	ExpiresAt       *time.Time
	Source          RoleBindingSource
	RequestID       string
	GrantedByUserID string
}

// RoleBindingFilters 是授权列表的筛选。ApplicationID 为空时列租户级授权。
type RoleBindingFilters struct {
	ApplicationID string
	UserID        string
}

// RoleRequestStatus 是角色申请的状态。
type RoleRequestStatus string

const (
	RoleRequestPending  RoleRequestStatus = "pending"
	RoleRequestApproved RoleRequestStatus = "approved"
	RoleRequestRejected RoleRequestStatus = "rejected"
	RoleRequestCanceled RoleRequestStatus = "canceled"
)

func IsValidRoleRequestStatus(status RoleRequestStatus) bool {
	switch status {
	case RoleRequestPending, RoleRequestApproved, RoleRequestRejected, RoleRequestCanceled:
		return true
	default:
		return false
	}
}

// RoleRequest 是一条角色申请。
type RoleRequest struct {
	ID              string
	Requester       UserSummary
	RoleKey         string
	RoleName        string
	RoleScope       RoleScope
	ApplicationID   string
	ApplicationSlug string
	ApplicationName string
	Reason          string
	DurationDays    int
	Status          RoleRequestStatus
	Reviewer        *UserSummary
	ReviewComment   string
	ReviewedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

var (
	ErrRoleRequestNotFound = errors.New("role request not found")
	// ErrInvalidRoleRequestInput 表示申请的角色、应用、理由或期限不合法。
	ErrInvalidRoleRequestInput = errors.New("invalid role request input")
	// ErrRoleRequestConflict 表示已经有同一角色的待审批申请，或已经拥有永久授权。
	ErrRoleRequestConflict = errors.New("role request conflict")
	// ErrRoleRequestNotPending 表示申请已经处理过或撤回了。
	ErrRoleRequestNotPending = errors.New("role request is not pending")
)

// RoleRequestInput 是提交申请的输入。DurationDays 为 0 表示永久。
type RoleRequestInput struct {
	RoleKey       string
	ApplicationID string
	Reason        string
	DurationDays  int
}

// RoleRequestView 区分「我的申请」和「待我审批」。
type RoleRequestView string

const (
	RoleRequestViewMine   RoleRequestView = "mine"
	RoleRequestViewReview RoleRequestView = "review"
)

// RoleRequestFilters 是申请列表的筛选。RequesterUserID 为空表示租户内全部申请。
type RoleRequestFilters struct {
	RequesterUserID string
	Status          RoleRequestStatus
}

// RoleReviewInput 是审批（通过或驳回）的输入。驳回时 Comment 必填。
type RoleReviewInput struct {
	Comment string
}

// RoleRequestDecision 是审批写回仓储的内容。Grant 只在通过时非空，和状态变更在同一个事务里写入。
type RoleRequestDecision struct {
	RequestID      string
	Status         RoleRequestStatus
	ReviewerUserID string
	ReviewComment  string
	ReviewedAt     time.Time
	Grant          *RoleGrant
}

// ActiveRoleBinding 是鉴权时读取的生效授权。CustomPermissions 只在自定义角色时有值。
type ActiveRoleBinding struct {
	RoleKey           string
	ApplicationID     string
	ExpiresAt         *time.Time
	CustomRoleName    string
	CustomPermissions []Permission
	IsCustom          bool
}

// Grants 是用户在当前租户内生效的全部权限。
type Grants struct {
	PlatformAdmin bool
	// Tenant 是租户级角色带来的权限，其中的应用权限对所有应用生效。
	Tenant map[Permission]bool
	// Applications 是应用级角色带来的权限，按应用 ID 分组。
	Applications map[string]map[Permission]bool
	// TenantRoles 是租户级授权，会话展示用。
	TenantRoles []SessionRole
}

// SessionRole 是会话里展示的一条租户级授权。
type SessionRole struct {
	Key       string
	Name      string
	ExpiresAt *time.Time
}

// RolePermissions 返回授权对应的权限；内置角色从代码取，自定义角色从数据库取。
func (b ActiveRoleBinding) RolePermissions() ([]Permission, string, bool) {
	if b.IsCustom {
		return b.CustomPermissions, b.CustomRoleName, true
	}
	role, ok := BuiltinRole(b.RoleKey)
	return role.Permissions, role.Name, ok
}

// NewGrants 把授权合并成权限集合。租户级授权的 ApplicationID 为空。
func NewGrants(platformAdmin bool, bindings []ActiveRoleBinding) Grants {
	grants := Grants{
		PlatformAdmin: platformAdmin,
		Tenant:        map[Permission]bool{},
		Applications:  map[string]map[Permission]bool{},
		TenantRoles:   []SessionRole{},
	}
	for _, binding := range bindings {
		permissions, name, ok := binding.RolePermissions()
		if !ok {
			continue
		}
		target := grants.Tenant
		if binding.ApplicationID != "" {
			target = grants.Applications[binding.ApplicationID]
			if target == nil {
				target = map[Permission]bool{}
				grants.Applications[binding.ApplicationID] = target
			}
		} else {
			grants.TenantRoles = append(grants.TenantRoles, SessionRole{Key: binding.RoleKey, Name: name, ExpiresAt: binding.ExpiresAt})
		}
		for _, permission := range permissions {
			target[permission] = true
		}
	}
	return grants
}

// Has 表示用户在某个应用（applicationID 为空表示租户范围）具备权限。
func (g Grants) Has(permission Permission, applicationID string) bool {
	if g.PlatformAdmin || g.Tenant[permission] {
		return true
	}
	return applicationID != "" && g.Applications[applicationID][permission]
}

// HasAnywhere 表示用户在租户范围或任一应用具备权限。
func (g Grants) HasAnywhere(permission Permission) bool {
	if g.Has(permission, "") {
		return true
	}
	for _, permissions := range g.Applications {
		if permissions[permission] {
			return true
		}
	}
	return false
}

// TenantPermissions 返回租户级生效的权限，按清单顺序。SuperAdmin 返回全部权限。
func (g Grants) TenantPermissions() []Permission {
	if g.PlatformAdmin {
		return AllPermissions()
	}
	return orderedPermissions(g.Tenant)
}

// ApplicationPermissions 返回应用级授权带来的权限，按应用分组、按清单顺序。
func (g Grants) ApplicationPermissions() map[string][]Permission {
	result := make(map[string][]Permission, len(g.Applications))
	for applicationID, permissions := range g.Applications {
		result[applicationID] = orderedPermissions(permissions)
	}
	return result
}

func orderedPermissions(set map[Permission]bool) []Permission {
	permissions := []Permission{}
	for _, info := range PermissionCatalog {
		if set[info.Key] {
			permissions = append(permissions, info.Key)
		}
	}
	return permissions
}

type AuthorizationResource struct {
	ApplicationID   string
	ApplicationSlug string
	ModuleID        string
	BuildRecordID   string
	ReleaseID       string
	TestPlanID      string
}

// ResolvedResource 是鉴权时解析出的资源归属。EnvironmentProtected 只在资源是构建或发布时有意义。
type ResolvedResource struct {
	ApplicationID        string
	EnvironmentProtected bool
}
