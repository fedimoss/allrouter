package controller

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/ai360"
	"github.com/QuantumNous/new-api/relay/channel/lingyiwanwu"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/moonshot"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// https://platform.openai.com/docs/api-reference/models/list

var openAIModels []dto.OpenAIModels
var openAIModelsMap map[string]dto.OpenAIModels
var channelId2Models map[int][]string

func init() {
	// https://platform.openai.com/docs/models/model-endpoint-compatibility
	for i := 0; i < constant.APITypeDummy; i++ {
		if i == constant.APITypeAIProxyLibrary {
			continue
		}
		adaptor := relay.GetAdaptor(i)
		channelName := adaptor.GetChannelName()
		modelNames := adaptor.GetModelList()
		for _, modelName := range modelNames {
			openAIModels = append(openAIModels, dto.OpenAIModels{
				Id:      modelName,
				Object:  "model",
				Created: 1626777600,
				OwnedBy: channelName,
			})
		}
	}
	for _, modelName := range ai360.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: ai360.ChannelName,
		})
	}
	for _, modelName := range moonshot.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: moonshot.ChannelName,
		})
	}
	for _, modelName := range lingyiwanwu.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: lingyiwanwu.ChannelName,
		})
	}
	for _, modelName := range minimax.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: minimax.ChannelName,
		})
	}
	for modelName, _ := range constant.MidjourneyModel2Action {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: "midjourney",
		})
	}
	openAIModelsMap = make(map[string]dto.OpenAIModels)
	for _, aiModel := range openAIModels {
		openAIModelsMap[aiModel.Id] = aiModel
	}
	channelId2Models = make(map[int][]string)
	for i := 1; i <= constant.ChannelTypeDummy; i++ {
		apiType, success := common.ChannelType2APIType(i)
		if !success || apiType == constant.APITypeAIProxyLibrary {
			continue
		}
		meta := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: i,
		}}
		adaptor := relay.GetAdaptor(apiType)
		adaptor.Init(meta)
		channelId2Models[i] = adaptor.GetModelList()
	}
	// 类型 60 的可选模型来自适配器：Seedance 列表加上两个 H3 模型。
	channelId2Models[constant.ChannelTypeNewAPIVideo] = relay.GetTaskAdaptor(constant.TaskPlatformNewAPIVideo).GetModelList()
	channelId2Models[constant.ChannelTypeAutodl] = []string{
		constant.ModelMiniMaxH3,
		constant.ModelMiniMaxH3Ref2va,
	}
	// 类型 100 的透传渠道在 ChannelTypeDummy 遍历范围之外，单独登记；它不维护静态模型列表，
	// 模型名由管理员手填或从上游拉取。
	if apiType, ok := common.ChannelType2APIType(constant.ChannelTypeKeep); ok {
		if adaptor := relay.GetAdaptor(apiType); adaptor != nil {
			channelId2Models[constant.ChannelTypeKeep] = adaptor.GetModelList()
		}
	}
	openAIModels = lo.UniqBy(openAIModels, func(m dto.OpenAIModels) string {
		return m.Id
	})
}

func channelOwnerName(channelType int) string {
	apiType, success := common.ChannelType2APIType(channelType)
	if !success {
		return strings.ToLower(constant.GetChannelTypeName(channelType))
	}
	adaptor := relay.GetAdaptor(apiType)
	if adaptor == nil {
		return strings.ToLower(constant.GetChannelTypeName(channelType))
	}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: channelType,
	}})
	if name := strings.TrimSpace(adaptor.GetChannelName()); name != "" {
		return name
	}
	return strings.ToLower(constant.GetChannelTypeName(channelType))
}

