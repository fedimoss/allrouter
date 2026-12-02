package model

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"gorm.io/gorm"
)

// ReserveProviderCost deducts the estimated provider import cost before the
// relay call. The reward portion is returned so the existing billing session
// or task snapshot can restore the same balance types on refund.
func ReserveProviderCost(providerId int, ownerUserId int, amount int) (int, error) {
	if providerId <= 0 || ownerUserId <= 0 || amount < 0 {
		return 0, fmt.Errorf("invalid provider cost reservation")
	}
	if amount == 0 {
		return 0, nil
	}
	rewardUsed := 0
	err := DB.Transaction(func(tx *gorm.DB) error {
		var owner User
		if err := tx.Set("gorm:query_option", "FOR UPDATE").
			Select("id", "quota", "reward_quota").Where("id = ?", ownerUserId).First(&owner).Error; err != nil {
			return err
		}
		if owner.Quota < amount {
			return fmt.Errorf("provider owner quota is not enough, user quota: %s, need quota: %s", logger.FormatQuota(owner.Quota), logger.FormatQuota(amount))
		}
		rewardUsed = owner.RewardQuota
		if rewardUsed < 0 {
			rewardUsed = 0
		}
		if rewardUsed > owner.Quota {
			rewardUsed = owner.Quota
		}
		if rewardUsed > amount {
			rewardUsed = amount
		}
		return tx.Model(&User{}).Where("id = ?", ownerUserId).Updates(map[string]interface{}{
			"quota":        gorm.Expr("quota - ?", amount),
			"reward_quota": gorm.Expr("reward_quota - ?", rewardUsed),
		}).Error
	})
	if err != nil {
		return 0, err
	}
	if cacheErr := cacheDecrUserQuota(ownerUserId, int64(amount)); cacheErr != nil {
		common.SysLog("failed to decrease provider owner quota cache: " + cacheErr.Error())
	}
	return rewardUsed, nil
}

// ReleaseProviderCost returns an unused reservation with its original reward
// and paid balance split.
func ReleaseProviderCost(ownerUserId int, amount int, rewardAmount int) error {
	if ownerUserId <= 0 || amount <= 0 {
		return nil
	}
	if rewardAmount < 0 {
		rewardAmount = 0
	}
	if rewardAmount > amount {
		rewardAmount = amount
	}
	if err := DB.Model(&User{}).Where("id = ?", ownerUserId).Updates(map[string]interface{}{
		"quota":        gorm.Expr("quota + ?", amount),
		"reward_quota": gorm.Expr("reward_quota + ?", rewardAmount),
	}).Error; err != nil {
		return err
	}
	if cacheErr := cacheIncrUserQuota(ownerUserId, int64(amount)); cacheErr != nil {
		common.SysLog("failed to increase provider owner quota cache: " + cacheErr.Error())
	}
	return nil
}

// settleProviderCostReservationTx reconciles the owner's pre-consumed cost
// with actual cost in the same transaction that records provider profit.
func settleProviderCostReservationTx(tx *gorm.DB, ownerUserId int, reserved int, reservedReward int, actual int) (int, error) {
	if reserved < 0 || actual < 0 {
		return 0, fmt.Errorf("provider cost reservation values cannot be negative")
	}
	delta := actual - reserved
	if delta == 0 {
		return 0, nil
	}
	if delta > 0 {
		var owner User
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Select("id", "quota", "reward_quota").Where("id = ?", ownerUserId).First(&owner).Error; err != nil {
			return 0, err
		}
		if owner.Quota < delta {
			return 0, fmt.Errorf("provider owner quota is not enough, user quota: %s, need additional quota: %s", logger.FormatQuota(owner.Quota), logger.FormatQuota(delta))
		}
		rewardUsed := owner.RewardQuota
		if rewardUsed < 0 {
			rewardUsed = 0
		}
		if rewardUsed > owner.Quota {
			rewardUsed = owner.Quota
		}
		if rewardUsed > delta {
			rewardUsed = delta
		}
		if err := tx.Model(&User{}).Where("id = ?", ownerUserId).Updates(map[string]interface{}{
			"quota":        gorm.Expr("quota - ?", delta),
			"reward_quota": gorm.Expr("reward_quota - ?", rewardUsed),
		}).Error; err != nil {
			return 0, err
		}
		return delta, nil
	}

	releaseAmount := -delta
	rewardRefund := reservedReward
	if rewardRefund < 0 {
		rewardRefund = 0
	}
	if rewardRefund > releaseAmount {
		rewardRefund = releaseAmount
	}
	if err := tx.Model(&User{}).Where("id = ?", ownerUserId).Updates(map[string]interface{}{
		"quota":        gorm.Expr("quota + ?", releaseAmount),
		"reward_quota": gorm.Expr("reward_quota + ?", rewardRefund),
	}).Error; err != nil {
		return 0, err
	}
	return delta, nil
}
