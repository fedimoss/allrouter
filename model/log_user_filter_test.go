package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLogUserFilterTest 准备三个用户（含邮箱）及各自日志；
// 其中 carol 属于服务商 2，用于验证服务商范围不会越权。
func setupLogUserFilterTest(t *testing.T) {
	t.Helper()
	truncateTables(t)

	users := []*User{
		{Id: 101, Username: "alice", Email: "alice@example.com", Status: common.UserStatusEnabled, AffCode: "log_filter_aff_101"},
		{Id: 102, Username: "bob", Email: "bob@example.com", Status: common.UserStatusEnabled, AffCode: "log_filter_aff_102"},
		{Id: 201, Username: "carol", Email: "carol@other.com", Status: common.UserStatusEnabled, ProviderId: 2, AffCode: "log_filter_aff_201"},
	}
	for _, user := range users {
		require.NoError(t, DB.Create(user).Error)
	}

	now := time.Now().Unix()
	logs := []*Log{
		{UserId: 101, Username: "alice", Type: LogTypeConsume, CreatedAt: now, Quota: 100, PromptTokens: 10, CompletionTokens: 5, ProviderId: 1, BillingSide: ""},
		{UserId: 102, Username: "bob", Type: LogTypeConsume, CreatedAt: now, Quota: 200, PromptTokens: 20, CompletionTokens: 8, ProviderId: 1, BillingSide: ""},
		{UserId: 201, Username: "carol", Type: LogTypeConsume, CreatedAt: now, Quota: 300, PromptTokens: 30, CompletionTokens: 9, ProviderId: 2, BillingSide: ""},
	}
	require.NoError(t, LOG_DB.Create(&logs).Error)
}

// TestGetAllLogsUserFilters 验证主站全量日志按用户 ID / 邮箱筛选的精确、通配、无匹配与 AND 语义。
func TestGetAllLogsUserFilters(t *testing.T) {
	setupLogUserFilterTest(t)

	// 覆盖无筛选、用户 ID、邮箱精确/通配、无匹配、AND 组合与非法通配符。
	tests := []struct {
		name        string
		userId      int
		email       string
		wantTotal   int64
		wantUserIds []int
		wantErr     bool
	}{
		{
			name:        "无用户筛选返回全部",
			wantTotal:   3,
			wantUserIds: []int{101, 102, 201},
		},
		{
			name:        "按用户ID精确筛选",
			userId:      101,
			wantTotal:   1,
			wantUserIds: []int{101},
		},
		{
			name:        "按邮箱精确筛选",
			email:       "alice@example.com",
			wantTotal:   1,
			wantUserIds: []int{101},
		},
		{
			name:        "按邮箱通配符筛选",
			email:       "%@example.com",
			wantTotal:   2,
			wantUserIds: []int{101, 102},
		},
		{
			name:        "邮箱无匹配用户返回空结果",
			email:       "nobody@example.com",
			wantTotal:   0,
			wantUserIds: []int{},
		},
		{
			name:        "用户ID与邮箱组合为AND语义",
			userId:      101,
			email:       "bob@example.com",
			wantTotal:   0,
			wantUserIds: []int{},
		},
		{
			name:        "用户ID与邮箱同时命中",
			userId:      101,
			email:       "alice@example.com",
			wantTotal:   1,
			wantUserIds: []int{101},
		},
		{
			name:        "邮箱通配符与用户ID取交集",
			userId:      101,
			email:       "%@example.com",
			wantTotal:   1,
			wantUserIds: []int{101},
		},
		{
			name:      "非法通配符返回错误",
			email:     "a%%b",
			wantTotal: 0,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs, total, err := GetAllLogs(0, 0, 0, "", "", "", 0, 10, 0, "", "", "", tt.userId, tt.email)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTotal, total)
			if tt.wantTotal == 0 {
				// 前端 setLogsFormat 直接对 items 取 .length；空结果必须是 [] 而不是 null。
				assert.NotNil(t, logs)
			}

			userIds := make([]int, 0, len(logs))
			for _, log := range logs {
				userIds = append(userIds, log.UserId)
			}
			assert.ElementsMatch(t, tt.wantUserIds, userIds)
		})
	}
}

// TestSumUsedQuotaUserFilters 验证统计接口与列表使用同一用户筛选口径。
func TestSumUsedQuotaUserFilters(t *testing.T) {
	setupLogUserFilterTest(t)

	// 统计必须与列表使用同一筛选口径；邮箱无匹配时返回零值。
	tests := []struct {
		name      string
		userId    int
		email     string
		wantQuota int
		wantRpm   int
		wantTpm   int
	}{
		{name: "无用户筛选", wantQuota: 600, wantRpm: 3, wantTpm: 82},
		{name: "按用户ID筛选", userId: 101, wantQuota: 100, wantRpm: 1, wantTpm: 15},
		{name: "按邮箱通配筛选", email: "%@example.com", wantQuota: 300, wantRpm: 2, wantTpm: 43},
		{name: "邮箱无匹配返回零值", email: "nobody@example.com", wantQuota: 0, wantRpm: 0, wantTpm: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stat, err := SumUsedQuota(0, 0, 0, "", "", "", 0, "", tt.userId, tt.email)
			require.NoError(t, err)
			assert.Equal(t, tt.wantQuota, stat.Quota)
			assert.Equal(t, tt.wantRpm, stat.Rpm)
			assert.Equal(t, tt.wantTpm, stat.Tpm)
		})
	}
}

