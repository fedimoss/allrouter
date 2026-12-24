package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/registrationcaptcha"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/google/uuid"

	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

func Login(c *gin.Context) {
	if !common.PasswordLoginEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordLoginDisabled)
		return
	}
	var loginRequest LoginRequest
	err := json.NewDecoder(c.Request.Body).Decode(&loginRequest)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	username := loginRequest.Username
	password := loginRequest.Password
	if username == "" || password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := model.User{
		Username: username,
		Password: password,
	}
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	err = user.ValidateAndFillInProvider(providerId)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDatabase):
			common.SysLog(fmt.Sprintf("Login database error for user %s: %v", username, err))
			common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		case errors.Is(err, model.ErrUserEmptyCredentials):
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		case errors.Is(err, model.ErrProviderLoginConflict):
			common.ApiErrorMsg(c, "账号名冲突，请联系管理员处理")
		default:
			common.ApiErrorI18n(c, i18n.MsgUserUsernameOrPasswordError)
		}
		return
	}

	// 检查是否启用2FA
	if model.IsTwoFAEnabled(user.Id) {
		// 设置pending session，等待2FA验证
		session := sessions.Default(c)
		session.Set("pending_username", user.Username)
		session.Set("pending_user_id", user.Id)
		session.Set("pending_remember", loginRequest.Remember)
		err := session.Save()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message": i18n.T(c, i18n.MsgUserRequire2FA),
			"success": true,
			"data": map[string]interface{}{
				"require_2fa": true,
			},
		})
		return
	}

	setupLogin(&user, c, loginRequest.Remember)
}

// establishUserSession 把登录态写入 session 与 cookie。
// 密码登录、第三方 OAuth、微信扫码等所有登录入口都必须走这里，
// 避免出现第二处 session 写入逻辑导致字段或 cookie 属性不一致。
// rememberMe 为 true 时会话有效期为 30 天，否则 7 天。
func establishUserSession(c *gin.Context, user *model.User, rememberMe bool) error {
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	session := sessions.Default(c)
	session.Set("id", user.Id)
	session.Set("provider_id", providerId)
	session.Set("username", user.Username)
	session.Set("role", user.Role)
	session.Set("status", user.Status)
	session.Set("group", user.Group)
	maxAge := common.SessionMaxAgeDefault
	if rememberMe {
		maxAge = common.SessionMaxAgeExtended
	}
	// session.Options 会整体替换 cookie 配置，因此必须保留全局默认属性，只动态调整 MaxAge。
	session.Options(sessions.Options{
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   common.SessionCookieSecure && common.IPRequestAddress(c.Request) == "",
		SameSite: http.SameSiteStrictMode,
	})
	if err := session.Save(); err != nil {
		return err
	}
	// 清理旧版本曾因缺少 Path=/ 写出的同名 session cookie
	clearLegacySessionCookies(c)
	return nil
}

// buildLoginUserPayload 组装返回给前端的登录用户信息。
// 前端据此写入 localStorage.user（路由守卫、角色与模块权限都依赖它）。
func buildLoginUserPayload(user *model.User, providerId int) map[string]any {
	return map[string]any{
		"id":                user.Id,
		"provider_id":       providerId,
		"username":          user.Username,
		"display_name":      user.DisplayName,
		"role":              user.Role,
		"status":            user.Status,
		"group":             user.Group,
		"is_provider_owner": model.IsProviderOwner(user.Id),
		"permissions":       user.Permissions,
	}
}

// setup session & cookies and then return user info
func setupLogin(user *model.User, c *gin.Context, rememberMe bool) {
	if err := establishUserSession(c, user, rememberMe); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
		return
	}
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
		"data":    buildLoginUserPayload(user, providerId),
	})
}

func Logout(c *gin.Context) {
	session := sessions.Default(c)
	session.Clear()
	err := session.Save()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	// 清理旧版本曾因缺少 Path=/ 写出的同名 session cookie
	clearLegacySessionCookies(c)
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
	})
}

// clearLegacySessionCookies 清理旧版本曾因缺少 Path=/ 写出的同名 session cookie。
func clearLegacySessionCookies(c *gin.Context) {
	legacyPaths := []string{
		"/api/user",
		"/api/user/login",
		"/api/user/passkey/login",
		"/api/oauth",
		"/api/oauth/telegram",
	}
	for _, path := range legacyPaths {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     common.SessionCookieName(c.Request),
			Value:    "",
			Path:     path,
			MaxAge:   -1,
			Expires:  time.Unix(1, 0),
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
	}
}

func canManageTargetRole(c *gin.Context, targetRole int) bool {
	myRole := c.GetInt("role")
	if myRole == common.RoleRootUser || myRole > targetRole {
		return true
	}
	// 委托管理员（被授权 user 模块的普通用户）可管理普通用户；
	// 路由层 AdminOrModuleAuth 已确保其持有 user 模块权限
	return isDelegatedAdmin(c) && targetRole == common.RoleCommonUser
}

func ensureGlobalUserIdentityAvailable(c *gin.Context, excludeUserId int, username string, email string) bool {
	usernameConflict, emailConflict, err := model.UserIdentityConflictFieldsGlobally(excludeUserId, username, email)
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if emailConflict {
		common.ApiErrorI18n(c, i18n.MsgUserEmailExists)
		return false
	}
	if usernameConflict {
		common.ApiErrorI18n(c, i18n.MsgUserExists)
		return false
	}
	return true
}

