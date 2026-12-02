package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		panic("failed to open test db: " + err.Error())
	}
	sqlDB, err := db.DB()
	if err != nil {
		panic("failed to get sql.DB: " + err.Error())
	}
	sqlDB.SetMaxOpenConns(1)

	model.DB = db
	model.LOG_DB = db

	common.UsingSQLite = true
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true

	if err := db.AutoMigrate(
		&model.Task{},
		&model.User{},
		&model.Token{},
		&model.Log{},
		&model.Channel{},
		&model.TopUp{},
		&model.UserSubscription{},
		&model.SubscriptionPreConsumeRecord{},
		&model.ConsumeRebate{},
		&model.Midjourney{},
		&model.ProviderModelPricing{},
		&model.RewardRecord{},
	); err != nil {
		panic("failed to migrate: " + err.Error())
	}

	os.Exit(m.Run())
}

// ---------------------------------------------------------------------------
// Seed helpers
// ---------------------------------------------------------------------------

func truncate(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		model.DB.Exec("DELETE FROM tasks")
		model.DB.Exec("DELETE FROM users")
		model.DB.Exec("DELETE FROM tokens")
		model.DB.Exec("DELETE FROM logs")
		model.DB.Exec("DELETE FROM channels")
		model.DB.Exec("DELETE FROM top_ups")
		model.DB.Exec("DELETE FROM user_subscriptions")
		model.DB.Exec("DELETE FROM subscription_pre_consume_records")
		model.DB.Exec("DELETE FROM consume_rebates")
		model.DB.Exec("DELETE FROM midjourneys")
		model.DB.Exec("DELETE FROM provider_model_pricings")
		model.DB.Exec("DELETE FROM reward_records")
	})
}

func seedUser(t *testing.T, id int, quota int) {
	t.Helper()
	user := &model.User{Id: id, Username: "test_user", AffCode: fmt.Sprintf("aff-%d", id), Quota: quota, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(user).Error)
}

func seedToken(t *testing.T, id int, userId int, key string, remainQuota int) {
	t.Helper()
	token := &model.Token{
		Id:          id,
		UserId:      userId,
		Key:         key,
		Name:        "test_token",
		Status:      common.TokenStatusEnabled,
		RemainQuota: remainQuota,
		UsedQuota:   0,
	}
	require.NoError(t, model.DB.Create(token).Error)
}

func seedSubscription(t *testing.T, id int, userId int, amountTotal int64, amountUsed int64) {
	t.Helper()
	sub := &model.UserSubscription{
		Id:          id,
		UserId:      userId,
		AmountTotal: amountTotal,
		AmountUsed:  amountUsed,
		Status:      "active",
		StartTime:   time.Now().Unix(),
		EndTime:     time.Now().Add(30 * 24 * time.Hour).Unix(),
	}
	require.NoError(t, model.DB.Create(sub).Error)
}

func seedChannel(t *testing.T, id int) {
	t.Helper()
	ch := &model.Channel{Id: id, Name: "test_channel", Key: "sk-test", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(ch).Error)
}

func makeTask(userId, channelId, quota, tokenId int, billingSource string, subscriptionId int) *model.Task {
	return &model.Task{
		TaskID:    "task_" + time.Now().Format("150405.000"),
		UserId:    userId,
		ChannelId: channelId,
		Quota:     quota,
		Status:    model.TaskStatus(model.TaskStatusInProgress),
		Group:     "default",
		Data:      json.RawMessage(`{}`),
		CreatedAt: time.Now().Unix(),
		UpdatedAt: time.Now().Unix(),
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource:  billingSource,
			SubscriptionId: subscriptionId,
			TokenId:        tokenId,
			BillingContext: &model.TaskBillingContext{
				ModelPrice:      0.02,
				GroupRatio:      1.0,
				OriginModelName: "test-model",
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Read-back helpers
// ---------------------------------------------------------------------------

func getUserQuota(t *testing.T, id int) int {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.Select("quota").Where("id = ?", id).First(&user).Error)
	return user.Quota
}

func getUserRewardQuota(t *testing.T, id int) int {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.Select("reward_quota").Where("id = ?", id).First(&user).Error)
	return user.RewardQuota
}

func getTokenRemainQuota(t *testing.T, id int) int {
	t.Helper()
	var token model.Token
	require.NoError(t, model.DB.Select("remain_quota").Where("id = ?", id).First(&token).Error)
	return token.RemainQuota
}

func getTokenUsedQuota(t *testing.T, id int) int {
	t.Helper()
	var token model.Token
	require.NoError(t, model.DB.Select("used_quota").Where("id = ?", id).First(&token).Error)
	return token.UsedQuota
}

func getSubscriptionUsed(t *testing.T, id int) int64 {
	t.Helper()
	var sub model.UserSubscription
	require.NoError(t, model.DB.Select("amount_used").Where("id = ?", id).First(&sub).Error)
	return sub.AmountUsed
}

func getLastLog(t *testing.T) *model.Log {
	t.Helper()
	var log model.Log
	err := model.LOG_DB.Order("id desc").First(&log).Error
	if err != nil {
		return nil
	}
	return &log
}

func countLogs(t *testing.T) int64 {
	t.Helper()
	var count int64
	model.LOG_DB.Model(&model.Log{}).Count(&count)
	return count
}

// ===========================================================================
// RefundTaskQuota tests
// ===========================================================================

func TestRefundTaskQuota_Wallet(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 1, 1, 1
	const initQuota, preConsumed = 10000, 3000
	const tokenRemain = 5000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-test-key", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)

	RefundTaskQuota(ctx, task, "task failed: upstream error")

	// User quota should increase by preConsumed
	assert.Equal(t, initQuota+preConsumed, getUserQuota(t, userID))

	// Token remain_quota should increase, used_quota should decrease
	assert.Equal(t, tokenRemain+preConsumed, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, -preConsumed, getTokenUsedQuota(t, tokenID))

	// A refund log should be created
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	assert.Equal(t, preConsumed, log.Quota)
	assert.Equal(t, "test-model", log.ModelName)
}

func TestRefundTaskQuota_Subscription(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID, subID = 2, 2, 2, 1
	const preConsumed = 2000
	const subTotal, subUsed int64 = 100000, 50000
	const tokenRemain = 8000

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-key", tokenRemain)
	seedChannel(t, channelID)
	seedSubscription(t, subID, userID, subTotal, subUsed)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceSubscription, subID)

	RefundTaskQuota(ctx, task, "subscription task failed")

	// Subscription used should decrease by preConsumed
	assert.Equal(t, subUsed-int64(preConsumed), getSubscriptionUsed(t, subID))

	// Subscription billing does not reserve the token's numeric allowance.
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
}

