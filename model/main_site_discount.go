package model

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const mainSiteDiscountOption = "MainSiteGroupDiscounts"
const mainSiteModelDiscountPrefix = "MainSiteModelGroupDiscounts."

var mainSiteDiscountWrites sync.Mutex

func stringsToAny(values []string) []any {
	result := make([]any, len(values))
	for i, value := range values {
		result[i] = value
	}
	return result
}

type MainSiteDiscountSettings struct {
	ModelName string                 `json:"model_name,omitempty"`
	Groups    ProviderGroupDiscounts `json:"groups"`
	Cache     *float64               `json:"cache,omitempty"`
}

type MainSiteModelDiscountRule struct {
	Key       string  `json:"rule_key"`
	ModelName string  `json:"model_name"`
	Group     string  `json:"group_name"`
	Ratio     float64 `json:"ratio"`
	Available bool    `json:"available"`
}

func mainSiteDiscountOptionKey(modelName string) string {
	if modelName == "" {
		return mainSiteDiscountOption
	}
	// Bound the option key length independently of the model name.
	return mainSiteModelDiscountPrefix + common.Sha256Encrypt(modelName)
}

func isMainSiteDiscountOption(key string) bool {
	return key == mainSiteDiscountOption || strings.HasPrefix(key, mainSiteModelDiscountPrefix)
}

func validateMainSiteDiscountOption(key, value string) error {
	if !isMainSiteDiscountOption(key) {
		return nil
	}
	var setting MainSiteDiscountSettings
	if err := common.UnmarshalJsonStr(value, &setting); err != nil {
		return err
	}
	if setting.ModelName != "" && (key == mainSiteDiscountOption || key != mainSiteDiscountOptionKey(setting.ModelName)) {
		return fmt.Errorf("model name does not match its discount configuration")
	}
	for group, ratio := range setting.Groups {
		if group == "" || group == "auto" || strings.TrimSpace(group) != group || ratio < 0.1 || ratio > 1 {
			return fmt.Errorf("invalid discount for group %q", group)
		}
	}
	if setting.Cache != nil && (key != mainSiteDiscountOption || *setting.Cache < 0.1 || *setting.Cache > 1) {
		return fmt.Errorf("invalid cache discount")
	}
	return nil
}

func GetMainSiteDiscountSettings(modelName string) MainSiteDiscountSettings {
	var setting MainSiteDiscountSettings
	key := mainSiteDiscountOptionKey(modelName)
	common.OptionMapRWMutex.RLock()
	value := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	if value != "" {
		_ = common.UnmarshalJsonStr(value, &setting)
		return setting
	}
	// A request can reach a different application instance immediately after
	// the admin saves the option. Fall back to the database when that instance's
	// OptionMap has not received the periodic option sync yet.
	if DB != nil {
		var option Option
		if err := DB.Where("key = ?", key).First(&option).Error; err == nil {
			_ = common.UnmarshalJsonStr(option.Value, &setting)
		}
	}
	return setting
}

func GetMainSiteDiscountSettingsForModels(modelNames []string) MainSiteDiscountSettings {
	keys := make([]string, 0, len(modelNames))
	nameByKey := make(map[string]string, len(modelNames))
	for _, name := range modelNames {
		if name == "" {
			continue
		}
		key := mainSiteDiscountOptionKey(name)
		if _, exists := nameByKey[key]; exists {
			continue
		}
		keys = append(keys, key)
		nameByKey[key] = name
	}
	if len(keys) == 0 {
		return MainSiteDiscountSettings{}
	}

	common.OptionMapRWMutex.RLock()
	for _, key := range keys {
		if value := common.OptionMap[key]; value != "" {
			var setting MainSiteDiscountSettings
			if common.UnmarshalJsonStr(value, &setting) == nil && len(setting.Groups) > 0 {
				common.OptionMapRWMutex.RUnlock()
				return setting
			}
		}
	}
	common.OptionMapRWMutex.RUnlock()

	var options []Option
	if err := DB.Where(clause.IN{
		Column: clause.Column{Name: "key"},
		Values: stringsToAny(keys),
	}).Find(&options).Error; err != nil {
		return MainSiteDiscountSettings{}
	}
	settingsByKey := make(map[string]MainSiteDiscountSettings, len(options))
	for _, option := range options {
		var setting MainSiteDiscountSettings
		if common.UnmarshalJsonStr(option.Value, &setting) == nil && len(setting.Groups) > 0 {
			settingsByKey[option.Key] = setting
		}
	}
	for _, key := range keys {
		if setting, exists := settingsByKey[key]; exists {
			if setting.ModelName == "" {
				setting.ModelName = nameByKey[key]
			}
			return setting
		}
	}
	return MainSiteDiscountSettings{}
}

