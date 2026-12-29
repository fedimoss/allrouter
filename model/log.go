package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

// 空指针表示未筛选，显式传 0 仍按严格大于比较。
type LogQueryFilter struct {
	BillingSource     string
	UseTimeGT         *uint64
	FirstResponseMsGT *uint64
}

func applyLogQueryFilters(tx *gorm.DB, filters []LogQueryFilter) *gorm.DB {
	for _, filter := range filters {
		if source := strings.TrimSpace(filter.BillingSource); source == "wallet" || source == "subscription" {
			tx = tx.Where("logs.other LIKE ?", "%\"billing_source\":\""+source+"\"%")
		}
		if filter.UseTimeGT != nil {
			tx = tx.Where("logs.use_time > ?", *filter.UseTimeGT)
		}
		if filter.FirstResponseMsGT != nil {
			tx = tx.Where("logs.is_stream = ?", true)
			tx = tx.Where(firstResponseMsExpr(tx.Dialector.Name())+" > ?", *filter.FirstResponseMsGT)
		}
	}
	return tx
}

// other 是文本列，历史记录可能为空或不是合法 JSON。只转换数值，避免单条坏数据导致整个查询失败。
func firstResponseMsExpr(dialect string) string {
	switch dialect {
	case "postgres":
		// PostgreSQL 9.6 没有 IS JSON。只截取日志写入的非负整数毫秒，限制位数以免 bigint 溢出。
		return `CAST(substring(logs.other from '[{,][[:space:]]*"frt"[[:space:]]*:[[:space:]]*([0-9]{1,18})[[:space:]]*[,}]') AS bigint)`
	case "mysql":
		return `CASE WHEN JSON_VALID(logs.other) THEN
			CASE WHEN JSON_TYPE(JSON_EXTRACT(logs.other, '$.frt')) = 'INTEGER'
			THEN CAST(JSON_UNQUOTE(JSON_EXTRACT(logs.other, '$.frt')) AS SIGNED) END END`
	default: // SQLite
		return `CASE WHEN json_valid(logs.other) THEN
			CASE WHEN json_type(logs.other, '$.frt') = 'integer'
			THEN json_extract(logs.other, '$.frt') END END`
	}
}

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		pattern, err := sanitizeLikePattern(value)
		if err != nil {
			return nil, err
		}
		return tx.Where(column+" LIKE ? ESCAPE '!'", pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

// resolveLogUserIds 把 user_id / email 筛选项解析成日志表的 user_id 集合。
// active=false 表示未启用用户筛选；active=true 且 ids 为空表示筛选条件匹配不到任何用户。
// 用户表在主库 DB，而日志可能位于独立的 LOG_DB，因此先解析邮箱再按 user_id 过滤，不能跨库 JOIN。
func resolveLogUserIds(userId int, email string) (ids []int, active bool, err error) {
	email = strings.TrimSpace(email)
	if userId <= 0 && email == "" {
		return nil, false, nil
	}
	if email == "" {
		return []int{userId}, true, nil
	}

	// Unscoped：软删除用户的日志仍然保留，邮箱筛选也应能找到它们；邮箱唯一性检查本身就使用 Unscoped。
	query := DB.Unscoped().Model(&User{})
	query, err = applyExplicitLogTextFilter(query, "email", email)
	if err != nil {
		return nil, true, err
	}
	var matched []int
	if err = query.Pluck("id", &matched).Error; err != nil {
		return nil, true, err
	}

	// user_id 与邮箱同时提供时是 AND 语义，取交集。
	if userId > 0 {
		for _, id := range matched {
			if id == userId {
				return []int{userId}, true, nil
			}
		}
		return []int{}, true, nil
	}
	return matched, true, nil
}

// applyLogUserIds 把解析结果应用到日志查询；未启用时原样返回，匹配不到用户时用 1 = 0 强制空结果。
func applyLogUserIds(tx *gorm.DB, ids []int, active bool) *gorm.DB {
	if !active {
		return tx
	}
	if len(ids) == 0 {
		return tx.Where("1 = 0")
	}
	return tx.Where("user_id IN ?", ids)
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	ProviderId        int    `json:"provider_id" gorm:"type:int;default:0;index"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	BaseModelName     string `json:"base_model_name" gorm:"index;default:''"`
	BillingSide       string `json:"billing_side" gorm:"type:varchar(32);default:'';index"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	ProviderName      string `json:"provider_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
)

const providerCostBillingSide = "provider_cost"

func excludeProviderCostLogs(tx *gorm.DB, column string) *gorm.DB {
	return tx.Where("COALESCE("+column+", '') <> ?", providerCostBillingSide)
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// delete(otherMap, "reject_reason")
			delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
		logs[i].Other = common.PublicErrorFieldsJSON(logs[i].Other)
		if logs[i].Type == LogTypeError || logs[i].Type == LogTypeRefund {
			logs[i].Content = common.PublicErrorText(logs[i].Content)
		}
		logs[i].Id = startIdx + i + 1
	}
}

func fillLogChannelNames(logs []*Log) error {
	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() == 0 {
		return nil
	}

	var channels []struct {
		Id   int    `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if common.MemoryCacheEnabled {
		for _, channelId := range channelIds.Items() {
			if cacheChannel, err := CacheGetChannel(channelId); err == nil {
				channels = append(channels, struct {
					Id   int    `gorm:"column:id"`
					Name string `gorm:"column:name"`
				}{
					Id:   channelId,
					Name: cacheChannel.Name,
				})
			}
		}
	} else if err := DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
		return err
	}

	channelMap := make(map[int]string, len(channels))
	for _, channel := range channels {
		channelMap[channel.Id] = channel.Name
	}
	for i := range logs {
		logs[i].ChannelName = channelMap[logs[i].ChannelId]
	}
	return nil
}

