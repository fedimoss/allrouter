package controller

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// applyTopUpDisplayCurrency 将充值记录列表中的美元金额按展示币种转换为本地币种
// 同时填充 DisplayCurrency 和 DisplaySymbol 字段供前端展示
// 加密货币（payment_method = "crypto"）跳过汇率换算，由 applyCryptoTokenSymbol 单独处理 DisplaySymbol
func applyTopUpDisplayCurrency(topups []*model.TopUp, displayInfo model.DisplayCurrencyInfo) {
	for _, topUp := range topups {
		if topUp == nil {
			continue
		}
		topUp.DisplayCurrency = displayInfo.Currency
		topUp.DisplaySymbol = displayInfo.Symbol
		// 兑换码展示发放时保存的原始金额和币种，不按查看记录时的当前汇率重算。
		// 历史记录没有 OriginalMoney，继续保持原有展示，不做回填或猜测。
		if topUp.GetBizType() == model.TopUpBizTypeRedemption && topUp.OriginalMoney > 0 {
			amount := decimal.NewFromFloat(topUp.OriginalMoney).Round(6).InexactFloat64()
			topUp.DisplayAmount = &amount
			topUp.Money = amount
			switch strings.ToUpper(strings.TrimSpace(topUp.Currency)) {
			case "CNY", "¥", "￥":
				topUp.DisplayCurrency = "CNY"
				topUp.DisplaySymbol = "¥"
			default:
				topUp.DisplayCurrency = "USD"
				topUp.DisplaySymbol = "$"
			}
			continue
		}
		// 加密货币不做法币汇率换算
		if topUp.PaymentMethod == "crypto" {
			continue
		}
		if displayInfo.Currency != "CNY" {
			continue
		}
		topUp.Money = model.RoundDisplayCurrencyAmount(topUp.Money * displayInfo.Rate)
	}
}

// applyCryptoTokenSymbol 为加密货币充值记录填充 DisplaySymbol
// 从 crypto_transactions 表批量查询 token_symbol，替换默认的法币符号
func applyCryptoTokenSymbol(topups []*model.TopUp) {
	var tradeNos []string
	indexByTradeNo := make(map[string]*model.TopUp)
	for _, topUp := range topups {
		if topUp == nil || topUp.PaymentMethod != "crypto" {
			continue
		}
		tradeNos = append(tradeNos, topUp.TradeNo)
		indexByTradeNo[topUp.TradeNo] = topUp
	}
	if len(tradeNos) == 0 {
		return
	}

	symbols, err := model.GetCryptoTokenSymbolsByTradeNos(tradeNos)
	if err != nil {
		return
	}
	for tradeNo, symbol := range symbols {
		if topUp, ok := indexByTradeNo[tradeNo]; ok {
			topUp.DisplaySymbol = symbol
		}
	}
}