func Register(c *gin.Context) {
	registrationCaptchaNoCache(c)
	if !common.RegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
		return
	}
	if !common.PasswordRegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordRegisterDisabled)
		return
	}
	var request struct {
		model.User
		CaptchaToken string `json:"captcha_token"`
	}
	err := common.DecodeJson(c.Request.Body, &request)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := request.User
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	scope, ok := registrationCaptchaScope(c, user.Email, false)
	if !ok {
		return
	}
	verifiedCaptcha, captchaErr := registrationcaptcha.CheckGrant(c.Request.Context(), request.CaptchaToken, scope)
	if captchaErr != nil {
		registrationCaptchaUnavailable(c, captchaErr)
		return
	}
	if !verifiedCaptcha {
		registrationCaptchaRequired(c)
		return
	}
	if common.EmailVerificationEnabled {
		if user.Email == "" || user.VerificationCode == "" {
			common.ApiErrorI18n(c, i18n.MsgUserEmailVerificationRequired)
			return
		}
		verified, verifyErr := common.VerifyCodeWithKey(c.Request.Context(), providerId, user.Email, user.VerificationCode, common.EmailVerificationPurpose)
		if verifyErr != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("failed to verify registration email code: %s", verifyErr.Error()))
			common.ApiErrorI18n(c, i18n.MsgRetryLater)
			return
		}
		if !verified {
			common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
			return
		}
	}
	if !ensureGlobalUserIdentityAvailable(c, 0, user.Username, user.Email) {
		return
	}
	affCode := user.AffCode // this code is the inviter's code, not the user's own code
	inviterId, _ := model.GetUserIdByAffCodeInProvider(providerId, affCode)
	cleanUser := model.User{
		ProviderId:  providerId,
		Username:    user.Username,
		Password:    user.Password,
		Email:       strings.TrimSpace(user.Email),
		DisplayName: user.Username,
		InviterId:   inviterId,
		Role:        common.RoleCommonUser, // 明确设置角色为普通用户
		// 服务端再次归一化，不能直接信任前端提交的时区字符串。
		Timezone:   normalizeRegistrationTimezone(user.Timezone),
		RegisterIp: getRegistrationIP(c),
	}
	cleanUser.SignupSource = strings.TrimSpace(user.SignupSource)
	// Keep the grant on form/email-code validation failures, but consume it
	// atomically before insertion so concurrent registration cannot replay it.
	consumed, captchaErr := registrationcaptcha.ConsumeGrant(c.Request.Context(), request.CaptchaToken, scope, registrationcaptcha.RegistrationPurpose)
	if captchaErr != nil {
		registrationCaptchaUnavailable(c, captchaErr)
		return
	}
	if !consumed {
		registrationCaptchaRequired(c)
		return
	}
	if err := cleanUser.Insert(inviterId); err != nil {
		common.ApiError(c, err)
		return
	}

	// 获取插入后的用户ID
	var insertedUser model.User
	if err := model.DB.Where("id = ?", cleanUser.Id).First(&insertedUser).Error; err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
		return
	}
	// 生成默认令牌
	if constant.GenerateDefaultToken {
		key, err := common.GenerateKey()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserDefaultTokenFailed)
			common.SysLog("failed to generate token key: " + err.Error())
			return
		}
		// 生成默认令牌
		token := model.Token{
			ProviderId:         providerId,
			UserId:             insertedUser.Id, // 使用插入后的用户ID
			Name:               cleanUser.Username + "的初始令牌",
			Key:                key,
			CreatedTime:        common.GetTimestamp(),
			AccessedTime:       common.GetTimestamp(),
			ExpiredTime:        -1,     // 永不过期
			RemainQuota:        500000, // 示例额度
			UnlimitedQuota:     true,
			ModelLimitsEnabled: false,
		}
		if setting.DefaultUseAutoGroup {
			token.Group = "auto"
		}
		if err := token.Insert(); err != nil {
			common.ApiErrorI18n(c, i18n.MsgCreateDefaultTokenErr)
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

// isDelegatedAdmin 判断当前请求是否来自"通过模块授权进入管理接口的普通用户"。
// 路由层的 AdminOrModuleAuth 中间件已确保此类用户持有对应模块权限。
func isDelegatedAdmin(c *gin.Context) bool {
	return c.GetInt("role") < common.RoleAdminUser
}

// delegatedHasModule 判断当前请求者是否为持有指定模块权限的主站(provider_id=0)普通用户，
// 用于控制器内部兜底校验（防止路由中间件放行后仍被硬编码角色判断拒绝）。
func delegatedHasModule(c *gin.Context, modules ...string) bool {
	if c.GetInt("role") >= common.RoleAdminUser {
		return false
	}
	userCache, err := model.GetUserCache(c.GetInt("id"))
	if err != nil {
		return false
	}
	return userCache.ProviderId == 0 && userCache.GetPermissionList().HasAny(modules...)
}

// delegatedCanManageTarget 模块授权的普通用户仅可管理主站(provider_id=0)的普通用户。
func delegatedCanManageTarget(target *model.User) bool {
	return target.Role == common.RoleCommonUser && target.ProviderId == 0
}

func GetAllUsers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	//根据ip 服务商站点查询用户
	ip := c.Query("ipClient")

	providerId := c.Query("provider_id")

	users, total, err := model.GetAllUsers(ip, providerId, pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)

	common.ApiSuccess(c, pageInfo)
	return
}

func SearchUsers(c *gin.Context) {
	keyword := c.Query("keyword")
	group := c.Query("group")
	//根据ip 服务商站点查询用户
	ip := c.Query("ipClient")
	providerId := c.Query("provider_id")
	pageInfo := common.GetPageQuery(c)
	users, total, err := model.SearchUsers(keyword, group, ip, providerId, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		if !isDelegatedAdmin(c) || !delegatedCanManageTarget(user) {
			common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user,
	})
	return
}

func GenerateAccessToken(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// get rand int 28-32
	randI := common.GetRandomInt(4)
	key, err := common.GenerateRandomKey(29 + randI)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgGenerateFailed)
		common.SysLog("failed to generate key: " + err.Error())
		return
	}
	user.SetAccessToken(key)

	if model.DB.Where("access_token = ?", user.AccessToken).First(user).RowsAffected != 0 {
		common.ApiErrorI18n(c, i18n.MsgUuidDuplicate)
		return
	}

	if err := user.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AccessToken,
	})
	return
}

// TransferAffQuota 将当前用户的全部待划转邀请额度转入站内奖励余额。
// 划转金额不从请求体读取，避免客户端指定部分金额或提交过期额度。
func TransferAffQuota(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	err = user.TransferAllAffQuotaToQuota()
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserTransferFailed, map[string]any{"Error": err.Error()})
		return
	}
	common.ApiSuccessI18n(c, i18n.MsgUserTransferSuccess, nil)
}

func GetAffCode(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if user.AffCode == "" {
		user.AffCode = common.GetRandomString(4)
		if err := user.Update(false); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AffCode,
	})
	return
}

func getInviteeFinancialSummary(inviterId *int, displayInfo model.DisplayCurrencyInfo) (gin.H, error) {
	var (
		summary *model.InviteeFinancialAggregation
		err     error
	)
	if inviterId == nil {
		summary, err = model.GetAllInviteeFinancialAggregation()
	} else {
		summary, err = model.GetInviteeFinancialAggregation(*inviterId)
	}
	if err != nil {
		return nil, err
	}
	// 被邀请人消费返佣总额: 普通用户按自己作为邀请人汇总, 管理员汇总全平台。
	// 口径与返利明细弹窗一致(含一、二级返佣), rebate_quota 为内部额度, 统一换算为展示币种。
	var rebateQuotaSum int64
	if inviterId == nil {
		rebateQuotaSum, err = model.SumAllConsumeRebateQuota()
	} else {
		rebateQuotaSum, err = model.SumConsumeRebateQuotaByInviter(*inviterId)
	}
	if err != nil {
		return nil, err
	}
	return gin.H{
		"topup_quota":  convertUsdToDisplay(summary.TopupFiatMoney+cryptoUsdtToUsd(summary.TopupCryptoMoney), displayInfo),
		"quota":        convertQuotaToDisplay(int(summary.QuotaSum), displayInfo),
		"used_quota":   convertQuotaToDisplay(int(summary.UsedQuotaSum), displayInfo),
		"rebate_quota": convertQuotaToDisplay(int(rebateQuotaSum), displayInfo), // 被邀请人累计返佣
	}, nil
}

