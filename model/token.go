package model

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Token struct {
	Id                 int            `json:"id"`
	ProviderId         int            `json:"provider_id" gorm:"type:int;default:0;index"`
	UserId             int            `json:"user_id" gorm:"index"`
	Key                string         `json:"key" gorm:"type:varchar(128);uniqueIndex"`
	Status             int            `json:"status" gorm:"default:1"`
	Name               string         `json:"name" gorm:"index" `
	CreatedTime        int64          `json:"created_time" gorm:"bigint"`
	AccessedTime       int64          `json:"accessed_time" gorm:"bigint"`
	ExpiredTime        int64          `json:"expired_time" gorm:"bigint;default:-1"` // -1 means never expired
	RemainQuota        int            `json:"remain_quota" gorm:"default:0"`
	UnlimitedQuota     bool           `json:"unlimited_quota"`
	ModelLimitsEnabled bool           `json:"model_limits_enabled"`
	ModelLimits        string         `json:"model_limits" gorm:"type:text"`
	AllowIps           *string        `json:"allow_ips" gorm:"default:''"`
	UsedQuota          int            `json:"used_quota" gorm:"default:0"` // used quota
	TotalTokenUsed     int64          `json:"total_token_used" gorm:"type:bigint;default:0"`
	Group              string         `json:"group" gorm:"default:''"`
	CrossGroupRetry    bool           `json:"cross_group_retry"` // 跨分组重试，仅auto分组有效
	MiniMaxH3Seed      *int64         `json:"-" gorm:"column:minimax_h3_seed;type:bigint"`
	DeletedAt          gorm.DeletedAt `gorm:"index"`
}

// tokenInsertMu closes the check-then-insert race between concurrent token
// creations in the same process.  The database transaction below additionally
// locks an existing token row on MySQL/PostgreSQL; the application-level lock
// is needed when no row exists yet.  The provider-scope check is intentionally
// kept in the model layer so every token creation path (HTTP, registration,
// jobs, and tests) observes the same invariant.
var tokenInsertMu sync.Mutex

const miniMaxH3MaxSeed = int64(1<<31 - 1)

func generateMiniMaxH3Seed() (int64, error) {
	randomSeed, err := rand.Int(rand.Reader, big.NewInt(miniMaxH3MaxSeed))
	if err != nil {
		return 0, fmt.Errorf("generate MiniMax-H3 seed: %w", err)
	}
	return randomSeed.Int64() + 1, nil
}

func (token *Token) Clean() {
	token.Key = ""
}

func MaskTokenKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return strings.Repeat("*", len(key))
	}
	if len(key) <= 8 {
		return key[:2] + "****" + key[len(key)-2:]
	}
	return key[:4] + "**********" + key[len(key)-4:]
}

func (token *Token) GetFullKey() string {
	return token.Key
}

func (token *Token) GetMaskedKey() string {
	return MaskTokenKey(token.Key)
}

func (token *Token) GetIpLimits() []string {
	// delete empty spaces
	//split with \n
	ipLimits := make([]string, 0)
	if token.AllowIps == nil {
		return ipLimits
	}
	cleanIps := strings.ReplaceAll(*token.AllowIps, " ", "")
	if cleanIps == "" {
		return ipLimits
	}
	ips := strings.Split(cleanIps, "\n")
	for _, ip := range ips {
		ip = strings.TrimSpace(ip)
		ip = strings.ReplaceAll(ip, ",", "")
		if ip != "" {
			ipLimits = append(ipLimits, ip)
		}
	}
	return ipLimits
}

func GetAllUserTokens(userId int, startIdx int, num int) ([]*Token, error) {
	return GetAllUserTokensInProvider(userId, 0, startIdx, num)
}

func GetAllUserTokensInProvider(userId int, providerId int, startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	var err error
	err = DB.Where("user_id = ? AND provider_id = ?", userId, providerId).Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	return tokens, err
}

// GetTokenByUserIdProviderAndName 按 (user_id, provider_id, name) 查询令牌，取最早创建的一条。
//
// 用于“扫码后复用同名 default 令牌”：同一用户在同一站点若已存在指定名称的令牌，
// 直接复用，避免重复创建。未找到时返回 gorm.ErrRecordNotFound。
func GetTokenByUserIdProviderAndName(userId int, providerId int, name string) (*Token, error) {
	if userId <= 0 || strings.TrimSpace(name) == "" {
		return nil, errors.New("user id 或令牌名称为空")
	}
	var token Token
	if err := DB.Where("user_id = ? AND provider_id = ? AND name = ?", userId, providerId, name).
		Order("id asc").First(&token).Error; err != nil {
		return nil, err
	}
	return &token, nil
}

