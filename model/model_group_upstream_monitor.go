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

func lockModelGroupMonitorOption(tx *gorm.DB, key string) (Option, bool, error) {
	if tx.Dialector.Name() == "sqlite" {
		_ = tx.Model(&Option{}).Where(&Option{Key: key}).UpdateColumn("key", key).Error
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
	var cfg upstreammonitor.ModelGroupConfig
	if common.UnmarshalJsonStr(option.Value, &cfg) != nil {
		return upstreammonitor.ModelGroupConfig{}, true, errors.New("Invalid stored upstream monitor configuration")
	}
	if cfg.Model == "" {
		cfg.Model = strings.TrimSpace(modelName)
	}
	if cfg.Group == "" {
		cfg.Group = strings.TrimSpace(group)
	}
	cfg.Normalize()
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
		modelName, group, ok := parseModelGroupUpstreamMonitorOptionKey(option.Key)
		if !ok {
			continue
		}
		var cfg upstreammonitor.ModelGroupConfig
		if common.UnmarshalJsonStr(option.Value, &cfg) != nil {
			continue
		}
		if cfg.Model == "" {
			cfg.Model = modelName
		}
		if cfg.Group == "" {
			cfg.Group = group
		}
		cfg.Normalize()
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
		option, found, err := lockModelGroupMonitorOption(tx, key)
		if err != nil {
			return err
		}
		var stored upstreammonitor.ModelGroupConfig
		if found && option.Value != "" {
			if common.UnmarshalJsonStr(option.Value, &stored) != nil {
				return errors.New("Invalid stored upstream monitor configuration")
			}
			stored.Normalize()
		}

		replaceRefresh := cfg.Config.RefreshToken != ""
		if clearRefreshToken && replaceRefresh {
			return errors.New("Invalid upstream monitor configuration")
		}
		cfg.Config.RefreshTokenOrigin = stored.Config.RefreshTokenOrigin
		cfg.Config.RefreshSessionID = stored.Config.RefreshSessionID
		if clearRefreshToken {
			cfg.Config.RefreshToken, cfg.Config.RefreshTokenOrigin, cfg.Config.RefreshSessionID = "", "", ""
		} else if !replaceRefresh {
			cfg.Config.RefreshToken = stored.Config.RefreshToken
		}
		if keepHeaders {
			cfg.Config.Headers = stored.Config.Headers
			cfg.Config.HeadersOrigin = stored.Config.HeadersOrigin
		} else {
			cfg.Config.HeadersOrigin = ""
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
		if cfg.Config.RefreshToken != "" {
			cfg.Config.RefreshSessionID = common.GetUUID()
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
	return upstreamMonitorSecretDB(DB).Where(&Option{Key: key}).Delete(&Option{}).Error
}

func RotateModelGroupUpstreamMonitorSession(ctx context.Context, modelName, group, sessionID string, exchange func(upstreammonitor.ModelGroupConfig) (string, string, error)) (upstreammonitor.ModelGroupConfig, error) {
	key := modelGroupUpstreamMonitorOptionKey(modelName, group)
	var result upstreammonitor.ModelGroupConfig
	err := upstreamMonitorSecretDB(DB).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		option, found, err := lockModelGroupMonitorOption(tx, key)
		if err != nil || !found {
			return ErrUpstreamMonitorSessionChanged
		}
		var current upstreammonitor.ModelGroupConfig
		if common.UnmarshalJsonStr(option.Value, &current) != nil {
			return errors.New("Invalid stored upstream monitor configuration")
		}
		current.Normalize()
		if !current.Enabled || current.Mode != "upstream" || current.Config.RefreshToken == "" || sessionID == "" || current.Config.RefreshSessionID != sessionID {
			return ErrUpstreamMonitorSessionChanged
		}
		access, refresh, err := exchange(current)
		if err != nil {
			return err
		}
		if access == "" && refresh == "" {
			result = current
			return nil
		}
		if !upstreammonitor.ValidSessionToken(access) || !upstreammonitor.ValidSessionToken(refresh) {
			return errors.New("Invalid upstream monitor refresh response")
		}
		current.Config.SetAccessToken(access, current.Config.RefreshTokenOrigin)
		current.Config.RefreshToken = refresh
		if err := current.Validate(); err != nil {
			return err
		}
		encoded, err := common.Marshal(current)
		if err != nil {
			return err
		}
		update := tx.Model(&Option{}).Where(&Option{Key: key}).UpdateColumn("value", string(encoded))
		if update.Error != nil || update.RowsAffected != 1 {
			return errors.New("Unable to save refreshed upstream monitor authentication")
		}
		result = current
		return nil
	})
	return result, err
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