func GetTopUpInfo(c *gin.Context) {
	// 获取支付方式
	payMethods := operation_setting.PayMethods
	// 获取当前用户的展示币种信息
	displayInfo := getDisplayCurrencyForUser(c)

	user, _ := model.GetUserById(c.GetInt("id"), false)
	// 根据用户时区解析 Stripe 价格配置
	var stripeCurrency *model.CurrencyStripeConfig
	enableStripeTopup := operation_setting.ContainsPayMethod(PaymentMethodStripe) &&
		setting.StripeApiSecret != "" &&
		setting.StripeWebhookSecret != ""
	if enableStripeTopup {
		stripeCurrency = resolveStripeCurrencyConfig(user)
		enableStripeTopup = stripeCurrency != nil
	}
	// 如果启用了 Waffo 支付，添加到支付方法列表
	enableWaffo := setting.WaffoEnabled &&
		((!setting.WaffoSandbox &&
			setting.WaffoApiKey != "" &&
			setting.WaffoPrivateKey != "" &&
			setting.WaffoPublicCert != "") ||
			(setting.WaffoSandbox &&
				setting.WaffoSandboxApiKey != "" &&
				setting.WaffoSandboxPrivateKey != "" &&
				setting.WaffoSandboxPublicCert != ""))
	if enableWaffo {
		hasWaffo := false
		for _, method := range payMethods {
			if method["type"] == "waffo" {
				hasWaffo = true
				break
			}
		}

		if !hasWaffo {
			waffoMethod := map[string]string{
				"name":      "Waffo (Global Payment)",
				"type":      "waffo",
				"color":     "rgba(var(--semi-blue-5), 1)",
				"min_topup": strconv.Itoa(setting.WaffoMinTopUp),
			}
			payMethods = append(payMethods, waffoMethod)
		}
	}

	// enableEpayTopUp: 易支付是否可用 —— 需同时配置支付地址、商户ID和商户密钥
	enableEpayTopUp := operation_setting.PayAddress != "" && operation_setting.EpayId != "" && operation_setting.EpayKey != ""
	// enableLakalaTopUp: 拉卡拉是否可用 —— 需在支付方式列表中启用且拉卡拉配置完整
	enableLakalaTopUp := operation_setting.ContainsPayMethod(model.PaymentProviderLakala) && isLakalaConfigured()
	// enableOnlineTopUp: 在线充值总开关 —— 易支付或拉卡拉任一可用即开启
	enableOnlineTopUp := enableEpayTopUp || enableLakalaTopUp
	// Waffo Pancake subscription checkout uses per-plan product IDs and does
	// not depend on the wallet top-up product. Expose a separate capability so
	// the subscription UI can render its button even when wallet top-up is not
	// configured for Pancake.
	enableWaffoPancakeSubscription := isWaffoPancakeSubscriptionWebhookEnabled()

	data := gin.H{
		"enable_online_topup":               enableOnlineTopUp,
		"enable_stripe_topup":               enableStripeTopup,
		"enable_creem_topup":                setting.CreemApiKey != "" && setting.CreemProducts != "[]",
		"enable_waffo_topup":                enableWaffo,
		"enable_waffo_pancake_subscription": enableWaffoPancakeSubscription,
		"waffo_pay_methods": func() interface{} {
			if enableWaffo {
				return setting.GetWaffoPayMethods()
			}
			return nil
		}(),
		"creem_products":     setting.CreemProducts,
		"pay_methods":        payMethods,
		"min_topup":          operation_setting.MinTopUp,
		"stripe_min_topup":   setting.StripeMinTopUp,
		"waffo_min_topup":    setting.WaffoMinTopUp,
		"amount_options":     operation_setting.GetPaymentSetting().AmountOptions,
		"discount":           operation_setting.GetPaymentSetting().AmountDiscount,
		"display_currency":   displayInfo.Currency,
		"display_symbol":     displayInfo.Symbol,
		"display_unit_price": displayInfo.Rate,
	}
	// 附加 CNY 汇率，供微信/支付宝支付时 USD→CNY 换算使用
	if cnyConfig, err := model.GetCurrencyConfig("CNY"); err == nil && cnyConfig.UnitPrice > 0 {
		data["cny_unit_price"] = cnyConfig.UnitPrice
	}
	// 附加币种信息供前端展示
	if stripeCurrency != nil {
		data["stripe_currency"] = stripeCurrency.Currency
		data["stripe_symbol"] = stripeCurrency.Symbol
		data["stripe_unit_price"] = stripeCurrency.UnitPrice
	}
	common.ApiSuccess(c, data)
}

type EpayRequest struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

type AmountRequest struct {
	Amount int64 `json:"amount"`
}

func GetEpayClient() *epay.Client {
	if operation_setting.PayAddress == "" || operation_setting.EpayId == "" || operation_setting.EpayKey == "" {
		return nil
	}
	withUrl, err := epay.NewClient(&epay.Config{
		PartnerID: operation_setting.EpayId,
		Key:       operation_setting.EpayKey,
	}, operation_setting.PayAddress)
	if err != nil {
		return nil
	}
	return withUrl
}

func getPayMoney(amount int64, group string) float64 {
	dAmount := decimal.NewFromInt(amount)
	// 充值金额以“展示类型”为准：
	// - USD/CNY: 前端传 amount 为金额单位；TOKENS: 前端传 tokens，需要换成 USD 金额
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		dAmount = dAmount.Div(dQuotaPerUnit)
	}

	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}

	dTopupGroupRatio := decimal.NewFromFloat(topupGroupRatio)
	dPrice := decimal.NewFromFloat(operation_setting.Price)
	// apply optional preset discount by the original request amount (if configured), default 1.0
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(amount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	dDiscount := decimal.NewFromFloat(discount)

	payMoney := dAmount.Mul(dPrice).Mul(dTopupGroupRatio).Mul(dDiscount)

	return payMoney.InexactFloat64()
}

func getMinTopup() int64 {
	minTopup := operation_setting.MinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dMinTopup := decimal.NewFromInt(int64(minTopup))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		minTopup = int(dMinTopup.Mul(dQuotaPerUnit).IntPart())
	}
	return int64(minTopup)
}

