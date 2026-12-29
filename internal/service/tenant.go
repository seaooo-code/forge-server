package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"forge-server/internal/domain"
)

type TenantStore interface {
	CreateTenant(ctx context.Context, tenant domain.Tenant) (domain.Tenant, error)
	GetTenant(ctx context.Context, id string) (domain.Tenant, error)
	ListTenants(ctx context.Context) ([]domain.Tenant, error)
	UpdateTenant(ctx context.Context, tenant domain.Tenant) (domain.Tenant, error)
}

// TenantService 管理租户与可选的飞书身份源配置。App Secret 加密落库，返回给调用方前清空。
type TenantService struct {
	store   TenantStore
	secrets SecretBox
}

func NewTenantService(store TenantStore, secrets SecretBox) *TenantService {
	return &TenantService{store: store, secrets: secrets}
}

// ListTenants 返回全部租户，AppSecret 已清空。
func (s *TenantService) ListTenants(ctx context.Context) ([]domain.Tenant, error) {
	tenants, err := s.store.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	for i := range tenants {
		tenants[i].FeishuAppSecret = ""
	}
	return tenants, nil
}

// ListActiveTenants 返回登录页可选的租户，AppSecret 已清空。
func (s *TenantService) ListActiveTenants(ctx context.Context) ([]domain.Tenant, error) {
	tenants, err := s.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	active := make([]domain.Tenant, 0, len(tenants))
	for _, tenant := range tenants {
		if tenant.Status == domain.TenantStatusActive {
			active = append(active, tenant)
		}
	}
	return active, nil
}

// ListLoginTenants 只返回启用且至少配置了一种身份源的租户。
func (s *TenantService) ListLoginTenants(ctx context.Context) ([]domain.LoginTenant, error) {
	tenants, err := s.ListActiveTenants(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]domain.LoginTenant, 0, len(tenants))
	for _, tenant := range tenants {
		if len(tenant.AuthProviders) == 0 {
			continue
		}
		result = append(result, domain.LoginTenant{ID: tenant.ID, Name: tenant.Name, AuthProviders: tenant.AuthProviders})
	}
	return result, nil
}

func (s *TenantService) CreateTenant(ctx context.Context, input domain.TenantInput) (domain.Tenant, error) {
	input = normalizeTenantInput(input)
	if !domain.IsValidTenantID(input.ID) || !validOptionalFeishuApp(input.FeishuAppID, input.FeishuAppSecret, true) {
		return domain.Tenant{}, domain.ErrInvalidTenantInput
	}
	if input.Status == "" {
		input.Status = domain.TenantStatusActive
	}
	if err := validateTenantFields(input, false); err != nil {
		return domain.Tenant{}, err
	}
	ciphertext := ""
	var err error
	if input.FeishuAppID != "" {
		ciphertext, err = s.encrypt(input.FeishuAppSecret)
		if err != nil {
			return domain.Tenant{}, err
		}
	}
	created, err := s.store.CreateTenant(ctx, domain.Tenant{
		ID:              input.ID,
		Name:            input.Name,
		FeishuAppID:     input.FeishuAppID,
		FeishuAppSecret: ciphertext,
		Status:          input.Status,
		SortOrder:       input.SortOrder,
	})
	if err != nil {
		return domain.Tenant{}, err
	}
	created.FeishuAppSecret = ""
	return created, nil
}

// UpdateTenant 修改名称、状态、排序和 App Secret。App ID 不能修改：同一用户在不同应用下的 open_id 不同，
// 换应用等于换一批用户，应新建租户。
func (s *TenantService) UpdateTenant(ctx context.Context, id string, input domain.TenantInput) (domain.Tenant, error) {
	input = normalizeTenantInput(input)
	input.ID = strings.TrimSpace(id)
	existing, err := s.store.GetTenant(ctx, input.ID)
	if err != nil {
		return domain.Tenant{}, err
	}
	if existing.FeishuAppID != "" && input.FeishuAppID != "" && input.FeishuAppID != existing.FeishuAppID {
		return domain.Tenant{}, domain.ErrInvalidTenantInput
	}
	if existing.FeishuAppID == "" && !validOptionalFeishuApp(input.FeishuAppID, input.FeishuAppSecret, true) {
		return domain.Tenant{}, domain.ErrInvalidTenantInput
	}
	if err := validateTenantFields(input, false); err != nil {
		return domain.Tenant{}, err
	}
	ciphertext := ""
	if input.FeishuAppSecret != "" {
		if ciphertext, err = s.encrypt(input.FeishuAppSecret); err != nil {
			return domain.Tenant{}, err
		}
	}
	updated, err := s.store.UpdateTenant(ctx, domain.Tenant{
		ID:              input.ID,
		Name:            input.Name,
		FeishuAppID:     firstNonEmptyTenantValue(existing.FeishuAppID, input.FeishuAppID),
		FeishuAppSecret: ciphertext,
		Status:          input.Status,
		SortOrder:       input.SortOrder,
	})
	if err != nil {
		return domain.Tenant{}, err
	}
	updated.FeishuAppSecret = ""
	return updated, nil
}

