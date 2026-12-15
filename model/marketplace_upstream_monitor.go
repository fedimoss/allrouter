package model

import (
	"context"
	"errors"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A channel may serve several visible groups and models. Fetch its monitor
// once, then project the result onto just those (model, group) pairs.
type MarketplaceMonitorTarget struct {
	ChannelID     int
	GroupsByModel map[string][]string
}

// MarketplaceMonitorTargets finds enabled abilities in the viewer's pricing
// scope. Bound query sizes across SQLite, MySQL and PostgreSQL, and check
// model/group pairs again because the IN lists form a cross product.
func MarketplaceMonitorTargets(ctx context.Context, modelGroups map[string][]string) ([]MarketplaceMonitorTarget, error) {
	var names, groups []string
	for name, allowed := range modelGroups {
		if len(allowed) > 0 {
			names = append(names, name)
			groups = append(groups, allowed...)
		}
	}
	byChannel := make(map[int]map[string][]string)
	groups = normalizeLookupValues(groups)
	for _, models := range lo.Chunk(names, 300) {
		for _, localGroups := range lo.Chunk(groups, 300) {
			var rows []Ability
			err := DB.WithContext(ctx).Table("abilities").
				Select("abilities.model, abilities.channel_id, abilities."+commonGroupCol).
				Joins("JOIN channels ON channels.id = abilities.channel_id").
				Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).
				Where("abilities.model IN ? AND abilities."+commonGroupCol+" IN ?", models, localGroups).
				Scan(&rows).Error
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				if !lo.Contains(modelGroups[row.Model], row.Group) {
					continue
				}
				if byChannel[row.ChannelId] == nil {
					byChannel[row.ChannelId] = make(map[string][]string)
				}
				byChannel[row.ChannelId][row.Model] = append(byChannel[row.ChannelId][row.Model], row.Group)
			}
		}
	}

	// Check saved settings in batches. Don't queue every channel on the site
	// or place any credentials in the work list. Re-read at dispatch time.
	var targets []MarketplaceMonitorTarget
	for _, ids := range lo.Chunk(lo.Keys(byChannel), 300) {
		keys := make([]any, 0, len(ids))
		byKey := make(map[string]int, len(ids))
		for _, id := range ids {
			key := channelUpstreamMonitorOptionKey(id)
			keys = append(keys, key)
			byKey[key] = id
		}
		var options []Option
		if err := upstreamMonitorSecretDB(DB).WithContext(ctx).
			Where(clause.IN{Column: clause.Column{Name: "key"}, Values: keys}).Find(&options).Error; err != nil {
			return nil, err
		}
		for _, option := range options {
			id, ok := byKey[option.Key]
			if !ok {
				continue
			}
			var flag struct {
				Enabled bool `json:"enabled"`
			}
			// Keep malformed settings visible as a failed source.
			if common.UnmarshalJsonStr(option.Value, &flag) == nil && !flag.Enabled {
				continue
			}
			targets = append(targets, MarketplaceMonitorTarget{ChannelID: id, GroupsByModel: byChannel[id]})
		}
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].ChannelID < targets[j].ChannelID })
	return targets, nil
}

// LoadChannel revalidates queued work just before a fetch. A nil channel
// means monitoring, routing or every relevant ability has been disabled.
func (target *MarketplaceMonitorTarget) LoadChannel(ctx context.Context) (*Channel, upstreammonitor.Config, error) {
	db := DB.WithContext(ctx)
	config, err := getChannelUpstreamMonitorConfig(upstreamMonitorSecretDB(db), target.ChannelID)
	if err != nil || !config.Enabled {
		return nil, config, err
	}
	var channel Channel
	err = db.Select("id", "type", "base_url", "setting", "model_mapping").
		Where("status = ?", common.ChannelStatusEnabled).First(&channel, target.ChannelID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, config, nil
	}
	if err != nil {
		return nil, config, err
	}
	var abilities []Ability
	if err := db.Select("model", "group").Where("channel_id = ? AND enabled = ?", target.ChannelID, true).
		Find(&abilities).Error; err != nil {
		return nil, config, err
	}
	active := make(map[string][]string)
	for _, ability := range abilities {
		if lo.Contains(target.GroupsByModel[ability.Model], ability.Group) {
			active[ability.Model] = append(active[ability.Model], ability.Group)
		}
	}
	if len(active) == 0 {
		return nil, config, nil
	}
	for _, groups := range active {
		sort.Strings(groups)
	}
	target.GroupsByModel = active
	return &channel, config, nil
}
