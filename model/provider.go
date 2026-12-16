package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/samber/hot"
	"gorm.io/gorm"
)

const (
	ProviderStatusDisabled = 0
	ProviderStatusEnabled  = 1

	ProviderDomainStatusPending  = 0
	ProviderDomainStatusVerified = 1

	ProviderPricingTypeRatio = "ratio"
	ProviderPricingTypeDelta = "delta"
)

type Provider struct {
	Id          int    `json:"id"`
	OwnerUserId int    `json:"owner_user_id" gorm:"index;not null"`
	Name        string `json:"name" gorm:"type:varchar(128);not null"`
	Status      int    `json:"status" gorm:"type:int;default:1;index"`
	CreatedAt   int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt   int64  `json:"updated_at" gorm:"bigint"`
}

type ProviderDomain struct {
	Id          int    `json:"id"`
	ProviderId  int    `json:"provider_id" gorm:"index;not null"`
	Domain      string `json:"domain" gorm:"type:varchar(255);uniqueIndex;not null"`
	Status      int    `json:"status" gorm:"type:int;default:0;index"`
	VerifyToken string `json:"verify_token" gorm:"type:varchar(64)"`
	CreatedAt   int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt   int64  `json:"updated_at" gorm:"bigint"`
}

type ProviderConfig struct {
	Id               int     `json:"id"`
	ProviderId       int     `json:"provider_id" gorm:"uniqueIndex;not null"`
	SiteName         string  `json:"site_name" gorm:"type:varchar(128)"`
	Logo             string  `json:"logo" gorm:"type:text"`
	ThemeColor       string  `json:"theme_color" gorm:"type:varchar(32);default:''"`
	SecondaryColor   string  `json:"secondary_color" gorm:"type:varchar(32);default:''"`
	LoginBackground  string  `json:"login_background" gorm:"type:text"`
	HomePageTheme    string  `json:"home_page_theme" gorm:"type:varchar(64);default:''"`
	HomeModules      string  `json:"home_modules" gorm:"type:text"`
	NavModules       string  `json:"nav_modules" gorm:"type:text"`
	PricingDisplay   string  `json:"pricing_display" gorm:"type:text"`
	Announcement     string  `json:"announcement" gorm:"type:text"`
	FooterText       string  `json:"footer_text" gorm:"type:text"`
	SupportUrl       string  `json:"support_url" gorm:"type:text"`
	ImportPriceRatio float64 `json:"import_price_ratio" gorm:"type:decimal(10,6);not null;default:1"`
	// ImportPriceRatioByGroup stores provider cost discounts by billable user group.
	ImportPriceRatioByGroup ProviderGroupDiscounts `json:"import_price_ratio_by_group,omitempty" gorm:"type:text"`
	// 缓存成本折扣比例：0 表示缓存按主站原价计费（不跟随 import_price_ratio，默认）；
	// 取值 (0,1]，例如 1 表示缓存部分（缓存读/缓存写）按主站原价计费，
	// 即"输入输出打折、缓存不打折"。缓存价格不受服务商加价（比例/差价）影响
	ImportCachePriceRatio float64 `json:"import_cache_price_ratio" gorm:"type:decimal(10,6);not null;default:0"`
	// 模型定价自动同步开关：开启后，主站模型新增/下架/恢复时会自动同步该服务商
	ModelPricingSyncEnabled bool `json:"model_pricing_sync_enabled" gorm:"default:false;index"`
	// 上次自动同步的 Unix 时间戳
	ModelPricingSyncLastAt int64 `json:"model_pricing_sync_last_at" gorm:"bigint;default:0"`
	// 上次自动同步结果摘要（JSON），包含新增/软禁用/恢复/跳过的模型名及计数
	ModelPricingSyncLastSummary string `json:"model_pricing_sync_last_summary" gorm:"type:text"`
	CreatedAt                   int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt                   int64  `json:"updated_at" gorm:"bigint"`
	// 三渠道客服二维码：存 [{url, desc}] JSON 数组（旧存量数据可能是单 URL 纯文本，读取时兼容解析）
	WechatSupport   string `json:"wechat_support" gorm:"type:text"`
	QQSupportQrcode string `json:"qq_support_qrcode" gorm:"type:text"`
	TelegramSupport string `json:"telegram_support" gorm:"type:text"`
}