// 邀请记录列表(管理员)
func GetUserAffRecords(c *gin.Context) {
	pageInfo := common.GetPageQuery(c) // 分页信息

	// 获取展示币种信息，计算各项展示金额
	displayInfo := getDisplayCurrencyForUser(c)

	// 获取全部邀请记录
	records, total, err := model.GetUserAffRecords(pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteeIDs := make([]int, 0, len(records))
	for _, record := range records {
		inviteeIDs = append(inviteeIDs, record.InviteeId)
	}
	topupSums, err := model.GetUsersTopupMoneySum(inviteeIDs)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteeSummary, err := getInviteeFinancialSummary(nil, displayInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 因为convertQuotaToDisplay后是小数, 用原有model必须转为整数, 影响精度
	displayRecords := make([]gin.H, 0, len(records))
	for _, record := range records {
		displayRecords = append(displayRecords, gin.H{
			"id":                 record.Id,
			"inviter_id":         record.InviterId,
			"invitee_id":         record.InviteeId,
			"invitee_name":       record.InviteeName,
			"invitee_email":      record.InviteeEmail,
			"register_time":      record.RegisterTime,
			"reward_quota":       convertQuotaToDisplay(record.RewardQuota, displayInfo),
			"invitee_quota":      convertQuotaToDisplay(record.InviteeQuota, displayInfo),     // 被邀请人余额
			"invitee_used_quota": convertQuotaToDisplay(record.InviteeUsedQuota, displayInfo), // 被邀请人消耗
			"topup_quota":        convertUsdToDisplay(topupSums[record.InviteeId].FiatMoney+cryptoUsdtToUsd(topupSums[record.InviteeId].CryptoMoney), displayInfo),
			"created_at":         record.CreatedAt,
		})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(displayRecords)
	common.ApiSuccess(c, gin.H{
		"page":            pageInfo.Page,
		"page_size":       pageInfo.PageSize,
		"total":           pageInfo.Total,
		"items":           pageInfo.Items,
		"display_symbol":  displayInfo.Symbol, // 展示币种符号
		"invitee_summary": inviteeSummary,
	})
}

// 指定用户邀请来的用户列表（管理员）
func GetUserInvitees(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId, err := strconv.Atoi(c.Param("id"))
	if err != nil || userId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	var inviter model.User
	if err := model.DB.Unscoped().Omit("password").Where("id = ?", userId).First(&inviter).Error; err != nil {
		common.ApiError(c, err)
		return
	}

	users, total, err := model.GetInvitedUsersByInviterId(userId, pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)
	common.ApiSuccess(c, gin.H{
		"inviter": gin.H{
			"id":           inviter.Id,
			"username":     inviter.Username,
			"display_name": inviter.DisplayName,
			"role":         inviter.Role,
			"aff_count":    inviter.AffCount,
		},
		"page":      pageInfo.Page,
		"page_size": pageInfo.PageSize,
		"total":     pageInfo.Total,
		"items":     pageInfo.Items,
	})
}

// 邀请记录列表(用户)
func GetSelfAffRecords(c *gin.Context) {
	pageInfo := common.GetPageQuery(c) // 分页信息
	userId := c.GetInt("id")           // 用户ID

	// 获取展示币种信息，计算各项展示金额
	displayInfo := getDisplayCurrencyForUser(c)

	// 获取用户邀请记录
	records, total, err := model.GetSelfAffRecords(userId, strings.TrimSpace(c.Query("keyword")), pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteeIDs := make([]int, 0, len(records))
	for _, record := range records {
		inviteeIDs = append(inviteeIDs, record.InviteeId)
	}
	topupSums, err := model.GetUsersTopupMoneySum(inviteeIDs)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteeSummary, err := getInviteeFinancialSummary(&userId, displayInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 因为convertQuotaToDisplay后是小数, 用原有model必须转为整数, 影响精度
	displayRecords := make([]gin.H, 0, len(records))
	for _, record := range records {
		displayRecords = append(displayRecords, gin.H{
			"id":                 record.Id,
			"inviter_id":         record.InviterId,
			"invitee_id":         record.InviteeId,
			"invitee_name":       record.InviteeName,
			"invitee_email":      record.InviteeEmail,
			"register_time":      record.RegisterTime,
			"reward_quota":       convertQuotaToDisplay(record.RewardQuota, displayInfo),
			"invitee_quota":      convertQuotaToDisplay(record.InviteeQuota, displayInfo),     // 被邀请人余额
			"invitee_used_quota": convertQuotaToDisplay(record.InviteeUsedQuota, displayInfo), // 被邀请人消耗
			"topup_quota":        convertUsdToDisplay(topupSums[record.InviteeId].FiatMoney+cryptoUsdtToUsd(topupSums[record.InviteeId].CryptoMoney), displayInfo),
			"created_at":         record.CreatedAt,
		})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(displayRecords)
	common.ApiSuccess(c, gin.H{
		"page":            pageInfo.Page,
		"page_size":       pageInfo.PageSize,
		"total":           pageInfo.Total,
		"items":           pageInfo.Items,
		"display_symbol":  displayInfo.Symbol, // 展示币种符号
		"invitee_summary": inviteeSummary,
	})
}

// 返利记录列表
func GetTopUpRebateRecords(c *gin.Context) {
	pageInfo := common.GetPageQuery(c) // 分页信息
	userId, err := strconv.Atoi(c.Query("user_id"))
	if err != nil || userId <= 0 {
		common.ApiError(c, errors.New("invalid user_id"))
		return
	}

	// 获取展示币种信息，计算各项展示金额
	displayInfo := getDisplayCurrencyForUser(c)

	currentUserId := c.GetInt("id")

	// 获取用户充值返利记录
	records, total, err := model.GetConsumeRebateRecordsByInviterAndInviteeId(currentUserId, userId, 1, pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 计算用户充值返利额度总和
	totalRebateQuota, err := model.SumConsumeRebateQuotaByInviterAndInviteeId(currentUserId, userId, 1)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	level2TotalRebateQuota, err := model.SumLevel2ConsumeRebateQuotaByInviterAndParentInviteeId(currentUserId, userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 因为convertQuotaToDisplay后是小数, 用原有model必须转为整数, 影响精度
	displayRecords := make([]gin.H, 0, len(records))
	for _, record := range records {
		displayRecords = append(displayRecords, gin.H{
			"rebate_quota": convertQuotaToDisplay8Decimal(record.RebateQuota, displayInfo),
			"created_at":   record.CreatedAt,
		})
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(displayRecords)
	common.ApiSuccess(c, gin.H{
		"page":               pageInfo.Page,
		"page_size":          pageInfo.PageSize,
		"total":              pageInfo.Total,
		"items":              pageInfo.Items,                                                    // 返利记录列表
		"total_rebate_quota": convertQuotaToDisplay8Decimal(int(totalRebateQuota), displayInfo), // 充值返利额度总和
		"level2_total_rebate_quota": convertQuotaToDisplay8Decimal(
			int(level2TotalRebateQuota),
			displayInfo,
		),
		"invitee_id":     userId,             // 被邀请人ID
		"display_symbol": displayInfo.Symbol, // 展示币种符号
	})
}

func GetSelf(c *gin.Context) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	id := c.GetInt("id")
	userRole := c.GetInt("role")
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 计算充值金额
	totalTopupQuota, err := model.SumTopUpByUserId(id, 0, 0, model.TopUpBizTypePayment)
	if err != nil {
		common.SysError("failed to get user topup quota: " + err.Error())
	}

	// 计算订阅总金额
	totalSubscriptionQuota, err := model.SumTopUpByUserId(id, 0, 0, model.TopUpBizTypeSubscription)
	if err != nil {
		common.SysError("failed to get user topup quota: " + err.Error())
	}
	//相加获取总充值金额
	totalTopupQuota += totalSubscriptionQuota

	// 计算福利奖励总额
	var welfareQuota float64

	// 1. 兑换码奖励
	var redemptionQuota int64
	redemptionResult := model.DB.Model(&model.Redemption{}).
		Select("COALESCE(SUM(quota), 0)").
		Where("used_user_id = ? AND status = ?", id, common.RedemptionCodeStatusUsed).
		Scan(&redemptionQuota)
	if redemptionResult.Error != nil {
		common.SysError("failed to get user redemption quota: " + redemptionResult.Error.Error())
	}

	// 2. 签到奖励
	var checkinQuota int64
	checkinResult := model.DB.Model(&model.Checkin{}).
		Select("COALESCE(SUM(quota_awarded), 0)").
		Where("user_id = ?", id).
		Scan(&checkinQuota)
	if checkinResult.Error != nil {
		common.SysError("failed to get user checkin quota: " + checkinResult.Error.Error())
	}

	// 3. 邀请转移奖励（邀请历史总额 - 邀请剩余额度）
	var inviteTransferQuota int64
	if user.AffHistoryQuota > 0 {
		inviteTransferQuota = int64(user.AffHistoryQuota - user.AffQuota)
	}

	// 5 消费返利(被邀请人使用充值额度消费,邀请人会被返利)
	var consumeRebatesQuota int64
	consumeRebatesResult := model.DB.Model(&model.ConsumeRebate{}).
		Select("COALESCE(SUM(rebate_quota), 0)").
		Where("inviter_id = ? ", id).
		Scan(&consumeRebatesQuota)
	if consumeRebatesResult.Error != nil {
		common.SysError("failed to get user consume rebates quota: " + consumeRebatesResult.Error.Error())
	}

	// 福利奖励总额 = 兑换码 + 签到 + 邀请转移 + 消费返利(单位是token数,要转化为金额)
	welfareQuota_token := redemptionQuota + checkinQuota + inviteTransferQuota + consumeRebatesQuota
	welfareQuota_amount := float64(welfareQuota_token) / common.QuotaPerUnit
	// 4. 新用户注册赠送奖励
	newuserQuota, err := model.GetUserNewUserRewardQuota(id)
	if err != nil {
		common.SysError("failed to get user newuser quota: " + err.Error())
		newuserQuota = 0
	}
	inviteeQuota, err := model.GetUserInviteeRewardQuota(id)
	if err != nil {
		common.SysError("failed to get user invitee quota: " + err.Error())
		inviteeQuota = 0
	}

	// 最终福利奖励总额（金额单位，float64）
	welfareQuota = welfareQuota_amount + newuserQuota + inviteeQuota

	// 获取指定时间范围内的请求成功次数和失败次数
	var requestResult model.RequestCountResult
	if userRole == common.RoleRootUser || userRole == common.RoleAdminUser {
		requestResult, _ = model.CountRequestLogs(startTimestamp, endTimestamp, 0)
	} else {
		requestResult, _ = model.CountRequestLogs(startTimestamp, endTimestamp, id)
	}
	// 指定时间范围内的请求次数
	periodRequestCount := requestResult.SuccessCount + requestResult.ErrorCount

	// 和昨天的请求次数比较
	var yesterdayChange string
	oneDay := int64(24 * 60 * 60)
	yesterdayStart := startTimestamp - oneDay
	yesterdayEnd := endTimestamp - oneDay
	var yesterdayResult model.RequestCountResult
	if userRole == common.RoleRootUser || userRole == common.RoleAdminUser {
		yesterdayResult, _ = model.CountRequestLogs(yesterdayStart, yesterdayEnd, 0)
	} else {
		yesterdayResult, _ = model.CountRequestLogs(yesterdayStart, yesterdayEnd, id)
	}
	yesterdayCount := yesterdayResult.SuccessCount + yesterdayResult.ErrorCount
	requestCountDelta := periodRequestCount - yesterdayCount
	if requestCountDelta == 0 {
		yesterdayChange = "0"
	} else {
		yesterdayChange = fmt.Sprintf("%+d", requestCountDelta)
	}

	// 全部请求次数（无时间限制）
	var totalRequestResult model.RequestCountResult
	if userRole == common.RoleRootUser || userRole == common.RoleAdminUser {
		totalRequestResult, _ = model.CountRequestLogs(0, 0, 0)
	} else {
		totalRequestResult, _ = model.CountRequestLogs(0, 0, id)
	}
	totalRequestCount := totalRequestResult.SuccessCount + totalRequestResult.ErrorCount

	// Hide admin remarks: set to empty to trigger omitempty tag, ensuring the remark field is not included in JSON returned to regular users
	user.Remark = ""

	// 计算用户权限信息
	permissions := calculateUserPermissions(userRole)

	// 获取用户设置并提取sidebar_modules
	userSetting := user.GetSetting()

	// 获取展示币种信息，计算各项展示金额
	displayInfo := getDisplayCurrencyForUser(c)
	wechatId := user.WeChatId
	if providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId); providerId > 0 {
		if scopedWechatId, scopeErr := model.GetWechatIdForUserInProvider(providerId, user); scopeErr != nil {
			common.SysLog("failed to load provider-scoped WeChat identity: " + scopeErr.Error())
		} else {
			wechatId = scopedWechatId
		}
	}
	var allUsersTotalTokenUsed int64
	if userRole == common.RoleRootUser || userRole == common.RoleAdminUser {
		if total, err := model.SumAllUsersTotalTokenUsed(); err == nil {
			allUsersTotalTokenUsed = total
		} else {
			common.SysError("failed to get all users total token used: " + err.Error())
		}
	}

	// 构建响应数据，包含用户信息和权限
	// provider_id 返回域名租户上下文（与 setupLogin 及 /api/status 的 site_provider_id 一致），
	// 而非用户记录的归属站点：服务商属主的账号注册在主站(provider_id=0)，
	// 若此处返回记录值，前端刷新用户信息后会把主站授权菜单（"管理员"分组）带到服务商站点。
	responseData := map[string]interface{}{
		"id":                        user.Id,
		"provider_id":               common.GetContextKeyInt(c, constant.ContextKeyProviderId),
		"username":                  user.Username,
		"display_name":              user.DisplayName,
		"avatar":                    user.Avatar,
		"role":                      user.Role,
		"status":                    user.Status,
		"email":                     user.Email,
		"github_id":                 user.GitHubId,
		"discord_id":                user.DiscordId,
		"oidc_id":                   user.OidcId,
		"wechat_id":                 wechatId,
		"telegram_id":               user.TelegramId,
		"group":                     user.Group,
		"quota":                     user.Quota,                                           // 原始内部额度（前端按 display_rate 换算展示）
		"reward_quota":              user.RewardQuota,                                     // 原始奖励剩余额度
		"reward_quota_display":      convertQuotaToDisplay(user.RewardQuota, displayInfo), // 转换后的奖励剩余额度
		"used_quota":                user.UsedQuota,                                       // 原始已消费额度（前端按 display_rate 换算展示）
		"total_token_used":          user.TotalTokenUsed,
		"display_symbol":            displayInfo.Symbol,   // 展示币种符号
		"display_currency":          displayInfo.Currency, // 展示币种代码（USD/CNY）
		"display_rate":              displayInfo.Rate,     // 展示币种汇率（相对 1 美元，USD 为 1）
		"request_count":             periodRequestCount,   // 请求次数
		"request_count_change":      yesterdayChange,      // 和昨天相比的变化
		"total_count":               totalRequestCount,    // 统计次数
		"aff_code":                  user.AffCode,
		"aff_count":                 user.AffCount,
		"aff_quota":                 user.AffQuota,                                            // 原始邀请额度，前端划转接口使用
		"aff_quota_display":         convertQuotaToDisplay(user.AffQuota, displayInfo),        // 转换后的邀请额度，前端展示使用
		"aff_history_quota":         user.AffHistoryQuota,                                     // 原始历史邀请收益
		"aff_history_quota_display": convertQuotaToDisplay(user.AffHistoryQuota, displayInfo), // 转换后的历史邀请收益，前端展示使用
		"total_topup_quota":         totalTopupQuota,
		"welfare_quota":             convertUsdToDisplay(welfareQuota, displayInfo), // 转换后的奖励
		"inviter_id":                user.InviterId,
		"linux_do_id":               user.LinuxDOId,
		"setting":                   user.Setting,
		"stripe_customer":           user.StripeCustomer,
		"phone_country_code":        user.PhoneCountryCode,
		"phone_number":              user.PhoneNumber,
		"timezone":                  user.Timezone,
		"sidebar_modules":           userSetting.SidebarModules, // 正确提取sidebar_modules字段
		"permissions":               permissions,                // 新增权限字段
		"module_permissions":        user.Permissions,           // 授予普通用户的页面级模块权限
	}
	if userRole == common.RoleRootUser || userRole == common.RoleAdminUser {
		responseData["all_users_total_token_used"] = allUsersTotalTokenUsed
	}

	responseData["is_provider_owner"] = model.IsProviderOwner(user.Id)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responseData,
	})
	return
}

// 计算用户权限的辅助函数
func calculateUserPermissions(userRole int) map[string]interface{} {
	permissions := map[string]interface{}{}

	// 根据用户角色计算权限
	if userRole == common.RoleRootUser {
		// 超级管理员不需要边栏设置功能
		permissions["sidebar_settings"] = false
		permissions["sidebar_modules"] = map[string]interface{}{}
	} else if userRole == common.RoleAdminUser {
		// 管理员可以设置边栏，但不包含系统设置功能
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": map[string]interface{}{
				"setting": false, // 管理员不能访问系统设置
			},
		}
	} else {
		// 普通用户只能设置个人功能，不包含管理员区域
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": false, // 普通用户不能访问管理员区域
		}
	}

	return permissions
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfig(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}
	//商家区域 -所有用户都能访问
	defaultConfig["merchant"] = map[string]interface{}{
		"enabled":       true,
		"oauth":         true,
		"certification": true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"callLog":    true,
			"provider":   true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"callLog":    true,
			"provider":   true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := json.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

func GetUserModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		id = c.GetInt("id")
	}
	user, err := model.GetUserCache(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	groups := service.GetUserUsableGroups(user.Group)
	// 收集用户可用分组；后续按分组筛选首选渠道，避免跨分组误判。
	groupNames := make([]string, 0, len(groups))
	for group := range groups {
		groupNames = append(groupNames, group)
	}

	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	var (
		models            []string
		videoPanels       map[string]string
		videoCapabilities map[string]service.SeedanceCapabilities
	)
	if providerId > 0 {
		// 分站必须复用模型广场的可见定价链路，不能从主站全量 abilities 回退。
		visiblePricing, baseByPublic, viewErr := loadProviderPricingView(
			providerId,
			filterHiddenMarketplacePricing(model.GetPricing()),
		)
		if viewErr != nil {
			common.ApiError(c, viewErr)
			return
		}
		usableGroup, _, _ := getPricingVisibilityContext(c)
		visiblePricing = filterPricingByUsableGroups(visiblePricing, usableGroup)
		models = visiblePricingModelNames(visiblePricing)
		baseModels := providerBaseModelNames(models, baseByPublic)
		owners := loadPreferredModelOwnerChannels(baseModels, groupNames)
		// 视频能力按 base model 判断，但面板和能力的 key 必须使用分站 public model。
		videoPanels, videoCapabilities = buildVideoCapabilitiesForPublicModels(models, baseByPublic, owners)
	} else {
		// 主站保持原有逻辑：按用户分组读取 abilities，visible_only 控制广场隐藏过滤。
		for group := range groups {
			for _, g := range model.GetGroupEnabledModels(group) {
				if !common.StringsContains(models, g) {
					models = append(models, g)
				}
			}
		}
		if c.Query("visible_only") == "true" {
			models = filterMarketplaceHiddenModelNames(models)
		}
		owners := loadPreferredModelOwnerChannels(models, groupNames)
		videoPanels, videoCapabilities = buildVideoCapabilities(models, owners)
	}

	c.JSON(http.StatusOK, gin.H{
		"success":            true,
		"message":            "",
		"data":               models,
		"video_panels":       videoPanels,
		"video_capabilities": videoCapabilities,
	})
	return
}

// loadPreferredModelOwnerChannels 查询首选渠道；失败时降级为空映射，不能阻断模型列表。
func loadPreferredModelOwnerChannels(modelNames []string, groups []string) map[string]model.PreferredModelOwnerChannel {
	owners, err := model.GetPreferredModelOwnerChannels(modelNames, groups)
	if err != nil {
		common.SysLog("GetPreferredModelOwnerChannels error: " + err.Error())
		return map[string]model.PreferredModelOwnerChannel{}
	}
	return owners
}

// visiblePricingModelNames 提取并排序分站可见模型名；分站展示的是 public model。
func visiblePricingModelNames(pricing []model.Pricing) []string {
	seen := make(map[string]struct{}, len(pricing))
	models := make([]string, 0, len(pricing))
	for _, item := range pricing {
		name := strings.TrimSpace(item.ModelName)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		models = append(models, name)
	}
	sort.Strings(models)
	return models
}

// providerBaseModelNames 把 public model 列表转换成去重后的主站 base model 列表。
func providerBaseModelNames(publicModels []string, baseByPublic map[string]string) []string {
	seen := make(map[string]struct{}, len(publicModels))
	baseModels := make([]string, 0, len(publicModels))
	for _, publicModel := range publicModels {
		baseModel := strings.TrimSpace(baseByPublic[publicModel])
		if baseModel == "" {
			// 兼容：映射缺失时保留 public 名称，避免整个模型被误删。
			baseModel = publicModel
		}
		if _, ok := seen[baseModel]; ok {
			continue
		}
		seen[baseModel] = struct{}{}
		baseModels = append(baseModels, baseModel)
	}
	return baseModels
}

func buildVideoCapabilities(modelNames []string, owners map[string]model.PreferredModelOwnerChannel) (map[string]string, map[string]service.SeedanceCapabilities) {
	return buildVideoCapabilitiesWithBaseModel(modelNames, owners, func(modelName string) string {
		return modelName
	})
}

// buildVideoCapabilitiesForPublicModels 用 public model 作为返回 key，用 base model 判断视频能力。
func buildVideoCapabilitiesForPublicModels(publicModels []string, baseByPublic map[string]string, owners map[string]model.PreferredModelOwnerChannel) (map[string]string, map[string]service.SeedanceCapabilities) {
	return buildVideoCapabilitiesWithBaseModel(publicModels, owners, func(publicModel string) string {
		if baseModel := strings.TrimSpace(baseByPublic[publicModel]); baseModel != "" {
			return baseModel
		}
		return publicModel
	})
}

func buildVideoCapabilitiesWithBaseModel(modelNames []string, owners map[string]model.PreferredModelOwnerChannel, baseModelFor func(string) string) (map[string]string, map[string]service.SeedanceCapabilities) {
	panels := make(map[string]string)
	capabilities := make(map[string]service.SeedanceCapabilities)
	for _, modelName := range modelNames {
		baseModelName := strings.TrimSpace(baseModelFor(modelName))
		if baseModelName == "" {
			baseModelName = modelName
		}
		// 没有首选渠道信息时 owner 为零值，后续会按模型名兜底判断。
		owner := owners[baseModelName]
		upstreamModel := baseModelName
		// 公开模型名可能被渠道重定向；能力必须按真实上游名判断。
		// 解析失败时保留公开名，避免因配置错误直接丢弃模型。
		if owner.ModelMapping != "" {
			resolved, _, resolveErr := model.ResolveMappedModelName(owner.ModelMapping, baseModelName)
			if resolveErr != nil {
				// 映射配置错误只记录日志，继续用公开名判断。
				common.SysLog("resolve model mapping for " + modelName + " failed: " + resolveErr.Error())
			} else {
				// 解析成功才覆盖上游模型名。
				upstreamModel = resolved
			}
		}
		// 混合渠道按映射后的模型选择面板，不能用整条渠道或公开别名前缀判断。
		if owner.ChannelType == constant.ChannelTypeNewAPIVideo && constant.IsMiniMaxH3Model(upstreamModel) {
			if upstreamModel == constant.ModelMiniMaxH3Ref2va { // 参考视频用单独面板
				panels[modelName] = "minimax_h3_ref2va"
			} else { // 普通 H3 面板
				panels[modelName] = "minimax_h3"
			}
			continue // 已选定面板，不再按 Seedance 规则判断
		}
		if owner.ChannelType != constant.ChannelTypeDoubaoVideo && !service.IsSeedanceModelName(upstreamModel) {
			continue
		}
		// 同一份能力矩阵同时供前端限制和后端校验使用，避免两套规则漂移。
		panelCapabilities := service.SeedanceCapabilitiesForModel(upstreamModel)
		// 面板类型和能力都按公开模型名作为 key，前端直接用模型名索引。
		panels[modelName] = panelCapabilities.Panel
		capabilities[modelName] = panelCapabilities
	}
	return panels, capabilities
}

func UpdateUser(c *gin.Context) {
	var updatedUser model.User
	err := json.NewDecoder(c.Request.Body).Decode(&updatedUser)
	if err != nil || updatedUser.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if updatedUser.Password == "" {
		updatedUser.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&updatedUser); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	originUser, err := model.GetUserById(updatedUser.Id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	updatedUser.Username = strings.TrimSpace(updatedUser.Username)
	myRole := c.GetInt("role")
	if myRole <= originUser.Role && myRole != common.RoleRootUser {
		if !isDelegatedAdmin(c) || !delegatedCanManageTarget(originUser) {
			common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
			return
		}
		// 委托管理员（被授权 user 模块的普通用户）不可变更目标角色
		updatedUser.Role = originUser.Role
	}
	if myRole <= updatedUser.Role && myRole != common.RoleRootUser {
		if !isDelegatedAdmin(c) || updatedUser.Role != originUser.Role {
			common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
			return
		}
	}
	if updatedUser.Password == "$I_LOVE_U" {
		updatedUser.Password = "" // rollback to what it should be
	}
	if updatedUser.Username != "" && updatedUser.Username != originUser.Username {
		if !ensureGlobalUserIdentityAvailable(c, updatedUser.Id, updatedUser.Username, "") {
			return
		}
	}
	updatedUser.Email = strings.TrimSpace(updatedUser.Email)
	if updatedUser.Email != "" && updatedUser.Email != originUser.Email {
		if !ensureGlobalUserIdentityAvailable(c, updatedUser.Id, "", updatedUser.Email) {
			return
		}
	}
	updateEmail := updatedUser.Email != "" && updatedUser.Email != originUser.Email
	updatePassword := updatedUser.Password != ""
	// Edit() 是指针接收者方法，内部会用数据库旧值回写整个结构体，
	// 必须先捕获请求提交的模块权限，否则保存的是旧值
	requestPermissions := updatedUser.Permissions
	// 消费分佣资格同样先捕获提交值，用于保存后的变更检测与邮件通知
	newRebateEnabled := updatedUser.InviteConsumeRebateEnabled == 1   // 更新消费分佣资格开关, 1 表示开启
	originRebateEnabled := originUser.InviteConsumeRebateEnabled == 1 // 旧值,  1 表示开启
	if err := updatedUser.Edit(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}
	// 模块权限仅超管可写：nil 表示请求未提交该字段（保持不变），空数组表示清空全部授权
	if myRole == common.RoleRootUser && originUser.Role == common.RoleCommonUser && requestPermissions != nil {
		if err := model.UpdateUserPermissions(originUser.Id, model.SanitizePermissionModules(originUser.ProviderId, requestPermissions)); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if updateEmail {
		if err := model.UpdateUserProfile(updatedUser.Id, map[string]interface{}{"email": updatedUser.Email}); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	// 服务商站点用户的消费分佣资格开关变化时发送变更通知
	// （发件配置跟随用户所属服务商，与分站内编辑的行为保持一致）；
	// 邮件发送结果不影响开关保存，仅在未发送时把提示带回给前端展示
	message := ""
	if originUser.ProviderId > 0 && newRebateEnabled != originRebateEnabled {
		message = notifyInviteRebateChange(c, updatedUser.Id, newRebateEnabled, originUser.ProviderId)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": message,
	})
	return
}

func AdminClearUserBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	bindingType := strings.ToLower(strings.TrimSpace(c.Param("binding_type")))
	if bindingType == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		if !isDelegatedAdmin(c) || !delegatedCanManageTarget(user) {
			common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
			return
		}
	}

	if err := user.ClearBinding(bindingType); err != nil {
		common.ApiError(c, err)
		return
	}

	model.RecordLog(user.Id, model.LogTypeManage, fmt.Sprintf("admin cleared %s binding for user %s", bindingType, user.Username))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "success",
	})
}

func UpdateSelf(c *gin.Context) {
	var requestData map[string]interface{}
	err := json.NewDecoder(c.Request.Body).Decode(&requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 检查是否是用户设置更新请求 (sidebar_modules 或 language)
	if sidebarModules, sidebarExists := requestData["sidebar_modules"]; sidebarExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新sidebar_modules字段
		if sidebarModulesStr, ok := sidebarModules.(string); ok {
			currentSetting.SidebarModules = sidebarModulesStr
		}

		// 保存更新后的设置
		user.SetSetting(currentSetting)
		if err := user.Update(false); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 检查是否是语言偏好更新请求
	if language, langExists := requestData["language"]; langExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新language字段
		if langStr, ok := language.(string); ok {
			currentSetting.Language = langStr
		}

		// 保存更新后的设置
		user.SetSetting(currentSetting)
		if err := user.Update(false); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// ============== 个人资料更新分支 ==============
	// 与 sidebar_modules、language 分支并列，在原有用户信息更新逻辑之前拦截。
	// 拦截条件：请求中包含以下 5 个 key 中的任意一个：
	//   avatar、phone_country_code、phone_number、timezone、email
	// 注意：username 不作为拦截条件，因为原来的用户名/密码/显示名更新逻辑也会传 username，
	//       避免误拦截导致密码修改等功能失效。
	//       但 username 会作为更新字段写入数据库（个人资料请求中 username 必定有值）。
	//
	// 空字符串处理：前端传 "phone_number": "" 时，map 中 key 存在、值为空字符串，
	//   hasXxx 为 true，会触发拦截并将空字符串写入数据库，实现字段清空效果。
	//   只有前端完全不传某个 key 时，hasXxx 才为 false，该字段不会更新。
	_, hasUsername := requestData["username"]
	_, hasAvatar := requestData["avatar"]
	_, hasPhoneCountryCode := requestData["phone_country_code"]
	_, hasPhoneNumber := requestData["phone_number"]
	_, hasTimezone := requestData["timezone"]
	_, hasEmail := requestData["email"]
	if hasAvatar || hasPhoneCountryCode || hasPhoneNumber || hasTimezone || hasEmail {
		updates := map[string]interface{}{}
		// username 不作为拦截条件，但进入分支后作为更新字段
		if hasUsername {
			// 检测用户名是否已存在
			if v, ok := requestData["username"].(string); ok {
				userId := c.GetInt("id")
				currentUser, err := model.GetUserById(userId, false)
				if err != nil {
					common.ApiError(c, err)
					return
				}
				username := strings.TrimSpace(v)
				if username == "" {
					common.ApiErrorI18n(c, i18n.MsgInvalidInput)
					return
				}
				if username != currentUser.Username {
					if !ensureGlobalUserIdentityAvailable(c, userId, username, "") {
						return
					}
				}
				updates["username"] = username
			}
		}
		if hasAvatar {
			if v, ok := requestData["avatar"].(string); ok {
				updates["avatar"] = v
			}
		}
		if hasPhoneCountryCode {
			if v, ok := requestData["phone_country_code"].(string); ok {
				updates["phone_country_code"] = v
			}
		}
		if hasPhoneNumber {
			if v, ok := requestData["phone_number"].(string); ok {
				updates["phone_number"] = v
			}
		}
		if hasTimezone {
			if v, ok := requestData["timezone"].(string); ok {
				updates["timezone"] = v
			}
		}
		if v, ok := requestData["email"].(string); ok {
			email := strings.TrimSpace(v)
			userId := c.GetInt("id")
			currentUser, err := model.GetUserById(userId, false)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			if email != "" && email != currentUser.Email {
				if !ensureGlobalUserIdentityAvailable(c, userId, "", email) {
					return
				}
			}
			updates["email"] = email
		}

		userId := c.GetInt("id")
		// 调用 model 层方法，使用 map[string]interface{} 更新，支持空字符串清空字段
		if err := model.UpdateUserProfile(userId, updates); err != nil {
			common.ApiError(c, err)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 原有的用户信息更新逻辑
	var user model.User
	requestDataBytes, err := json.Marshal(requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	err = json.Unmarshal(requestDataBytes, &user)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	if user.Password == "" {
		user.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidInput)
		return
	}

	cleanUser := model.User{
		Id:          c.GetInt("id"),
		Username:    strings.TrimSpace(user.Username),
		Password:    user.Password,
		DisplayName: user.DisplayName,
	}
	currentUser, err := model.GetUserById(cleanUser.Id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if cleanUser.Username != "" && cleanUser.Username != currentUser.Username {
		if !ensureGlobalUserIdentityAvailable(c, cleanUser.Id, cleanUser.Username, "") {
			return
		}
	}
	if user.Password == "$I_LOVE_U" {
		user.Password = "" // rollback to what it should be
		cleanUser.Password = ""
	}
	updatePassword, err := checkUpdatePassword(user.OriginalPassword, user.Password, cleanUser.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := cleanUser.Update(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func checkUpdatePassword(originalPassword string, newPassword string, userId int) (updatePassword bool, err error) {
	var currentUser *model.User
	currentUser, err = model.GetUserById(userId, true)
	if err != nil {
		return
	}

	// 密码不为空,需要验证原密码
	// 支持第一次账号绑定时原密码为空的情况
	if !common.ValidatePasswordAndHash(originalPassword, currentUser.Password) && currentUser.Password != "" {
		err = fmt.Errorf("原密码错误")
		return
	}
	if newPassword == "" {
		return
	}
	updatePassword = true
	return
}

func DeleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	originUser, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role && !(isDelegatedAdmin(c) && delegatedCanManageTarget(originUser)) {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	err = model.HardDeleteUserById(id)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}
}

func DeleteSelf(c *gin.Context) {
	id := c.GetInt("id")
	user, _ := model.GetUserById(id, false)

	if user.Role == common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
		return
	}

	err := model.DeleteUserById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func CreateUser(c *gin.Context) {
	var user model.User
	err := json.NewDecoder(c.Request.Body).Decode(&user)
	user.Username = strings.TrimSpace(user.Username)
	if err != nil || user.Username == "" || user.Password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	if user.DisplayName == "" {
		user.DisplayName = user.Username
	}
	user.Email = strings.TrimSpace(user.Email)
	if !ensureGlobalUserIdentityAvailable(c, 0, user.Username, user.Email) {
		return
	}
	myRole := c.GetInt("role")
	// 委托管理员（被授权 user 模块的普通用户）只能创建普通用户
	if isDelegatedAdmin(c) {
		user.Role = common.RoleCommonUser
	}
	if user.Role >= myRole && !(isDelegatedAdmin(c) && user.Role == common.RoleCommonUser) {
		common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
		return
	}
	// Even for admin users, we cannot fully trust them!
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		Role:        user.Role, // 保持管理员设置的角色
		RegisterIp:  getRegistrationIP(c),
	}
	// 模块权限仅超管可写，且仅对普通用户生效（新建弹窗不提交 role 时默认创建普通用户）
	if myRole == common.RoleRootUser && user.Permissions != nil && cleanUser.Role <= common.RoleCommonUser {
		cleanUser.Permissions = model.SanitizePermissionModules(cleanUser.ProviderId, user.Permissions)
	}
	if err := cleanUser.Insert(0); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ManageRequest struct {
	Id     int    `json:"id"`
	Action string `json:"action"`
	Value  int    `json:"value"`
	Mode   string `json:"mode"`
}

// ManageUser Only admin user can do this
func ManageUser(c *gin.Context) {
	var req ManageRequest
	err := json.NewDecoder(c.Request.Body).Decode(&req)

	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := model.User{
		Id: req.Id,
	}
	// Fill attributes
	model.DB.Unscoped().Where(&user).First(&user)
	if user.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgUserNotExists)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		if !isDelegatedAdmin(c) || !delegatedCanManageTarget(&user) {
			common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
			return
		}
	}
	switch req.Action {
	case "disable":
		user.Status = common.UserStatusDisabled
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDisableRootUser)
			return
		}
	case "enable":
		user.Status = common.UserStatusEnabled
	case "delete":
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
			return
		}
		if err := user.Delete(); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "promote":
		if myRole != common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserAdminCannotPromote)
			return
		}
		if user.Role >= common.RoleAdminUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyAdmin)
			return
		}
		user.Role = common.RoleAdminUser
	case "demote":
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDemoteRootUser)
			return
		}
		if user.Role == common.RoleCommonUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyCommon)
			return
		}
		user.Role = common.RoleCommonUser
	case "add_quota":
		common.ApiError(c, errors.New("管理员修改用户余额功能已禁用"))
		return
		adminName := c.GetString("username")
		switch req.Mode {
		case "add":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.IncreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLog(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员(%s)增加用户额度 %s", adminName, logger.LogQuota(req.Value)))
		case "subtract":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.DecreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLog(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员(%s)减少用户额度 %s", adminName, logger.LogQuota(req.Value)))
		case "override":
			oldQuota := user.Quota
			if err := model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", req.Value).Error; err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLog(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员(%s)覆盖用户额度从 %s 为 %s", adminName, logger.LogQuota(oldQuota), logger.LogQuota(req.Value)))
		default:
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}

	if err := user.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}
	clearUser := model.User{
		Role:   user.Role,
		Status: user.Status,
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    clearUser,
	})
	return
}

type emailBindRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

func EmailBind(c *gin.Context) {
	var req emailBindRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, errors.New("invalid request body"))
		return
	}
	email := strings.TrimSpace(req.Email)
	code := req.Code
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	verified, verifyErr := common.VerifyCodeWithKey(c.Request.Context(), providerId, email, code, common.EmailVerificationPurpose)
	if verifyErr != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("failed to verify email binding code: %s", verifyErr.Error()))
		common.ApiErrorI18n(c, i18n.MsgRetryLater)
		return
	}
	if !verified {
		common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
		return
	}
	session := sessions.Default(c)
	id := session.Get("id")
	user := model.User{
		Id: id.(int),
	}
	if !ensureGlobalUserIdentityAvailable(c, user.Id, "", email) {
		return
	}
	err := user.FillUserById()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user.Email = email
	err = user.Update(false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type topUpRequest struct {
	Key string `json:"key"`
}

var topUpLocks sync.Map
var topUpCreateLock sync.Mutex

type topUpTryLock struct {
	ch chan struct{}
}

func newTopUpTryLock() *topUpTryLock {
	return &topUpTryLock{ch: make(chan struct{}, 1)}
}

func (l *topUpTryLock) TryLock() bool {
	select {
	case l.ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *topUpTryLock) Unlock() {
	select {
	case <-l.ch:
	default:
	}
}

func getTopUpLock(userID int) *topUpTryLock {
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	topUpCreateLock.Lock()
	defer topUpCreateLock.Unlock()
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	l := newTopUpTryLock()
	topUpLocks.Store(userID, l)
	return l
}

func TopUp(c *gin.Context) {
	id := c.GetInt("id")
	lock := getTopUpLock(id)
	if !lock.TryLock() {
		common.ApiErrorI18n(c, i18n.MsgUserTopUpProcessing)
		return
	}
	defer lock.Unlock()
	req := topUpRequest{}
	err := c.ShouldBindJSON(&req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	quota, err := model.Redeem(req.Key, id)
	if err != nil {
		if errors.Is(err, model.ErrRedeemFailed) {
			common.ApiErrorI18n(c, i18n.MsgRedeemFailed)
			return
		}
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    quota,
	})
}

type UpdateUserSettingRequest struct {
	QuotaWarningType                 string  `json:"notify_type"`
	QuotaWarningThreshold            float64 `json:"quota_warning_threshold"`
	WebhookUrl                       string  `json:"webhook_url,omitempty"`
	WebhookSecret                    string  `json:"webhook_secret,omitempty"`
	NotificationEmail                string  `json:"notification_email,omitempty"`
	BarkUrl                          string  `json:"bark_url,omitempty"`
	GotifyUrl                        string  `json:"gotify_url,omitempty"`
	GotifyToken                      string  `json:"gotify_token,omitempty"`
	GotifyPriority                   int     `json:"gotify_priority,omitempty"`
	UpstreamModelUpdateNotifyEnabled *bool   `json:"upstream_model_update_notify_enabled,omitempty"`
	AcceptUnsetModelRatioModel       bool    `json:"accept_unset_model_ratio_model"`
}

func UpdateUserSetting(c *gin.Context) {
	var req UpdateUserSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 验证预警类型
	if req.QuotaWarningType != dto.NotifyTypeEmail && req.QuotaWarningType != dto.NotifyTypeWebhook && req.QuotaWarningType != dto.NotifyTypeBark && req.QuotaWarningType != dto.NotifyTypeGotify {
		common.ApiErrorI18n(c, i18n.MsgSettingInvalidType)
		return
	}

	// 验证预警阈值
	if req.QuotaWarningThreshold <= 0 {
		common.ApiErrorI18n(c, i18n.MsgQuotaThresholdGtZero)
		return
	}

	// 如果是webhook类型,验证webhook地址
	if req.QuotaWarningType == dto.NotifyTypeWebhook {
		if req.WebhookUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.WebhookUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookInvalid)
			return
		}
	}

	// 如果是邮件类型，验证邮箱地址
	if req.QuotaWarningType == dto.NotifyTypeEmail && req.NotificationEmail != "" {
		// 验证邮箱格式
		if !strings.Contains(req.NotificationEmail, "@") {
			common.ApiErrorI18n(c, i18n.MsgSettingEmailInvalid)
			return
		}
	}

	// 如果是Bark类型，验证Bark URL
	if req.QuotaWarningType == dto.NotifyTypeBark {
		if req.BarkUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.BarkUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.BarkUrl, "https://") && !strings.HasPrefix(req.BarkUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	// 如果是Gotify类型，验证Gotify URL和Token
	if req.QuotaWarningType == dto.NotifyTypeGotify {
		if req.GotifyUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlEmpty)
			return
		}
		if req.GotifyToken == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyTokenEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.GotifyUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.GotifyUrl, "https://") && !strings.HasPrefix(req.GotifyUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	existingSettings := user.GetSetting()
	upstreamModelUpdateNotifyEnabled := existingSettings.UpstreamModelUpdateNotifyEnabled
	if user.Role >= common.RoleAdminUser && req.UpstreamModelUpdateNotifyEnabled != nil {
		upstreamModelUpdateNotifyEnabled = *req.UpstreamModelUpdateNotifyEnabled
	}

	// 构建设置
	settings := dto.UserSetting{
		NotifyType:                       req.QuotaWarningType,
		QuotaWarningThreshold:            req.QuotaWarningThreshold,
		UpstreamModelUpdateNotifyEnabled: upstreamModelUpdateNotifyEnabled,
		AcceptUnsetRatioModel:            req.AcceptUnsetModelRatioModel,
	}

	// 如果是webhook类型,添加webhook相关设置
	if req.QuotaWarningType == dto.NotifyTypeWebhook {
		settings.WebhookUrl = req.WebhookUrl
		if req.WebhookSecret != "" {
			settings.WebhookSecret = req.WebhookSecret
		}
	}

	// 如果提供了通知邮箱，添加到设置中
	if req.QuotaWarningType == dto.NotifyTypeEmail && req.NotificationEmail != "" {
		settings.NotificationEmail = req.NotificationEmail
	}

	// 如果是Bark类型，添加Bark URL到设置中
	if req.QuotaWarningType == dto.NotifyTypeBark {
		settings.BarkUrl = req.BarkUrl
	}

	// 如果是Gotify类型，添加Gotify配置到设置中
	if req.QuotaWarningType == dto.NotifyTypeGotify {
		settings.GotifyUrl = req.GotifyUrl
		settings.GotifyToken = req.GotifyToken
		// Gotify优先级范围0-10，超出范围则使用默认值5
		if req.GotifyPriority < 0 || req.GotifyPriority > 10 {
			settings.GotifyPriority = 5
		} else {
			settings.GotifyPriority = req.GotifyPriority
		}
	}

	// 更新用户设置
	user.SetSetting(settings)
	if err := user.Update(false); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}

	common.ApiSuccessI18n(c, i18n.MsgSettingSaved, nil)
}