func fillLogProviderNames(logs []*Log) error {
	providerIds := types.NewSet[int]()
	userIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ProviderId > 0 {
			providerIds.Add(log.ProviderId)
		} else if log.UserId > 0 {
			userIds.Add(log.UserId)
		}
	}

	userProviderMap := make(map[int]int)
	if userIds.Len() > 0 {
		var users []struct {
			Id         int `gorm:"column:id"`
			ProviderId int `gorm:"column:provider_id"`
		}
		if err := DB.Table("users").Select("id, provider_id").Where("id IN ?", userIds.Items()).Find(&users).Error; err != nil {
			return err
		}
		for _, user := range users {
			if user.ProviderId > 0 {
				userProviderMap[user.Id] = user.ProviderId
				providerIds.Add(user.ProviderId)
			}
		}
	}

	if providerIds.Len() == 0 {
		return nil
	}

	var providers []struct {
		Id   int    `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if err := DB.Table("providers").Select("id, name").Where("id IN ?", providerIds.Items()).Find(&providers).Error; err != nil {
		return err
	}
	providerNameMap := make(map[int]string, len(providers))
	for _, provider := range providers {
		providerNameMap[provider.Id] = provider.Name
	}
	for _, log := range logs {
		providerId := log.ProviderId
		if providerId <= 0 {
			providerId = userProviderMap[log.UserId]
		}
		if providerId > 0 {
			log.ProviderId = providerId
			log.ProviderName = providerNameMap[providerId]
		}
	}
	return nil
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order("id desc").Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := LOG_DB.Create(log).Error; err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, content))
	username := c.GetString("username")
	if contextUserId := c.GetInt("id"); contextUserId != userId {
		if resolvedUsername, err := GetUsernameById(userId, false); err == nil {
			username = resolvedUsername
		}
	}
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(other)
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	log := &Log{
		UserId:            userId,
		ProviderId:        providerId,
		Username:          username,
		CreatedAt:         common.GetTimestamp(),
		Type:              LogTypeError,
		Content:           content,
		PromptTokens:      0,
		CompletionTokens:  0,
		TokenName:         tokenName,
		ModelName:         modelName,
		Quota:             0,
		ChannelId:         channelId,
		TokenId:           tokenId,
		UseTime:           useTimeSeconds,
		IsStream:          isStream,
		Group:             group,
		Ip:                c.ClientIP(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
	// SkipIP is used for synthetic billing entries that do not belong to the
	// caller represented by the Gin context (for example provider cost logs).
	SkipIP bool `json:"-"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	if contextUserId := c.GetInt("id"); contextUserId != userId {
		if resolvedUsername, err := GetUsernameById(userId, false); err == nil && resolvedUsername != "" {
			username = resolvedUsername
		}
	}
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(params.Other)
	providerId := common.GetContextKeyInt(c, constant.ContextKeyProviderId)
	billingSide := ""
	baseModelName := ""
	if params.Other != nil {
		if v, ok := params.Other["provider_id"].(int); ok {
			providerId = v
		}
		if v, ok := params.Other["billing_side"].(string); ok {
			billingSide = v
		}
		if v, ok := params.Other["provider_base_model"].(string); ok {
			baseModelName = v
		}
	}
	ip := c.ClientIP()
	if params.SkipIP {
		ip = ""
	}
	log := &Log{
		UserId:            userId,
		ProviderId:        providerId,
		Username:          username,
		CreatedAt:         common.GetTimestamp(),
		Type:              LogTypeConsume,
		Content:           params.Content,
		PromptTokens:      params.PromptTokens,
		CompletionTokens:  params.CompletionTokens,
		TokenName:         params.TokenName,
		ModelName:         params.ModelName,
		BaseModelName:     baseModelName,
		BillingSide:       billingSide,
		Quota:             params.Quota,
		ChannelId:         params.ChannelId,
		TokenId:           params.TokenId,
		UseTime:           params.UseTimeSeconds,
		IsStream:          params.IsStream,
		Group:             params.Group,
		Ip:                ip,
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		gopool.Go(func() {
			LogQuotaData(userId, username, params.ModelName, params.Quota, common.GetTimestamp(), params.PromptTokens+params.CompletionTokens)
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	providerId := 0
	billingSide := ""
	baseModelName := ""
	if params.Other != nil {
		switch v := params.Other["provider_id"].(type) {
		case int:
			providerId = v
		case int64:
			providerId = int(v)
		case float64:
			providerId = int(v)
		}
		if v, ok := params.Other["billing_side"].(string); ok {
			billingSide = v
		}
		if v, ok := params.Other["provider_base_model"].(string); ok {
			baseModelName = v
		}
	}
	log := &Log{
		UserId:        params.UserId,
		ProviderId:    providerId,
		Username:      username,
		CreatedAt:     common.GetTimestamp(),
		Type:          params.LogType,
		Content:       params.Content,
		TokenName:     tokenName,
		ModelName:     params.ModelName,
		BaseModelName: baseModelName,
		BillingSide:   billingSide,
		Quota:         params.Quota,
		ChannelId:     params.ChannelId,
		TokenId:       params.TokenId,
		Group:         params.Group,
		Other:         common.MapToJsonStr(params.Other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, userId int, email string, filters ...LogQueryFilter) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	// 高级筛选：按用户 ID / 邮箱收窄日志范围；邮箱先在主库解析成 user_id，再按 IN 过滤。
	userIds, userFilterActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return nil, 0, err
	}
	tx = applyLogUserIds(tx, userIds, userFilterActive)
	tx = applyLogQueryFilters(tx, filters)
	// 使用新 session 分别执行 Count 和 Find，避免 GORM 链式调用的状态污染
	// 导致 Count 的 SELECT count(*) 或 Limit 残留影响 Find 的结果
	countTx := tx.Session(&gorm.Session{})
	err = countTx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	findTx := tx.Session(&gorm.Session{})
	err = findTx.Order("logs.created_at desc, logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}

	if err = fillLogChannelNames(logs); err != nil {
		return logs, total, err
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func buildAdminCallLogsQuery(startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, requestId string, upstreamRequestId string, userId int, email string) (*gorm.DB, error) {
	tx := LOG_DB.Model(&Log{}).
		Where("logs.type = ?", LogTypeConsume).
		Where("(logs.billing_side = ? OR logs.billing_side = ? OR logs.billing_side IS NULL)", "", "provider_user")

	var err error
	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	// 高级筛选：按用户 ID / 邮箱收窄日志范围；邮箱先在主库解析成 user_id，再按 IN 过滤。
	userIds, userFilterActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return nil, err
	}
	tx = applyLogUserIds(tx, userIds, userFilterActive)
	return tx, nil
}

func GetAdminCallLogs(startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, userId int, email string, filters ...LogQueryFilter) (logs []*Log, total int64, err error) {
	tx, err := buildAdminCallLogsQuery(startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, requestId, upstreamRequestId, userId, email)
	if err != nil {
		return nil, 0, err
	}

	tx = applyLogQueryFilters(tx, filters)
	if err = tx.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err = tx.Session(&gorm.Session{}).Order("logs.created_at desc, logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	if err = fillLogChannelNames(logs); err != nil {
		return logs, total, err
	}
	if err = fillLogProviderNames(logs); err != nil {
		return logs, total, err
	}
	return logs, total, nil
}

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, filters ...LogQueryFilter) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}
	tx = excludeProviderCostLogs(tx, "logs.billing_side")

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	tx = applyLogQueryFilters(tx, filters)
	err = tx.Session(&gorm.Session{}).Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	err = tx.Session(&gorm.Session{}).Order("logs.created_at desc, logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

func GetProviderUserLogs(providerId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, group string, requestId string, userId int, email string, filters ...LogQueryFilter) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.provider_id = ?", providerId)
	} else {
		tx = LOG_DB.Where("logs.provider_id = ? and logs.type = ?", providerId, logType)
	}
	tx = tx.Where("(logs.billing_side = ? OR logs.billing_side = ? OR logs.billing_side IS NULL)", "", "provider_user")

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	// 高级筛选：按用户 ID / 邮箱收窄日志范围；邮箱先在主库解析成 user_id，再按 IN 过滤。
	userIds, userFilterActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return nil, 0, err
	}
	tx = applyLogUserIds(tx, userIds, userFilterActive)
	tx = applyLogQueryFilters(tx, filters)
	err = tx.Session(&gorm.Session{}).Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count provider user logs: " + err.Error())
		return nil, 0, errors.New("查询服务商使用日志失败")
	}
	err = tx.Session(&gorm.Session{}).Order("logs.created_at desc, logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search provider user logs: " + err.Error())
		return nil, 0, errors.New("查询服务商使用日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

func sumUsageStats(userId *int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, includeProviderCost bool, filterUserIds []int, filterUserActive bool, filters ...LogQueryFilter) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(quota), 0) quota")
	rpmTpmQuery := LOG_DB.Table("logs").Select("COUNT(*) rpm, COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) tpm")

	if userId != nil {
		tx = tx.Where("user_id = ?", *userId)
		rpmTpmQuery = rpmTpmQuery.Where("user_id = ?", *userId)
	}
	// 额度与 rpm/tpm 是两个独立查询，必须同时应用用户筛选，否则统计结果会互相矛盾。
	if filterUserActive {
		tx = applyLogUserIds(tx, filterUserIds, true)
		rpmTpmQuery = applyLogUserIds(rpmTpmQuery, filterUserIds, true)
	}
	if !includeProviderCost {
		tx = excludeProviderCostLogs(tx, "billing_side")
		rpmTpmQuery = excludeProviderCostLogs(rpmTpmQuery, "billing_side")
	}

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	tx = applyLogQueryFilters(tx, filters)
	rpmTpmQuery = applyLogQueryFilters(rpmTpmQuery, filters)
	// 执行查询。GORM 1.31 的 Scan 会先清零目标结构体，两个查询必须使用独立目标。
	var quotaStat Stat
	if err := tx.Scan(&quotaStat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Quota = quotaStat.Quota

	return stat, nil
}

// SumUsedQuota serves the administrator's all-log view, which intentionally
// includes provider cost entries to match GetAllLogs.
func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, userId int, email string, filters ...LogQueryFilter) (stat Stat, err error) {
	// 解析用户筛选条件并应用到统计查询，保证与列表使用同一口径。
	filterUserIds, filterUserActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return stat, err
	}
	return sumUsageStats(nil, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, true, filterUserIds, filterUserActive, filters...)
}