func TestRefundTaskQuota_SubscriptionZeroTaskQuotaUsesPreConsumed(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID, subID = 205, 205, 205, 205
	const preConsumed int64 = 1
	const subUsed int64 = 50001
	const tokenRemain = 8000

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-zero-refund", tokenRemain)
	seedChannel(t, channelID)
	seedSubscription(t, subID, userID, 100000, subUsed)

	settled := preConsumed
	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "subscription-zero-task-refund",
		UserId:             userID,
		UserSubscriptionId: subID,
		ModelName:          "test-model",
		PreConsumed:        preConsumed,
		SettledAmount:      &settled,
		Status:             "consumed",
	}
	require.NoError(t, model.DB.Create(record).Error)

	// SettleBilling keeps a one-unit subscription reservation when the upstream
	// task reports actualQuota == 0, so the task row contains Quota=0 while its
	// private billing snapshot still carries the refundable pre-consume amount.
	task := makeTask(userID, channelID, 0, tokenID, BillingSourceSubscription, subID)
	task.PrivateData.SubscriptionRequestId = record.RequestId
	task.PrivateData.SubscriptionPreConsumed = preConsumed

	RefundTaskQuota(ctx, task, "subscription task failed after zero-priced submit")

	assert.Equal(t, subUsed-preConsumed, getSubscriptionUsed(t, subID))
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))
	var refunded model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?", record.RequestId).First(&refunded).Error)
	assert.NotNil(t, refunded.SettledAmount)
	assert.Equal(t, int64(0), *refunded.SettledAmount)
	assert.Equal(t, int64(1), countLogs(t))
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, int(preConsumed), log.Quota)
}

func TestRecalculateTaskQuota_SubscriptionZeroTaskQuotaUsesPreConsumedBaseline(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID, subID = 206, 206, 206, 206
	const preConsumed int64 = 1
	const subUsed int64 = 50001
	const tokenRemain = 8000
	const actualQuota = 5

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-zero-settle", tokenRemain)
	seedChannel(t, channelID)
	seedSubscription(t, subID, userID, 100000, subUsed)

	settled := preConsumed
	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "subscription-zero-task-settle",
		UserId:             userID,
		UserSubscriptionId: subID,
		ModelName:          "test-model",
		PreConsumed:        preConsumed,
		SettledAmount:      &settled,
		Status:             "consumed",
	}
	require.NoError(t, model.DB.Create(record).Error)

	task := makeTask(userID, channelID, 0, tokenID, BillingSourceSubscription, subID)
	task.PrivateData.SubscriptionRequestId = record.RequestId
	task.PrivateData.SubscriptionPreConsumed = preConsumed

	RecalculateTaskQuota(ctx, task, actualQuota, "subscription task completion")

	// The one-unit submit reservation is already included in the record.  Only
	// the four-unit completion delta should be charged.
	assert.Equal(t, subUsed+int64(actualQuota)-preConsumed, getSubscriptionUsed(t, subID))
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, actualQuota, task.Quota)
	var settledRecord model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?", record.RequestId).First(&settledRecord).Error)
	require.NotNil(t, settledRecord.SettledAmount)
	assert.Equal(t, int64(actualQuota), *settledRecord.SettledAmount)
}

func TestRefundTaskQuota_ZeroQuota(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID = 3
	seedUser(t, userID, 5000)

	task := makeTask(userID, 0, 0, 0, BillingSourceWallet, 0)

	RefundTaskQuota(ctx, task, "zero quota task")

	// No change to user quota
	assert.Equal(t, 5000, getUserQuota(t, userID))

	// No log created
	assert.Equal(t, int64(0), countLogs(t))
}

