package service

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
)

func paidQuotaRuleGroup(info *relaycommon.RelayInfo) string {
	if group := strings.TrimSpace(info.UsingGroup); group != "" {
		return group
	}
	return strings.TrimSpace(info.UserGroup)
}

func requiresPaidQuota(info *relaycommon.RelayInfo, group string) (bool, error) {
	modelName := info.OriginModelName
	if info.ProviderId > 0 && info.ProviderPublicModel != "" {
		modelName = info.ProviderPublicModel
	}
	return model.ModelRequiresPaidQuota(info.ProviderId, group, modelName)
}

// CheckPaidQuotaRetryGroup keeps a retry from reusing a reservation made under a different funding rule.
func CheckPaidQuotaRetryGroup(info *relaycommon.RelayInfo, group string) *types.NewAPIError {
	if info.Billing == nil || group == "" || info.PaidQuotaPolicyGroup == group {
		return nil
	}
	paidOnly, err := requiresPaidQuota(info, group)
	if err != nil {
		return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
	}
	if paidOnly != info.WalletPaidOnly {
		return types.NewErrorWithStatusCode(fmt.Errorf("分组 %s 的充值余额支付规则与本次预扣费不一致，请指定分组后重试", group),
			types.ErrorCodeInsufficientUserQuota, http.StatusPaymentRequired, types.ErrOptionWithSkipRetry())
	}
	return nil
}