func RequestEpay(c *gin.Context) {
	var req EpayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "参数错误"})
		return
	}
	if req.Amount < getMinTopup() {
		c.JSON(200, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", getMinTopup())})
		return
	}

	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "获取用户分组失败"})
		return
	}
	payMoney := getPayMoney(req.Amount, group)

	// epay 只接受人民币，统一换算：
	//   epayChargeMoney → 发给 epay 的人民币金额
	//   usdMoney        → 存入 top_ups.money 的美元等值金额（与 Stripe 一致）
	displayInfo := getDisplayCurrencyForUser(c)
	cnyConfig, _ := model.GetCurrencyConfig("CNY")
	cnyRate := 1.0
	if cnyConfig != nil && cnyConfig.UnitPrice > 0 {
		cnyRate = cnyConfig.UnitPrice
	}

	var epayChargeMoney float64 // 发送给 epay 的 CNY 金额
	var usdMoney float64        // 存入 DB 的 USD 金额
	if displayInfo.Currency == "CNY" {
		// CNY 用户：payMoney 是人民币
		epayChargeMoney = payMoney
		usdMoney = decimal.NewFromFloat(payMoney).Div(decimal.NewFromFloat(cnyRate)).Round(6).InexactFloat64()
	} else {
		// USD 用户：payMoney 是美元
		epayChargeMoney = decimal.NewFromFloat(payMoney).Mul(decimal.NewFromFloat(cnyRate)).Round(2).InexactFloat64()
		usdMoney = payMoney
	}

	if epayChargeMoney < 0.01 {
		c.JSON(200, gin.H{"message": "error", "data": "充值金额过低"})
		return
	}

	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		c.JSON(200, gin.H{"message": "error", "data": "支付方式不存在"})
		return
	}

	callBackAddress := service.GetCallbackAddress()
	returnBaseURL := common.GetTrustedRequestBaseURLWithDomains(c, system_setting.ServerAddress, getPaymentTrustedDomains(c))
	returnUrl, _ := url.Parse(returnBaseURL + "/console/log")
	notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify")
	tradeNo := fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix())
	tradeNo = fmt.Sprintf("USR%dNO%s", id, tradeNo)

	amount := req.Amount
	// Token 展示模式下，前端传入的是 token 数量；入库时仍按基础充值额度记录。
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dAmount := decimal.NewFromInt(int64(amount))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		amount = dAmount.Div(dQuotaPerUnit).IntPart()
	}
	// 拉卡拉作为独立支付方式配置在“充值方式设置”中，命中后走拉卡拉预下单；其他方式继续走易支付。
	if req.PaymentMethod == model.PaymentProviderLakala {
		requestLakalaWechatPay(c, req, amount, usdMoney, epayChargeMoney, tradeNo)
		return
	}
	client := GetEpayClient()
	if client == nil {
		c.JSON(200, gin.H{"message": "error", "data": "当前管理员未配置支付信息"})
		return
	}
	uri, params, err := client.Purchase(&epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           fmt.Sprintf("TUC%d", req.Amount),
		Money:          strconv.FormatFloat(epayChargeMoney, 'f', 2, 64),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	})
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "拉起支付失败"})
		return
	}
	topUp := &model.TopUp{
		ProviderId:      c.GetInt("provider_id"),
		UserId:          id,
		Amount:          amount,
		Money:           usdMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderEpay,
		BizType:         model.TopUpBizTypePayment,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
		Currency:        "￥", // 默认为人民币(微信)
		OriginalMoney:   epayChargeMoney,
	}
	if err := topUp.CapturePaymentSnapshot(epayChargeMoney); err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "充值订单金额无效"})
		return
	}
	err = topUp.Insert()
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}
	c.JSON(200, gin.H{"message": "success", "data": params, "url": uri})
}

// tradeNo lock
var orderLocks sync.Map
var createLock sync.Mutex

// refCountedMutex 带引用计数的互斥锁，确保最后一个使用者才从 map 中删除
type refCountedMutex struct {
	mu       sync.Mutex
	refCount int
}

// LockOrder 尝试对给定订单号加锁
func LockOrder(tradeNo string) {
	createLock.Lock()
	var rcm *refCountedMutex
	if v, ok := orderLocks.Load(tradeNo); ok {
		rcm = v.(*refCountedMutex)
	} else {
		rcm = &refCountedMutex{}
		orderLocks.Store(tradeNo, rcm)
	}
	rcm.refCount++
	createLock.Unlock()
	rcm.mu.Lock()
}