// sanitizeLikePattern 校验并清洗用户输入的 LIKE 搜索模式。
// 规则：
//  1. 转义 ! 和 _（使用 ! 作为 ESCAPE 字符，兼容 MySQL/PostgreSQL/SQLite）
//  2. 连续的 % 合并为单个 %
//  3. 最多允许 2 个 %
//  4. 含 % 时（模糊搜索），去掉 % 后关键词长度必须 >= 2
//  5. 不含 % 时按精确匹配
func sanitizeLikePattern(input string) (string, error) {
	// 1. 先转义 ESCAPE 字符 ! 自身，再转义 _
	//    使用 ! 而非 \ 作为 ESCAPE 字符，避免 MySQL 中反斜杠的字符串转义问题
	input = strings.ReplaceAll(input, "!", "!!")
	input = strings.ReplaceAll(input, `_`, `!_`)

	// 2. 连续的 % 直接拒绝
	if strings.Contains(input, "%%") {
		return "", errors.New("搜索模式中不允许包含连续的 % 通配符")
	}

	// 3. 统计 % 数量，不得超过 2
	count := strings.Count(input, "%")
	if count > 2 {
		return "", errors.New("搜索模式中最多允许包含 2 个 % 通配符")
	}

	// 4. 含 % 时，去掉 % 后关键词长度必须 >= 2
	if count > 0 {
		stripped := strings.ReplaceAll(input, "%", "")
		if len(stripped) < 2 {
			return "", errors.New("使用模糊搜索时，关键词长度至少为 2 个字符")
		}
		return input, nil
	}

	// 5. 无 % 时，精确全匹配
	return input, nil
}

const searchHardLimit = 100

func SearchUserTokens(userId int, keyword string, token string, offset int, limit int) (tokens []*Token, total int64, err error) {
	return SearchUserTokensInProvider(userId, 0, keyword, token, offset, limit)
}

func SearchUserTokensInProvider(userId int, providerId int, keyword string, token string, offset int, limit int) (tokens []*Token, total int64, err error) {
	// model 层强制截断
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	if token != "" {
		token = strings.TrimPrefix(token, "sk-")
	}

	// 超量用户（令牌数超过上限）只允许精确搜索，禁止模糊搜索
	maxTokens := operation_setting.GetMaxUserTokens()
	hasFuzzy := strings.Contains(keyword, "%") || strings.Contains(token, "%")
	if hasFuzzy {
		count, err := CountUserTokensInProvider(userId, providerId)
		if err != nil {
			common.SysLog("failed to count user tokens: " + err.Error())
			return nil, 0, errors.New("获取令牌数量失败")
		}
		if int(count) > maxTokens {
			return nil, 0, errors.New("令牌数量超过上限，仅允许精确搜索，请勿使用 % 通配符")
		}
	}

	baseQuery := DB.Model(&Token{}).Where("user_id = ? AND provider_id = ?", userId, providerId)

	// 非空才加 LIKE 条件，空则跳过（不过滤该字段）
	if keyword != "" {
		keywordPattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}
	if token != "" {
		tokenPattern, err := sanitizeLikePattern(token)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where(commonKeyCol+" LIKE ? ESCAPE '!'", tokenPattern)
	}

	// 先查匹配总数（用于分页，受 maxTokens 上限保护，避免全表 COUNT）
	err = baseQuery.Limit(maxTokens).Count(&total).Error
	if err != nil {
		common.SysError("failed to count search tokens: " + err.Error())
		return nil, 0, errors.New("搜索令牌失败")
	}

	// 再分页查数据
	err = baseQuery.Order("id desc").Offset(offset).Limit(limit).Find(&tokens).Error
	if err != nil {
		common.SysError("failed to search tokens: " + err.Error())
		return nil, 0, errors.New("搜索令牌失败")
	}
	return tokens, total, nil
}

func ValidateUserToken(key string) (token *Token, err error) {
	return ValidateUserTokenInProvider(key, 0)
}

func ValidateUserTokenInProvider(key string, providerId int) (token *Token, err error) {
	return validateUserTokenInProvider(key, providerId, false)
}

