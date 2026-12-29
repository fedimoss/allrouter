package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// 耗时以秒输入。首字在日志中为整数毫秒，按十进制拼接避免浮点截断。
func logQueryFilter(c *gin.Context) (model.LogQueryFilter, bool) {
	filter := model.LogQueryFilter{BillingSource: c.Query("billing_source")}
	if raw := strings.TrimSpace(c.Query("use_time_gt")); raw != "" {
		seconds, err := strconv.ParseUint(raw, 10, 63)
		if err != nil {
			common.ApiErrorMsg(c, "用时必须是非负整数秒")
			return filter, false
		}
		filter.UseTimeGT = &seconds
	}
	if raw := strings.TrimSpace(c.Query("frt_gt")); raw != "" {
		whole, fraction, _ := strings.Cut(raw, ".")
		if len(fraction) > 3 || (whole == "" && fraction == "") {
			common.ApiErrorMsg(c, "首字用时必须是非负秒数，最多支持三位小数")
			return filter, false
		}
		ms, err := strconv.ParseUint(whole+fraction+strings.Repeat("0", 3-len(fraction)), 10, 63)
		if err != nil {
			common.ApiErrorMsg(c, "首字用时必须是非负秒数，最多支持三位小数")
			return filter, false
		}
		filter.FirstResponseMsGT = &ms
	}
	return filter, true
}

func GetAllLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	logs, total, err := model.GetAllLogs(logType, startTimestamp, endTimestamp, modelName, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), channel, group, requestId, upstreamRequestId, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetAdminCallLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	logs, total, err := model.GetAdminCallLogs(startTimestamp, endTimestamp, modelName, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), channel, group, requestId, upstreamRequestId, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUserLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	logs, total, err := model.GetUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, upstreamRequestId, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetProviderUserLogs(c *gin.Context) {
	provider, _, ok := getPermittedProvider(c, "providerLogs")
	if !ok {
		return
	}
	pageInfo := common.GetPageQuery(c)
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	requestId := c.Query("request_id")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	logs, total, err := model.GetProviderUserLogs(provider.Id, logType, startTimestamp, endTimestamp, modelName, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

// Deprecated: SearchAllLogs 已废弃，前端未使用该接口。
func SearchAllLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

// Deprecated: SearchUserLogs 已废弃，前端未使用该接口。
func SearchUserLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

func GetLogByKey(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		c.JSON(200, gin.H{
			"success": false,
			"message": "无效的令牌",
		})
		return
	}
	logs, err := model.GetLogByTokenId(tokenId)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data":    logs,
	})
}

func GetLogsStat(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	stat, err := model.SumUsedQuota(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, "")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": stat.Quota,
			"rpm":   stat.Rpm,
			"tpm":   stat.Tpm,
		},
	})
	return
}

func GetAdminCallLogsStat(c *gin.Context) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	stat, err := model.SumAdminCallUsedQuota(startTimestamp, endTimestamp, modelName, username, tokenName, channel, group, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": stat.Quota,
			"rpm":   stat.Rpm,
			"tpm":   stat.Tpm,
		},
	})
	return
}

func GetLogsSelfStat(c *gin.Context) {
	userId := c.GetInt("id")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	quotaNum, err := model.SumUserUsedQuota(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, channel, group, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": quotaNum.Quota,
			"rpm":   quotaNum.Rpm,
			"tpm":   quotaNum.Tpm,
		},
	})
	return
}

func GetProviderUserLogsStat(c *gin.Context) {
	provider, _, ok := getPermittedProvider(c, "providerLogs")
	if !ok {
		return
	}
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	group := c.Query("group")
	// 高级筛选：用户 ID 精确匹配；邮箱由 model 层在主库解析为 user_id。仅主站管理员会提交。
	userId, _ := strconv.Atoi(c.Query("user_id"))
	email := c.Query("email")
	filter, ok := logQueryFilter(c)
	if !ok {
		return
	}
	stat, err := model.SumProviderUserUsedQuota(provider.Id, logType, startTimestamp, endTimestamp, modelName, username, tokenName, group, userId, email, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": stat.Quota,
			"rpm":   stat.Rpm,
			"tpm":   stat.Tpm,
		},
	})
	return
}

func DeleteHistoryLogs(c *gin.Context) {
	targetTimestamp, _ := strconv.ParseInt(c.Query("target_timestamp"), 10, 64)
	if targetTimestamp == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "target timestamp is required",
		})
		return
	}
	count, err := model.DeleteOldLog(c.Request.Context(), targetTimestamp, 100)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
	return
}
