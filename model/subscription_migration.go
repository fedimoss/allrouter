package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The regular application migrations are intentionally disabled in
// model/main.go.  Subscription enforcement, however, needs a small set of
// columns that may not exist in installations created by an older release.
// These schema-only models keep the startup migration limited to subscription
// tables and avoid inheriting the model tags whose TEXT defaults are rejected
// by MySQL 5.7.
type subscriptionPlanSchema struct {
	Id                      int     `gorm:"primaryKey"`
	ProviderId              int     `gorm:"type:int;not null;default:0;index;index:idx_subscription_plan_purchase_group,priority:1"`
	Title                   string  `gorm:"type:varchar(128);not null"`
	Subtitle                string  `gorm:"type:varchar(255);default:''"`
	ChipBgColor             string  `gorm:"type:varchar(32);not null;default:''"`
	ChipTextColor           string  `gorm:"type:varchar(32);not null;default:''"`
	PriceAmount             float64 `gorm:"type:decimal(10,6);not null;default:0"`
	Currency                string  `gorm:"type:varchar(8);not null;default:'USD'"`
	DurationUnit            string  `gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue           int     `gorm:"type:int;not null;default:1"`
	CustomSeconds           int64   `gorm:"type:bigint;not null;default:0"`
	Enabled                 bool    `gorm:"default:true"`
	SortOrder               int     `gorm:"type:int;default:0"`
	AllowPurchase           int     `gorm:"type:int;default:1"`
	ModelLimits             string  `gorm:"type:text"`
	ModelGroup              string  `gorm:"type:varchar(64);not null;default:''"`
	StripePriceId           string  `gorm:"type:varchar(128);default:''"`
	StripePriceCnyId        string  `gorm:"type:varchar(128);default:''"`
	CreemProductId          string  `gorm:"type:varchar(128);default:''"`
	WaffoPancakeProductId   string  `gorm:"type:varchar(128);default:''"`
	MaxPurchasePerUser      int     `gorm:"type:int;default:0"`
	PurchaseLimitGroup      string  `gorm:"type:varchar(64);not null;default:'';index:idx_subscription_plan_purchase_group,priority:2"`
	TotalPurchaseLimit      int64   `gorm:"type:bigint;not null;default:0"`
	IssuedCount             int64   `gorm:"type:bigint;not null;default:0"`
	ReservedCount           int64   `gorm:"type:bigint;not null;default:0"`
	UpgradeGroup            string  `gorm:"type:varchar(64);default:''"`
	TotalAmount             int64   `gorm:"type:bigint;not null;default:0"`
	QuotaResetPeriod        string  `gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64   `gorm:"type:bigint;default:0"`
	QuotaWindowMode         string  `gorm:"type:varchar(16);not null;default:'legacy'"`
	FiveHourAmount          int64   `gorm:"type:bigint;not null;default:0"`
	FiveHourWindowSeconds   int64   `gorm:"type:bigint;not null;default:0"`
	WeeklyAmount            int64   `gorm:"type:bigint;not null;default:0"`
	QuotaWindows            string  `gorm:"type:text"`
	CreatedAt               int64   `gorm:"type:bigint"`
	UpdatedAt               int64   `gorm:"type:bigint"`
}

func (subscriptionPlanSchema) TableName() string { return "subscription_plans" }

type subscriptionOrderSchema struct {
	Id               int `gorm:"primaryKey"`
	UserId           int `gorm:"index"`
	PlanId           int `gorm:"index"`
	ProviderId       int `gorm:"type:int;not null;default:0;index"`
	Money            float64
	Currency         string  `gorm:"type:varchar(10);default:''"`
	OriginalMoney    float64 `gorm:"type:decimal(18,6);default:0"`
	TradeNo          string  `gorm:"type:varchar(255);uniqueIndex"`
	PaymentMethod    string  `gorm:"type:varchar(50)"`
	PaymentProvider  string  `gorm:"type:varchar(50);default:''"`
	PaymentProductId string  `gorm:"type:varchar(128);default:''"`
	PlanSnapshot     string  `gorm:"type:text"`
	Status           string
	CreateTime       int64
	CompleteTime     int64
	StockStatus      string `gorm:"type:varchar(16);not null;default:'';index;index:idx_subscription_orders_reserved_stock_expiry,priority:2"`
	StockExpiresAt   int64  `gorm:"type:bigint;not null;default:0;index;index:idx_subscription_orders_reserved_stock_expiry,priority:1"`
	ProviderPayload  string `gorm:"type:text"`
}

