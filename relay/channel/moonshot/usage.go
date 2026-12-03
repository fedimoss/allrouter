package moonshot

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

const (
	cacheWrite5mHeader = "Msh-Usage-Cache-Write-Tokens-5m"
	cacheWrite1hHeader = "Msh-Usage-Cache-Write-Tokens-1h"
)

// Preserve authoritative upstream counters before a streaming handler writes headers.
// Missing counters stay missing; cache hits do not prove a particular write TTL.
func copyCacheWriteHeaders(c *gin.Context, resp *http.Response) {
	if c == nil || resp == nil {
		return
	}
	for _, name := range []string{cacheWrite5mHeader, cacheWrite1hHeader} {
		if value := resp.Header.Get(name); value != "" {
			c.Header(name, value)
		}
	}
}

func normalizeCacheWriteUsage(info *relaycommon.RelayInfo, usage *dto.Usage, headers http.Header) {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeMoonshot || usage == nil || info.RelayFormat == types.RelayFormatClaude {
		return // Native Messages already reports creation and its TTL split.
	}
	usage.UsageSemantic = "openai"

	maxWrite := usage.PromptTokens - usage.PromptTokensDetails.CachedTokens
	if maxWrite < 0 {
		return
	}
	write := usage.PromptTokensDetails.CacheWriteTokens
	if write == nil && usage.InputTokensDetails != nil {
		write = usage.InputTokensDetails.CacheWriteTokens
	}
	five, fiveErr := strconv.Atoi(headers.Get(cacheWrite5mHeader))
	hour, hourErr := strconv.Atoi(headers.Get(cacheWrite1hHeader))
	validSplit := fiveErr == nil && hourErr == nil && five >= 0 && hour >= 0 &&
		five <= maxWrite && hour <= maxWrite-five

	if write != nil && *write >= 0 && *write <= maxWrite {
		usage.PromptTokensDetails.CachedCreationTokens = *write
		// Only trust a TTL breakdown that agrees with the reported aggregate.
		if validSplit && five+hour == *write {
			usage.ClaudeCacheCreation5mTokens = five
			usage.ClaudeCacheCreation1hTokens = hour
		}
		return
	}
	if write == nil && validSplit {
		usage.PromptTokensDetails.CachedCreationTokens = five + hour
		usage.ClaudeCacheCreation5mTokens = five
		usage.ClaudeCacheCreation1hTokens = hour
	}
}