// UnlockOrder 释放给定订单号的锁
func UnlockOrder(tradeNo string) {
	v, ok := orderLocks.Load(tradeNo)
	if !ok {
		return
	}
	rcm := v.(*refCountedMutex)
	rcm.mu.Unlock()

	createLock.Lock()
	rcm.refCount--
	if rcm.refCount == 0 {
		orderLocks.Delete(tradeNo)
	}
	createLock.Unlock()
}

func EpayNotify(c *gin.Context) {
	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		if err := c.Request.ParseForm(); err != nil {
			log.Println("易支付回调POST解析失败:", err)
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}

	if len(params) == 0 {
		log.Println("易支付回调参数为空")
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		log.Println("易支付回调失败 未找到配置信息")
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			log.Println("易支付回调写入失败")
		}
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			log.Println("易支付回调写入失败")
		}
		log.Println("易支付回调签名验证失败")
		return
	}

	if verifyInfo.TradeStatus == epay.StatusTradeSuccess {
		log.Println(verifyInfo)
		LockOrder(verifyInfo.ServiceTradeNo)
		defer UnlockOrder(verifyInfo.ServiceTradeNo)

		// 先做订单存在性与金额一致性校验，避免“签名正确但金额不匹配”的异常回调被继续入账。
		topUp := model.GetTopUpByTradeNo(verifyInfo.ServiceTradeNo)
		if topUp == nil {
			log.Printf("易支付回调未找到本地订单: tradeNo=%s", verifyInfo.ServiceTradeNo)
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		if !epayTopUpCallbackMatches(verifyInfo.Money, topUp) {
			log.Printf("易支付回调金额校验失败: tradeNo=%s, callback_money=%s, local_money=%.6f", verifyInfo.ServiceTradeNo, verifyInfo.Money, topUp.Money)
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}

		// 再进入模型层做“支付方式必须一致”的最终校验，防止跨支付网关串单入账。
		if err := model.RechargeEpay(verifyInfo.ServiceTradeNo, verifyInfo.Type); err != nil {
			log.Printf("易支付回调处理失败: %v, tradeNo=%s", err, verifyInfo.ServiceTradeNo)
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}

		log.Printf("易支付回调处理成功，订单号: %s", verifyInfo.ServiceTradeNo)
		_, _ = c.Writer.Write([]byte("success"))
	} else {
		log.Printf("易支付异常回调: %v", verifyInfo)
		_, _ = c.Writer.Write([]byte("fail"))
	}
}

