package common

import (
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/tidwall/gjson"
)

// Match upstream's vendor-reported search accounting without replacing this
// fork's request converters. These hooks never enable a tool in a request.
func (info *RelayInfo) initVendorToolBilling() {
	switch info.ChannelType {
	case constant.ChannelTypeAzure:
		info.VendorToolUsage = azureResponsesToolUsage
	case constant.ChannelTypeAli:
		info.VendorToolUsage = aliResponsesToolUsage
		info.WebSearchBillingKey = "search_strategy_agent"
	case constant.ChannelTypeDeepSeek:
		info.VendorToolUsage = deepSeekResponsesToolUsage
		info.WebSearchBillingKey = "deepseek_search"
		info.WebFetchBillingKey = "deepseek_fetch"
	case constant.ChannelTypeXai:
		info.VendorToolUsage = xaiResponsesToolUsage
	}
}

func vendorUsageField(raw []byte, path string) gjson.Result {
	value := gjson.GetBytes(raw, path)
	if !value.Exists() {
		value = gjson.GetBytes(raw, "response."+path)
	}
	return value
}

func azureResponsesToolUsage(raw []byte) map[string]int {
	count := vendorUsageField(raw, "tool_usage.web_search.num_requests")
	if !count.Exists() {
		return nil
	}
	return map[string]int{"bing_web_search": int(count.Int()), dto.BuildInToolWebSearch: 0, dto.BuildInToolWebSearchPreview: 0}
}

func aliResponsesToolUsage(raw []byte) map[string]int {
	count := vendorUsageField(raw, "usage.x_tools.web_search.count")
	if !count.Exists() {
		return nil
	}
	return map[string]int{"search_strategy_agent": int(count.Int()), dto.BuildInToolWebSearch: 0, dto.BuildInToolWebSearchPreview: 0}
}

func xaiResponsesToolUsage(raw []byte) map[string]int {
	details := vendorUsageField(raw, "usage.server_side_tool_usage_details")
	if !details.IsObject() {
		return nil
	}
	counts := make(map[string]int)
	if value := details.Get("web_search_calls"); value.Exists() {
		counts[dto.BuildInToolWebSearch] = int(value.Int())
		counts[dto.BuildInToolWebSearchPreview] = 0
	}
	if value := details.Get("x_posts_fetched"); value.Exists() {
		counts["x_search_posts"] = int(value.Int())
	}
	if value := details.Get("x_users_fetched"); value.Exists() {
		counts["x_search_profiles"] = int(value.Int())
	}
	return counts
}

func deepSeekResponsesToolUsage(raw []byte) map[string]int {
	output := vendorUsageField(raw, "output")
	if !output.IsArray() || len(output.Array()) == 0 {
		return nil
	}
	counts := map[string]int{"deepseek_search": 0, "deepseek_fetch": 0}
	for _, item := range output.Array() {
		if item.Get("type").String() != dto.BuildInCallWebSearchCall || item.Get("status").String() != "completed" {
			continue
		}
		if item.Get("action.type").String() == "open_page" {
			counts["deepseek_fetch"]++
		} else {
			counts["deepseek_search"]++
		}
	}
	return counts
}
