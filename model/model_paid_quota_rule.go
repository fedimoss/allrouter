package model

import (
	"strings"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ModelPaidQuotaRule applies to one public model in a concrete group and site.
// ProviderId zero is reserved for the main site.
type ModelPaidQuotaRule struct {
	ProviderId int    `json:"provider_id" gorm:"primaryKey;autoIncrement:false"`
	ModelName  string `json:"model_name" gorm:"type:varchar(255);primaryKey"`
	GroupName  string `json:"group_name" gorm:"type:varchar(64);primaryKey"`
}

func ListModelPaidQuotaRules(providerId int) ([]ModelPaidQuotaRule, error) {
	rules := make([]ModelPaidQuotaRule, 0)
	err := DB.Where("provider_id = ?", providerId).Order("group_name, model_name").Find(&rules).Error
	return rules, err
}

func ListModelPaidQuotaEligibleGroups(baseModel string) ([]string, error) {
	names := []string{baseModel}
	if matched := ratio_setting.FormatMatchingModelName(baseModel); matched != baseModel {
		names = append(names, matched)
	}
	groups := make([]string, 0)
	err := DB.Model(&Ability{}).Where("model IN ? AND enabled = ?", names, true).
		Distinct("group").Pluck("group", &groups).Error
	return groups, err
}

func ModelRequiresPaidQuota(providerId int, groupName, modelName string) (bool, error) {
	groupName = strings.TrimSpace(groupName)
	modelName = strings.TrimSpace(modelName)
	if groupName == "" || modelName == "" {
		return false, nil
	}
	names := []string{modelName}
	if providerId == 0 {
		if matched := ratio_setting.FormatMatchingModelName(modelName); matched != modelName {
			names = append(names, matched)
		}
	}
	var count int64
	err := DB.Model(&ModelPaidQuotaRule{}).
		Where("provider_id = ? AND group_name = ? AND model_name IN ?", providerId, groupName, names).
		Count(&count).Error
	return count > 0, err
}

func SetMainModelPaidQuotaRule(groupName, modelName string, enabled bool) error {
	query := DB.Where("provider_id = ? AND group_name = ? AND model_name = ?", 0, groupName, modelName)
	if !enabled {
		return query.Delete(&ModelPaidQuotaRule{}).Error
	}
	return DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&ModelPaidQuotaRule{
		ModelName: modelName,
		GroupName: groupName,
	}).Error
}

// ReplaceProviderModelPaidQuotaGroups runs in the transaction saving the pricing row.
func ReplaceProviderModelPaidQuotaGroups(tx *gorm.DB, providerId int, oldName, modelName string, groups []string) error {
	names := []string{modelName}
	if oldName != "" && oldName != modelName {
		names = append(names, oldName)
	}
	if err := tx.Where("provider_id = ? AND model_name IN ?", providerId, names).Delete(&ModelPaidQuotaRule{}).Error; err != nil {
		return err
	}
	if len(groups) == 0 {
		return nil
	}
	rules := make([]ModelPaidQuotaRule, 0, len(groups))
	for _, group := range groups {
		rules = append(rules, ModelPaidQuotaRule{ProviderId: providerId, ModelName: modelName, GroupName: group})
	}
	return tx.Create(&rules).Error
}