// ValidateUserTokenInProviderForSubscription keeps token identity/status/
// provider/expiry validation intact while allowing an enabled token with a
// zero numeric balance to authenticate when its user has an active
// subscription in the same provider scope.  This exception is intentionally
// opt-in; ordinary token authentication retains the existing exhausted-token
// behavior.
func ValidateUserTokenInProviderForSubscription(key string, providerId int) (*Token, error) {
	return validateUserTokenInProvider(key, providerId, true)
}

func validateUserTokenInProvider(key string, providerId int, allowSubscriptionQuotaBypass bool) (token *Token, err error) {
	if key == "" {
		return nil, ErrTokenNotProvided
	}
	token, err = GetTokenByKey(key, false)
	if err == nil {
		allowZeroQuota := false
		if allowSubscriptionQuotaBypass && token != nil && !token.UnlimitedQuota &&
			token.RemainQuota == 0 &&
			(token.Status == common.TokenStatusEnabled || token.Status == common.TokenStatusExhausted) &&
			(token.ExpiredTime == -1 || token.ExpiredTime >= common.GetTimestamp()) {
			hasSubscription, subErr := HasActiveUserSubscription(token.UserId, providerId)
			if subErr != nil {
				return nil, fmt.Errorf("%w: %v", ErrDatabase, subErr)
			}
			allowZeroQuota = hasSubscription
		}
		return validateUserTokenRecordWithQuota(token, providerId, allowZeroQuota)
	}
	common.SysLog("ValidateUserToken: failed to get token: " + err.Error())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
}

// ValidateUserTokenByIds 用于已由短期能力票据绑定身份、但请求本身不携带 API key
// 的内部执行路径。它按主键和用户 ID 读取令牌，再复用 TokenAuth 的完整状态校验。
func ValidateUserTokenByIds(id int, userId int) (*Token, error) {
	token, err := GetTokenByIds(id, userId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTokenInvalid
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	// Redis 模式下令牌剩余额度和状态可能比数据库记录更新。先用主键绑定身份，
	// 再回到现有 key 缓存校验链，并确认缓存结果仍属于同一个令牌和用户。
	// This is an internal, identity-bound continuation just like TokenAuth;
	// use the subscription-aware validator so a zero-balance token can continue
	// a request funded by an active subscription.  The provider scope comes
	// from the already-bound row and is therefore not caller-controlled.
	if common.RedisEnabled {
		validated, err := ValidateUserTokenInProviderForSubscription(token.Key, token.ProviderId)
		if err != nil {
			return validated, err
		}
		if validated == nil || validated.Id != id || validated.UserId != userId {
			return validated, ErrTokenInvalid
		}
		return validated, nil
	}
	// Keep the same subscription exception when Redis is disabled.  Without
	// this, image client-stream tickets (which restore by token ID/user ID)
	// reject an otherwise valid subscription solely because the token's own
	// numeric balance is zero.
	allowZeroQuota := false
	if token != nil && !token.UnlimitedQuota && token.RemainQuota == 0 &&
		(token.Status == common.TokenStatusEnabled || token.Status == common.TokenStatusExhausted) &&
		(token.ExpiredTime == -1 || token.ExpiredTime >= common.GetTimestamp()) {
		hasSubscription, subErr := HasActiveUserSubscription(token.UserId, token.ProviderId)
		if subErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrDatabase, subErr)
		}
		allowZeroQuota = hasSubscription
	}
	return validateUserTokenRecordWithQuota(token, token.ProviderId, allowZeroQuota)
}

func validateUserTokenRecord(token *Token, providerId int) (*Token, error) {
	return validateUserTokenRecordWithQuota(token, providerId, false)
}

func validateUserTokenRecordWithQuota(token *Token, providerId int, allowZeroQuota bool) (*Token, error) {
	if token == nil || token.ProviderId != providerId {
		return token, ErrTokenInvalid
	}
	if token.Status == common.TokenStatusExpired ||
		(token.Status != common.TokenStatusEnabled &&
			!(allowZeroQuota && token.Status == common.TokenStatusExhausted)) {
		return token, ErrTokenInvalid
	}
	if token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
		if !common.RedisEnabled {
			token.Status = common.TokenStatusExpired
			if err := token.SelectUpdate(); err != nil {
				common.SysLog("failed to update token status" + err.Error())
			}
		}
		return token, ErrTokenInvalid
	}
	if !token.UnlimitedQuota && (token.RemainQuota < 0 || (token.RemainQuota == 0 && !allowZeroQuota)) {
		if !common.RedisEnabled {
			token.Status = common.TokenStatusExhausted
			if err := token.SelectUpdate(); err != nil {
				common.SysLog("failed to update token status" + err.Error())
			}
		}
		return token, ErrTokenInvalid
	}
	return token, nil
}

