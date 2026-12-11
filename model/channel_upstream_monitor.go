package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The Secret suffix keeps the entire configuration, including authentication
// headers, out of the generic options API. This uses the existing TEXT store and
// avoids coupling upstream monitoring to the channel schema or typed settings.
func channelUpstreamMonitorOptionKey(channelID int) string {
	return fmt.Sprintf("ChannelUpstreamMonitor:%d:Secret", channelID)
}

func GetChannelUpstreamMonitorConfig(channelID int) (upstreammonitor.Config, error) {
	return getChannelUpstreamMonitorConfig(DB, channelID)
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
func SaveChannelUpstreamMonitorConfig(channelID int, config upstreammonitor.Config, keepHeaders bool) error {
	config.Normalize()
	if err := config.Validate(); err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var channel Channel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "type", "base_url").First(&channel, channelID).Error; err != nil {
			return err
		}
		if keepHeaders {
			stored, err := getChannelUpstreamMonitorConfig(tx, channelID)
			if err != nil {
				return err
			}
			config.Headers = stored.Headers
			config.HeadersOrigin = stored.HeadersOrigin
		} else {
			config.HeadersOrigin = ""
		}
		// Turning monitoring off must remain possible after a BaseURL change or
		// with legacy credentials. Keep their original binding; validate it again
		// before re-enabling. Newly entered headers still require a valid target.
		if len(config.Headers) > 0 && (config.Enabled || !keepHeaders) {
			endpoint, err := upstreammonitor.ResolveEndpoint(channel.GetBaseURL(), config.Endpoint)
			if err != nil {
				return err
			}
			if keepHeaders {
				if err := config.CheckHeadersOrigin(endpoint); err != nil {
					return err
				}
			} else {
				config.HeadersOrigin, err = upstreammonitor.EndpointOrigin(endpoint)
				if err != nil {
					return err
				}
			}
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