func TestRefundTaskQuota_NoToken(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 4, 4
	const initQuota, preConsumed = 10000, 1500

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0) // TokenId=0

	RefundTaskQuota(ctx, task, "no token task failed")

	// User quota refunded
	assert.Equal(t, initQuota+preConsumed, getUserQuota(t, userID))

	// Log created
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
}

func TestRefundTaskQuota_RetriesOnlyUncommittedTokenSide(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 116, 116, 116
	const reserved = 1200
	const userAfterPreConsume, tokenAfterPreConsume = 8800, 3800
	seedUser(t, userID, userAfterPreConsume)
	seedToken(t, tokenID, userID, "sk-async-refund-partial", tokenAfterPreConsume)
	seedChannel(t, channelID)
	task := makeTask(userID, channelID, reserved, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task-async-partial-refund"
	require.NoError(t, model.DB.Create(task).Error)

	oldAdjuster := taskTokenQuotaAdjuster
	t.Cleanup(func() { taskTokenQuotaAdjuster = oldAdjuster })
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, _ int) error {
		return fmt.Errorf("injected token refund failure")
	}
	RefundTaskQuota(ctx, task, "partial refund")
	assert.Equal(t, userAfterPreConsume+reserved, getUserQuota(t, userID), "funding must be refunded once")
	assert.Equal(t, tokenAfterPreConsume, getTokenRemainQuota(t, tokenID))
	assert.True(t, task.PrivateData.BillingSettlementPending)
	assert.False(t, task.PrivateData.BillingRefunded)

	var reloaded model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&reloaded).Error)
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, delta int) error {
		return model.IncreaseTokenQuota(tokenID, "sk-async-refund-partial", -delta)
	}
	RefundTaskQuota(ctx, &reloaded, "partial refund retry")
	assert.Equal(t, userAfterPreConsume+reserved, getUserQuota(t, userID), "funding refund must not be repeated")
	assert.Equal(t, tokenAfterPreConsume+reserved, getTokenRemainQuota(t, tokenID))
	assert.True(t, reloaded.PrivateData.BillingRefunded)
	assert.False(t, reloaded.PrivateData.BillingSettlementPending)

	// A duplicate retry after full completion is a no-op.
	RefundTaskQuota(ctx, &reloaded, "duplicate refund")
	assert.Equal(t, userAfterPreConsume+reserved, getUserQuota(t, userID))
	assert.Equal(t, tokenAfterPreConsume+reserved, getTokenRemainQuota(t, tokenID))
}

// ===========================================================================
// RecalculateTaskQuota tests
// ===========================================================================

func TestRecalculate_PositiveDelta(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 10, 10, 10
	const initQuota, preConsumed = 10000, 2000
	const actualQuota = 3000 // under-charged by 1000
	const tokenRemain = 5000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-recalc-pos", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)

	RecalculateTaskQuota(ctx, task, actualQuota, "adaptor adjustment")

	// User quota should decrease by the delta (1000 additional charge)
	assert.Equal(t, initQuota-(actualQuota-preConsumed), getUserQuota(t, userID))

	// Token should also be charged the delta
	assert.Equal(t, tokenRemain-(actualQuota-preConsumed), getTokenRemainQuota(t, tokenID))

	// task.Quota should be updated to actualQuota
	assert.Equal(t, actualQuota, task.Quota)

	// Log type should be Consume (additional charge)
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, actualQuota-preConsumed, log.Quota)
}

func TestRecalculate_NegativeDelta(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 11, 11, 11
	const initQuota, preConsumed = 10000, 5000
	const actualQuota = 3000 // over-charged by 2000
	const tokenRemain = 5000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-recalc-neg", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)

	RecalculateTaskQuota(ctx, task, actualQuota, "adaptor adjustment")

	// User quota should increase by abs(delta) = 2000 (refund overpayment)
	assert.Equal(t, initQuota+(preConsumed-actualQuota), getUserQuota(t, userID))

	// Token should be refunded the difference
	assert.Equal(t, tokenRemain+(preConsumed-actualQuota), getTokenRemainQuota(t, tokenID))

	// task.Quota updated
	assert.Equal(t, actualQuota, task.Quota)

	// Log type should be Refund
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	assert.Equal(t, preConsumed-actualQuota, log.Quota)
}

func TestRecalculate_ZeroDelta(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID = 12
	const initQuota, preConsumed = 10000, 3000

	seedUser(t, userID, initQuota)

	task := makeTask(userID, 0, preConsumed, 0, BillingSourceWallet, 0)

	RecalculateTaskQuota(ctx, task, preConsumed, "exact match")

	// No change to user quota
	assert.Equal(t, initQuota, getUserQuota(t, userID))

	// No log created (delta is zero)
	assert.Equal(t, int64(0), countLogs(t))
}

func TestRecalculate_ActualQuotaZero(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID = 13
	const initQuota = 10000

	seedUser(t, userID, initQuota)

	task := makeTask(userID, 0, 5000, 0, BillingSourceWallet, 0)

	RecalculateTaskQuota(ctx, task, 0, "zero actual")

	// No change (early return)
	assert.Equal(t, initQuota, getUserQuota(t, userID))
	assert.Equal(t, int64(0), countLogs(t))
}