func GetTokenByIds(id int, userId int) (*Token, error) {
	if id == 0 || userId == 0 {
		return nil, errors.New("id 或 userId 为空！")
	}
	token := Token{Id: id, UserId: userId}
	var err error = nil
	err = DB.First(&token, "id = ? and user_id = ?", id, userId).Error
	return &token, err
}

func GetTokenByIdsInProvider(id int, userId int, providerId int) (*Token, error) {
	if id == 0 || userId == 0 {
		return nil, errors.New("id 或 userId 为空！")
	}
	token := Token{Id: id, UserId: userId, ProviderId: providerId}
	err := DB.First(&token, "id = ? and user_id = ? and provider_id = ?", id, userId, providerId).Error
	return &token, err
}

func GetTokenById(id int) (*Token, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	token := Token{Id: id}
	var err error = nil
	err = DB.First(&token, "id = ?", id).Error
	if shouldUpdateRedis(true, err) {
		gopool.Go(func() {
			if err := cacheSetToken(token); err != nil {
				common.SysLog("failed to update user status cache: " + err.Error())
			}
		})
	}
	return &token, err
}

// GetOrCreateTokenMiniMaxH3Seed returns the stable MiniMax-H3 seed assigned to a token.
func GetOrCreateTokenMiniMaxH3Seed(tokenId int) (int64, error) {
	if tokenId <= 0 {
		return 0, errors.New("token id is required")
	}

	var tokenSeed struct {
		Seed *int64 `gorm:"column:minimax_h3_seed"`
	}
	if err := DB.Model(&Token{}).
		Select("minimax_h3_seed").
		Where("id = ?", tokenId).
		Take(&tokenSeed).Error; err != nil {
		return 0, err
	}
	if tokenSeed.Seed != nil {
		return *tokenSeed.Seed, nil
	}

	candidate, err := generateMiniMaxH3Seed()
	if err != nil {
		return 0, err
	}
	if err := DB.Model(&Token{}).
		Where("id = ? AND minimax_h3_seed IS NULL", tokenId).
		Update("minimax_h3_seed", candidate).Error; err != nil {
		return 0, err
	}

	tokenSeed.Seed = nil
	if err := DB.Model(&Token{}).
		Select("minimax_h3_seed").
		Where("id = ?", tokenId).
		Take(&tokenSeed).Error; err != nil {
		return 0, err
	}
	if tokenSeed.Seed == nil {
		return 0, errors.New("MiniMax-H3 seed was not persisted")
	}
	return *tokenSeed.Seed, nil
}

// GetOrCreateUserMiniMaxH3Seed returns the stable MiniMax-H3 seed assigned to a user.
func GetOrCreateUserMiniMaxH3Seed(userId int) (int64, error) {
	if userId <= 0 {
		return 0, errors.New("user id is required")
	}

	var userSeed struct {
		Seed *int64 `gorm:"column:minimax_h3_seed"`
	}
	if err := DB.Model(&User{}).
		Select("minimax_h3_seed").
		Where("id = ?", userId).
		Take(&userSeed).Error; err != nil {
		return 0, err
	}
	if userSeed.Seed != nil {
		return *userSeed.Seed, nil
	}

	candidate, err := generateMiniMaxH3Seed()
	if err != nil {
		return 0, err
	}
	if err := DB.Model(&User{}).
		Where("id = ? AND minimax_h3_seed IS NULL", userId).
		Update("minimax_h3_seed", candidate).Error; err != nil {
		return 0, err
	}

	userSeed.Seed = nil
	if err := DB.Model(&User{}).
		Select("minimax_h3_seed").
		Where("id = ?", userId).
		Take(&userSeed).Error; err != nil {
		return 0, err
	}
	if userSeed.Seed == nil {
		return 0, errors.New("MiniMax-H3 user seed was not persisted")
	}
	return *userSeed.Seed, nil
}