// SumUserUsedQuota matches the user-visible log list: it is scoped by the
// immutable user ID and excludes synthetic provider cost entries.
func SumUserUsedQuota(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, channel int, group string, filters ...LogQueryFilter) (stat Stat, err error) {
	return sumUsageStats(&userId, startTimestamp, endTimestamp, modelName, "", tokenName, channel, group, false, nil, false, filters...)
}

func SumAdminCallUsedQuota(startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, userId int, email string, filters ...LogQueryFilter) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(quota), 0) quota")
	rpmTpmQuery := LOG_DB.Table("logs").Select("COUNT(*) rpm, COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) tpm")

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)
	tx = tx.Where("(billing_side = ? OR billing_side = ? OR billing_side IS NULL)", "", "provider_user")
	rpmTpmQuery = rpmTpmQuery.Where("(billing_side = ? OR billing_side = ? OR billing_side IS NULL)", "", "provider_user")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}
	// 解析用户筛选条件并应用到统计查询，保证与列表使用同一口径。
	filterUserIds, filterUserActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return stat, err
	}
	// 额度与 rpm/tpm 查询同时收窄，保持统计口径一致。
	tx = applyLogUserIds(tx, filterUserIds, filterUserActive)
	rpmTpmQuery = applyLogUserIds(rpmTpmQuery, filterUserIds, filterUserActive)

	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	tx = applyLogQueryFilters(tx, filters)
	rpmTpmQuery = applyLogQueryFilters(rpmTpmQuery, filters)
	var quotaStat Stat
	if err := tx.Scan(&quotaStat).Error; err != nil {
		common.SysError("failed to query admin call log stat: " + err.Error())
		return stat, errors.New("查询调用日志统计失败")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query admin call log rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询调用日志统计失败")
	}
	stat.Quota = quotaStat.Quota

	return stat, nil
}