func LoadMainSiteDiscountSettings(modelName string) (settings, defaults MainSiteDiscountSettings, err error) {
	key := mainSiteDiscountOptionKey(modelName)
	var options []Option
	err = DB.Where(clause.IN{
		Column: clause.Column{Name: "key"},
		Values: []any{mainSiteDiscountOption, key},
	}).Find(&options).Error
	if err != nil {
		return settings, defaults, err
	}
	for _, option := range options {
		target := &settings
		if option.Key == mainSiteDiscountOption {
			target = &defaults
		}
		if err := common.UnmarshalJsonStr(option.Value, target); err != nil {
			return settings, defaults, err
		}
	}
	if modelName == "" {
		settings = defaults
	}
	return settings, defaults, nil
}

func SetMainSiteDiscountSettings(modelName string, setting MainSiteDiscountSettings) error {
	setting.ModelName = modelName
	value, err := common.Marshal(setting)
	if err != nil {
		return err
	}
	return UpdateOption(mainSiteDiscountOptionKey(modelName), string(value))
}

// ListMainSiteModelDiscountRules also resolves option keys saved before model
// names were included in their values. Include disabled and deleted catalog
// entries when recovering names so their old rules can still be removed.
func ListMainSiteModelDiscountRules(billingGroups []string) ([]string, []MainSiteModelDiscountRule, error) {
	var abilities []Ability
	if err := DB.Model(&Ability{}).Distinct("model", "group", "enabled").Find(&abilities).Error; err != nil {
		return nil, nil, err
	}
	var catalog []string
	if err := DB.Unscoped().Model(&Model{}).Distinct("model_name").Pluck("model_name", &catalog).Error; err != nil {
		return nil, nil, err
	}
	namesByKey := make(map[string]string)
	for _, name := range catalog {
		namesByKey[mainSiteDiscountOptionKey(name)] = name
	}
	activeGroups := make(map[string]map[string]bool)
	for _, ability := range abilities {
		namesByKey[mainSiteDiscountOptionKey(ability.Model)] = ability.Model
		if ability.Enabled && slices.Contains(billingGroups, ability.Group) {
			if activeGroups[ability.Model] == nil {
				activeGroups[ability.Model] = make(map[string]bool)
			}
			activeGroups[ability.Model][ability.Group] = true
		}
	}
	models := make([]string, 0, len(activeGroups))
	for name := range activeGroups {
		models = append(models, name)
	}
	slices.Sort(models)

	var options []Option
	prefixCondition := clause.Like{Column: clause.Column{Name: "key"}, Value: mainSiteModelDiscountPrefix + "%"}
	if err := DB.Where(prefixCondition).Find(&options).Error; err != nil {
		return nil, nil, err
	}
	rules := make([]MainSiteModelDiscountRule, 0)
	for _, option := range options {
		var setting MainSiteDiscountSettings
		if err := common.UnmarshalJsonStr(option.Value, &setting); err != nil {
			return nil, nil, err
		}
		name := setting.ModelName
		if name == "" {
			name = namesByKey[option.Key]
		}
		for group, ratio := range setting.Groups {
			available := name != "" && slices.ContainsFunc(abilityModelNames(name), func(candidate string) bool {
				return activeGroups[candidate][group]
			})
			rules = append(rules, MainSiteModelDiscountRule{Key: option.Key, ModelName: name, Group: group, Ratio: ratio, Available: available})
		}
	}
	slices.SortFunc(rules, func(a, b MainSiteModelDiscountRule) int {
		if result := strings.Compare(a.ModelName, b.ModelName); result != 0 {
			return result
		}
		if result := strings.Compare(a.Group, b.Group); result != 0 {
			return result
		}
		return strings.Compare(a.Key, b.Key)
	})
	return models, rules, nil
}