func getPreferredModelOwners(modelNames []string, groups []string) map[string]string {
	channelTypes, err := model.GetPreferredModelOwnerChannelTypes(modelNames, groups)
	if err != nil {
		common.SysLog(fmt.Sprintf("GetPreferredModelOwnerChannelTypes error: %v", err))
		return map[string]string{}
	}

	ownerByChannelType := make(map[int]string)
	owners := make(map[string]string, len(channelTypes))
	for modelName, channelType := range channelTypes {
		owner, ok := ownerByChannelType[channelType]
		if !ok {
			owner = channelOwnerName(channelType)
			ownerByChannelType[channelType] = owner
		}
		if owner != "" {
			owners[modelName] = owner
		}
	}
	return owners
}

func buildOpenAIModel(modelName string, ownerByModel map[string]string) dto.OpenAIModels {
	return buildOpenAIModelWithBaseModel(modelName, modelName, ownerByModel)
}

// getSupportedEndpointTypes ensures the pricing/ability cache is initialized
// before reading a model's endpoint capabilities.  The list and detail model
// endpoints both use this helper so they cannot diverge (the static model
// registry does not carry endpoint metadata itself).
func getSupportedEndpointTypes(modelName string) []constant.EndpointType {
	if model.DB != nil {
		model.GetPricing()
	}
	endpoints := model.GetModelSupportEndpointTypes(modelName)
	if endpoints == nil {
		return []constant.EndpointType{}
	}
	return endpoints
}

// buildOpenAIModelWithBaseModel 用 base model 查询静态元数据和 endpoint 能力，
// 但对外暴露的 id 始终使用调用方传入的 public model。
func buildOpenAIModelWithBaseModel(modelName, baseModelName string, ownerByModel map[string]string) dto.OpenAIModels {
	if strings.TrimSpace(baseModelName) == "" {
		baseModelName = modelName
	}
	var oaiModel dto.OpenAIModels
	if staticModel, ok := openAIModelsMap[baseModelName]; ok {
		oaiModel = staticModel
	} else {
		oaiModel = dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: "custom",
		}
	}
	// 兼容：provider public name 可能只是别名，响应 id 必须使用分站名称。
	oaiModel.Id = modelName
	if owner, ok := ownerByModel[modelName]; ok && owner != "" {
		oaiModel.OwnedBy = owner
	}
	oaiModel.SupportedEndpointTypes = getSupportedEndpointTypes(baseModelName)
	return oaiModel
}

type modelListGroups struct {
	userGroup   string
	tokenGroup  string
	ownerGroups []string
}

func filterMarketplaceHiddenModelNames(modelNames []string) []string {
	if len(modelNames) == 0 {
		return modelNames
	}

	hiddenModels := make(map[string]struct{})
	for _, pricing := range model.GetPricing() {
		if pricing.MarketplaceHidden {
			hiddenModels[pricing.ModelName] = struct{}{}
		}
	}

	visibleModels := make([]string, 0, len(modelNames))
	for _, modelName := range modelNames {
		if _, hidden := hiddenModels[modelName]; !hidden {
			visibleModels = append(visibleModels, modelName)
		}
	}
	return visibleModels
}

func getModelListGroups(c *gin.Context) (modelListGroups, error) {
	tokenGroup := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if userGroup == "" && (tokenGroup == "" || tokenGroup == "auto") {
		var err error
		userGroup, err = model.GetUserGroup(c.GetInt("id"), false)
		if err != nil {
			return modelListGroups{}, err
		}
	}

	if tokenGroup == "auto" {
		return modelListGroups{
			userGroup:   userGroup,
			tokenGroup:  tokenGroup,
			ownerGroups: service.GetUserAutoGroup(userGroup),
		}, nil
	}

	group := userGroup
	if tokenGroup != "" {
		group = tokenGroup
	}
	return modelListGroups{
		userGroup:   userGroup,
		tokenGroup:  tokenGroup,
		ownerGroups: []string{group},
	}, nil
}

