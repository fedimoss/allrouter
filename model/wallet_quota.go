package model

import (
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInsufficientWalletQuota = errors.New("user quota is not enough")
	ErrInsufficientTokenQuota  = errors.New("token quota is not enough")
	ErrWalletCommitUnknown     = errors.New("wallet transaction commit outcome unknown")
)

// WalletAccount binds both sides of a charge to the authenticated user.
// Playground and provider cost reservations have no numeric token allowance.
type WalletAccount struct {
	UserID    int
	TokenID   int
	WithToken bool
	PaidOnly  bool
}

type WalletReservation struct {
	UserQuota int
	UserQuotaBreakdown
}

func lockedWalletToken(tx *gorm.DB, userID, tokenID int, token *Token) *gorm.DB {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "key", "remain_quota", "unlimited_quota").
		Where("id = ? AND user_id = ?", tokenID, userID).First(token)
}

func lockWallet(tx *gorm.DB, id int) (*User, error) {
	var user User
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "quota", "reward_quota").Where("id = ?", id).First(&user).Error
	return &user, err
}

// Locking serializes the reward/paid split on MySQL and PostgreSQL. The
// conditional write also guards SQLite, which omits FOR UPDATE.
func debitWalletTx(tx *gorm.DB, user *User, amount int, paidOnly bool) (UserQuotaBreakdown, error) {
	var b UserQuotaBreakdown
	reward := max(0, min(user.RewardQuota, user.Quota))
	if paidOnly && user.Quota-reward < amount {
		return b, fmt.Errorf("%w: available %s, need %s", ErrInsufficientUserPaidQuota, logger.FormatQuota(user.Quota-reward), logger.FormatQuota(amount))
	}
	if user.Quota < amount {
		return b, fmt.Errorf("%w, user quota: %s, need quota: %s", ErrInsufficientWalletQuota, logger.FormatQuota(user.Quota), logger.FormatQuota(amount))
	}
	if !paidOnly {
		b.RewardUsed = min(reward, amount)
	}
	b.Total = amount
	b.PaidUsed = amount - b.RewardUsed
	result := tx.Model(&User{}).Where("id = ? AND quota = ? AND COALESCE(reward_quota, 0) = ?", user.Id, user.Quota, user.RewardQuota).
		Updates(map[string]any{"quota": user.Quota - amount, "reward_quota": user.RewardQuota - b.RewardUsed})
	if result.Error != nil {
		return b, result.Error
	}
	if result.RowsAffected != 1 {
		return b, errors.New("wallet changed during debit")
	}
	return b, nil
}

func debitProviderCostTx(tx *gorm.DB, id, amount int) (int, error) {
	user, err := lockWallet(tx, id)
	if err != nil {
		return 0, err
	}
	b, err := debitWalletTx(tx, user, amount, false)
	if err != nil {
		return 0, fmt.Errorf("provider owner quota: %w", err)
	}
	return b.RewardUsed, nil
}

// Reserve checks both balances inside the transaction, including when the
// trust threshold would allow skipping the reservation. Redis is never used
// as the source of either balance.
func (a WalletAccount) Reserve(amount, trust int) (WalletReservation, error) {
	if amount < 0 {
		return WalletReservation{}, errors.New("negative wallet reservation")
	}
	return a.apply(amount, 0, true, trust)
}

// Adjust applies a positive charge or a negative refund synchronously, even
// in batch mode. rewardRefund is the reward portion of a refund.
func (a WalletAccount) Adjust(delta, rewardRefund int) (UserQuotaBreakdown, error) {
	if delta == math.MinInt || rewardRefund < 0 || (rewardRefund > 0 && (delta >= 0 || rewardRefund > -delta)) {
		return UserQuotaBreakdown{}, errors.New("invalid reward refund")
	}
	if delta == 0 {
		return UserQuotaBreakdown{}, nil
	}
	r, err := a.apply(delta, rewardRefund, false, 0)
	return r.UserQuotaBreakdown, err
}

func (a WalletAccount) apply(delta, rewardRefund int, reserve bool, trust int) (WalletReservation, error) {
	var result WalletReservation
	var token Token
	if a.UserID <= 0 || (a.WithToken && a.TokenID <= 0) {
		return result, errors.New("invalid wallet or token id")
	}
	// A successful callback followed by a transaction error means COMMIT
	// failed to confirm. Never compensate or retry a possibly committed delta.
	committing := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := lockWallet(tx, a.UserID)
		if err != nil {
			return err
		}
		result.UserQuota = user.Quota
		if reserve && (user.Quota <= 0 || user.Quota < delta) {
			return fmt.Errorf("%w, user quota: %s, need quota: %s", ErrInsufficientWalletQuota, logger.FormatQuota(user.Quota), logger.FormatQuota(delta))
		}
		if a.WithToken {
			err = lockedWalletToken(tx, a.UserID, a.TokenID, &token).Error
			if err != nil {
				return err
			}
			if delta > 0 && !token.UnlimitedQuota && token.RemainQuota < delta {
				return fmt.Errorf("%w, token remain quota: %s, need quota: %s", ErrInsufficientTokenQuota, logger.FormatQuota(token.RemainQuota), logger.FormatQuota(delta))
			}
		}
		trusted := trust > 0 && !a.PaidOnly && user.Quota > trust &&
			a.WithToken && (token.UnlimitedQuota || token.RemainQuota > trust)
		if delta == 0 || (reserve && trusted) {
			return nil
		}
		if delta > 0 {
			result.UserQuotaBreakdown, err = debitWalletTx(tx, user, delta, a.PaidOnly)
			if err != nil {
				return err
			}
		} else {
			update := tx.Model(&User{}).Where("id = ?", a.UserID).Updates(map[string]any{
				"quota":        gorm.Expr("quota + ?", -delta),
				"reward_quota": gorm.Expr("COALESCE(reward_quota, 0) + ?", rewardRefund),
			})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
		}
		if a.WithToken {
			guarded := tx.Where("user_id = ? AND remain_quota = ?", a.UserID, token.RemainQuota)
			if err := updateTokenBalanceTx(guarded, token.Id, -delta); err != nil {
				return err
			}
		}
		committing = true
		return nil
	})
	if committing && common.RedisEnabled {
		// Invalidate instead of applying a delta to a potentially stale value.
		if cacheErr := invalidateUserCache(a.UserID); cacheErr != nil {
			common.SysLog("invalidate wallet cache: " + cacheErr.Error())
		}
		if a.WithToken {
			if cacheErr := cacheDeleteToken(token.Key); cacheErr != nil {
				common.SysLog("invalidate token cache: " + cacheErr.Error())
			}
		}
	}
	if err != nil {
		if committing {
			err = fmt.Errorf("%w (user=%d token=%d delta=%d): %w", ErrWalletCommitUnknown, a.UserID, a.TokenID, delta, err)
		}
		return WalletReservation{}, err
	}
	return result, nil
}