func (subscriptionOrderSchema) TableName() string { return "subscription_orders" }

type userSubscriptionSchema struct {
	Id                              int    `gorm:"primaryKey"`
	UserId                          int    `gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId                          int    `gorm:"index"`
	ProviderId                      int    `gorm:"type:int;not null;default:0;index"`
	AmountTotal                     int64  `gorm:"type:bigint;not null;default:0"`
	AmountUsed                      int64  `gorm:"type:bigint;not null;default:0"`
	StartTime                       int64  `gorm:"type:bigint"`
	EndTime                         int64  `gorm:"type:bigint;index;index:idx_user_sub_active,priority:3"`
	Status                          string `gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2"`
	Source                          string `gorm:"type:varchar(32);default:'order'"`
	LastResetTime                   int64  `gorm:"type:bigint;default:0"`
	NextResetTime                   int64  `gorm:"type:bigint;default:0;index"`
	UpgradeGroup                    string `gorm:"type:varchar(64);default:''"`
	PrevUserGroup                   string `gorm:"type:varchar(64);default:''"`
	QuotaWindowMode                 string `gorm:"type:varchar(16);not null;default:'legacy'"`
	FiveHourAmount                  int64  `gorm:"type:bigint;not null;default:0"`
	FiveHourWindowSeconds           int64  `gorm:"type:bigint;not null;default:0"`
	WeeklyAmount                    int64  `gorm:"type:bigint;not null;default:0"`
	QuotaResetPeriodSnapshot        string `gorm:"type:varchar(16);default:''"`
	QuotaResetCustomSecondsSnapshot int64  `gorm:"type:bigint;default:0"`
	QuotaWindowsSnapshot            string `gorm:"type:text"`
	PlanPolicySnapshotVersion       int    `gorm:"type:int;not null;default:0"`
	ModelLimitsSnapshot             string `gorm:"type:text"`
	ModelGroupSnapshot              string `gorm:"type:varchar(64);not null;default:''"`
	PlanTitleSnapshot               string `gorm:"type:varchar(255);not null;default:''"`
	CreatedAt                       int64  `gorm:"type:bigint"`
	UpdatedAt                       int64  `gorm:"type:bigint"`
}

func (userSubscriptionSchema) TableName() string { return "user_subscriptions" }