func TestRecalculate_Subscription_NegativeDelta(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID, subID = 14, 14, 14, 2
	const preConsumed = 5000
	const actualQuota = 2000 // over-charged by 3000
	const subTotal, subUsed int64 = 100000, 50000
	const tokenRemain = 8000

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-recalc", tokenRemain)
	seedChannel(t, channelID)
	seedSubscription(t, subID, userID, subTotal, subUsed)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceSubscription, subID)

	RecalculateTaskQuota(ctx, task, actualQuota, "subscription over-charge")

	// Subscription used should decrease by delta (refund 3000)
	assert.Equal(t, subUsed-int64(preConsumed-actualQuota), getSubscriptionUsed(t, subID))

	// Subscription billing does not adjust token quota, including negative
	// settlement deltas.
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))

	assert.Equal(t, actualQuota, task.Quota)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
}

// TestRecalculateTaskQuota_RetriesOnlyUncommittedTokenSide verifies that an
// asynchronous settlement remains recoverable when funding succeeds but the
// token store fails.  The task row is reloaded between attempts to exercise
// the durable billing checkpoint rather than in-memory state only.
func TestRecalculateTaskQuota_RetriesOnlyUncommittedTokenSide(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 115, 115, 115
	const preConsumed, actualQuota = 1000, 1500
	const userAfterPreConsume, tokenAfterPreConsume = 9000, 4000
	seedUser(t, userID, userAfterPreConsume)
	seedToken(t, tokenID, userID, "sk-async-partial", tokenAfterPreConsume)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task-async-partial-settlement"
	require.NoError(t, model.DB.Create(task).Error)

	attempts := 0
	oldAdjuster := taskTokenQuotaAdjuster
	t.Cleanup(func() { taskTokenQuotaAdjuster = oldAdjuster })
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, _ int) error {
		attempts++
		if attempts == 1 {
			return fmt.Errorf("injected token persistence failure")
		}
		return nil
	}

	RecalculateTaskQuota(ctx, task, actualQuota, "partial settlement")
	assert.Equal(t, userAfterPreConsume-500, getUserQuota(t, userID), "funding side must commit once")
	assert.Equal(t, tokenAfterPreConsume, getTokenRemainQuota(t, tokenID), "failed token side must remain unchanged")
	assert.Equal(t, preConsumed, task.Quota, "task quota is not advanced until both sides commit")
	assert.True(t, task.PrivateData.BillingSettlementPending)
	assert.Equal(t, actualQuota, task.PrivateData.BillingSettlementTarget)
	assert.Equal(t, actualQuota, task.PrivateData.BillingSettlementFundingAmount)
	assert.Equal(t, preConsumed, task.PrivateData.BillingSettlementTokenAmount)

	var reloaded model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&reloaded).Error)
	assert.True(t, reloaded.PrivateData.BillingSettlementPending, "checkpoint must survive process restart")

	// The retry succeeds on the token side.  Funding must not be charged again.
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, delta int) error {
		attempts++
		return model.DecreaseTokenQuota(tokenID, "sk-async-partial", delta)
	}
	RecalculateTaskQuota(ctx, &reloaded, actualQuota, "partial settlement retry")

	assert.Equal(t, userAfterPreConsume-500, getUserQuota(t, userID), "funding must not be double charged")
	assert.Equal(t, tokenAfterPreConsume-500, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, actualQuota, reloaded.Quota)
	assert.False(t, reloaded.PrivateData.BillingSettlementPending)
	var persisted model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&persisted).Error)
	assert.False(t, persisted.PrivateData.BillingSettlementPending)
}

func TestRetryPendingTaskBilling_ResumesTerminalSuccess(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 117, 117, 117
	const preConsumed, actualQuota = 1000, 1500
	const userAfterPreConsume, tokenAfterPreConsume = 9000, 4000
	seedUser(t, userID, userAfterPreConsume)
	seedToken(t, tokenID, userID, "sk-terminal-success", tokenAfterPreConsume)
	seedChannel(t, channelID)
	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task-terminal-success-recovery"
	task.Status = model.TaskStatusSuccess
	require.NoError(t, model.DB.Create(task).Error)

	oldAdjuster := taskTokenQuotaAdjuster
	t.Cleanup(func() { taskTokenQuotaAdjuster = oldAdjuster })
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, _ int) error {
		return fmt.Errorf("injected terminal token failure")
	}
	RecalculateTaskQuota(ctx, task, actualQuota, "terminal partial settlement")
	assert.True(t, task.PrivateData.BillingSettlementPending)
	assert.Equal(t, userAfterPreConsume-500, getUserQuota(t, userID))

	var reloaded model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&reloaded).Error)
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, delta int) error {
		return model.DecreaseTokenQuota(tokenID, "sk-terminal-success", delta)
	}
	assert.Equal(t, 1, RetryPendingTaskBilling(ctx, 20))
	assert.Equal(t, userAfterPreConsume-500, getUserQuota(t, userID), "recovery must not double charge funding")
	assert.Equal(t, tokenAfterPreConsume-500, getTokenRemainQuota(t, tokenID))
	var persisted model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&persisted).Error)
	assert.False(t, persisted.PrivateData.BillingSettlementPending)
	assert.Equal(t, actualQuota, persisted.Quota)
}