// TestGetAdminCallLogsUserFilters 验证调用日志列表与统计同样应用用户筛选。
func TestGetAdminCallLogsUserFilters(t *testing.T) {
	setupLogUserFilterTest(t)

	logs, total, err := GetAdminCallLogs(0, 0, "", "", "", 0, 10, 0, "", "", "", 0, "alice@example.com")
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, 101, logs[0].UserId)

	logs, total, err = GetAdminCallLogs(0, 0, "", "", "", 0, 10, 0, "", "", "", 0, "nobody@example.com")
	require.NoError(t, err)
	assert.Empty(t, logs)
	assert.Equal(t, int64(0), total)

	stat, err := SumAdminCallUsedQuota(0, 0, "", "", "", 0, "", 0, "%@example.com")
	require.NoError(t, err)
	assert.Equal(t, 300, stat.Quota)
	assert.Equal(t, 2, stat.Rpm)
	assert.Equal(t, 43, stat.Tpm)
}

// TestGetProviderUserLogsUserFiltersStayProviderScoped 验证服务商日志的用户筛选不会突破 provider 作用域。
func TestGetProviderUserLogsUserFiltersStayProviderScoped(t *testing.T) {
	setupLogUserFilterTest(t)

	logs, total, err := GetProviderUserLogs(1, 0, 0, 0, "", "", "", 0, 10, "", "", 0, "")
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, logs, 2)

	// 服务商 1 用服务商 2 名下用户的邮箱筛选，结果必须为空，不能越权。
	logs, total, err = GetProviderUserLogs(1, 0, 0, 0, "", "", "", 0, 10, "", "", 0, "carol@other.com")
	require.NoError(t, err)
	assert.Empty(t, logs)
	assert.Equal(t, int64(0), total)

	// 同理，直接传其他服务商的用户 ID 也不能命中。
	logs, total, err = GetProviderUserLogs(1, 0, 0, 0, "", "", "", 0, 10, "", "", 201, "")
	require.NoError(t, err)
	assert.Empty(t, logs)
	assert.Equal(t, int64(0), total)

	stat, err := SumProviderUserUsedQuota(1, 0, 0, 0, "", "", "", "", 0, "")
	require.NoError(t, err)
	assert.Equal(t, 300, stat.Quota)
	assert.Equal(t, 2, stat.Rpm)
	assert.Equal(t, 43, stat.Tpm)

	stat, err = SumProviderUserUsedQuota(1, 0, 0, 0, "", "", "", "", 0, "carol@other.com")
	require.NoError(t, err)
	assert.Equal(t, Stat{}, stat)
}

// TestGetAllLogsEmailFilterIncludesSoftDeletedUsers 验证软删除用户的历史日志仍可按邮箱筛出。
func TestGetAllLogsEmailFilterIncludesSoftDeletedUsers(t *testing.T) {
	truncateTables(t)

	require.NoError(t, DB.Create(&User{
		Id:        301,
		Username:  "deleted",
		Email:     "deleted@example.com",
		Status:    common.UserStatusEnabled,
		AffCode:   "log_filter_aff_301",
		DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true},
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    301,
		Username:  "deleted",
		Type:      LogTypeConsume,
		CreatedAt: time.Now().Unix(),
		Quota:     10,
	}).Error)

	logs, total, err := GetAllLogs(0, 0, 0, "", "", "", 0, 10, 0, "", "", "", 0, "deleted@example.com")
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, 301, logs[0].UserId)
}

// TestGetAllLogsEmailFilterWithSeparateLogDB 验证邮箱解析走主库 DB，日志查询走 LOG_DB，
// 两者可以是不同的数据库（LOG_SQL_DSN 场景）。
func TestGetAllLogsEmailFilterWithSeparateLogDB(t *testing.T) {
	truncateTables(t)

	require.NoError(t, DB.Create(&User{
		Id:       101,
		Username: "alice",
		Email:    "alice@example.com",
		Status:   common.UserStatusEnabled,
	}).Error)

	originalLogDB := LOG_DB
	logDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, logDB.AutoMigrate(&Log{}))
	LOG_DB = logDB
	t.Cleanup(func() {
		LOG_DB = originalLogDB
	})

	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    101,
		Username:  "alice",
		Type:      LogTypeConsume,
		CreatedAt: time.Now().Unix(),
		Quota:     100,
	}).Error)

	logs, total, err := GetAllLogs(0, 0, 0, "", "", "", 0, 10, 0, "", "", "", 0, "alice@example.com")
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, 101, logs[0].UserId)
}