type ProviderModelPricing struct {
	Id              int    `json:"id"`
	ProviderId      int    `json:"provider_id" gorm:"index;not null;index:idx_provider_public_model,unique"`
	PublicModelName string `json:"public_model_name" gorm:"type:varchar(255);not null;index:idx_provider_public_model,unique"`
	BaseModelName   string `json:"base_model_name" gorm:"type:varchar(255);not null;index"`
	Enabled         bool   `json:"enabled" gorm:"default:true;index"`
	// ImportPriceRatio overrides the provider-wide default for this public model.
	// Nil inherits ProviderConfig.ImportPriceRatio; cache pricing remains separate.
	ImportPriceRatio *float64 `json:"import_price_ratio,omitempty" gorm:"type:decimal(10,6)"`
	// ImportPriceRatioByGroup overrides the provider default for selected user groups.
	ImportPriceRatioByGroup ProviderGroupDiscounts `json:"import_price_ratio_by_group,omitempty" gorm:"type:text"`
	// 同步软禁用标记：true 表示该行是被自动同步逻辑（主站模型下架）禁用的；
	// 服务商/管理员手动保存时会清为 false，避免后续同步误改服务商的手动状态
	SyncDisabled             bool    `json:"sync_disabled" gorm:"default:false;index"`
	PricingType              string  `json:"pricing_type" gorm:"type:varchar(16);not null;default:'ratio'"`
	Ratio                    float64 `json:"ratio" gorm:"type:decimal(18,8);default:1"`
	DeltaModelRatio          float64 `json:"delta_model_ratio" gorm:"type:decimal(18,8);default:0"`
	DeltaModelPrice          float64 `json:"delta_model_price" gorm:"type:decimal(18,8);default:0"`
	ConsumeRebateRatioLevel1 float64 `json:"consume_rebate_ratio_level1" gorm:"type:decimal(10,6);not null;default:0"`
	ConsumeRebateRatioLevel2 float64 `json:"consume_rebate_ratio_level2" gorm:"type:decimal(10,6);not null;default:0"`
	// BaseBillingMode is response-only metadata populated by the provider
	// pricing controller and is never persisted in provider rows.
	BaseBillingMode string   `json:"base_billing_mode,omitempty" gorm:"-"`
	PaidQuotaGroups []string `json:"paid_quota_groups,omitempty" gorm:"-"`
	CreatedAt       int64    `json:"created_at" gorm:"bigint"`
	UpdatedAt       int64    `json:"updated_at" gorm:"bigint"`
}

type ProviderContext struct {
	ProviderId  int
	OwnerUserId int
	Name        string
	Domain      string
	Config      *ProviderConfig
}

// ProviderGroupDiscounts stores a JSON object in a portable TEXT column.
type ProviderGroupDiscounts map[string]float64

