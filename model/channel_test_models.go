package model

import (
	"context"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// ChannelTestCandidates is a planning projection, not a list of relay-ready
// channels. Even a completely empty allowlist must not load channel secrets.
func ChannelTestCandidates() ([]*Channel, error) {
	var rows []*Channel
	err := NewChannelSortOptions("", "", false).Apply(DB).
		Select("id", "status", "models", "test_model").Find(&rows).Error
	return rows, err
}

// EnabledChannelTestModels reads only local model names, never channel records
// or credentials. A disabled channel's recovery schedule is not a sync source.
func EnabledChannelTestModels(ctx context.Context) ([]string, error) {
	var rows []string
	if err := DB.WithContext(ctx).Model(&Channel{}).Where("status = ? AND models IS NOT NULL", common.ChannelStatusEnabled).Pluck("models", &rows).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	names := make([]string, 0)
	for _, raw := range rows {
		channel := Channel{Models: raw}
		for _, name := range channel.GetModels() {
			if name = strings.TrimSpace(name); name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names, nil
}
