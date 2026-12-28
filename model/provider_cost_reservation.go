package model

import (
	"fmt"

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
	b, err := DecreaseUserQuotaPreferReward(ownerUserId, amount)
	if err != nil {
		return 0, fmt.Errorf("provider owner quota: %w", err)
	}
	return b.RewardUsed, nil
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
	return IncreaseUserQuotaByBreakdown(ownerUserId, amount, rewardAmount)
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
		_, err := debitProviderCostTx(tx, ownerUserId, delta)
		return delta, err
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
