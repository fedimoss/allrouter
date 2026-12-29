package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/shopspring/decimal"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

func invalidRequestParamFromDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		return ""
	}

	field := strings.ToLower(typeErr.Field)
	for _, separator := range []string{".", "["} {
		if index := strings.LastIndex(field, separator); index >= 0 {
			field = field[index+1:]
			break
		}
	}
	switch field {
	case "temperature":
		return "temperature"
	case "top_p", "topp":
		return "top_p"
	default:
		return ""
	}
}

func invalidRelayRequestError(err error) *types.NewAPIError {
	if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
	}
	if param := invalidRequestParamFromDecodeError(err); param != "" {
		return types.NewInvalidRequestParamError(err, param)
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

func applyProviderRelayModel(c *gin.Context, request dto.Request) *types.NewAPIError {
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	if providerId == 0 {
		return nil
	}
	publicModel := strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
	if publicModel == "" {
		return nil
	}
	cachedRule, _ := common.GetContextKey(c, constant.ContextKeyProviderRelayPricing)
	rule, _ := cachedRule.(*model.ProviderModelPricing)
	if rule == nil {
		var err error
		rule, err = model.GetProviderModelPricing(providerId, publicModel)
		if err != nil {
			return types.NewError(fmt.Errorf("provider model %s not available", publicModel), types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		}
	}
	common.SetContextKey(c, constant.ContextKeyProviderPublicModel, rule.PublicModelName)
	common.SetContextKey(c, constant.ContextKeyProviderBaseModel, rule.BaseModelName)
	common.SetContextKey(c, constant.ContextKeyProviderPricingId, rule.Id)
	common.SetContextKey(c, constant.ContextKeyProviderPricingType, rule.PricingType)
	common.SetContextKey(c, constant.ContextKeyProviderPricingRatio, rule.Ratio)
	common.SetContextKey(c, constant.ContextKeyProviderDeltaRatio, rule.DeltaModelRatio)
	common.SetContextKey(c, constant.ContextKeyProviderDeltaPrice, rule.DeltaModelPrice)
	var cfg model.ProviderConfig
	model.DB.Select("import_price_ratio, import_price_ratio_by_group, import_cache_price_ratio").Where("provider_id = ?", providerId).First(&cfg)
	groupRatios := make(map[string]float64)
	for group := range cfg.ImportPriceRatioByGroup {
		groupRatios[group] = model.EffectiveProviderImportPriceRatioForGroup(rule.ImportPriceRatioByGroup, cfg.ImportPriceRatioByGroup, rule.ImportPriceRatio, cfg.ImportPriceRatio, group)
	}
	for group := range rule.ImportPriceRatioByGroup {
		groupRatios[group] = model.EffectiveProviderImportPriceRatioForGroup(rule.ImportPriceRatioByGroup, cfg.ImportPriceRatioByGroup, rule.ImportPriceRatio, cfg.ImportPriceRatio, group)
	}
	groupRatios[""] = model.EffectiveProviderImportPriceRatio(rule.ImportPriceRatio, cfg.ImportPriceRatio)
	c.Set("provider_import_price_ratios_by_group", groupRatios)
	updateProviderImportPriceRatioForGroup(c)
	common.SetContextKey(c, constant.ContextKeyProviderImportCachePriceRatio, cfg.ImportCachePriceRatio)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, rule.BaseModelName)
	if request != nil {
		request.SetModelName(rule.BaseModelName)
	}
	return nil
}

func updateProviderImportPriceRatioForGroup(c *gin.Context) {
	value, exists := c.Get("provider_import_price_ratios_by_group")
	if !exists {
		return
	}
	ratios, ok := value.(map[string]float64)
	if !ok {
		return
	}
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if group == "auto" {
		group = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	}
	ratio, ok := ratios[group]
	if !ok {
		ratio = ratios[""]
	}
	common.SetContextKey(c, constant.ContextKeyProviderImportPriceRatio, ratio)
}

func providerImportPriceRatio(c *gin.Context) float64 {
	ratio := common.GetContextKeyFloat64(c, constant.ContextKeyProviderImportPriceRatio)
	if ratio <= 0 {
		return 1
	}
	return ratio
}

func calculateProviderPreConsumeQuota(c *gin.Context, priceData types.PriceData, preConsumedTokens int) (providerUserQuota int, importCostQuota int) {
	importCostQuota = int(decimal.NewFromInt(int64(priceData.QuotaToPreConsume)).
		Mul(decimal.NewFromFloat(providerImportPriceRatio(c))).
		Round(0).IntPart())
	if priceData.QuotaToPreConsume > 0 && importCostQuota == 0 {
		importCostQuota = 1
	}
	providerUserQuota = importCostQuota
	pricingType := common.GetContextKeyString(c, constant.ContextKeyProviderPricingType)
	if pricingType == model.ProviderPricingTypeDelta {
		if priceData.UsePrice {
			providerUserQuota += int(decimal.NewFromFloat(common.GetContextKeyFloat64(c, constant.ContextKeyProviderDeltaPrice)).
				Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
				Mul(decimal.NewFromFloat(priceData.GroupRatioInfo.GroupRatio)).
				Round(0).IntPart())
		} else {
			providerUserQuota += int(decimal.NewFromFloat(common.GetContextKeyFloat64(c, constant.ContextKeyProviderDeltaRatio)).
				Mul(decimal.NewFromInt(int64(preConsumedTokens))).
				Mul(decimal.NewFromFloat(priceData.GroupRatioInfo.GroupRatio)).
				Round(0).IntPart())
		}
	} else {
		ratio := common.GetContextKeyFloat64(c, constant.ContextKeyProviderPricingRatio)
		if ratio == 0 {
			ratio = 1
		}
		providerUserQuota = int(decimal.NewFromInt(int64(importCostQuota)).Mul(decimal.NewFromFloat(ratio)).Round(0).IntPart())
	}
	if providerUserQuota < 0 {
		providerUserQuota = 0
	}
	if importCostQuota < 0 {
		importCostQuota = 0
	}
	return providerUserQuota, importCostQuota
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	defer func() {
		if newAPIError != nil {
			if newAPIError.StatusCode == http.StatusTooManyRequests {
				c.Header("Retry-After", "1")
			}
			if newAPIError.StatusCode == http.StatusServiceUnavailable {
				c.Header("Retry-After", "5")
			}
			logger.LogError(c, fmt.Sprintf("relay error: %s", newAPIError.Error()))
			clientErr := newAPIError.ForClient()
			clientErr.SetMessage(common.MessageWithRequestId(clientErr.Error(), requestId))
			if relayFormat != types.RelayFormatOpenAIRealtime && c.Writer.Written() &&
				strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
				helper.StreamErrorData(c, relayFormat, clientErr)
				return
			}
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, clientErr.ToOpenAIError())
			case types.RelayFormatClaude:
				c.JSON(clientErr.StatusCode, gin.H{
					"type":  "error",
					"error": clientErr.ToClaudeError(),
				})
			default:
				c.JSON(clientErr.StatusCode, gin.H{
					"error": clientErr.ToOpenAIError(),
				})
			}
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		newAPIError = invalidRelayRequestError(err)
		return
	}
	if apiErr := applyProviderRelayModel(c, request); apiErr != nil {
		newAPIError = apiErr
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}
	performanceAttempted := false
	defer func() {
		if panicValue := recover(); panicValue != nil {
			service.RecordModelPerformance(relayInfo, types.NewErrorWithStatusCode(errors.New("relay panic"), types.ErrorCodeBadResponse, http.StatusInternalServerError), performanceAttempted, c.Request.Context().Err())
			panic(panicValue)
		}
		service.RecordModelPerformance(relayInfo, newAPIError, performanceAttempted, c.Request.Context().Err())
	}()

	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		if service.IsMediaInputError(err) {
			newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		}
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		preConsumeQuota := priceData.QuotaToPreConsume
		providerImportCostPreConsume := 0
		if common.GetContextKeyInt(c, constant.ContextKeyProviderId) > 0 &&
			common.GetContextKeyString(c, constant.ContextKeyProviderPublicModel) != "" {
			preConsumeQuota, providerImportCostPreConsume = calculateProviderPreConsumeQuota(c, priceData, tokens)
		}
		if ownerUserId := common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId); ownerUserId > 0 {
			if providerImportCostPreConsume > 0 {
				rewardReserved, reserveErr := model.ReserveProviderCost(relayInfo.ProviderId, ownerUserId, providerImportCostPreConsume)
				if reserveErr != nil {
					newAPIError = types.NewError(reserveErr, types.ErrorCodeInsufficientUserQuota, types.ErrOptionWithStatusCode(http.StatusPaymentRequired))
					return
				}
				relayInfo.ProviderOwnerReservedQuota = providerImportCostPreConsume
				relayInfo.ProviderOwnerReservedRewardQuota = rewardReserved
				common.SetContextKey(c, constant.ContextKeyProviderBaseQuota, providerImportCostPreConsume)
				common.SetContextKey(c, constant.ContextKeyProviderUserQuota, preConsumeQuota)
			}
		}
		newAPIError = service.PreConsumeBilling(c, preConsumeQuota, relayInfo)
		if newAPIError != nil {
			if relayInfo.ProviderOwnerReservedQuota > 0 {
				if releaseErr := model.ReleaseProviderCost(common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId), relayInfo.ProviderOwnerReservedQuota, relayInfo.ProviderOwnerReservedRewardQuota); releaseErr != nil {
					common.SysLog("failed to release provider cost reservation after pre-consume failure: " + releaseErr.Error())
				}
			}
			return
		}
	}

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			if relayInfo.ProviderOwnerReservedQuota > 0 {
				if releaseErr := model.ReleaseProviderCost(common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId), relayInfo.ProviderOwnerReservedQuota, relayInfo.ProviderOwnerReservedRewardQuota); releaseErr != nil {
					common.SysLog("failed to release provider cost reservation after relay failure: " + releaseErr.Error())
				}
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		previousGroup := relayInfo.UsingGroup
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		if relayInfo.UsingGroup != previousGroup {
			if err := helper.RefreshUserModelDiscount(relayInfo); err != nil {
				newAPIError = types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
				break
			}
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		performanceAttempted = true
		relayInfo.PerformanceOutputTokens = 0
		switch relayFormat {
		case types.RelayFormatOpenAIRealtime:
			newAPIError = relay.WssHelper(c, relayInfo)
		case types.RelayFormatClaude:
			newAPIError = relay.ClaudeHelper(c, relayInfo)
		case types.RelayFormatGemini:
			newAPIError = geminiRelayHandler(c, relayInfo)
		default:
			newAPIError = relayHandler(c, relayInfo)
		}

		if newAPIError == nil {
			relayInfo.LastError = nil
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		forceBalanceFailover := service.IsUpstreamAccountBalanceError(newAPIError)
		// 某些复合请求会在当前文本渠道内部调用另一个独立渠道。例如 Responses
		// 生图桥接的图片子请求失败时，错误已经按图片渠道记录，不能再归因到文本渠道。
		if !types.IsSkipChannelErrorHandling(newAPIError) {
			processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError)
		}
		newAPIError = service.NormalizeUpstreamAccountBalanceError(newAPIError)
		relayInfo.LastError = newAPIError

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry(), forceBalanceFailover) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = common.SafeIntFromUint(maxCompletionTokens)
		} else {
			meta.MaxTokens = common.SafeIntFromUint(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = common.SafeIntFromUint(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = common.SafeIntFromUint(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)

	if err != nil {
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if apiErr := service.CheckPaidQuotaRetryGroup(info, selectGroup); apiErr != nil {
		return nil, apiErr
	}
	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)
	updateProviderImportPriceRatioForGroup(c)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int, forceBalanceFailover bool) bool {
	if openaiErr == nil {
		return false
	}
	// Channel affinity normally wins over status-code retry. An upstream account
	// balance failure is different: staying on that channel cannot recover the
	// request and would defeat the intended 403 -> sanitized 503 failover path.
	if !forceBalanceFailover && service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if forceBalanceFailover {
		return true
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, err.Error()))
	publicErr := service.NormalizeUpstreamAccountBalanceError(err).ForClient()
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = publicErr.GetErrorType()
		other["error_code"] = publicErr.GetErrorCode()
		other["status_code"] = publicErr.StatusCode
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		model.RecordErrorLog(c, userId, channelId, modelName, tokenName, publicErr.MaskSensitiveErrorWithStatusCode(), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	}

}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *dto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.StatusCode != 0 {
			statusCode = mjErr.StatusCode
		}
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		if statusCode == http.StatusTooManyRequests {
			c.Header("Retry-After", "1")
		} else if statusCode == http.StatusServiceUnavailable {
			c.Header("Retry-After", "5")
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

func RelayTask(c *gin.Context) {
	retainMiniMaxH3Frames := false
	retainMiniMaxH3ReferenceVideos := false
	// 标记 Seedance 素材是否已经交给任务；只有入库成功才延迟到轮询终态清理。
	retainSeedanceMedia := false
	defer func() {
		if !retainMiniMaxH3Frames {
			for _, frameID := range c.GetStringSlice(service.MiniMaxH3FrameIDsContextKey) {
				_ = service.DeleteMiniMaxH3Frame(c.GetInt("id"), frameID)
			}
		}
		if !retainMiniMaxH3ReferenceVideos {
			for _, videoID := range c.GetStringSlice(service.MiniMaxH3ReferenceVideoIDsContextKey) {
				_ = service.DeleteMiniMaxH3ReferenceVideo(c.GetInt("id"), videoID)
			}
		}
		// 提交失败或任务未入库时必须立即清理，否则会留下孤儿文件。
		if !retainSeedanceMedia {
			service.CleanupSeedanceMedia(c.GetInt("id"), c.GetStringSlice(service.SeedanceMediaIDsContextKey))
		}
	}()

	// Task requests are parsed by the task adaptor later in the flow, so there
	// is no dto.Request available yet. Resolve the provider model here using the
	// model captured by Distribute; otherwise task billing falls back to the
	// main-site per-second price.
	if apiErr := applyProviderRelayModel(c, nil); apiErr != nil {
		respondTaskError(c, service.TaskErrorWrapperLocal(apiErr.Err, "provider_model_unavailable", apiErr.StatusCode))
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}

	var result *relay.TaskSubmitResult
	var taskErr *dto.TaskError
	defer func() {
		if taskErr != nil {
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			if relayInfo.ProviderOwnerReservedQuota > 0 {
				if releaseErr := model.ReleaseProviderCost(common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId), relayInfo.ProviderOwnerReservedQuota, relayInfo.ProviderOwnerReservedRewardQuota); releaseErr != nil {
					common.SysLog("failed to release provider task cost reservation after submit failure: " + releaseErr.Error())
				}
			}
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", channelErr.StatusCode)
				break
			}
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		result, taskErr = relay.RelayTaskSubmit(c, relayInfo)
		if taskErr == nil {
			break
		}
		// 本地文件或校验失败换站点也解决不了；无效受理回执可能已经对应一笔已扣费任务。
		if channel.Type == constant.ChannelTypeNewAPIVideo && taskErr.LocalError {
			break // 类型 60 的本地错误不再换渠道重试
		}

		forceBalanceFailover := false
		if !taskErr.LocalError {
			upstreamCause := taskErr.Error
			if upstreamCause == nil {
				upstreamCause = errors.New(taskErr.Message)
			}
			processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(upstreamCause, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode))
			normalizedTaskErr := service.NormalizeUpstreamAccountBalanceTaskError(taskErr)
			forceBalanceFailover = normalizedTaskErr != taskErr
			taskErr = normalizedTaskErr
		}

		if !shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry(), forceBalanceFailover) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
			taskErr = service.TaskErrorWrapperLocal(settleErr, "settle_task_billing_failed", http.StatusInternalServerError)
			respondTaskError(c, taskErr)
			return
		}

		task := model.InitTask(result.Platform, relayInfo)
		// Keep the original video prompt in the public task metadata so the
		// playground can render it when a historical task is selected. The
		// upstream response does not consistently include the request prompt.
		// 类型 60 的回执不含提示词，和 H3、豆包视频一样把原始 prompt 存下来。
		if constant.IsMiniMaxH3Model(task.Properties.OriginModelName) || result.Platform == constant.TaskPlatformNewAPIVideo ||
			relayInfo.ChannelType == constant.ChannelTypeDoubaoVideo ||
			(relayInfo.ChannelType == constant.ChannelTypeVolcEngine &&
				strings.Contains(strings.ToLower(relayInfo.OriginModelName), "seedance")) {
			// 上游查询响应通常不带提示词；这里保存原始 prompt 供后续回显。
			if request, requestErr := relaycommon.GetTaskRequest(c); requestErr == nil {
				task.Properties.Input = request.Prompt
			}
		}
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		if result.Queued || result.Platform == constant.TaskPlatformNewAPIVideo { // 入队任务和类型 60 都要钉住提交时选中的 Key
			task.PrivateData.Key = relayInfo.ApiKey
		}
		if result.Platform == constant.TaskPlatformNewAPIVideo {
			// 之后改渠道地址不能把钉住的 Key 发到另一个站点。
			task.PrivateData.NewAPIVideoBaseURL = relayInfo.ChannelBaseUrl // 同时钉住提交时的根地址
		}
		task.PrivateData.PublicBaseURL = common.GetRequestBaseURL(c, system_setting.ServerAddress)
		task.PrivateData.MiniMaxH3FrameIDs = c.GetStringSlice(service.MiniMaxH3FrameIDsContextKey)
		task.PrivateData.MiniMaxH3ReferenceVideoIDs = c.GetStringSlice(service.MiniMaxH3ReferenceVideoIDsContextKey)
		// 素材 ID 随任务持久化；轮询拿到终态后才能安全删除参考文件。
		task.PrivateData.SeedanceMediaIDs = c.GetStringSlice(service.SeedanceMediaIDsContextKey)
		if result.Queued {
			task.Status = model.TaskStatusNotStart
			task.Progress = "0%"
			task.PrivateData.PendingRequest = result.PendingRequest
		}
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		if relayInfo.BillingSource == service.BillingSourceSubscription {
			task.PrivateData.SubscriptionRequestId = relayInfo.RequestId
			task.PrivateData.SubscriptionPreConsumed = relayInfo.SubscriptionPreConsumed
		}
		task.PrivateData.TokenId = relayInfo.TokenId
		// 钱包计费的异步任务：持久化奖励/充值消费拆分快照。
		// 此快照用于后续差额结算和退款时按原路返回额度（奖励退回奖励，充值退回充值）。
		if relayInfo.BillingSource == service.BillingSourceWallet && relayInfo.Billing != nil {
			task.PrivateData.WalletQuotaBreakdownRecorded = true
			task.PrivateData.WalletRewardUsed = relayInfo.WalletRewardConsumed
			task.PrivateData.WalletPaidUsed = relayInfo.WalletPaidConsumed
		}
		task.PrivateData.BillingContext = &model.TaskBillingContext{
			ModelPrice:                       relayInfo.PriceData.ModelPrice,
			GroupRatio:                       relayInfo.PriceData.GroupRatioInfo.GroupRatio,
			ModelRatio:                       relayInfo.PriceData.ModelRatio,
			OtherRatios:                      relayInfo.PriceData.OtherRatios,
			OriginModelName:                  relayInfo.OriginModelName,
			ProviderId:                       relayInfo.ProviderId,
			ProviderPricingId:                relayInfo.ProviderPricingId,
			ProviderPublicModel:              relayInfo.ProviderPublicModel,
			ProviderBaseModel:                relayInfo.ProviderBaseModel,
			PerCallBilling:                   common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
			BillingMode:                      relayInfo.PriceData.BillingMode,
			BillingUnit:                      relayInfo.PriceData.BillingUnit,
			Resolution:                       relayInfo.PriceData.Resolution,
			UnitPrice:                        relayInfo.PriceData.UnitPrice,
			UnitCount:                        relayInfo.PriceData.UnitCount,
			OutputCount:                      relayInfo.PriceData.OutputCount,
			BaseQuota:                        relayInfo.PriceData.BaseQuota,
			ProviderBaseQuota:                common.GetContextKeyInt(c, constant.ContextKeyProviderBaseQuota),
			ProviderUserQuota:                common.GetContextKeyInt(c, constant.ContextKeyProviderUserQuota),
			ProviderOwnerUserId:              common.GetContextKeyInt(c, constant.ContextKeyProviderOwnerUserId),
			ProviderOwnerReservedQuota:       relayInfo.ProviderOwnerReservedQuota,
			ProviderOwnerReservedRewardQuota: relayInfo.ProviderOwnerReservedRewardQuota,
			WalletPaidOnly:                   relayInfo.WalletPaidOnly,
		}
		if discount := relayInfo.PriceData.MainSiteDiscount; discount.Active() {
			task.PrivateData.BillingContext.MainSiteDiscount = &discount
		}
		// 原生 H3，以及类型 60 上走 H3 队列的任务，都记录输出短边和任务类型。
		if constant.IsMiniMaxH3Model(task.Properties.OriginModelName) || (result.Platform == constant.TaskPlatformNewAPIVideo && relayInfo.Action == constant.TaskActionMiniMaxH3Generate) {
			task.PrivateData.MiniMaxH3OutputShortEdge = service.MiniMaxH3SourceShortEdge
			task.PrivateData.MiniMaxH3TaskType = c.GetString("minimax_h3_task_type")
			if outputShortEdge := c.GetInt("minimax_h3_output_short_edge"); outputShortEdge > 0 {
				task.PrivateData.MiniMaxH3OutputShortEdge = outputShortEdge
			}
		}
		task.Quota = result.Quota
		task.Data = result.TaskData
		task.Action = relayInfo.Action
		if insertErr := task.Insert(); insertErr != nil {
			// SettleBilling runs before task.Insert for ordinary asynchronous
			// submissions.  If persistence fails, the task row cannot carry a
			// durable refund checkpoint; explicitly roll back the already-settled
			// session instead of calling the pre-settlement Refund path (which
			// intentionally skips settled sessions).
			if rollbackErr := service.RollbackSettledBilling(c, relayInfo); rollbackErr != nil {
				common.SysLog("error rolling back settled billing after task persistence failure: " + rollbackErr.Error())
			}
			taskErr = service.TaskErrorWrapperLocal(insertErr, "insert_task_failed", http.StatusInternalServerError)
			respondTaskError(c, taskErr)
			return
		}
		if task.Action == constant.TaskActionMiniMaxH3Generate && len(c.GetStringSlice(service.MiniMaxH3FrameIDsContextKey)) > 0 {
			retainMiniMaxH3Frames = true
		}
		if task.Action == constant.TaskActionMiniMaxH3Generate && len(c.GetStringSlice(service.MiniMaxH3ReferenceVideoIDsContextKey)) > 0 {
			retainMiniMaxH3ReferenceVideos = true
		}
		// 任务已成功入库，必须保留素材到轮询终态，否则上游可能读不到文件。
		if len(task.PrivateData.SeedanceMediaIDs) > 0 {
			retainSeedanceMedia = true
		}
		service.LogTaskConsumption(c, relayInfo)
		if result.Queued || result.Platform == constant.TaskPlatformNewAPIVideo { // 类型 60 的受理回执由适配器生成，这里直接返回
			c.Data(http.StatusOK, "application/json", result.TaskData)
		}
		if result.Queued { // 只有真正入队的任务才唤醒派发，Seedance 不占 H3 并发
			service.TriggerMiniMaxH3Dispatch()
		}
	}

	if taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *dto.TaskError) {
	if taskErr == nil {
		return
	}
	// 先把已知上游错误归一成友好文案，再做 H3 脱敏和响应。
	// 顺序不能反：未知错误仍保持原样，便于排障。
	service.LocalizeTaskError(c, taskErr)
	taskErr.Message = service.SanitizeMiniMaxH3PublicMessage(taskErr.Message)
	taskErr.Code = service.SanitizeMiniMaxH3PublicCode(taskErr.Code)
	if taskErr.StatusCode == http.StatusTooManyRequests {
		c.Header("Retry-After", "1")
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	if taskErr.StatusCode == http.StatusServiceUnavailable {
		c.Header("Retry-After", "5")
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *dto.TaskError, retryTimes int, forceBalanceFailover bool) bool {
	if taskErr == nil {
		return false
	}
	if !forceBalanceFailover && service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if forceBalanceFailover {
		return true
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
