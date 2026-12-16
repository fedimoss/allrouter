package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	channelUpstreamMonitorOptionPrefix = "ChannelUpstreamMonitor:"
	channelUpstreamMonitorOptionSuffix = ":Secret"
)

// EnabledChannelUpstreamMonitor pairs an enabled channel with its enabled
// upstream monitor configuration for background cache synchronization.
type EnabledChannelUpstreamMonitor struct {
	Channel *Channel
	Config  upstreammonitor.Config
}

// The Secret suffix keeps the entire configuration, including authentication
// headers, out of the generic options API. This uses the existing TEXT store and
// avoids coupling upstream monitoring to the channel schema or typed settings.
func channelUpstreamMonitorOptionKey(channelID int) string {
	return fmt.Sprintf("%s%d%s", channelUpstreamMonitorOptionPrefix, channelID, channelUpstreamMonitorOptionSuffix)
}

func parseChannelUpstreamMonitorOptionKey(key string) (int, bool) {
	if !strings.HasPrefix(key, channelUpstreamMonitorOptionPrefix) || !strings.HasSuffix(key, channelUpstreamMonitorOptionSuffix) {
		return 0, false
	}
	rawID := key[len(channelUpstreamMonitorOptionPrefix) : len(key)-len(channelUpstreamMonitorOptionSuffix)]
	id, err := strconv.Atoi(rawID)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// ListEnabledChannelUpstreamMonitors returns enabled channels that have a valid,
// enabled upstream monitor configuration. Credentials are read through the
// silent DB session so SQL logs never expose tokens or headers.
func ListEnabledChannelUpstreamMonitors(ctx context.Context) ([]EnabledChannelUpstreamMonitor, error) {
	if DB == nil {
		return nil, nil
	}
	var options []Option
	err := upstreamMonitorSecretDB(DB).WithContext(ctx).
		Where(clause.Like{Column: clause.Column{Name: "key"}, Value: channelUpstreamMonitorOptionPrefix + "%" + channelUpstreamMonitorOptionSuffix}).
		Find(&options).Error
	if err != nil {
		return nil, err
	}
	configsByID := make(map[int]upstreammonitor.Config, len(options))
	ids := make([]int, 0, len(options))
	for _, option := range options {
		channelID, ok := parseChannelUpstreamMonitorOptionKey(option.Key)
		if !ok {
			continue
		}
		var config upstreammonitor.Config
		if common.UnmarshalJsonStr(option.Value, &config) != nil {
			continue
		}
		config.Normalize()
		if !config.Enabled || config.Validate() != nil {
			continue
		}
		configsByID[channelID] = config
		ids = append(ids, channelID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	sort.Ints(ids)
	results := make([]EnabledChannelUpstreamMonitor, 0, len(ids))
	for _, chunk := range lo.Chunk(ids, 300) {
		var channels []*Channel
		if err := DB.WithContext(ctx).
			Select("id", "type", "base_url", "setting", "status").
			Where("status = ? AND id IN ?", common.ChannelStatusEnabled, chunk).
			Order("id asc").
			Find(&channels).Error; err != nil {
			return nil, err
		}
		for _, ch := range channels {
			if cfg, ok := configsByID[ch.Id]; ok {
				results = append(results, EnabledChannelUpstreamMonitor{
					Channel: ch,
					Config:  cfg,
				})
			}
		}
	}
	return results, nil
}

func GetChannelUpstreamMonitorConfig(channelID int) (upstreammonitor.Config, error) {
	return getChannelUpstreamMonitorConfig(upstreamMonitorSecretDB(DB), channelID)
}

// SQL errors and debug traces must not include the JSON containing credentials.
func upstreamMonitorSecretDB(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
}

func lockUpstreamMonitorChannel(tx *gorm.DB, channelID int) (*Channel, error) {
	// SQLite omits FOR UPDATE. Reserve its writer before reading either row, so
	// another process cannot redeem the same rotating token in parallel.
	if tx.Dialector.Name() == "sqlite" {
		if err := tx.Model(&Channel{}).Where("id = ?", channelID).UpdateColumn("id", channelID).Error; err != nil {
			return nil, err
		}
	}
	var channel Channel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "type", "base_url", "setting").First(&channel, channelID).Error
	return &channel, err
}

func getChannelUpstreamMonitorConfig(db *gorm.DB, channelID int) (upstreammonitor.Config, error) {
	config := upstreammonitor.Config{}
	option := Option{}
	err := db.Where(&Option{Key: channelUpstreamMonitorOptionKey(channelID)}).First(&option).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return config, err
	}
	if err == nil && common.UnmarshalJsonStr(option.Value, &config) != nil {
		return config, errors.New("Invalid stored upstream monitor configuration")
	}
	config.Normalize()
	return config, nil
}

// keepHeaders allows a write-only credential field: an unchanged form never
// has to retrieve stored secrets. Passing false replaces (or clears) all headers.
func SaveChannelUpstreamMonitorConfig(channelID int, config upstreammonitor.Config, keepHeaders bool, clearRefreshToken ...bool) error {
	config.Normalize()
	if err := config.Validate(); err != nil {
		return err
	}
	return upstreamMonitorSecretDB(DB).Transaction(func(tx *gorm.DB) error {
		channel, err := lockUpstreamMonitorChannel(tx, channelID)
		if err != nil {
			return err
		}
		stored, err := getChannelUpstreamMonitorConfig(tx, channelID)
		if err != nil {
			return err
		}
		clearRefresh := len(clearRefreshToken) > 0 && clearRefreshToken[0]
		replaceRefresh := config.RefreshToken != ""
		if clearRefresh && replaceRefresh {
			return errors.New("Invalid upstream monitor configuration")
		}
		// Internal origin/session fields are never accepted from API input.
		config.RefreshTokenOrigin = stored.RefreshTokenOrigin
		config.RefreshSessionID = stored.RefreshSessionID
		if clearRefresh {
			config.RefreshToken, config.RefreshTokenOrigin, config.RefreshSessionID = "", "", ""
		} else if !replaceRefresh {
			config.RefreshToken = stored.RefreshToken
		}
		if keepHeaders {
			config.Headers = stored.Headers
			config.HeadersOrigin = stored.HeadersOrigin
		} else {
			config.HeadersOrigin = ""
		}
		// Turning monitoring off must remain possible after a BaseURL change or
		// with legacy credentials. Keep their original binding; validate it again
		// before re-enabling. Newly entered headers still require a valid target.
		if (len(config.Headers) > 0 || config.RefreshToken != "") && (config.Enabled || !keepHeaders || replaceRefresh) {
			endpoint, err := upstreammonitor.ResolveEndpoint(channel.GetBaseURL(), config.Endpoint)
			if err != nil {
				return err
			}
			origin, err := upstreammonitor.EndpointOrigin(endpoint)
			if err != nil {
				return err
			}
			if !keepHeaders {
				config.HeadersOrigin = origin
			}
			if replaceRefresh {
				config.RefreshTokenOrigin = origin
			}
			if err := config.CheckHeadersOrigin(endpoint); err != nil {
				return err
			}
		}
		// Any saved edit invalidates refresh work started from an older form,
		// including disabling then re-enabling an otherwise identical config.
		if config.RefreshToken != "" {
			config.RefreshSessionID = common.GetUUID()
		}
		if err := config.Validate(); err != nil {
			return err
		}
		value, err := common.Marshal(config)
		if err != nil {
			return err
		}
		return tx.Save(&Option{Key: channelUpstreamMonitorOptionKey(channelID), Value: string(value)}).Error
	})
}

var ErrUpstreamMonitorSessionChanged = errors.New("Upstream monitor configuration changed; refresh and try again")

// RotateChannelUpstreamMonitorSession serializes exchanges across instances
// sharing the database. The callback runs after re-reading the current session;
// it can reuse a pair already rotated by a preceding request. Config saves and
// channel deletion use the same channel row lock.
func RotateChannelUpstreamMonitorSession(ctx context.Context, channelID int, sessionID string, exchange func(*Channel, upstreammonitor.Config) (string, string, error)) (upstreammonitor.Config, error) {
	var result upstreammonitor.Config
	err := upstreamMonitorSecretDB(DB).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockUpstreamMonitorChannel(tx, channelID)
		if err != nil {
			return ErrUpstreamMonitorSessionChanged
		}
		current, err := getChannelUpstreamMonitorConfig(tx, channelID)
		if err != nil {
			return err
		}
		if !current.Enabled || current.RefreshToken == "" || sessionID == "" || current.RefreshSessionID != sessionID {
			return ErrUpstreamMonitorSessionChanged
		}
		access, refresh, err := exchange(channel, current)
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
		current.SetAccessToken(access, current.RefreshTokenOrigin)
		current.RefreshToken = refresh
		if err := current.Validate(); err != nil {
			return err
		}
		encoded, err := common.Marshal(current)
		if err != nil {
			return err
		}
		// Update only the existing option: a deleted config must not reappear.
		update := tx.Model(&Option{}).Where(&Option{Key: channelUpstreamMonitorOptionKey(channelID)}).UpdateColumn("value", string(encoded))
		if update.Error != nil || update.RowsAffected != 1 {
			return errors.New("Unable to save refreshed upstream monitor authentication")
		}
		result = current
		return nil
	})
	return result, err
}

// Keep cleanup with this feature instead of changing every channel delete
// controller. GORM runs the hook in the delete transaction, including bulk
// deletes. Deleting then reusing an ID must not resurrect monitoring credentials.
func (channel *Channel) BeforeDelete(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&Option{}) {
		return nil
	}
	query := tx.Session(&gorm.Session{NewDB: true}).Model(&Channel{})
	where, hasWhere := tx.Statement.Clauses["WHERE"]
	if channel.Id > 0 {
		query = query.Where("id = ?", channel.Id)
	} else if !hasWhere {
		return nil // Let GORM reject deletes without a condition.
	}
	if hasWhere {
		query = query.Clauses(where.Expression)
	}
	var ids []int
	if err := query.Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for start := 0; start < len(ids); start += 200 {
		end := start + 200
		if end > len(ids) {
			end = len(ids)
		}
		keys := make([]any, 0, end-start)
		for _, id := range ids[start:end] {
			keys = append(keys, channelUpstreamMonitorOptionKey(id))
		}
		if err := tx.Session(&gorm.Session{NewDB: true}).Where(clause.IN{Column: clause.Column{Name: "key"}, Values: keys}).Delete(&Option{}).Error; err != nil {
			return err
		}
	}
	return nil
}