func TestRetryPendingTaskBilling_ResumesTerminalFailureRefund(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 118, 118, 118
	const reserved = 1200
	const userAfterPreConsume, tokenAfterPreConsume = 8800, 3800
	seedUser(t, userID, userAfterPreConsume)
	seedToken(t, tokenID, userID, "sk-terminal-failure", tokenAfterPreConsume)
	seedChannel(t, channelID)
	task := makeTask(userID, channelID, reserved, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task-terminal-failure-recovery"
	task.Status = model.TaskStatusFailure
	require.NoError(t, model.DB.Create(task).Error)

	oldAdjuster := taskTokenQuotaAdjuster
	t.Cleanup(func() { taskTokenQuotaAdjuster = oldAdjuster })
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, _ int) error {
		return fmt.Errorf("injected terminal refund token failure")
	}
	RefundTaskQuota(ctx, task, "terminal partial refund")
	assert.True(t, task.PrivateData.BillingSettlementPending)
	assert.Equal(t, userAfterPreConsume+reserved, getUserQuota(t, userID))

	var reloaded model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&reloaded).Error)
	taskTokenQuotaAdjuster = func(_ context.Context, _ *model.Task, delta int) error {
		return model.IncreaseTokenQuota(tokenID, "sk-terminal-failure", -delta)
	}
	assert.Equal(t, 1, RetryPendingTaskBilling(ctx, 20))
	assert.Equal(t, userAfterPreConsume+reserved, getUserQuota(t, userID), "recovery must not double refund funding")
	assert.Equal(t, tokenAfterPreConsume+reserved, getTokenRemainQuota(t, tokenID))
	var persisted model.Task
	require.NoError(t, model.DB.Where("id = ?", task.ID).First(&persisted).Error)
	assert.True(t, persisted.PrivateData.BillingRefunded)
	assert.False(t, persisted.PrivateData.BillingSettlementPending)
}

// ===========================================================================
// CAS + Billing integration tests
// Simulates the flow in updateVideoSingleTask (service/task_polling.go)
// ===========================================================================

// simulatePollBilling reproduces the CAS + billing logic from updateVideoSingleTask.
// It takes a persisted task (already in DB), applies the new status, and performs
// the conditional update + billing exactly as the polling loop does.
func simulatePollBilling(ctx context.Context, task *model.Task, newStatus model.TaskStatus, actualQuota int) {
	snap := task.Snapshot()

	shouldRefund := false
	shouldSettle := false
	quota := task.Quota

	task.Status = newStatus
	switch string(newStatus) {
	case model.TaskStatusSuccess:
		task.Progress = "100%"
		task.FinishTime = 9999
		shouldSettle = true
	case model.TaskStatusFailure:
		task.Progress = "100%"
		task.FinishTime = 9999
		task.FailReason = "upstream error"
		if quota != 0 {
			shouldRefund = true
		}
	default:
		task.Progress = "50%"
	}

	isDone := task.Status == model.TaskStatus(model.TaskStatusSuccess) || task.Status == model.TaskStatus(model.TaskStatusFailure)
	if isDone && snap.Status != task.Status {
		won, err := task.UpdateWithStatus(snap.Status)
		if err != nil {
			shouldRefund = false
			shouldSettle = false
		} else if !won {
			shouldRefund = false
			shouldSettle = false
		}
	} else if !snap.Equal(task.Snapshot()) {
		_, _ = task.UpdateWithStatus(snap.Status)
	}

	if shouldSettle && actualQuota > 0 {
		RecalculateTaskQuota(ctx, task, actualQuota, "test settle")
	}
	if shouldRefund {
		RefundTaskQuota(ctx, task, task.FailReason)
	}
}

func TestCASGuardedRefund_Win(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 20, 20, 20
	const initQuota, preConsumed = 10000, 4000
	const tokenRemain = 6000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-cas-refund-win", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatus(model.TaskStatusInProgress)
	require.NoError(t, model.DB.Create(task).Error)

	simulatePollBilling(ctx, task, model.TaskStatus(model.TaskStatusFailure), 0)

	// CAS wins: task in DB should now be FAILURE
	var reloaded model.Task
	require.NoError(t, model.DB.First(&reloaded, task.ID).Error)
	assert.EqualValues(t, model.TaskStatusFailure, reloaded.Status)

	// Refund should have happened
	assert.Equal(t, initQuota+preConsumed, getUserQuota(t, userID))
	assert.Equal(t, tokenRemain+preConsumed, getTokenRemainQuota(t, tokenID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
}

func TestCASGuardedRefund_Lose(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 21, 21, 21
	const initQuota, preConsumed = 10000, 4000
	const tokenRemain = 6000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-cas-refund-lose", tokenRemain)
	seedChannel(t, channelID)

	// Create task with IN_PROGRESS in DB
	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatus(model.TaskStatusInProgress)
	require.NoError(t, model.DB.Create(task).Error)

	// Simulate another process already transitioning to FAILURE
	model.DB.Model(&model.Task{}).Where("id = ?", task.ID).Update("status", model.TaskStatusFailure)

	// Our process still has the old in-memory state (IN_PROGRESS) and tries to transition
	// task.Status is still IN_PROGRESS in the snapshot
	simulatePollBilling(ctx, task, model.TaskStatus(model.TaskStatusFailure), 0)

	// CAS lost: user quota should NOT change (no double refund)
	assert.Equal(t, initQuota, getUserQuota(t, userID))
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))

	// No billing log should be created
	assert.Equal(t, int64(0), countLogs(t))
}