func GetTokenByKey(key string, fromDB bool) (token *Token, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) && token != nil {
			gopool.Go(func() {
				if err := cacheSetToken(*token); err != nil {
					common.SysLog("failed to update user status cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		// Try Redis first
		token, err := cacheGetTokenByKey(key)
		if err == nil {
			return token, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Where(commonKeyCol+" = ?", key).First(&token).Error
	return token, err
}

func (token *Token) Insert() error {
	if token == nil || token.UserId <= 0 {
		return errors.New("user id is required")
	}

	tokenInsertMu.Lock()
	defer tokenInsertMu.Unlock()

	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}

	// Serialize token creation for this database user across application
	// instances. The user row always exists for a real token; locking it avoids
	// the check-then-insert race when the user has no tokens yet.
	userQuery := tx.Model(&User{}).Select("id").Where("id = ?", token.UserId)
	if !common.UsingSQLite {
		userQuery = userQuery.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var owner User
	if err := userQuery.First(&owner).Error; err != nil {
		return rollback(err)
	}

	// Lock an existing token row where supported.  This prevents two processes
	// from concurrently observing different provider scopes for a user. SQLite
	// serializes the write transaction itself and does not support FOR UPDATE.
	query := tx.Select("id", "provider_id").
		Where("user_id = ? AND provider_id <> ?", token.UserId, token.ProviderId).
		Order("id").Limit(1)
	if !common.UsingSQLite {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var conflicting Token
	err := query.First(&conflicting).Error
	if err == nil {
		return rollback(ErrTokenProviderConflict)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return rollback(err)
	}

	if err = tx.Create(token).Error; err != nil {
		return rollback(err)
	}
	if err = tx.Commit().Error; err != nil {
		return err
	}
	return nil
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (token *Token) Update() (err error) {
	defer func() {
		if shouldUpdateRedis(true, err) {
			gopool.Go(func() {
				err := cacheSetToken(*token)
				if err != nil {
					common.SysLog("failed to update token cache: " + err.Error())
				}
			})
		}
	}()
	err = DB.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota",
		"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry").Updates(token).Error
	return err
}

func (token *Token) SelectUpdate() (err error) {
	defer func() {
		if shouldUpdateRedis(true, err) {
			gopool.Go(func() {
				err := cacheSetToken(*token)
				if err != nil {
					common.SysLog("failed to update token cache: " + err.Error())
				}
			})
		}
	}()
	// This can update zero values
	return DB.Model(token).Select("accessed_time", "status").Updates(token).Error
}

func (token *Token) Delete() (err error) {
	defer func() {
		if shouldUpdateRedis(true, err) {
			gopool.Go(func() {
				err := cacheDeleteToken(token.Key)
				if err != nil {
					common.SysLog("failed to delete token cache: " + err.Error())
				}
			})
		}
	}()
	err = DB.Delete(token).Error
	return err
}

func (token *Token) IsModelLimitsEnabled() bool {
	return token.ModelLimitsEnabled
}

func (token *Token) GetModelLimits() []string {
	if token.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(token.ModelLimits, ",")
}

func (token *Token) GetModelLimitsMap() map[string]bool {
	limits := token.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func DisableModelLimits(tokenId int) error {
	token, err := GetTokenById(tokenId)
	if err != nil {
		return err
	}
	token.ModelLimitsEnabled = false
	token.ModelLimits = ""
	return token.Update()
}

func DeleteTokenById(id int, userId int) (err error) {
	return DeleteTokenByIdInProvider(id, userId, 0)
}

func DeleteTokenByIdInProvider(id int, userId int, providerId int) (err error) {
	// Why we need userId here? In case user want to delete other's token.
	if id == 0 || userId == 0 {
		return errors.New("id 或 userId 为空！")
	}
	token := Token{Id: id, UserId: userId, ProviderId: providerId}
	err = DB.Where(token).First(&token).Error
	if err != nil {
		return err
	}
	return token.Delete()
}

func IncreaseTokenQuota(id int, key string, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	return updateTokenBalance(DB, id, key, quota)
}

func DecreaseTokenQuota(id int, key string, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	return updateTokenBalance(DB, id, key, -quota)
}

// ReserveTokenQuota is for legacy token-only callers. Wallet reservations
// update both balances through WalletAccount.Reserve.
func ReserveTokenQuota(userID, id int, key string, quota int) error {
	if quota < 0 {
		return errors.New("negative token reservation")
	}
	db := DB.Where("user_id = ? AND (unlimited_quota = ? OR remain_quota >= ?)", userID, true, quota)
	err := updateTokenBalance(db, id, key, -quota)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrInsufficientTokenQuota
	}
	return err
}

// Legacy task adjustments must be visible to concurrent wallet reservations.
func updateTokenBalance(db *gorm.DB, id int, key string, delta int) error {
	if delta == 0 {
		return nil
	}
	if err := updateTokenBalanceTx(db, id, delta); err != nil {
		return err
	}
	if common.RedisEnabled {
		if err := cacheDeleteToken(key); err != nil {
			common.SysLog("invalidate token balance cache: " + err.Error())
		}
	}
	return nil
}

func updateTokenBalanceTx(db *gorm.DB, id, delta int) error {
	result := db.Model(&Token{}).Where("id = ?", id).Updates(map[string]any{
		"remain_quota":  gorm.Expr("remain_quota + ?", delta),
		"used_quota":    gorm.Expr("used_quota - ?", delta),
		"accessed_time": common.GetTimestamp(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func UpdateTokenTotalTokenUsed(id int, tokenUsed int) {
	if id <= 0 || tokenUsed <= 0 {
		return
	}
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTokenTotalTokenUsed, id, tokenUsed)
		return
	}
	updateTokenTotalTokenUsed(id, tokenUsed)
}

func updateTokenTotalTokenUsed(id int, tokenUsed int) {
	err := DB.Model(&Token{}).Where("id = ?", id).Update("total_token_used", gorm.Expr("total_token_used + ?", tokenUsed)).Error
	if err != nil {
		common.SysLog("failed to update token total token used: " + err.Error())
	}
}

// CountUserTokens returns total number of tokens for the given user, used for pagination
func CountUserTokens(userId int) (int64, error) {
	return CountUserTokensInProvider(userId, 0)
}

func CountUserTokensInProvider(userId int, providerId int) (int64, error) {
	var total int64
	err := DB.Model(&Token{}).Where("user_id = ? AND provider_id = ?", userId, providerId).Count(&total).Error
	return total, err
}

// BatchDeleteTokens 删除指定用户的一组令牌，返回成功删除数量
func BatchDeleteTokens(ids []int, userId int) (int, error) {
	return BatchDeleteTokensInProvider(ids, userId, 0)
}

func BatchDeleteTokensInProvider(ids []int, userId int, providerId int) (int, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids 不能为空！")
	}

	tx := DB.Begin()

	var tokens []Token
	if err := tx.Where("user_id = ? AND provider_id = ? AND id IN (?)", userId, providerId, ids).Find(&tokens).Error; err != nil {
		tx.Rollback()
		return 0, err
	}

	if err := tx.Where("user_id = ? AND provider_id = ? AND id IN (?)", userId, providerId, ids).Delete(&Token{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}

	if err := tx.Commit().Error; err != nil {
		return 0, err
	}

	if common.RedisEnabled {
		gopool.Go(func() {
			for _, t := range tokens {
				_ = cacheDeleteToken(t.Key)
			}
		})
	}

	return len(tokens), nil
}

func GetTokenKeysByIds(ids []int, userId int) ([]Token, error) {
	return GetTokenKeysByIdsInProvider(ids, userId, 0)
}

func GetTokenKeysByIdsInProvider(ids []int, userId int, providerId int) ([]Token, error) {
	var tokens []Token
	err := DB.Select("id", commonKeyCol).
		Where("user_id = ? AND provider_id = ? AND id IN (?)", userId, providerId, ids).
		Find(&tokens).Error
	return tokens, err
}

// InvalidateUserTokensCache 清理指定用户所有令牌在 Redis 中的缓存，
// 配合 InvalidateUserCache 使用，可在用户被禁用/删除时立即阻断其令牌的请求。
// 下一次请求将从数据库重新加载令牌及用户状态，从而立即识别出被禁用的用户。
func InvalidateUserTokensCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	if userId <= 0 {
		return errors.New("userId 无效")
	}
	var tokens []Token
	if err := DB.Unscoped().
		Select("id", commonKeyCol).
		Where("user_id = ?", userId).
		Find(&tokens).Error; err != nil {
		return err
	}
	var firstErr error
	for _, t := range tokens {
		if t.Key == "" {
			continue
		}
		if err := cacheDeleteToken(t.Key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