func SumProviderUserUsedQuota(providerId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, group string, userId int, email string, filters ...LogQueryFilter) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("sum(quota) quota")
	rpmTpmQuery := LOG_DB.Table("logs").Select("count(*) rpm, sum(prompt_tokens) + sum(completion_tokens) tpm")

	tx = tx.Where("provider_id = ?", providerId)
	rpmTpmQuery = rpmTpmQuery.Where("provider_id = ?", providerId)
	tx = tx.Where("(billing_side = ? OR billing_side = ? OR billing_side IS NULL)", "", "provider_user")
	rpmTpmQuery = rpmTpmQuery.Where("(billing_side = ? OR billing_side = ? OR billing_side IS NULL)", "", "provider_user")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
		rpmTpmQuery = rpmTpmQuery.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}
	// 解析用户筛选条件并应用到统计查询，保证与列表使用同一口径。
	filterUserIds, filterUserActive, err := resolveLogUserIds(userId, email)
	if err != nil {
		return stat, err
	}
	// 额度与 rpm/tpm 查询同时收窄，保持统计口径一致。
	tx = applyLogUserIds(tx, filterUserIds, filterUserActive)
	rpmTpmQuery = applyLogUserIds(rpmTpmQuery, filterUserIds, filterUserActive)

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	tx = applyLogQueryFilters(tx, filters)
	rpmTpmQuery = applyLogQueryFilters(rpmTpmQuery, filters)
	var quotaStat Stat
	if err := tx.Scan(&quotaStat).Error; err != nil {
		common.SysError("failed to query provider log stat: " + err.Error())
		return stat, errors.New("查询服务商日志统计失败")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query provider rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询服务商日志统计失败")
	}
	stat.Quota = quotaStat.Quota

	return stat, nil
}

