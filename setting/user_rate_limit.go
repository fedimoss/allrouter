package setting

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

const ModelRequestRateLimitUserOptionKey = "ModelRequestRateLimitUser"

var userModelRateLimits = struct {
	sync.RWMutex
	limits map[int][2]int
}{limits: make(map[int][2]int)}

// parseUserModelRateLimits requires canonical user IDs and exactly two counts.
// Decode each count through a pointer so JSON null cannot silently become zero
// (zero explicitly exempts that counter from rate limiting).
func parseUserModelRateLimits(value string) (map[int][2]int, error) {
	if common.GetJsonType(json.RawMessage(value)) != "object" {
		return nil, fmt.Errorf("user rate limits must be a JSON object")
	}
	var entries map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(value, &entries); err != nil {
		return nil, err
	}
	limits := make(map[int][2]int, len(entries))
	for key, raw := range entries {
		userID, err := strconv.Atoi(key)
		if err != nil || userID <= 0 || strconv.Itoa(userID) != key {
			return nil, fmt.Errorf("invalid user ID %q: use a positive integer without leading zeros", key)
		}
		var counts []*int
		if err := common.Unmarshal(raw, &counts); err != nil || len(counts) != 2 {
			return nil, fmt.Errorf("user %s: expected [total requests, successful requests]", key)
		}
		for _, count := range counts {
			if count == nil || *count < 0 || *count > math.MaxInt32 {
				return nil, fmt.Errorf("user %s: counts must be integers between 0 and 2147483647", key)
			}
		}
		limits[userID] = [2]int{*counts[0], *counts[1]}
	}
	return limits, nil
}

func CheckModelRequestRateLimitUser(value string) error {
	_, err := parseUserModelRateLimits(value)
	return err
}

func UpdateModelRequestRateLimitUserByJSONString(value string) error {
	limits, err := parseUserModelRateLimits(value)
	if err != nil {
		return err
	}
	userModelRateLimits.Lock()
	defer userModelRateLimits.Unlock()
	userModelRateLimits.limits = limits
	return nil
}

func ModelRequestRateLimitUser2JSONString() string {
	userModelRateLimits.RLock()
	defer userModelRateLimits.RUnlock()
	value, err := common.Marshal(userModelRateLimits.limits)
	if err != nil {
		common.SysError("failed to marshal user model rate limits: " + err.Error())
		return "{}"
	}
	return string(value)
}

func GetUserRateLimit(userID int) (totalCount, successCount int, found bool) {
	userModelRateLimits.RLock()
	defer userModelRateLimits.RUnlock()
	limits, found := userModelRateLimits.limits[userID]
	return limits[0], limits[1], found
}
