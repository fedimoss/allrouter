package model

import (
	"context"
	"errors"
	"maps"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/upstreammonitor"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Save paths receive write-only credentials. Only carry the refresh schedule
// forward when both halves of the previously saved pair are unchanged.
func mergeMonitorCredentials(c *upstreammonitor.Config, stored upstreammonitor.Config, keepHeaders, clearRefresh bool) error {
	replaceRefresh := c.RefreshToken != ""
	if clearRefresh && replaceRefresh {
		return errors.New("Invalid upstream monitor configuration")
	}
	// Never trust origin, version or scheduling fields from a client.
	c.HeadersOrigin, c.RefreshTokenOrigin, c.RefreshSessionID, c.RefreshAt = "", "", "", 0
	if !clearRefresh && !replaceRefresh {
		c.RefreshToken, c.RefreshTokenOrigin = stored.RefreshToken, stored.RefreshTokenOrigin
	}
	if keepHeaders {
		c.Headers, c.HeadersOrigin = stored.Headers, stored.HeadersOrigin
		if replaceRefresh {
			// A newly supplied RT may be for a different login. Redeem it
			// before the first GET instead of sending the old Authorization.
			c.Headers = maps.Clone(stored.Headers)
			for name := range c.Headers {
				if strings.EqualFold(name, "Authorization") {
					delete(c.Headers, name)
				}
			}
			if len(c.Headers) == 0 {
				c.HeadersOrigin = ""
			}
		} else if c.RefreshToken != "" {
			c.RefreshAt = stored.RefreshAt
		}
	}
	if c.RefreshToken != "" {
		// Even disabling and re-enabling invalidates any in-flight work.
		c.RefreshSessionID = common.GetUUID()
	}
	return nil
}

// A monitor can be stored directly (legacy channel) or within a model/group.
// Keep the complete record when replacing only the rotating credentials.
type monitorSessionRow struct {
	key    string
	config *upstreammonitor.Config
	group  *upstreammonitor.ModelGroupConfig
}

func decodeMonitorSession(option Option) (monitorSessionRow, error) {
	row := monitorSessionRow{key: option.Key}
	if strings.HasPrefix(option.Key, modelGroupUpstreamMonitorOptionPrefix) {
		row.group = &upstreammonitor.ModelGroupConfig{}
		if err := common.UnmarshalJsonStr(option.Value, row.group); err != nil {
			return row, errors.New("Invalid stored upstream monitor configuration")
		}
		row.group.Normalize()
		row.config = &row.group.Config
	} else {
		row.config = &upstreammonitor.Config{}
		if err := common.UnmarshalJsonStr(option.Value, row.config); err != nil {
			return row, errors.New("Invalid stored upstream monitor configuration")
		}
		row.config.Normalize()
	}
	return row, nil
}

func (row monitorSessionRow) sameSession(expected upstreammonitor.Config) bool {
	c := row.config
	// Group normalization also clears Config.Enabled for manual monitors.
	return c.Enabled && c.RefreshSessionID != "" && c.RefreshToken != "" && c.RefreshToken == expected.RefreshToken &&
		c.RefreshTokenOrigin != "" && c.RefreshTokenOrigin == expected.RefreshTokenOrigin &&
		(len(c.Headers) == 0 || c.HeadersOrigin == c.RefreshTokenOrigin)
}

// A peer must still point at the origin it authorized. In particular, an
// admin may have changed a legacy channel's BaseURL without editing its monitor.
func (row monitorSessionRow) validPeer(tx *gorm.DB) (bool, error) {
	if row.group != nil {
		return row.group.Validate() == nil && row.config.CheckHeadersOrigin(row.config.Endpoint) == nil, nil
	}
	id, ok := parseChannelUpstreamMonitorOptionKey(row.key)
	if !ok || row.config.Validate() != nil {
		return false, nil
	}
	var ch Channel
	err := tx.Select("id", "type", "base_url").Where("status = ?", common.ChannelStatusEnabled).First(&ch, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	resolved, err := upstreammonitor.ResolveEndpoint(ch.GetBaseURL(), row.config.Endpoint)
	return err == nil && row.config.CheckHeadersOrigin(resolved) == nil, nil
}

// Only scan the two monitor namespaces, and only on a rotation. No token in
// SQL parameters or keys. Recheck membership under row locks before exchange;
// an admin may have cleared, disabled, or replaced a configuration meanwhile.
func lockMonitorSessionRows(tx *gorm.DB, key string, expected upstreammonitor.Config) ([]monitorSessionRow, error) {
	var options []Option
	err := tx.Where(clause.Or(
		clause.Like{Column: clause.Column{Name: "key"}, Value: channelUpstreamMonitorOptionPrefix + "%" + channelUpstreamMonitorOptionSuffix},
		clause.Like{Column: clause.Column{Name: "key"}, Value: modelGroupUpstreamMonitorOptionPrefix + "%" + modelGroupUpstreamMonitorOptionSuffix},
	)).Find(&options).Error
	if err != nil {
		return nil, err
	}

	keys := []string{key}
	for _, opt := range options {
		if opt.Key == key || !strings.Contains(opt.Value, "refresh_token") {
			continue
		}
		row, err := decodeMonitorSession(opt)
		if err == nil && row.sameSession(expected) {
			keys = append(keys, opt.Key)
		}
	}

	// All workers lock the same set in the same order, even for different
	// monitor URLs. SQLite's writer reservation is acquired before this scan.
	sort.Strings(keys)
	rows := make([]monitorSessionRow, 0, len(keys))
	for _, k := range keys {
		opt, found, err := lockUpstreamMonitorOption(tx, k)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		row, err := decodeMonitorSession(opt)
		if err != nil {
			if k == key {
				return nil, err
			}
			continue
		}
		if k != key {
			if !row.sameSession(expected) {
				continue
			}
			valid, err := row.validPeer(tx)
			if err != nil {
				return nil, err
			}
			if !valid {
				continue
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (row monitorSessionRow) save(tx *gorm.DB, tokens upstreammonitor.SessionTokens) error {
	c := row.config
	c.SetAccessToken(tokens.AccessToken, c.RefreshTokenOrigin)
	c.RefreshToken = tokens.RefreshToken
	c.RefreshAt = tokens.RefreshAt
	var value any = c
	if row.group != nil {
		value = row.group
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return err
	}
	// Deleted configurations must never be recreated by an in-flight fetch.
	update := tx.Model(&Option{}).Where(&Option{Key: row.key}).UpdateColumn("value", string(encoded))
	if update.Error != nil || update.RowsAffected != 1 {
		return errors.New("Unable to save refreshed upstream monitor authentication")
	}
	return nil
}

// RotateUpstreamMonitorSession uses the channel id for legacy monitors and
// the (model, group) key otherwise. A queued reader reuses a rotation committed
// by another instance, but must not act on an administratively changed config.
func RotateUpstreamMonitorSession(ctx context.Context, channelID int, modelName, group string, expected upstreammonitor.Config, exchange func(*Channel, string, upstreammonitor.Config) (upstreammonitor.SessionTokens, error)) (upstreammonitor.Config, error) {
	var result upstreammonitor.Config
	if expected.RefreshSessionID == "" || expected.RefreshToken == "" || expected.RefreshTokenOrigin == "" {
		return result, ErrUpstreamMonitorSessionChanged
	}
	err := upstreamMonitorSecretDB(DB).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channel *Channel
		var err error
		key := modelGroupUpstreamMonitorOptionKey(modelName, group)
		if channelID > 0 {
			key = channelUpstreamMonitorOptionKey(channelID)
			channel, err = lockUpstreamMonitorChannel(tx, channelID)
			if err != nil {
				return ErrUpstreamMonitorSessionChanged
			}
		} else if tx.Dialector.Name() == "sqlite" {
			if err := tx.Model(&Option{}).Where(&Option{Key: key}).UpdateColumn("key", key).Error; err != nil {
				return err
			}
		}
		rows, err := lockMonitorSessionRows(tx, key, expected)
		if err != nil {
			return err
		}
		var current *upstreammonitor.Config
		var proxy string
		for _, row := range rows {
			if row.key == key {
				current = row.config
				if row.group != nil {
					proxy = row.group.Proxy
				}
				break
			}
		}
		if current == nil || !current.Enabled || current.RefreshToken == "" || current.RefreshSessionID != expected.RefreshSessionID || current.RefreshTokenOrigin != expected.RefreshTokenOrigin {
			return ErrUpstreamMonitorSessionChanged
		}
		tokens, err := exchange(channel, proxy, *current)
		if err != nil {
			return err
		}
		if tokens == (upstreammonitor.SessionTokens{}) {
			result = *current
			return nil
		}
		if !upstreammonitor.ValidSessionToken(tokens.AccessToken) || !upstreammonitor.ValidSessionToken(tokens.RefreshToken) {
			return errors.New("Invalid upstream monitor refresh response")
		}
		for _, row := range rows {
			if err := row.save(tx, tokens); err != nil {
				return err
			}
		}
		result = *current
		return nil
	})
	if err != nil {
		return upstreammonitor.Config{}, err
	}
	return result, nil
}