// UploadAvatar 上传头像
func UploadAvatar(c *gin.Context) {
	userId := c.GetInt("id") // 用户ID
	file, err := c.FormFile("avatar")
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserAvatarNotSelected)
		return
	}

	// 校验文件大小（比如限制 2MB）
	if file.Size > 2<<20 {
		common.ApiErrorI18n(c, i18n.MsgUserAvatarSizeExceeded)
		return
	}

	// 校验文件类型
	contentType := file.Header.Get("Content-Type")
	if contentType != "image/jpeg" && contentType != "image/png" {
		common.ApiErrorI18n(c, i18n.MsgUserAvatarFormatUnsupported)
		return
	}

	// 打开文件内容
	src, err := file.Open()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer src.Close()

	// 路径: static/avatar/用户ID
	baseDir := filepath.Join("static", "avatar", strconv.Itoa(userId))
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		common.ApiError(c, err)
		return
	}

	// 创建SHA256哈希计算器，用于生成文件唯一标识
	hasher := sha256.New()

	// 创建临时目录，用于暂存文件
	// 路径: static/avatar/用户ID/tmp
	tmpDir := filepath.Join(baseDir, "tmp")
	_ = os.MkdirAll(tmpDir, 0755) // 忽略创建错误，可能已存在

	// 获取文件扩展名
	ext := strings.ToLower(filepath.Ext(file.Filename))

	// 构建临时文件路径（使用随机文件名）,防止上传文件名重复
	// 路径: static/avatar/用户ID/tmp/xxxxxx.jpg
	tmpPath := filepath.Join(tmpDir, uuid.New().String()+ext)

	// 创建临时文件
	dst, err := os.Create(tmpPath)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 手动控制关闭时机：将文件内容同时复制到临时文件和哈希计算器
	// 使用io.MultiWriter实现一次读取，同时写入两个目标
	_, err = io.Copy(io.MultiWriter(dst, hasher), src)
	if err != nil {
		dst.Close() // 出错时立即关闭目标文件
		common.ApiError(c, err)
	}

	// 先关闭目标文件，确保数据完全写入
	if err := dst.Close(); err != nil {
		common.ApiError(c, err)
		return
	}

	// 生成文件哈希值（十六进制字符串）
	hash := hex.EncodeToString(hasher.Sum(nil))

	// 构建最终文件路径（使用哈希值+原始扩展名）
	// 路径: static/avatar/用户ID/xxxxxx.jpg
	finalPath := filepath.Join(baseDir, hash+ext)

	// 将临时文件移动到最终位置（原子操作，比复制更高效）
	if err := os.Rename(tmpPath, finalPath); err != nil {
		common.ApiError(c, err)
		return
	}

	// 返回成功响应
	avatarURL := "/static/avatar/" + strconv.Itoa(userId) + "/" + hash + ext
	common.ApiSuccess(c, gin.H{"url": avatarURL})
}
