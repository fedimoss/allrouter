package ratio_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

var modelPaidQuotaOnlyMap = types.NewRWMap[string, bool]()

// ModelPaidQuotaOnly2JSONString serializes the per-model wallet funding policy.
func ModelPaidQuotaOnly2JSONString() string {
	return modelPaidQuotaOnlyMap.MarshalJSONString()
}

// ValidateModelPaidQuotaOnlyJSON validates a model-name to boolean policy map.
func ValidateModelPaidQuotaOnlyJSON(jsonStr string) error {
	var values map[string]bool
	return common.UnmarshalJsonStr(jsonStr, &values)
}

// UpdateModelPaidQuotaOnlyByJSONString replaces the model funding policy map.
func UpdateModelPaidQuotaOnlyByJSONString(jsonStr string) error {
	return types.LoadFromJsonStringWithCallback(modelPaidQuotaOnlyMap, jsonStr, InvalidateExposedDataCache)
}

// ModelUsesPaidQuotaOnly reports whether a model's wallet charges must use
// recharged quota exclusively. Exact model names take precedence over wildcard
// entries, with the longest matching wildcard prefix winning.
func ModelUsesPaidQuotaOnly(modelName string) bool {
	modelName = FormatMatchingModelName(strings.TrimSpace(modelName))
	policies := modelPaidQuotaOnlyMap.ReadAll()
	if enabled, ok := policies[modelName]; ok {
		return enabled
	}
	bestPrefixLength := -1
	enabled := false
	for pattern, value := range policies {
		if !strings.HasSuffix(pattern, "*") {
			continue
		}
		prefix := strings.TrimSuffix(pattern, "*")
		if len(prefix) > bestPrefixLength && strings.HasPrefix(modelName, prefix) {
			bestPrefixLength = len(prefix)
			enabled = value
		}
	}
	return enabled
}