func (discounts ProviderGroupDiscounts) Value() (driver.Value, error) {
	if len(discounts) == 0 {
		return "{}", nil
	}
	data, err := common.Marshal(discounts)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func (discounts *ProviderGroupDiscounts) Scan(value any) error {
	*discounts = nil
	if value == nil {
		return nil
	}
	var data []byte
	switch value := value.(type) {
	case []byte:
		data = value
	case string:
		data = []byte(value)
	default:
		return fmt.Errorf("cannot scan %T into ProviderGroupDiscounts", value)
	}
	if len(data) == 0 {
		return nil
	}
	return common.Unmarshal(data, discounts)
}

type providerContextCacheEntry struct {
	Found       bool            `json:"found"`
	ProviderId  int             `json:"provider_id"`
	OwnerUserId int             `json:"owner_user_id"`
	Name        string          `json:"name"`
	Domain      string          `json:"domain"`
	Config      *ProviderConfig `json:"config,omitempty"`
}

type providerPublicConfigCacheEntry struct {
	Found  bool           `json:"found"`
	Config ProviderConfig `json:"config"`
}

type TreeProvider struct {
	Id          int    `json:"id"`
	ProviderId  int    `json:"provider_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        int    `json:"role"`
	Status      int    `json:"status"`
	InviterId   int    `json:"inviter_id"`

	Children []*TreeProvider `json:"children"`

	// 分页信息（关键）
	HasMoreChildren bool `json:"has_more_children"`
}

// providerTreeUserRow keeps GORM from treating TreeProvider.Children as a
// database relation while loading the flat user rows for one tree level.
type providerTreeUserRow struct {
	Id          int
	ProviderId  int
	Username    string
	DisplayName string
	Role        int
	Status      int
	InviterId   int
}

type childCountRow struct {
	InviterId int
	Count     int64
}

const (
	providerDomainContextCacheNamespace = "new-api:provider_domain_context:v2"
	providerPublicConfigCacheNamespace  = "new-api:provider_public_config:v1"
	providerDomainContextCacheTTL       = 5 * time.Minute
	providerDomainContextMissCacheTTL   = 1 * time.Minute
	providerPublicConfigCacheTTL        = 5 * time.Minute
)

var (
	providerDomainContextCacheOnce sync.Once
	providerDomainContextCache     *cachex.HybridCache[providerContextCacheEntry]

	providerPublicConfigCacheOnce sync.Once
	providerPublicConfigCache     *cachex.HybridCache[providerPublicConfigCacheEntry]
)

func getProviderDomainContextCache() *cachex.HybridCache[providerContextCacheEntry] {
	providerDomainContextCacheOnce.Do(func() {
		providerDomainContextCache = cachex.NewHybridCache[providerContextCacheEntry](cachex.HybridCacheConfig[providerContextCacheEntry]{
			Namespace:  cachex.Namespace(providerDomainContextCacheNamespace),
			Redis:      common.RDB,
			RedisCodec: cachex.JSONCodec[providerContextCacheEntry]{},
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			Memory: func() *hot.HotCache[string, providerContextCacheEntry] {
				return hot.NewHotCache[string, providerContextCacheEntry](hot.LRU, 10000).
					WithTTL(providerDomainContextCacheTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return providerDomainContextCache
}

func getProviderPublicConfigCache() *cachex.HybridCache[providerPublicConfigCacheEntry] {
	providerPublicConfigCacheOnce.Do(func() {
		providerPublicConfigCache = cachex.NewHybridCache[providerPublicConfigCacheEntry](cachex.HybridCacheConfig[providerPublicConfigCacheEntry]{
			Namespace:  cachex.Namespace(providerPublicConfigCacheNamespace),
			Redis:      common.RDB,
			RedisCodec: cachex.JSONCodec[providerPublicConfigCacheEntry]{},
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			Memory: func() *hot.HotCache[string, providerPublicConfigCacheEntry] {
				return hot.NewHotCache[string, providerPublicConfigCacheEntry](hot.LRU, 10000).
					WithTTL(providerPublicConfigCacheTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return providerPublicConfigCache
}

func NormalizeProviderDomain(domain string) string {
	address, err := common.ParseProviderAddress(domain)
	if err != nil {
		return ""
	}
	return address.Key()
}

var ErrProviderPrimaryDomainRequired = errors.New("the primary address must be a domain; edit it or save a replacement primary domain together with the backup addresses")

// ValidateProviderDomain is used for configuration, which requires explicit IP
// ports and only permits HTTP IP backups. Requests use NormalizeProviderDomain.
func ValidateProviderDomain(domain string, primary bool) (string, error) {
	address, err := common.ParseProviderAddress(domain)
	if err != nil {
		return "", err
	}
	if address.IsIP {
		if primary {
			return "", ErrProviderPrimaryDomainRequired
		}
		if address.Port == "" || address.Scheme == "https" {
			return "", common.ErrInvalidProviderAddress
		}
	}
	return address.Key(), nil
}

func ProviderDomainLookupCandidates(domain string) []string {
	domain = NormalizeProviderDomain(domain)
	if domain == "" {
		return nil
	}
	candidates := []string{domain}
	if address, err := common.ParseProviderAddress(domain); err == nil && address.IsIP {
		return candidates
	}
	if strings.HasPrefix(domain, "www.") {
		candidates = append(candidates, strings.TrimPrefix(domain, "www."))
	} else {
		candidates = append(candidates, "www."+domain)
	}
	return candidates
}

func GetProviderContextByDomain(domain string) (*ProviderContext, error) {
	domain = NormalizeProviderDomain(domain)
	if domain == "" {
		return nil, nil
	}
	var providerDomain ProviderDomain
	result := DB.Where("domain = ? AND status = ?", domain, ProviderDomainStatusVerified).Find(&providerDomain)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		for _, candidate := range ProviderDomainLookupCandidates(domain) {
			if candidate == domain {
				continue
			}
			result = DB.Where("domain = ? AND status = ?", candidate, ProviderDomainStatusVerified).Find(&providerDomain)
			if result.Error != nil {
				return nil, result.Error
			}
			if result.RowsAffected > 0 {
				break
			}
		}
		if result.RowsAffected == 0 {
			return nil, nil
		}
	}
	var provider Provider
	if err := DB.Where("id = ? AND status = ?", providerDomain.ProviderId, ProviderStatusEnabled).First(&provider).Error; err != nil {
		return nil, err
	}
	var cfg ProviderConfig
	_ = DB.Where("provider_id = ?", provider.Id).Find(&cfg).Error
	ctx := &ProviderContext{
		ProviderId:  provider.Id,
		OwnerUserId: provider.OwnerUserId,
		Name:        provider.Name,
		Domain:      domain,
	}
	if cfg.Id != 0 {
		ctx.Config = &cfg
	}
	return ctx, nil
}

func GetProviderContextByDomainCached(domain string) (*ProviderContext, error) {
	domain = NormalizeProviderDomain(domain)
	if domain == "" {
		return nil, nil
	}

	cache := getProviderDomainContextCache()
	entry, found, err := cache.Get(domain)
	if err != nil {
		common.SysLog("failed to get provider domain context cache: " + err.Error())
	} else if found {
		if !entry.Found {
			return nil, nil
		}
		ctx := &ProviderContext{
			ProviderId:  entry.ProviderId,
			OwnerUserId: entry.OwnerUserId,
			Name:        entry.Name,
			Domain:      entry.Domain,
		}
		if cfg, err := GetProviderPublicConfigCached(entry.ProviderId); err == nil && cfg != nil {
			ctx.Config = cfg
		}
		return ctx, nil
	}

	ctx, err := GetProviderContextByDomain(domain)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		if err := cache.SetWithTTL(domain, providerContextCacheEntry{Found: false}, providerDomainContextMissCacheTTL); err != nil {
			common.SysLog("failed to set provider domain context miss cache: " + err.Error())
		}
		return nil, nil
	}

	entry = providerContextCacheEntry{
		Found:       true,
		ProviderId:  ctx.ProviderId,
		OwnerUserId: ctx.OwnerUserId,
		Name:        ctx.Name,
		Domain:      ctx.Domain,
	}
	if err := cache.SetWithTTL(domain, entry, providerDomainContextCacheTTL); err != nil {
		common.SysLog("failed to set provider domain context cache: " + err.Error())
	}
	if ctx.Config != nil {
		if err := getProviderPublicConfigCache().SetWithTTL(strconv.Itoa(ctx.ProviderId), providerPublicConfigCacheEntry{Found: true, Config: *ctx.Config}, providerPublicConfigCacheTTL); err != nil {
			common.SysLog("failed to set provider public config cache: " + err.Error())
		}
	} else {
		if cfg, err := GetProviderPublicConfigCached(ctx.ProviderId); err == nil && cfg != nil {
			ctx.Config = cfg
		}
	}
	return ctx, nil
}

func GetProviderPublicConfigCached(providerId int) (*ProviderConfig, error) {
	if providerId <= 0 {
		return nil, nil
	}
	key := strconv.Itoa(providerId)
	cache := getProviderPublicConfigCache()
	entry, found, err := cache.Get(key)
	if err != nil {
		common.SysLog("failed to get provider public config cache: " + err.Error())
	} else if found {
		if !entry.Found {
			return nil, nil
		}
		cfg := entry.Config
		return &cfg, nil
	}

	var cfg ProviderConfig
	err = DB.Where("provider_id = ?", providerId).First(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if cacheErr := cache.SetWithTTL(key, providerPublicConfigCacheEntry{Found: false}, providerPublicConfigCacheTTL); cacheErr != nil {
			common.SysLog("failed to set provider public config miss cache: " + cacheErr.Error())
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := cache.SetWithTTL(key, providerPublicConfigCacheEntry{Found: true, Config: cfg}, providerPublicConfigCacheTTL); err != nil {
		common.SysLog("failed to set provider public config cache: " + err.Error())
	}
	return &cfg, nil
}

// ProviderConfigListItem 服务商列表的轻量字段，仅包含列表展示所需信息
type ProviderConfigListItem struct {
	Id         int    `json:"id"`
	ProviderId int    `json:"provider_id"`
	SiteName   string `json:"site_name"`
}

// GetProviderConfigList 分页查询 provider_configs，仅取 id / provider_id / site_name
func GetProviderConfigList(startIdx int, pageSize int) ([]ProviderConfigListItem, int64, error) {
	var total int64
	if err := DB.Model(&ProviderConfig{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []ProviderConfigListItem
	if err := DB.Model(&ProviderConfig{}).
		Select("id, provider_id, site_name").
		Order("id asc").
		Offset(startIdx).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func InvalidateProviderDomainCache(providerId int) {
	if providerId <= 0 {
		return
	}
	var domains []string
	if err := DB.Model(&ProviderDomain{}).Where("provider_id = ?", providerId).Pluck("domain", &domains).Error; err != nil {
		common.SysLog("failed to list provider domains for cache invalidation: " + err.Error())
		return
	}
	for _, domain := range domains {
		InvalidateProviderDomainCacheByDomain(domain)
	}
}

func InvalidateProviderDomainCacheByDomain(domain string) {
	cache := getProviderDomainContextCache()
	for _, candidate := range ProviderDomainLookupCandidates(domain) {
		if candidate == "" {
			continue
		}
		if _, err := cache.DeleteMany([]string{candidate}); err != nil {
			common.SysLog("failed to invalidate provider domain cache: " + err.Error())
		}
	}
}

func InvalidateProviderPublicConfigCache(providerId int) {
	if providerId <= 0 {
		return
	}
	if _, err := getProviderPublicConfigCache().DeleteMany([]string{strconv.Itoa(providerId)}); err != nil {
		common.SysLog("failed to invalidate provider public config cache: " + err.Error())
	}
}

func GetProviderVerifiedDomains(providerId int) ([]string, error) {
	if providerId <= 0 {
		return nil, nil
	}
	var domains []ProviderDomain
	if err := DB.Where("provider_id = ? AND status = ?", providerId, ProviderDomainStatusVerified).Order("id asc").Find(&domains).Error; err != nil {
		return nil, err
	}
	verifiedDomains := make([]string, 0, len(domains))
	seen := make(map[string]struct{}, len(domains))
	for _, domain := range domains {
		// Domain-only consumers keep using the primary/backup domains. IP
		// addresses are manual access entries, not canonical site domains.
		address, err := common.ParseProviderAddress(domain.Domain)
		if err != nil || address.IsIP {
			continue
		}
		for _, normalized := range ProviderDomainLookupCandidates(domain.Domain) {
			if normalized == "" {
				continue
			}
			if _, ok := seen[normalized]; ok {
				continue
			}
			seen[normalized] = struct{}{}
			verifiedDomains = append(verifiedDomains, normalized)
		}
	}
	return verifiedDomains, nil
}

func GetProviderByOwnerUserId(ownerUserId int) (*Provider, error) {
	if ownerUserId == 0 {
		return nil, errors.New("owner user id is empty")
	}
	var provider Provider
	err := DB.Where("owner_user_id = ?", ownerUserId).First(&provider).Error
	return &provider, err
}

func GetProviderById(id int) (*Provider, error) {
	if id == 0 {
		return nil, errors.New("provider id is empty")
	}
	var provider Provider
	err := DB.Where("id = ?", id).First(&provider).Error
	return &provider, err
}

func IsProviderOwner(userId int) bool {
	if userId == 0 {
		return false
	}
	var count int64
	if err := DB.Model(&Provider{}).Where("owner_user_id = ? AND status = ?", userId, ProviderStatusEnabled).Count(&count).Error; err != nil {
		common.SysLog("failed to check provider owner: " + err.Error())
		return false
	}
	return count > 0
}

func GetProviderModelPricing(providerId int, publicModelName string) (*ProviderModelPricing, error) {
	if providerId == 0 || strings.TrimSpace(publicModelName) == "" {
		return nil, errors.New("provider id or model name is empty")
	}
	var pricing ProviderModelPricing
	err := DB.Where("provider_id = ? AND public_model_name = ? AND enabled = ?", providerId, publicModelName, true).First(&pricing).Error
	return &pricing, err
}

func EffectiveProviderImportPriceRatio(modelRatio *float64, defaultRatio float64) float64 {
	if modelRatio != nil && *modelRatio > 0 && *modelRatio <= 1 {
		return *modelRatio
	}
	if defaultRatio > 0 && defaultRatio <= 1 {
		return defaultRatio
	}
	return 1
}

// EffectiveProviderImportPriceRatioForGroup resolves the cost discount in order:
// model group override, legacy model-wide override, provider group default, legacy
// provider-wide default. Legacy scalar fields keep existing configurations working.
func EffectiveProviderImportPriceRatioForGroup(modelRatios, defaultRatios map[string]float64, modelRatio *float64, defaultRatio float64, group string) float64 {
	if ratio, ok := modelRatios[group]; ok && ratio > 0 && ratio <= 1 {
		return ratio
	}
	if modelRatio != nil && *modelRatio > 0 && *modelRatio <= 1 {
		return *modelRatio
	}
	if ratio, ok := defaultRatios[group]; ok && ratio > 0 && ratio <= 1 {
		return ratio
	}
	if defaultRatio > 0 && defaultRatio <= 1 {
		return defaultRatio
	}
	return 1
}

func (p *ProviderModelPricing) BeforeCreate(tx *gorm.DB) error {
	now := time.Now().Unix()
	p.CreatedAt = now
	p.UpdatedAt = now
	if p.PricingType == "" {
		p.PricingType = ProviderPricingTypeRatio
	}
	if p.Ratio == 0 {
		p.Ratio = 1
	}
	return nil
}

func (p *ProviderModelPricing) BeforeUpdate(tx *gorm.DB) error {
	p.UpdatedAt = time.Now().Unix()
	return nil
}

func GetTreeChilendUsers(providerId int, ownerUserId int, parentId int, pageInfo *common.PageInfo) ([]*TreeProvider, error) {
	if providerId <= 0 || ownerUserId <= 0 || parentId <= 0 {
		return nil, errors.New("invalid provider tree query")
	}
	provider, err := GetProviderById(providerId)
	if err != nil {
		return nil, err
	}
	if provider.Status != ProviderStatusEnabled {
		return nil, errors.New("provider is not enabled")
	}
	// Bind the query to the provider selected by the caller. Looking up a
	// provider by owner here is ambiguous when one owner manages more than one
	// provider.
	if provider.OwnerUserId != ownerUserId {
		return nil, errors.New("current user is not provider root")
	}
	if parentId != ownerUserId {
		var count int64
		if err := DB.Model(&User{}).
			Where("id = ? AND provider_id = ?", parentId, providerId).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, errors.New("parent user is not in provider")
		}
	}
	// TODO: 查询当前节点的子节点
	ups, total, err := GetChilendsProvide(parentId, provider, pageInfo)
	if pageInfo != nil {
		pageInfo.SetTotal(total)
	}

	if err != nil {
		return nil, err
	}
	return ups, nil
}

// 查询当前用户归属哪个服务商（为了各个服务商数据隔离）
func GetProviderRoot(userId int, providerId int) (*Provider, error) {

	var currnode *User
	err := DB.Model(&User{}).Where(" id = ?", userId).First(&currnode).Error
	if err != nil {
		return nil, err
	}
	if userId == providerId { //当前用户是服务商本人
		return GetProviderByOwnerUserId(currnode.Id)
	}
	p, err := GetProviderById(currnode.ProviderId)

	return p, nil
}

func GetChilendsProvide(parentId int, provider *Provider, pageInfo *common.PageInfo) ([]*TreeProvider, int, error) {
	var rows []*providerTreeUserRow
	var tree []*TreeProvider
	var err error
	var total int64
	if pageInfo == nil {
		pageInfo = &common.PageInfo{Page: 1, PageSize: common.ItemsPerPage}
	}
	query := DB.Model(&User{})
	if parentId == provider.OwnerUserId {
		query = query.Where("provider_id = ? and inviter_id IN (0,?)  ", provider.Id, parentId)
	} else {
		query = query.Where("provider_id = ? AND inviter_id = ?", provider.Id, parentId)
	}

	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err = query.
		Order("id asc").
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Select("id", "provider_id", "username", "display_name", "role", "status", "inviter_id").
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	//当前层userids
	userids := make([]int, 0, len(rows))
	for _, u := range rows {
		userids = append(userids, u.Id)
	}
	var childCounts []childCountRow
	if len(userids) > 0 {
		//查询是否有下一层
		err = DB.Model(&User{}).Select("inviter_id, COUNT(*) as count").Where("provider_id = ? AND inviter_id IN ?", provider.Id, userids).Group("inviter_id").Scan(&childCounts).Error
		if err != nil {
			return nil, 0, err
		}
	}
	childRows := make(map[int]int64, len(childCounts))
	for _, row := range childCounts {
		childRows[row.InviterId] = row.Count
	}
	for _, row := range rows {
		u := &TreeProvider{
			Id:              row.Id,
			ProviderId:      row.ProviderId,
			Username:        row.Username,
			DisplayName:     row.DisplayName,
			Role:            row.Role,
			Status:          row.Status,
			InviterId:       row.InviterId,
			Children:        make([]*TreeProvider, 0),
			HasMoreChildren: childRows[row.Id] > 0,
		}
		tree = append(tree, u)
	}
	return tree, int(total), nil
}