type subscriptionPreConsumeSchema struct {
	Id                 int    `gorm:"primaryKey"`
	RequestId          string `gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `gorm:"index"`
	UserSubscriptionId int    `gorm:"index;index:idx_sub_pre_consume_window,priority:1"`
	ModelName          string `gorm:"type:varchar(255);default:'';index"`
	QuotaType          int    `gorm:"type:int;default:0"`
	PreConsumed        int64  `gorm:"type:bigint;not null;default:0"`
	SettledAmount      *int64 `gorm:"type:bigint"`
	SettledAt          int64  `gorm:"type:bigint;default:0"`
	Status             string `gorm:"type:varchar(32);index;index:idx_sub_pre_consume_window,priority:2"`
	CreatedAt          int64  `gorm:"type:bigint;index:idx_sub_pre_consume_window,priority:3"`
	UpdatedAt          int64  `gorm:"type:bigint;index"`
}

func (subscriptionPreConsumeSchema) TableName() string { return "subscription_pre_consume_records" }

// cryptoTransactionSchema contains only the additive checkout snapshot field
// needed by subscription-backed crypto payments.  The global startup
// AutoMigrate is intentionally disabled in this project, so this schema is
// upgraded explicitly alongside the subscription tables.
type cryptoTransactionSchema struct {
	Id            int `gorm:"primaryKey"`
	TokenDecimals int `gorm:"type:int;not null;default:0"`
}

func (cryptoTransactionSchema) TableName() string { return "crypto_transactions" }

// migrateSubscriptionSchema performs the only startup schema maintenance that
// the subscription feature requires. It is intentionally separate from the
// project's disabled global AutoMigrate so unrelated tables are untouched.
// AutoMigrate is used with schema-only models whose TEXT columns have no
// defaults, keeping the operation valid on MySQL 5.7 as well as SQLite and
// PostgreSQL.
func migrateSubscriptionSchema() error {
	if DB == nil {
		return errors.New("database is not initialized")
	}

	// SQLite's existing subscription_plans table needs a small hand-written
	// upgrade because older SQLite versions cannot add several NOT NULL columns
	// through GORM's normal ALTER path. The helper is idempotent.
	if common.UsingSQLite {
		if err := ensureSubscriptionPlanTableSQLite(); err != nil {
			return fmt.Errorf("migrate subscription_plans: %w", err)
		}
		if err := ensureSQLiteSubscriptionTables(); err != nil {
			return err
		}
		// Midjourney tasks live in a legacy table that is intentionally outside
		// the subscription table set.  When that table exists, add only the
		// billing snapshot columns needed by subscription-backed submissions;
		// never create a partial Midjourney table on a fresh installation.
		if err := ensureMidjourneyBillingSchema(); err != nil {
			return err
		}
	} else {
		models := []any{
			&subscriptionPlanSchema{},
			&subscriptionOrderSchema{},
			&userSubscriptionSchema{},
			&subscriptionPreConsumeSchema{},
		}
		for _, schema := range models {
			if err := DB.AutoMigrate(schema); err != nil {
				return fmt.Errorf("migrate subscription schema %T: %w", schema, err)
			}
		}
		if err := ensureMidjourneyBillingSchema(); err != nil {
			return err
		}
	}
	if err := ensureCryptoTransactionSchema(); err != nil {
		return err
	}

	return backfillSubscriptionSchema()
}

// ensureCryptoTransactionSchema adds TokenDecimals to existing crypto
// transaction tables.  New installations get it from the normal model
// definition; this helper is for deployments where global AutoMigrate is
// disabled.  It is intentionally a no-op when the optional crypto table does
// not exist yet.
func ensureCryptoTransactionSchema() error {
	if DB == nil || !DB.Migrator().HasTable("crypto_transactions") {
		return nil
	}
	if common.UsingSQLite {
		var cols []struct {
			Name string `gorm:"column:name"`
		}
		if err := DB.Raw("PRAGMA table_info(`crypto_transactions`)").Scan(&cols).Error; err != nil {
			return fmt.Errorf("inspect SQLite crypto_transactions: %w", err)
		}
		for _, col := range cols {
			if col.Name == "token_decimals" {
				return nil
			}
		}
		if err := DB.Exec("ALTER TABLE `crypto_transactions` ADD COLUMN `token_decimals` integer NOT NULL DEFAULT 0").Error; err != nil {
			return fmt.Errorf("add SQLite crypto_transactions.token_decimals: %w", err)
		}
		return nil
	}
	if DB.Migrator().HasColumn(&cryptoTransactionSchema{}, "TokenDecimals") {
		return nil
	}
	if err := DB.Migrator().AddColumn(&cryptoTransactionSchema{}, "TokenDecimals"); err != nil {
		return fmt.Errorf("add crypto_transactions.token_decimals: %w", err)
	}
	return nil
}

// ensureMidjourneyBillingSchema adds the internal billing snapshot columns to
// an existing midjourneys table.  The global AutoMigrate is intentionally
// disabled, and creating a new partial table here would break installations
// that have not enabled the Midjourney feature, so a missing table is a no-op.
// The operation is additive and idempotent on SQLite, MySQL and PostgreSQL.
func ensureMidjourneyBillingSchema() error {
	if DB == nil || !DB.Migrator().HasTable("midjourneys") {
		return nil
	}
	columns := []struct {
		name string
		ddl  string
	}{
		{name: "billing_source", ddl: "`billing_source` varchar(32) NOT NULL DEFAULT ''"},
		{name: "billing_pre_consumed", ddl: "`billing_pre_consumed` bigint NOT NULL DEFAULT 0"},
		{name: "subscription_id", ddl: "`subscription_id` integer NOT NULL DEFAULT 0"},
		{name: "subscription_request_id", ddl: "`subscription_request_id` varchar(128) NOT NULL DEFAULT ''"},
		{name: "subscription_pre_consumed", ddl: "`subscription_pre_consumed` bigint NOT NULL DEFAULT 0"},
		{name: "token_id", ddl: "`token_id` integer NOT NULL DEFAULT 0"},
		{name: "billing_refunded", ddl: "`billing_refunded` integer NOT NULL DEFAULT 0"},
		{name: "billing_refund_funding_done", ddl: "`billing_refund_funding_done` integer NOT NULL DEFAULT 0"},
		{name: "billing_refund_token_done", ddl: "`billing_refund_token_done` integer NOT NULL DEFAULT 0"},
	}

	if common.UsingSQLite {
		var cols []struct {
			Name string `gorm:"column:name"`
		}
		if err := DB.Raw("PRAGMA table_info(`midjourneys`)").Scan(&cols).Error; err != nil {
			return fmt.Errorf("inspect SQLite midjourneys: %w", err)
		}
		existing := make(map[string]struct{}, len(cols))
		for _, col := range cols {
			existing[col.Name] = struct{}{}
		}
		for _, col := range columns {
			if _, ok := existing[col.name]; ok {
				continue
			}
			if err := DB.Exec("ALTER TABLE `midjourneys` ADD COLUMN " + col.ddl).Error; err != nil {
				return fmt.Errorf("add SQLite midjourneys.%s: %w", col.name, err)
			}
		}
		return nil
	}

	// GORM's Migrator emits dialect-specific ALTER TABLE statements and is
	// therefore preferable to hand-written quoting for MySQL/PostgreSQL.
	for _, col := range []string{
		"BillingSource", "BillingPreConsumed", "SubscriptionId",
		"SubscriptionRequestId", "SubscriptionPreConsumed", "TokenId", "BillingRefunded",
		"BillingRefundFundingDone", "BillingRefundTokenDone",
	} {
		if DB.Migrator().HasColumn(&Midjourney{}, col) {
			continue
		}
		if err := DB.Migrator().AddColumn(&Midjourney{}, col); err != nil {
			return fmt.Errorf("add midjourneys.%s: %w", col, err)
		}
	}
	return nil
}

// ensureSQLiteSubscriptionTables upgrades legacy SQLite tables without asking
// GORM to parse/rebuild their historical CREATE TABLE statements. Older
// glebarez/sqlite versions reject some valid legacy declarations (for example
// a DOUBLE column) while rebuilding a table, whereas ADD COLUMN is portable
// and sufficient for this additive subscription migration.
func ensureSQLiteSubscriptionTables() error {
	tables := []struct {
		name    string
		schema  any
		columns []sqliteColumnDef
		indexes []string
	}{
		{
			name:   "subscription_orders",
			schema: &subscriptionOrderSchema{},
			columns: []sqliteColumnDef{
				{Name: "provider_id", DDL: "`provider_id` integer NOT NULL DEFAULT 0"},
				{Name: "currency", DDL: "`currency` varchar(10) DEFAULT ''"},
				{Name: "original_money", DDL: "`original_money` decimal(18,6) DEFAULT 0"},
				{Name: "payment_provider", DDL: "`payment_provider` varchar(50) DEFAULT ''"},
				{Name: "payment_product_id", DDL: "`payment_product_id` varchar(128) DEFAULT ''"},
				{Name: "plan_snapshot", DDL: "`plan_snapshot` text"},
				{Name: "stock_status", DDL: "`stock_status` varchar(16) NOT NULL DEFAULT ''"},
				{Name: "stock_expires_at", DDL: "`stock_expires_at` bigint NOT NULL DEFAULT 0"},
			},
			indexes: []string{
				"CREATE INDEX IF NOT EXISTS `idx_subscription_orders_reserved_stock_expiry` ON `subscription_orders` (`stock_expires_at`, `id`)",
			},
		},
		{
			name:   "user_subscriptions",
			schema: &userSubscriptionSchema{},
			columns: []sqliteColumnDef{
				{Name: "provider_id", DDL: "`provider_id` integer NOT NULL DEFAULT 0"},
				{Name: "quota_window_mode", DDL: "`quota_window_mode` varchar(16) NOT NULL DEFAULT 'legacy'"},
				{Name: "five_hour_amount", DDL: "`five_hour_amount` bigint NOT NULL DEFAULT 0"},
				{Name: "five_hour_window_seconds", DDL: "`five_hour_window_seconds` bigint NOT NULL DEFAULT 0"},
				{Name: "weekly_amount", DDL: "`weekly_amount` bigint NOT NULL DEFAULT 0"},
				{Name: "quota_reset_period_snapshot", DDL: "`quota_reset_period_snapshot` varchar(16) DEFAULT ''"},
				{Name: "quota_reset_custom_seconds_snapshot", DDL: "`quota_reset_custom_seconds_snapshot` bigint DEFAULT 0"},
				{Name: "quota_windows_snapshot", DDL: "`quota_windows_snapshot` text"},
				{Name: "plan_policy_snapshot_version", DDL: "`plan_policy_snapshot_version` integer NOT NULL DEFAULT 0"},
				{Name: "model_limits_snapshot", DDL: "`model_limits_snapshot` text"},
				{Name: "model_group_snapshot", DDL: "`model_group_snapshot` varchar(64) NOT NULL DEFAULT ''"},
				{Name: "plan_title_snapshot", DDL: "`plan_title_snapshot` varchar(255) NOT NULL DEFAULT ''"},
			},
			indexes: nil,
		},
		{
			name:   "subscription_pre_consume_records",
			schema: &subscriptionPreConsumeSchema{},
			columns: []sqliteColumnDef{
				{Name: "model_name", DDL: "`model_name` varchar(255) NOT NULL DEFAULT ''"},
				{Name: "quota_type", DDL: "`quota_type` integer NOT NULL DEFAULT 0"},
				{Name: "settled_amount", DDL: "`settled_amount` bigint"},
				{Name: "settled_at", DDL: "`settled_at` bigint NOT NULL DEFAULT 0"},
			},
			indexes: []string{
				// The legacy SQLite upgrade path intentionally avoids GORM's
				// table-rebuild AutoMigrate. Recreate the request-id uniqueness
				// constraint explicitly so idempotency remains enforced after an
				// upgrade from a pre-window schema.
				"CREATE UNIQUE INDEX IF NOT EXISTS `idx_subscription_pre_consume_records_request_id` ON `subscription_pre_consume_records` (`request_id`)",
				"CREATE INDEX IF NOT EXISTS `idx_sub_pre_consume_window` ON `subscription_pre_consume_records` (`user_subscription_id`, `status`, `created_at`)",
			},
		},
	}
	for _, table := range tables {
		created := false
		if !DB.Migrator().HasTable(table.name) {
			if err := DB.AutoMigrate(table.schema); err != nil {
				return fmt.Errorf("create SQLite %s: %w", table.name, err)
			}
			created = true
		}
		if !created {
			var cols []struct {
				Name string `gorm:"column:name"`
			}
			if err := DB.Raw("PRAGMA table_info(`" + table.name + "`)").Scan(&cols).Error; err != nil {
				return fmt.Errorf("inspect SQLite %s: %w", table.name, err)
			}
			existing := make(map[string]struct{}, len(cols))
			for _, col := range cols {
				existing[col.Name] = struct{}{}
			}
			for _, col := range table.columns {
				if _, ok := existing[col.Name]; ok {
					continue
				}
				if err := DB.Exec("ALTER TABLE `" + table.name + "` ADD COLUMN " + col.DDL).Error; err != nil {
					return fmt.Errorf("add SQLite %s.%s: %w", table.name, col.Name, err)
				}
			}
		}
		for _, indexSQL := range table.indexes {
			if err := DB.Exec(indexSQL).Error; err != nil {
				return fmt.Errorf("create SQLite subscription index: %w", err)
			}
		}
	}
	return nil
}

// backfillSubscriptionSchema preserves inventory semantics for orders created
// before stock reservation fields existed and normalizes shared purchase-limit
// keys. The updates are idempotent and use only SQL constructs shared by all
// supported databases.
func backfillSubscriptionSchema() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&SubscriptionPlan{}).
			Where("purchase_limit_group IS NULL").
			UpdateColumn("purchase_limit_group", "").Error; err != nil {
			return fmt.Errorf("normalize empty purchase limit groups: %w", err)
		}
		if err := tx.Model(&SubscriptionPlan{}).
			Where("purchase_limit_group <> ''").
			UpdateColumn("purchase_limit_group", gorm.Expr("LOWER(TRIM(purchase_limit_group))")).Error; err != nil {
			return fmt.Errorf("normalize purchase limit groups: %w", err)
		}

		// Historical pending orders did not reserve stock. Treat them as active
		// reservations so a newly configured global limit cannot be oversold.
		now := common.GetTimestamp()
		if err := tx.Model(&SubscriptionOrder{}).
			Where("status = ? AND (stock_status = '' OR stock_status IS NULL)", common.TopUpStatusPending).
			Updates(map[string]any{
				"stock_status":     SubscriptionStockStatusReserved,
				"stock_expires_at": gorm.Expr("CASE WHEN stock_expires_at > 0 THEN stock_expires_at WHEN COALESCE(create_time, 0) > 0 THEN create_time + ? ELSE ? END", DefaultSubscriptionStockReservationSeconds, now+DefaultSubscriptionStockReservationSeconds),
			}).Error; err != nil {
			return fmt.Errorf("backfill pending subscription reservations: %w", err)
		}

		var planIDs []int
		if err := tx.Model(&SubscriptionPlan{}).Pluck("id", &planIDs).Error; err != nil {
			return fmt.Errorf("list subscription plans for counters: %w", err)
		}
		for _, planID := range planIDs {
			var issued, reserved int64
			if err := tx.Model(&UserSubscription{}).Where("plan_id = ?", planID).Count(&issued).Error; err != nil {
				return fmt.Errorf("count issued subscriptions for plan %d: %w", planID, err)
			}
			if err := tx.Model(&SubscriptionOrder{}).
				Where("plan_id = ? AND status = ? AND stock_status = ?", planID, common.TopUpStatusPending, SubscriptionStockStatusReserved).
				Count(&reserved).Error; err != nil {
				return fmt.Errorf("count reserved subscriptions for plan %d: %w", planID, err)
			}

			updates := map[string]any{"reserved_count": reserved}
			var plan SubscriptionPlan
			if err := tx.Select("id", "issued_count").First(&plan, planID).Error; err != nil {
				return fmt.Errorf("load subscription plan %d counters: %w", planID, err)
			}
			if plan.IssuedCount < issued {
				updates["issued_count"] = issued
			}
			if err := tx.Model(&SubscriptionPlan{}).Where("id = ?", planID).Updates(updates).Error; err != nil {
				return fmt.Errorf("backfill subscription plan %d counters: %w", planID, err)
			}
		}
		return nil
	})
}