func TestCASGuardedSettle_Win(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 22, 22, 22
	const initQuota, preConsumed = 10000, 5000
	const actualQuota = 3000 // over-charged, should get partial refund
	const tokenRemain = 8000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-cas-settle-win", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatus(model.TaskStatusInProgress)
	require.NoError(t, model.DB.Create(task).Error)

	simulatePollBilling(ctx, task, model.TaskStatus(model.TaskStatusSuccess), actualQuota)

	// CAS wins: task should be SUCCESS
	var reloaded model.Task
	require.NoError(t, model.DB.First(&reloaded, task.ID).Error)
	assert.EqualValues(t, model.TaskStatusSuccess, reloaded.Status)

	// Settlement should refund the over-charge (5000 - 3000 = 2000 back to user)
	assert.Equal(t, initQuota+(preConsumed-actualQuota), getUserQuota(t, userID))
	assert.Equal(t, tokenRemain+(preConsumed-actualQuota), getTokenRemainQuota(t, tokenID))

	// task.Quota should be updated to actualQuota
	assert.Equal(t, actualQuota, task.Quota)
}

func TestNonTerminalUpdate_NoBilling(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 23, 23
	const initQuota, preConsumed = 10000, 3000

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.Status = model.TaskStatus(model.TaskStatusInProgress)
	task.Progress = "20%"
	require.NoError(t, model.DB.Create(task).Error)

	// Simulate a non-terminal poll update (still IN_PROGRESS, progress changed)
	simulatePollBilling(ctx, task, model.TaskStatus(model.TaskStatusInProgress), 0)

	// User quota should NOT change
	assert.Equal(t, initQuota, getUserQuota(t, userID))

	// No billing log
	assert.Equal(t, int64(0), countLogs(t))

	// Task progress should be updated in DB
	var reloaded model.Task
	require.NoError(t, model.DB.First(&reloaded, task.ID).Error)
	assert.Equal(t, "50%", reloaded.Progress)
}

// ===========================================================================
// Mock adaptor for settleTaskBillingOnComplete tests
// ===========================================================================

type mockAdaptor struct {
	adjustReturn int
}

func (m *mockAdaptor) Init(_ *relaycommon.RelayInfo) {}
func (m *mockAdaptor) FetchTask(string, string, map[string]any, string) (*http.Response, error) {
	return nil, nil
}
func (m *mockAdaptor) ParseTaskResult([]byte) (*relaycommon.TaskInfo, error) { return nil, nil }
func (m *mockAdaptor) AdjustBillingOnComplete(_ *model.Task, _ *relaycommon.TaskInfo) int {
	return m.adjustReturn
}

// ===========================================================================
// PerCallBilling tests — settleTaskBillingOnComplete
// ===========================================================================

func TestSettle_PerCallBilling_SkipsAdaptorAdjust(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 30, 30, 30
	const initQuota, preConsumed = 10000, 5000
	const tokenRemain = 8000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-percall-adaptor", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.PrivateData.BillingContext.PerCallBilling = true

	adaptor := &mockAdaptor{adjustReturn: 2000}
	taskResult := &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}

	settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)

	// Per-call: no adjustment despite adaptor returning 2000
	assert.Equal(t, initQuota, getUserQuota(t, userID))
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, preConsumed, task.Quota)
	assert.Equal(t, int64(0), countLogs(t))
}

func TestSettle_PerCallBilling_SkipsTotalTokens(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 31, 31, 31
	const initQuota, preConsumed = 10000, 4000
	const tokenRemain = 7000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-percall-tokens", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.PrivateData.BillingContext.PerCallBilling = true

	adaptor := &mockAdaptor{adjustReturn: 0}
	taskResult := &relaycommon.TaskInfo{Status: model.TaskStatusSuccess, TotalTokens: 9999}

	settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)

	// Per-call: no recalculation by tokens
	assert.Equal(t, initQuota, getUserQuota(t, userID))
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, preConsumed, task.Quota)
	assert.Equal(t, int64(0), countLogs(t))
}

