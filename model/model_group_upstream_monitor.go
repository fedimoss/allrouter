package model

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	modelGroupUpstreamMonitorOptionPrefix = "ModelGroupUpstreamMonitor:"
	modelGroupUpstreamMonitorOptionSuffix = ":Secret"
)

func modelGroupUpstreamMonitorOptionKey(modelName, group string) string {
	return fmt.Sprintf("%s%s:%s%s",
		modelGroupUpstreamMonitorOptionPrefix,
		url.PathEscape(strings.TrimSpace(modelName)),
		url.PathEscape(strings.TrimSpace(group)),
		modelGroupUpstreamMonitorOptionSuffix,
	)
}

func parseModelGroupUpstreamMonitorOptionKey(key string) (string, string, bool) {
	if !strings.HasPrefix(key, modelGroupUpstreamMonitorOptionPrefix) || !strings.HasSuffix(key, modelGroupUpstreamMonitorOptionSuffix) {
		return "", "", false
	}
	inner := key[len(modelGroupUpstreamMonitorOptionPrefix) : len(key)-len(modelGroupUpstreamMonitorOptionSuffix)]
	rawModel, rawGroup, ok := strings.Cut(inner, ":")
	if !ok || rawModel == "" || rawGroup == "" || strings.Contains(rawGroup, ":") {
		return "", "", false
	}
	modelName, err1 := url.PathUnescape(rawModel)
	group, err2 := url.PathUnescape(rawGroup)
	if err1 != nil || err2 != nil || strings.TrimSpace(modelName) == "" || strings.TrimSpace(group) == "" {
		return "", "", false
	}
	return modelName, group, true
}

// PathEscape leaves ':' intact (for example, local model tags like llm:8b).
// Use the saved pair to disambiguate the key, falling back to parsing only
// legacy records that did not include both names. Keep existing keys valid.
func decodeModelGroupMonitor(option Option) (upstreammonitor.ModelGroupConfig, error) {
	var cfg upstreammonitor.ModelGroupConfig
	invalid := errors.New("Invalid stored upstream monitor configuration")
	if common.UnmarshalJsonStr(option.Value, &cfg) != nil {
		return cfg, invalid
	}
	if cfg.Model == "" || cfg.Group == "" {
		name, group, ok := parseModelGroupUpstreamMonitorOptionKey(option.Key)
		if !ok {
			return cfg, invalid
		}
		if cfg.Model == "" {
			cfg.Model = name
		}
		if cfg.Group == "" {
			cfg.Group = group
		}
	}
	cfg.Normalize()
	if modelGroupUpstreamMonitorOptionKey(cfg.Model, cfg.Group) != option.Key {
		return cfg, invalid
	}
	return cfg, nil
}

func lockUpstreamMonitorOption(tx *gorm.DB, key string) (Option, bool, error) {
	if tx.Dialector.Name() == "sqlite" {
		if err := tx.Model(&Option{}).Where(&Option{Key: key}).UpdateColumn("key", key).Error; err != nil {
			return Option{}, false, err
		}
	}
	var option Option
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(&Option{Key: key}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Option{}, false, nil
	}
	if err != nil {
		return Option{}, false, err
	}
	return option, true, nil
}

func GetModelGroupUpstreamMonitorConfig(modelName, group string) (upstreammonitor.ModelGroupConfig, bool, error) {
	if DB == nil {
		return upstreammonitor.ModelGroupConfig{}, false, nil
	}
	key := modelGroupUpstreamMonitorOptionKey(modelName, group)
	var option Option
	err := upstreamMonitorSecretDB(DB).Where(&Option{Key: key}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return upstreammonitor.ModelGroupConfig{}, false, nil
	}
	if err != nil {
		return upstreammonitor.ModelGroupConfig{}, false, err
	}
	cfg, err := decodeModelGroupMonitor(option)
	if err != nil || cfg.Model != strings.TrimSpace(modelName) || cfg.Group != strings.TrimSpace(group) {
		return upstreammonitor.ModelGroupConfig{}, true, errors.New("Invalid stored upstream monitor configuration")
	}
	return cfg, true, nil
}

func ListModelGroupUpstreamMonitorConfigs(ctx context.Context) ([]upstreammonitor.ModelGroupConfig, error) {
	if DB == nil {
		return nil, nil
	}
	var options []Option
	err := upstreamMonitorSecretDB(DB).WithContext(ctx).
		Where(clause.Like{Column: clause.Column{Name: "key"}, Value: modelGroupUpstreamMonitorOptionPrefix + "%" + modelGroupUpstreamMonitorOptionSuffix}).
		Find(&options).Error
	if err != nil {
		return nil, err
	}
	results := make([]upstreammonitor.ModelGroupConfig, 0, len(options))
	for _, option := range options {
		cfg, err := decodeModelGroupMonitor(option)
		if err != nil {
			continue
		}
		results = append(results, cfg)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Model != results[j].Model {
			return results[i].Model < results[j].Model
		}
		return results[i].Group < results[j].Group
	})
	return results, nil
}