// getUserOpenAIModels 为列表和详情共用相同的可见模型集合及元数据构建逻辑。
// modelFilter 非空时只构建指定 public model，但仍执行完整的分组、令牌和分站过滤。
func getUserOpenAIModels(c *gin.Context, modelFilter string) ([]dto.OpenAIModels, error) {
	acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
	if !acceptUnsetRatioModel {
		userId := c.GetInt("id")
		if userId > 0 {
			userSettings, _ := model.GetUserSetting(userId, false)
			if userSettings.AcceptUnsetRatioModel {
				acceptUnsetRatioModel = true
			}
		}
	}

	userModelNames := make([]string, 0)
	groups, err := getModelListGroups(c)
	if err != nil {
		return nil, fmt.Errorf("get user group failed")
	}
	ownerGroups := groups.ownerGroups
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	var providerBaseByPublic map[string]string
	var providerVisibleModels []string
	var providerVisibleSet map[string]struct{}
	if providerId > 0 {
		// 分站 /v1/models 必须与模型广场、操练场共用同一批可见 public model。
		visiblePricing, baseByPublic, viewErr := loadProviderPricingView(
			providerId,
			filterHiddenMarketplacePricing(model.GetPricing()),
		)
		if viewErr != nil {
			return nil, fmt.Errorf("get provider pricing failed")
		}
		usableGroup, _, _ := getPricingVisibilityContext(c)
		visiblePricing = filterPricingByUsableGroups(visiblePricing, usableGroup)
		providerVisibleModels = visiblePricingModelNames(visiblePricing)
		providerBaseByPublic = baseByPublic
		providerVisibleSet = make(map[string]struct{}, len(providerVisibleModels))
		for _, modelName := range providerVisibleModels {
			providerVisibleSet[modelName] = struct{}{}
		}
	}
	modelLimitEnable := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
	if modelLimitEnable {
		s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
		var tokenModelLimit map[string]bool
		if ok {
			tokenModelLimit = s.(map[string]bool)
		} else {
			tokenModelLimit = map[string]bool{}
		}
		for allowModel, _ := range tokenModelLimit {
			modelName := strings.TrimSpace(allowModel)
			if modelName == "" {
				continue
			}
			baseModelName := modelName
			if providerId > 0 {
				// 分站 token 白名单按 public name 匹配；未同步模型直接忽略。
				if _, visible := providerVisibleSet[modelName]; !visible {
					continue
				}
				resolvedBase, ok := providerBaseByPublic[modelName]
				if !ok {
					continue
				}
				baseModelName = resolvedBase
			}
			if !acceptUnsetRatioModel {
				if !helper.HasModelBillingConfig(baseModelName) {
					continue
				}
			}
			userModelNames = append(userModelNames, modelName)
		}
	} else {
		if providerId > 0 {
			// 分站只使用 provider 定价视图，不能回退主站整组 abilities。
			for _, modelName := range providerVisibleModels {
				baseModelName := providerBaseByPublic[modelName]
				if !acceptUnsetRatioModel && !helper.HasModelBillingConfig(baseModelName) {
					continue
				}
				userModelNames = append(userModelNames, modelName)
			}
		} else {
			var models []string
			if groups.tokenGroup == "auto" {
				for _, autoGroup := range ownerGroups {
					groupModels := model.GetGroupEnabledModels(autoGroup)
					for _, g := range groupModels {
						if !common.StringsContains(models, g) {
							models = append(models, g)
						}
					}
				}
			} else {
				models = model.GetGroupEnabledModels(ownerGroups[0])
			}
			for _, modelName := range models {
				if !acceptUnsetRatioModel && !helper.HasModelBillingConfig(modelName) {
					continue
				}
				userModelNames = append(userModelNames, modelName)
			}
			userModelNames = filterMarketplaceHiddenModelNames(userModelNames)
		}
	}

	if modelFilter != "" {
		filteredModelNames := make([]string, 0, 1)
		for _, modelName := range userModelNames {
			if modelName == modelFilter {
				filteredModelNames = append(filteredModelNames, modelName)
				break
			}
		}
		userModelNames = filteredModelNames
	}

	ownerByModel := map[string]string{}
	if len(ownerGroups) > 0 {
		if providerId > 0 {
			// owner 查询按 base model 进行，再把结果映射回 public model。
			baseModels := providerBaseModelNames(userModelNames, providerBaseByPublic)
			ownersByBase := getPreferredModelOwners(baseModels, ownerGroups)
			for _, publicModel := range userModelNames {
				baseModel := providerBaseByPublic[publicModel]
				if owner := ownersByBase[baseModel]; owner != "" {
					ownerByModel[publicModel] = owner
				}
			}
		} else {
			ownerByModel = getPreferredModelOwners(userModelNames, ownerGroups)
		}
	}
	userOpenAiModels := make([]dto.OpenAIModels, 0, len(userModelNames))
	for _, modelName := range userModelNames {
		if providerId > 0 {
			baseModelName := providerBaseByPublic[modelName]
			userOpenAiModels = append(userOpenAiModels, buildOpenAIModelWithBaseModel(modelName, baseModelName, ownerByModel))
		} else {
			userOpenAiModels = append(userOpenAiModels, buildOpenAIModel(modelName, ownerByModel))
		}
	}
	return userOpenAiModels, nil
}