// ResolveLoginTenant 确定登录使用的租户：指定了 ID 就用它（必须启用中）；没指定时只有一个启用租户才能自动选中。
func (s *TenantService) ResolveLoginTenant(ctx context.Context, id string) (domain.Tenant, domain.FeishuApp, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		active, err := s.ListActiveTenants(ctx)
		if err != nil {
			return domain.Tenant{}, domain.FeishuApp{}, err
		}
		configured := active[:0]
		for _, tenant := range active {
			if tenant.FeishuAppID != "" {
				configured = append(configured, tenant)
			}
		}
		switch len(configured) {
		case 0:
			return domain.Tenant{}, domain.FeishuApp{}, domain.ErrFeishuAuthNotConfigured
		case 1:
			id = configured[0].ID
		default:
			return domain.Tenant{}, domain.FeishuApp{}, domain.ErrTenantRequired
		}
	}
	return s.ResolveApp(ctx, id)
}

// ResolveApp 读取启用中租户的应用凭证。租户不存在或已停用时返回 ErrFeishuTenantNotFound。
func (s *TenantService) ResolveApp(ctx context.Context, id string) (domain.Tenant, domain.FeishuApp, error) {
	tenant, err := s.store.GetTenant(ctx, strings.TrimSpace(id))
	if err != nil {
		return domain.Tenant{}, domain.FeishuApp{}, err
	}
	if tenant.Status != domain.TenantStatusActive {
		return domain.Tenant{}, domain.FeishuApp{}, domain.ErrTenantNotFound
	}
	if tenant.FeishuAppID == "" || tenant.FeishuAppSecret == "" {
		return domain.Tenant{}, domain.FeishuApp{}, domain.ErrFeishuAuthNotConfigured
	}
	if s.secrets == nil {
		return domain.Tenant{}, domain.FeishuApp{}, domain.ErrFeishuAuthNotConfigured
	}
	secret, err := s.secrets.Decrypt(tenant.FeishuAppSecret)
	if err != nil {
		return domain.Tenant{}, domain.FeishuApp{}, fmt.Errorf("decrypt feishu app secret: %w", err)
	}
	tenant.FeishuAppSecret = ""
	return tenant, domain.FeishuApp{AppID: tenant.FeishuAppID, AppSecret: secret}, nil
}

func (s *TenantService) encrypt(plaintext string) (string, error) {
	if s.secrets == nil {
		return "", domain.ErrFeishuAuthNotConfigured
	}
	ciphertext, err := s.secrets.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("encrypt feishu app secret: %w", err)
	}
	return ciphertext, nil
}

func normalizeTenantInput(input domain.TenantInput) domain.TenantInput {
	input.ID = strings.TrimSpace(input.ID)
	input.Name = strings.TrimSpace(input.Name)
	input.FeishuAppID = strings.TrimSpace(input.FeishuAppID)
	input.FeishuAppSecret = strings.TrimSpace(input.FeishuAppSecret)
	return input
}

func validateTenantFields(input domain.TenantInput, secretRequired bool) error {
	nameLength := utf8.RuneCountInString(input.Name)
	if nameLength == 0 || nameLength > domain.MaxTenantNameLength {
		return domain.ErrInvalidTenantInput
	}
	if !domain.IsValidTenantStatus(input.Status) {
		return domain.ErrInvalidTenantInput
	}
	if (secretRequired && input.FeishuAppSecret == "") || len(input.FeishuAppSecret) > domain.MaxFeishuAppSecretLength {
		return domain.ErrInvalidTenantInput
	}
	if input.SortOrder < 0 || input.SortOrder > 10000 {
		return domain.ErrInvalidTenantInput
	}
	return nil
}

func validOptionalFeishuApp(appID string, appSecret string, secretRequired bool) bool {
	if appID == "" {
		return appSecret == ""
	}
	return domain.IsValidFeishuAppID(appID) && (!secretRequired || appSecret != "")
}

func firstNonEmptyTenantValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