func SaveModelGroupUpstreamMonitorConfig(cfg upstreammonitor.ModelGroupConfig, keepHeaders bool, clearRefreshToken bool) (upstreammonitor.ModelGroupConfig, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return upstreammonitor.ModelGroupConfig{}, err
	}
	key := modelGroupUpstreamMonitorOptionKey(cfg.Model, cfg.Group)
	var saved upstreammonitor.ModelGroupConfig
	err := upstreamMonitorSecretDB(DB).Transaction(func(tx *gorm.DB) error {
		option, found, err := lockUpstreamMonitorOption(tx, key)
		if err != nil {
			return err
		}
		var stored upstreammonitor.ModelGroupConfig
		if found && option.Value != "" {
			stored, err = decodeModelGroupMonitor(option)
			if err != nil || stored.Model != cfg.Model || stored.Group != cfg.Group {
				return errors.New("Invalid stored upstream monitor configuration")
			}
		}

		replaceRefresh := cfg.Config.RefreshToken != ""
		if cfg.Mode == "local" {
			keepHeaders, clearRefreshToken = false, true
		}
		if err := mergeMonitorCredentials(&cfg.Config, stored.Config, keepHeaders, clearRefreshToken); err != nil {
			return err
		}

		if cfg.Mode == "upstream" && (len(cfg.Config.Headers) > 0 || cfg.Config.RefreshToken != "") && (cfg.Enabled || !keepHeaders || replaceRefresh) {
			endpoint, err := upstreammonitor.ResolveEndpoint("", cfg.Config.Endpoint)
			if err != nil {
				return err
			}
			origin, err := upstreammonitor.EndpointOrigin(endpoint)
			if err != nil {
				return err
			}
			if !keepHeaders {
				cfg.Config.HeadersOrigin = origin
			}
			if replaceRefresh {
				cfg.Config.RefreshTokenOrigin = origin
			}
			if err := cfg.Config.CheckHeadersOrigin(endpoint); err != nil {
				return err
			}
		}
		nowUnix := time.Now().Unix()
		cfg.UpdatedAt = nowUnix
		if cfg.Manual != nil {
			cfg.Manual.UpdatedAt = nowUnix
		}
		if err := cfg.Validate(); err != nil {
			return err
		}
		encoded, err := common.Marshal(cfg)
		if err != nil {
			return err
		}
		if err := tx.Save(&Option{Key: key, Value: string(encoded)}).Error; err != nil {
			return err
		}
		saved = cfg
		return nil
	})
	return saved, err
}

func DeleteModelGroupUpstreamMonitorConfig(modelName, group string) error {
	if DB == nil {
		return nil
	}
	modelName = strings.TrimSpace(modelName)
	group = strings.TrimSpace(group)
	if modelName == "" || group == "" {
		return errors.New("Model and group are required")
	}
	key := modelGroupUpstreamMonitorOptionKey(modelName, group)
	return upstreamMonitorSecretDB(DB).Transaction(func(tx *gorm.DB) error {
		option, found, err := lockUpstreamMonitorOption(tx, key)
		if err != nil || !found {
			return err
		}
		stored, err := decodeModelGroupMonitor(option)
		if err != nil || stored.Model != modelName || stored.Group != group {
			return errors.New("Invalid stored upstream monitor configuration")
		}
		return tx.Where(&Option{Key: key}).Delete(&Option{}).Error
	})
}

// ListAvailableModelGroups returns all (model -> sorted visible groups) pairs
// backed by enabled channels and enabled abilities, for the admin channel
// monitor catalog.
func ListAvailableModelGroups(ctx context.Context) (map[string][]string, error) {
	if DB == nil {
		return map[string][]string{}, nil
	}
	groupCol := commonGroupCol
	if groupCol == "" {
		groupCol = "`group`"
	}
	var rows []struct {
		Model string `gorm:"column:model"`
		Group string `gorm:"column:group"`
	}
	err := DB.WithContext(ctx).Table("abilities").
		Select("DISTINCT abilities.model, abilities."+groupCol).
		Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byModel := make(map[string][]string)
	seen := make(map[string]map[string]bool)
	for _, row := range rows {
		m := strings.TrimSpace(row.Model)
		g := strings.TrimSpace(row.Group)
		if m == "" || g == "" {
			continue
		}
		if seen[m] == nil {
			seen[m] = make(map[string]bool)
		}
		if seen[m][g] {
			continue
		}
		seen[m][g] = true
		byModel[m] = append(byModel[m], g)
	}
	for _, groups := range byModel {
		sort.Strings(groups)
	}
	return byModel, nil
}