// CountLogs 统计指定类型和用户的日志数量，userId为0时统计所有用户
func CountLogs(logType int, startTimestamp int64, endTimestamp int64, userId int) (int64, error) {
	var count int64
	tx := LOG_DB.Model(&Log{}).Where("type = ?", logType)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if userId != 0 {
		tx = tx.Where("user_id = ?", userId)
	}
	err := tx.Count(&count).Error
	return count, err
}

// RequestCountResult 合并查询请求次数结果
type RequestCountResult struct {
	SuccessCount int64 `json:"success_count"`
	ErrorCount   int64 `json:"error_count"`
}

// CountRequestLogs 一条SQL同时统计成功和失败次数，userId为0时统计所有用户
func CountRequestLogs(startTimestamp int64, endTimestamp int64, userId int) (RequestCountResult, error) {
	var result RequestCountResult
	tx := LOG_DB.Model(&Log{}).
		Select("SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) as success_count, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) as error_count",
			LogTypeConsume, LogTypeError)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if userId != 0 {
		tx = tx.Where("user_id = ?", userId)
	}
	err := tx.Scan(&result).Error
	return result, err
}

// CountRequestLogsByUserIds 统计一组用户在时间范围内的请求次数(成功+失败)。
// userIds 为空时返回全零;时间参数为 0 时表示不限制,与 CountRequestLogs 语义一致。
func CountRequestLogsByUserIds(startTimestamp int64, endTimestamp int64, userIds []int) (RequestCountResult, error) {
	var result RequestCountResult
	if len(userIds) == 0 {
		return result, nil
	}
	tx := LOG_DB.Model(&Log{}).
		Select("SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) as success_count, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) as error_count",
			LogTypeConsume, LogTypeError).
		Where("user_id IN ?", userIds)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	err := tx.Scan(&result).Error
	return result, err
}