func ListModels(c *gin.Context, modelType int) {
	userOpenAiModels, err := getUserOpenAIModels(c, "")
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	switch modelType {
	case constant.ChannelTypeAnthropic:
		useranthropicModels := make([]dto.AnthropicModel, len(userOpenAiModels))
		firstModelID, lastModelID := "", ""
		for i, model := range userOpenAiModels {
			useranthropicModels[i] = dto.AnthropicModel{
				ID:          model.Id,
				CreatedAt:   time.Unix(int64(model.Created), 0).UTC().Format(time.RFC3339),
				DisplayName: model.Id,
				Type:        "model",
			}
		}
		if len(useranthropicModels) > 0 {
			firstModelID = useranthropicModels[0].ID
			lastModelID = useranthropicModels[len(useranthropicModels)-1].ID
		}
		c.JSON(200, gin.H{
			"data":     useranthropicModels,
			"first_id": firstModelID,
			"has_more": false,
			"last_id":  lastModelID,
		})
	case constant.ChannelTypeGemini:
		userGeminiModels := make([]dto.GeminiModel, len(userOpenAiModels))
		for i, model := range userOpenAiModels {
			userGeminiModels[i] = dto.GeminiModel{
				Name:        model.Id,
				DisplayName: model.Id,
			}
		}
		c.JSON(200, gin.H{
			"models":        userGeminiModels,
			"nextPageToken": nil,
		})
	default:
		c.JSON(200, gin.H{
			"success": true,
			"data":    userOpenAiModels,
			"object":  "list",
		})
	}
}

func ChannelListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    openAIModels,
	})
}

func DashboardListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    channelId2Models,
	})
}

func EnabledListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    model.GetEnabledModels(),
	})
}

func RetrieveModel(c *gin.Context, modelType int) {
	modelId := c.Param("model")
	models, err := getUserOpenAIModels(c, modelId)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	for _, aiModel := range models {
		if aiModel.Id != modelId {
			continue
		}
		switch modelType {
		case constant.ChannelTypeAnthropic:
			c.JSON(200, dto.AnthropicModel{
				ID:          aiModel.Id,
				CreatedAt:   time.Unix(int64(aiModel.Created), 0).UTC().Format(time.RFC3339),
				DisplayName: aiModel.Id,
				Type:        "model",
			})
		default:
			c.JSON(200, aiModel)
		}
		return
	}
	openAIError := types.OpenAIError{
		Message: fmt.Sprintf("The model '%s' does not exist", modelId),
		Type:    "invalid_request_error",
		Param:   "model",
		Code:    "model_not_found",
	}
	c.JSON(200, gin.H{
		"error": openAIError,
	})
}
