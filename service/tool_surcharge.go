package service

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// ToolSurchargeItem uses the same log format as upstream new-api.
type ToolSurchargeItem struct {
	Name  string  `json:"name"`
	Count int     `json:"count"`
	Price float64 `json:"price"`
}

func (s textQuotaSummary) hasBillableUsage() bool {
	return s.TotalTokens > 0 ||
		(s.IsClaudeUsageSemantic && (s.CacheTokens > 0 || s.CacheCreationTokens > 0 ||
			s.CacheCreationTokens5m > 0 || s.CacheCreationTokens1h > 0)) ||
		!s.ToolCallSurchargeQuota.IsZero()
}

func calculateTextToolCallSurcharge(ctx *gin.Context, info *relaycommon.RelayInfo, summary *textQuotaSummary) decimal.Decimal {
	// A fixed per-request model price already includes tools. Expression-based
	// token billing still pays the tool surcharge exactly once at settlement.
	if info.PriceData.UsePrice {
		return decimal.Zero
	}
	counts := make(map[string]int)
	if info.ResponsesUsageInfo != nil {
		for name, tool := range info.BuiltInTools {
			if tool != nil {
				counts[name] = tool.CallCount
			}
		}
	}
	if count := ctx.GetInt("claude_web_search_requests"); count > 0 {
		if _, recorded := counts[dto.BuildInToolWebSearch]; !recorded {
			counts[dto.BuildInToolWebSearch] = count
		}
	}
	if info.RelayMode != relayconstant.RelayModeResponses && strings.HasSuffix(summary.ModelName, "search-preview") {
		if _, recorded := counts[dto.BuildInToolWebSearchPreview]; !recorded {
			counts[dto.BuildInToolWebSearchPreview] = 1
		}
	}

	var items []ToolSurchargeItem
	for name, count := range counts {
		if count > relaycommon.MaxBillableToolCallCount {
			logger.LogWarn(ctx, fmt.Sprintf("tool surcharge count clamped: tool=%s count=%d", name, count))
			count = relaycommon.MaxBillableToolCallCount
		}
		price := operation_setting.GetToolPriceForModel(name, summary.ModelName)
		if count <= 0 || price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
			continue
		}
		items = append(items, ToolSurchargeItem{Name: name, Count: count, Price: price})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	summary.ToolSurchargeItems = items

	var surcharge decimal.Decimal
	for _, item := range items {
		surcharge = surcharge.Add(decimal.NewFromFloat(item.Price).
			Mul(decimal.NewFromInt(int64(item.Count))).Div(decimal.NewFromInt(1000)).
			Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	}
	return surcharge
}
