package service

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

var ErrInsufficientTokenQuota = model.ErrInsufficientTokenQuota

func tokenPreConsumeError(err error) *types.NewAPIError {
	if errors.Is(err, ErrInsufficientTokenQuota) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusPaymentRequired, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

func ReturnPreConsumedQuota(c *gin.Context, relayInfo *relaycommon.RelayInfo) {
	if relayInfo.Billing != nil {
		relayInfo.Billing.Refund(c)
		return
	}
	if relayInfo.FinalPreConsumedQuota != 0 {
		logger.LogInfo(c, fmt.Sprintf("用户 %d 请求失败, 返还预扣费额度 %s", relayInfo.UserId, logger.FormatQuota(relayInfo.FinalPreConsumedQuota)))
		gopool.Go(func() {
			relayInfoCopy := *relayInfo

			err := PostConsumeQuota(&relayInfoCopy, -relayInfoCopy.FinalPreConsumedQuota, 0, false)
			if err != nil {
				common.SysLog("error return pre-consumed quota: " + err.Error())
			}
		})
	}
}

// PreConsumeQuota checks if the user has enough quota to pre-consume.
// It returns the pre-consumed quota if successful, or an error if not.
func PreConsumeQuota(c *gin.Context, preConsumedQuota int, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	paidOnly, err := requiresPaidQuota(relayInfo, paidQuotaRuleGroup(relayInfo))
	if err != nil {
		return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
	}
	if paidOnly && preConsumedQuota < 1 {
		preConsumedQuota = 1
	}
	relayInfo.PaidQuotaPolicyGroup = paidQuotaRuleGroup(relayInfo)
	session := &BillingSession{relayInfo: relayInfo, funding: &WalletFunding{userId: relayInfo.UserId, paidOnly: paidOnly}}
	if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
		return apiErr
	}
	relayInfo.Billing = session
	return nil
}