// CountInviteRewardsByUserId 统计指定用户在时间范围内的邀请奖励次数
func CountInviteRewardsByUserId(userId int, startTimestamp, endTimestamp int64) (int64, error) {
	var count int64
	tx := LOG_DB.Table("logs").
		Where("user_id = ? AND type = ? AND content LIKE ?", userId, LogTypeSystem, "邀请用户赠送%")
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	err := tx.Count(&count).Error
	return count, err
}

// GetUserNewUserRewardQuota 获取用户的新用户注册赠送额度（金额单位）
func GetUserNewUserRewardQuota(userId int) (float64, error) {
	if user, err := GetUserById(userId, false); err == nil && user != nil && user.ProviderId > 0 {
		if has, err := HasRewardRecordsBySourceInProvider(user.ProviderId, userId, "new_user"); err == nil && has {
			return GetUserRewardQuotaBySourceInProvider(user.ProviderId, userId, "new_user")
		}
	}
	var logContent string

	// 只查 content 字段
	err := LOG_DB.Model(&Log{}).
		Where("user_id = ? AND type = ? AND content LIKE ?", userId, LogTypeSystem, "新用户注册赠送%").
		Order("id DESC"). // 防止多条日志，取最新的
		Pluck("content", &logContent).Error

	if err != nil {
		return 0, err
	}

	if logContent == "" {
		return 0, nil
	}

	// 示例：新用户注册赠送 ＄20.000000 额度
	// 只匹配 "赠送" 后面的数字（允许有空格/货币符号）
	re := regexp.MustCompile(`赠送\s*[^\d]*([\d]+(\.[\d]+)?)`)
	match := re.FindStringSubmatch(logContent)

	if len(match) < 2 {
		return 0, nil
	}

	amountStr := match[1]
	amount, err := strconv.ParseFloat(amountStr, 64)
	if err != nil {
		return 0, err
	}

	return amount, nil
}

// GetUsersLastActiveTime 批量查询用户最后活跃时间(最后一次请求时间)
func GetUsersLastActiveTime(userIds []int) (map[int]int64, error) {
	if len(userIds) == 0 {
		return map[int]int64{}, nil
	}
	type result struct {
		UserId   int   `json:"user_id"`
		LastTime int64 `json:"last_time"`
	}
	var results []result
	err := LOG_DB.Model(&Log{}).
		Select("user_id, MAX(created_at) as last_time").
		Where("user_id IN ?", userIds).
		Group("user_id").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}
	m := make(map[int]int64, len(results))
	for _, r := range results {
		m[r.UserId] = r.LastTime
	}
	return m, nil
}

// TopUpMoneySumByUser 单个用户的充值实付金额汇总：按是否加密货币拆分
type TopUpMoneySumByUser struct {
	UserId      int     `json:"user_id"`
	FiatMoney   float64 `gorm:"column:fiat_money"`   // 非加密货币 money 总和（美元）
	CryptoMoney float64 `gorm:"column:crypto_money"` // 加密货币 money 总和（USDT）
}