func UpdateMainSiteModelDiscountGroups(modelName string, changes map[string]*float64) error {
	if modelName == "" {
		return fmt.Errorf("model name is required")
	}
	return updateMainSiteModelDiscountGroups(mainSiteDiscountOptionKey(modelName), modelName, changes)
}

func RemoveMainSiteModelDiscountGroup(key, group string) error {
	digest, ok := strings.CutPrefix(key, mainSiteModelDiscountPrefix)
	if !ok || len(digest) != 64 {
		return fmt.Errorf("invalid model discount key")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return fmt.Errorf("invalid model discount key")
	}
	return updateMainSiteModelDiscountGroups(key, "", map[string]*float64{group: nil})
}

func updateMainSiteModelDiscountGroups(key, modelName string, changes map[string]*float64) error {
	mainSiteDiscountWrites.Lock()
	defer mainSiteDiscountWrites.Unlock()

	option := Option{Key: key}
	addsDiscount := false
	for _, ratio := range changes {
		if ratio != nil {
			addsDiscount = true
			break
		}
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if addsDiscount {
			initial := Option{Key: key, Value: "{}"}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
				return err
			}
		} else if tx.Dialector.Name() == "sqlite" {
			// SQLite has no row lock. Take its write lock before the read.
			if err := tx.Model(&Option{}).Where(&option).UpdateColumn("value", gorm.Expr("value")).Error; err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(&option).First(&option).Error; err != nil {
			return err
		}
		var setting MainSiteDiscountSettings
		if err := common.UnmarshalJsonStr(option.Value, &setting); err != nil {
			return err
		}
		if modelName != "" {
			setting.ModelName = modelName
		}
		if setting.Groups == nil {
			setting.Groups = make(ProviderGroupDiscounts)
		}
		for group, ratio := range changes {
			if ratio == nil {
				delete(setting.Groups, group)
			} else {
				setting.Groups[group] = *ratio
			}
		}
		value, err := common.Marshal(setting)
		if err != nil {
			return err
		}
		option.Value = string(value)
		if err := validateMainSiteDiscountOption(key, option.Value); err != nil {
			return err
		}
		return tx.Model(&option).Update("value", option.Value).Error
	}); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return updateOptionMap(option.Key, option.Value)
}

func saveMainSiteDiscountOption(option Option) error {
	if err := validateMainSiteDiscountOption(option.Key, option.Value); err != nil {
		return err
	}
	// Serialize local saves so the committed value and runtime option are updated in order.
	mainSiteDiscountWrites.Lock()
	defer mainSiteDiscountWrites.Unlock()
	if err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&option).Error; err != nil {
		return err
	}
	return updateOptionMap(option.Key, option.Value)
}

func (setting MainSiteDiscountSettings) Discount(modelSetting MainSiteDiscountSettings, group string) types.MainSiteDiscount {
	cache := 1.0
	if setting.Cache != nil {
		cache = *setting.Cache
	}
	return types.MainSiteDiscount{
		Ratio:      EffectiveProviderImportPriceRatioForGroup(modelSetting.Groups, setting.Groups, nil, 1, group),
		CacheRatio: cache,
	}
}