func TestSettle_NonPerCall_AdaptorAdjustWorks(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 32, 32, 32
	const initQuota, preConsumed = 10000, 5000
	const adaptorQuota = 3000
	const tokenRemain = 8000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-nonpercall-adj", tokenRemain)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	// PerCallBilling defaults to false

	adaptor := &mockAdaptor{adjustReturn: adaptorQuota}
	taskResult := &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}

	settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)

	// Non-per-call: adaptor adjustment applies (refund 2000)
	assert.Equal(t, initQuota+(preConsumed-adaptorQuota), getUserQuota(t, userID))
	assert.Equal(t, tokenRemain+(preConsumed-adaptorQuota), getTokenRemainQuota(t, tokenID))
	assert.Equal(t, adaptorQuota, task.Quota)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
}

func TestMainConsumeRebate_AllInvitersAndIdempotent(t *testing.T) {
	truncate(t)
	oldRatio := common.InviteTopupRebateRatio
	common.InviteTopupRebateRatio = 10
	t.Cleanup(func() { common.InviteTopupRebateRatio = oldRatio })

	const inviterID, inviteeID = 101, 102
	seedUser(t, inviterID, 0)
	seedUser(t, inviteeID, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", inviteeID).Update("inviter_id", inviterID).Error)

	ctx := &model.ConsumeRebateContext{ProviderId: 0, PublicModelName: "test-model", BaseModelName: "test-model"}
	_, rebate, err := model.ApplyInviteConsumeRebate(inviteeID, "main-rebate-request", 1000, ctx)
	require.NoError(t, err)
	assert.Equal(t, 100, rebate)
	assert.Equal(t, 100, getUserQuota(t, inviterID))
	assert.Equal(t, 100, getUserRewardQuota(t, inviterID))

	// The inviter qualification flag remains at its default 0, but main-site
	// users still participate. Repeating the same settlement must not pay twice.
	_, _, err = model.ApplyInviteConsumeRebate(inviteeID, "main-rebate-request", 1000, ctx)
	require.NoError(t, err)
	assert.Equal(t, 100, getUserQuota(t, inviterID))
	var count int64
	require.NoError(t, model.DB.Model(&model.ConsumeRebate{}).Where("request_id = ?", "main-rebate-request").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestMainConsumeRebate_RejectsCrossSiteInviter(t *testing.T) {
	truncate(t)
	oldRatio := common.InviteTopupRebateRatio
	common.InviteTopupRebateRatio = 10
	t.Cleanup(func() { common.InviteTopupRebateRatio = oldRatio })

	const inviterID, inviteeID = 103, 104
	inviter := &model.User{Id: inviterID, ProviderId: 1, Username: "provider_inviter", AffCode: "provider-aff", Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(inviter).Error)
	seedUser(t, inviteeID, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", inviteeID).Update("inviter_id", inviterID).Error)

	_, rebate, err := model.ApplyInviteConsumeRebate(inviteeID, "cross-site-request", 1000, &model.ConsumeRebateContext{ProviderId: 0})
	require.NoError(t, err)
	assert.Zero(t, rebate)
	assert.Equal(t, 0, getUserQuota(t, inviterID))
}

func TestProviderConsumeRebate_StillRequiresQualification(t *testing.T) {
	truncate(t)
	const providerID, inviterID, inviteeID = 3, 111, 112
	inviter := &model.User{Id: inviterID, ProviderId: providerID, Username: "provider_inviter", AffCode: "provider-111", Status: common.UserStatusEnabled}
	invitee := &model.User{Id: inviteeID, ProviderId: providerID, Username: "provider_invitee", AffCode: "provider-112", InviterId: inviterID, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(inviter).Error)
	require.NoError(t, model.DB.Create(invitee).Error)
	pricing := &model.ProviderModelPricing{
		ProviderId:               providerID,
		PublicModelName:          "public-model",
		BaseModelName:            "base-model",
		Enabled:                  true,
		ConsumeRebateRatioLevel1: 10,
	}
	require.NoError(t, model.DB.Create(pricing).Error)
	ctx := &model.ConsumeRebateContext{ProviderId: providerID, ProviderPricingId: pricing.Id, PublicModelName: pricing.PublicModelName}

	_, rebate, err := model.ApplyInviteConsumeRebate(inviteeID, "provider-disabled-request", 1000, ctx)
	require.NoError(t, err)
	assert.Zero(t, rebate)
	assert.Equal(t, 0, getUserQuota(t, inviterID))

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", inviterID).Update("invite_consume_rebate_enabled", 1).Error)
	_, rebate, err = model.ApplyInviteConsumeRebate(inviteeID, "provider-enabled-request", 1000, ctx)
	require.NoError(t, err)
	assert.Equal(t, 100, rebate)
	assert.Equal(t, 100, getUserQuota(t, inviterID))
}

func TestRefundTaskQuota_PreservesWalletFundingBreakdown(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	const userID = 105
	seedUser(t, userID, 0)

	task := makeTask(userID, 0, 1000, 0, BillingSourceWallet, 0)
	task.PrivateData.WalletQuotaBreakdownRecorded = true
	task.PrivateData.WalletRewardUsed = 600
	task.PrivateData.WalletPaidUsed = 400

	RefundTaskQuota(ctx, task, "task failed")

	assert.Equal(t, 1000, getUserQuota(t, userID))
	assert.Equal(t, 600, getUserRewardQuota(t, userID))
	assert.Zero(t, task.PrivateData.WalletRewardUsed)
	assert.Zero(t, task.PrivateData.WalletPaidUsed)
	assert.True(t, task.PrivateData.ConsumeRebateSettled)
}

func TestFinalizeTaskConsumeRebate_UsesFinalPaidQuota(t *testing.T) {
	truncate(t)
	oldRatio := common.InviteTopupRebateRatio
	common.InviteTopupRebateRatio = 10
	t.Cleanup(func() { common.InviteTopupRebateRatio = oldRatio })

	ctx := context.Background()
	const inviterID, inviteeID = 106, 107
	seedUser(t, inviterID, 0)
	seedUser(t, inviteeID, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", inviteeID).Update("inviter_id", inviterID).Error)

	// The task originally consumed reward=600 and paid=400. Its final charge is
	// reduced from 1000 to 700, so the paid tail is refunded first and only 100
	// paid quota remains eligible for rebate.
	task := makeTask(inviteeID, 0, 1000, 0, BillingSourceWallet, 0)
	task.TaskID = "task-final-paid-snapshot"
	task.PrivateData.WalletQuotaBreakdownRecorded = true
	task.PrivateData.WalletRewardUsed = 600
	task.PrivateData.WalletPaidUsed = 400

	RecalculateTaskQuota(ctx, task, 700, "final adjustment")
	FinalizeTaskConsumeRebate(ctx, task)
	FinalizeTaskConsumeRebate(ctx, task)

	assert.Equal(t, 300, getUserQuota(t, inviteeID))
	assert.Equal(t, 0, getUserRewardQuota(t, inviteeID))
	assert.Equal(t, 600, task.PrivateData.WalletRewardUsed)
	assert.Equal(t, 100, task.PrivateData.WalletPaidUsed)
	assert.Equal(t, 10, getUserQuota(t, inviterID))
	assert.Equal(t, 10, getUserRewardQuota(t, inviterID))
	assert.True(t, task.PrivateData.ConsumeRebateSettled)
}

func TestRefundMidjourneyQuota_PreservesWalletFundingBreakdown(t *testing.T) {
	truncate(t)
	const userID = 108
	seedUser(t, userID, 0)
	task := &model.Midjourney{
		UserId:                       userID,
		Quota:                        1000,
		WalletRewardUsed:             700,
		WalletPaidUsed:               300,
		WalletQuotaBreakdownRecorded: 1,
	}

	require.NoError(t, RefundMidjourneyQuota(task))
	assert.Equal(t, 1000, getUserQuota(t, userID))
	assert.Equal(t, 700, getUserRewardQuota(t, userID))
	assert.Zero(t, task.WalletRewardUsed)
	assert.Zero(t, task.WalletPaidUsed)
	assert.Equal(t, 1, task.ConsumeRebateSettled)
}

func TestFinalizeMidjourneyConsumeRebate_AppliesOnce(t *testing.T) {
	truncate(t)
	oldRatio := common.InviteTopupRebateRatio
	common.InviteTopupRebateRatio = 10
	t.Cleanup(func() { common.InviteTopupRebateRatio = oldRatio })

	const inviterID, inviteeID = 109, 110
	seedUser(t, inviterID, 0)
	seedUser(t, inviteeID, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", inviteeID).Update("inviter_id", inviterID).Error)
	task := &model.Midjourney{
		UserId:                       inviteeID,
		MjId:                         "mj-final-rebate",
		Action:                       "IMAGINE",
		Quota:                        1000,
		WalletRewardUsed:             500,
		WalletPaidUsed:               500,
		WalletQuotaBreakdownRecorded: 1,
	}

	FinalizeMidjourneyConsumeRebate(context.Background(), task)
	FinalizeMidjourneyConsumeRebate(context.Background(), task)

	assert.Equal(t, 50, getUserQuota(t, inviterID))
	assert.Equal(t, 50, getUserRewardQuota(t, inviterID))
	assert.Equal(t, 1, task.ConsumeRebateSettled)
}

func TestTaskAdjustFundingPaidOnlyUsesQuotaMinusReward(t *testing.T) {
	truncate(t)
	const userID = 111
	require.NoError(t, model.DB.Create(&model.User{
		Id: userID, Username: "paid-only-task-user", AffCode: "paid-only-task-aff",
		Quota: 100, RewardQuota: 60, Status: common.UserStatusEnabled,
	}).Error)
	task := makeTask(userID, 0, 0, 0, BillingSourceWallet, 0)
	task.PrivateData.WalletQuotaBreakdownRecorded = true
	task.PrivateData.BillingContext.WalletPaidOnly = true

	require.NoError(t, taskAdjustFunding(task, 30))
	assert.Equal(t, 70, getUserQuota(t, userID))
	assert.Equal(t, 60, getUserRewardQuota(t, userID))
	assert.Equal(t, 30, task.PrivateData.WalletPaidUsed)
	assert.Zero(t, task.PrivateData.WalletRewardUsed)

	err := taskAdjustFunding(task, 11)
	require.ErrorIs(t, err, model.ErrInsufficientUserPaidQuota)
	assert.Equal(t, 70, getUserQuota(t, userID))
	assert.Equal(t, 60, getUserRewardQuota(t, userID))
}