// GetUsersTopupMoneySum 批量查询用户充值实付金额汇总（与 SumTopUpMoneyByProvider 同口径）
// 基于 top_ups 表按 money 统计：非加密货币的 money 为美元，加密货币的 money 为 USDT（上层换算）。
// 仅计 status=success，包含在线支付+订阅，排除内部结算流水（服务商分润/订阅收入）
// 与兑换码（兑换码在福利金额中单独统计）。
// 注意：不能用 SUM(amount) —— amount 是充值数量（如 ¥10 充值对应 10），不是内部额度；
// 也不能按 logs(type=topup) 的 quota 统计：RecordLog 写充值日志时不带 quota 字段，恒为 0。
func GetUsersTopupMoneySum(userIds []int) (map[int]TopUpMoneySumByUser, error) {
	if len(userIds) == 0 {
		return map[int]TopUpMoneySumByUser{}, nil
	}
	var results []TopUpMoneySumByUser
	err := DB.Model(&TopUp{}).
		Select("user_id, "+
			"COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN 0 ELSE money END), 0) AS fiat_money, "+
			"COALESCE(SUM(CASE WHEN payment_method = 'crypto' THEN money ELSE 0 END), 0) AS crypto_money").
		Where("user_id IN ? AND status = ?", userIds, common.TopUpStatusSuccess).
		Where("biz_type IN ?", []string{TopUpBizTypePayment, TopUpBizTypeSubscription}).
		Where("payment_method NOT IN ?", []string{TopUpPaymentMethodProviderProfit, TopUpPaymentMethodProviderSubscription}).
		Group("user_id").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}
	m := make(map[int]TopUpMoneySumByUser, len(results))
	for _, r := range results {
		m[r.UserId] = r
	}
	return m, nil
}

// SumAllUsedQuota 查询所有用户在时间范围内的消费总额
func SumAllUsedQuota(startTimestamp, endTimestamp int64) (int, error) {
	var quota int
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(quota), 0)").
		Where("type = ?", LogTypeConsume)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	err := tx.Scan(&quota).Error
	return quota, err
}

// SumUsedQuotaByProvider 查询某服务商站点用户在时间范围内的消费总额（与 SumAllUsedQuota 同口径）
func SumUsedQuotaByProvider(providerId int, startTimestamp, endTimestamp int64) (int, error) {
	var quota int
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(quota), 0)").
		Where("type = ? AND provider_id = ?", LogTypeConsume, providerId)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	err := tx.Scan(&quota).Error
	return quota, err
}

// SumUsedQuotaByUserId 查询指定用户在时间范围内的消费总额
func SumUsedQuotaByUserId(userId int, startTimestamp, endTimestamp int64) (int, error) {
	var quota int
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(quota), 0)").
		Where("user_id = ? AND type = ?", userId, LogTypeConsume)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	err := tx.Scan(&quota).Error
	return quota, err
}

func GetUserInviteeRewardQuota(userId int) (float64, error) {
	if user, err := GetUserById(userId, false); err == nil && user != nil && user.ProviderId > 0 {
		if has, err := HasRewardRecordsBySourceInProvider(user.ProviderId, userId, "invitee_reward"); err == nil && has {
			return GetUserRewardQuotaBySourceInProvider(user.ProviderId, userId, "invitee_reward")
		}
	}
	var logContent string

	err := LOG_DB.Model(&Log{}).
		Where("user_id = ? AND type = ? AND content LIKE ?", userId, LogTypeSystem, "使用邀请码赠送%").
		Order("id DESC").
		Pluck("content", &logContent).Error
	if err != nil {
		return 0, err
	}

	if logContent == "" {
		return 0, nil
	}

	re := regexp.MustCompile(`赠送\s*[^\d]*([\d]+(\.[\d]+)?)`)
	match := re.FindStringSubmatch(logContent)
	if len(match) < 2 {
		return 0, nil
	}

	amount, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, err
	}

	return amount, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("ifnull(sum(prompt_tokens),0) + ifnull(sum(completion_tokens),0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func DeleteOldLog(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	var total int64 = 0

	for {
		if nil != ctx.Err() {
			return total, ctx.Err()
		}

		result := LOG_DB.Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
		if nil != result.Error {
			return total, result.Error
		}

		total += result.RowsAffected

		if result.RowsAffected < int64(limit) {
			break
		}
	}

	return total, nil
}