func RequestAmount(c *gin.Context) {
	var req AmountRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "参数错误"})
		return
	}

	if req.Amount < getMinTopup() {
		c.JSON(200, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", getMinTopup())})
		return
	}
	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		c.JSON(200, gin.H{"message": "error", "data": "获取用户分组失败"})
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if payMoney <= 0.01 {
		c.JSON(200, gin.H{"message": "error", "data": "充值金额过低"})
		return
	}
	c.JSON(200, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func GetUserTopUps(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	//支付方式（在线充值/充值返佣等来源，逗号分隔）
	payMethod := c.Query("payment_method")
	//单个充值类型（支付方式维度）
	payType := c.Query("payment_type")
	//支付状态（pending/success/failed/expired）
	status := c.Query("status")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" || payMethod != "" || payType != "" || status != "" {
		topups, total, err = model.SearchUserTopUps(userId, keyword, payMethod, payType, status, pageInfo)
	} else {
		topups, total, err = model.GetUserTopUps(userId, pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 将充值金额转换为用户本地币种展示
	displayInfo := getDisplayCurrencyForUser(c)
	applyTopUpDisplayCurrency(topups, displayInfo)
	applyCryptoTokenSymbol(topups)

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

// GetInviteeTopUps 获取指定被邀请人的充值记录（邀请明细页「账单」弹窗使用）。
// 权限：管理员与邀请明细列表口径一致，可查看任意用户；
// 普通用户仅能查看自己直接邀请的用户，避免越权查看他人账单。
// query 参数 "user_id": 被邀请人 ID
func GetInviteeTopUps(c *gin.Context) {
	inviteeId, err := strconv.Atoi(c.Query("user_id"))
	if err != nil || inviteeId <= 0 {
		common.ApiErrorMsg(c, "invalid user_id")
		return
	}

	// 非管理员需校验邀请关系：只能查看自己直接邀请的用户
	if c.GetInt("role") < common.RoleAdminUser {
		invitee, err := model.GetUserById(inviteeId, false)
		if err != nil {
			common.ApiErrorMsg(c, "用户不存在")
			return
		}
		if invitee.InviterId != c.GetInt("id") {
			common.ApiErrorMsg(c, "无权查看该用户的账单")
			return
		}
	}

	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	//支付方式（在线充值/充值返佣等来源，逗号分隔）
	payMethod := c.Query("payment_method")
	//单个充值类型（支付方式维度）
	payType := c.Query("payment_type")
	//支付状态（pending/success/failed/expired）
	status := c.Query("status")

	var (
		topups []*model.TopUp
		total  int64
	)
	if keyword != "" || payMethod != "" || payType != "" || status != "" {
		topups, total, err = model.SearchUserTopUps(inviteeId, keyword, payMethod, payType, status, pageInfo)
	} else {
		topups, total, err = model.GetUserTopUps(inviteeId, pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 展示币种按查看者（当前登录用户）的时区解析，与邀请明细列表口径一致
	displayInfo := getDisplayCurrencyForUser(c)
	applyTopUpDisplayCurrency(topups, displayInfo)
	applyCryptoTokenSymbol(topups)

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

// GetAllTopUps 获取充值记录：主站管理员/被授权用户看全平台，
// 服务商站长与被授权的分站成员看本站范围（provider_id>0）。
func GetAllTopUps(c *gin.Context) {
	providerId, ok := getBillingProviderID(c)
	if !ok {
		return
	}

	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	//账单类型, redemption（兑换码）,payment（在线充值）
	bizType := c.Query("biz_type")
	if bizType != "" && (bizType != "redemption" && bizType != "payment") {
		common.ApiError(c, errors.New("bill type error"))
		return
	}
	//支付方式（在线充值/充值返佣等来源，逗号分隔）
	payMethod := c.Query("payment_method")
	//单个充值类型（支付方式维度）
	payType := c.Query("payment_type")
	//支付状态（pending/success/failed/expired）
	status := c.Query("status")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" || payMethod != "" || bizType != "" || payType != "" || status != "" {
		if providerId > 0 {
			topups, total, err = model.SearchProviderTopUps(providerId, keyword, bizType, payMethod, payType, status, pageInfo)
		} else {
			topups, total, err = model.SearchAllTopUps(keyword, bizType, payMethod, payType, status, pageInfo)
		}
	} else {
		if providerId > 0 {
			topups, total, err = model.GetProviderTopUps(providerId, pageInfo)
		} else {
			topups, total, err = model.GetAllTopUps(pageInfo)
		}
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 将充值金额转换为管理员本地币种展示
	displayInfo := getDisplayCurrencyForUser(c)
	applyTopUpDisplayCurrency(topups, displayInfo)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

type AdminCompleteTopupRequest struct {
	TradeNo string `json:"trade_no"`
}

// AdminCompleteTopUp 管理员补单接口
func AdminCompleteTopUp(c *gin.Context) {
	var req AdminCompleteTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TradeNo == "" {
		common.ApiErrorMsg(c, "参数错误")
		return
	}

	// 订单级互斥，防止并发补单
	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	if err := model.ManualCompleteTopUp(req.TradeNo); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// 管理员/站长查看订单详情
func GetUserTopupDetails(c *gin.Context) {
	providerId, ok := getBillingProviderID(c)
	if !ok {
		return
	}

	var req struct {
		TopUpID int    `json:"topup_id" form:"topup_id"`
		TradeNo string `json:"trade_no" form:"trade_no"`
	}

	if err := c.ShouldBind(&req); err != nil {
		common.ApiErrorMsg(c, "参数错误")
		return
	}

	var (
		topDetails *model.TopUpDetails
		err        error
	)
	if req.TradeNo != "" {
		topDetails, err = model.GetTopUpDetailsByTradeNo(req.TradeNo)
	} else if req.TopUpID > 0 {
		topDetails, err = model.GetTopUpDetailsById(req.TopUpID)
	} else {
		common.ApiErrorMsg(c, "无效的topup_id或trade_no")
		return
	}

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "充值记录不存在")
			return
		}
		logger.LogError(c, "query topup detail failed: "+err.Error())
		common.ApiErrorMsg(c, "查询充值详情失败")
		return
	}

	// 站长/分站成员只能查看本站订单，防止跨站越权
	if providerId > 0 && (topDetails.TopUp == nil || topDetails.TopUp.ProviderId != providerId) {
		common.ApiErrorMsg(c, "无权查看该充值记录")
		return
	}

	common.ApiSuccess(c, topDetails)
}
