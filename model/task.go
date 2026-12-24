package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type TaskStatus string

func (t TaskStatus) ToVideoStatus() string {
	var status string
	switch t {
	case TaskStatusNotStart, TaskStatusDispatching, TaskStatusQueued, TaskStatusSubmitted:
		status = dto.VideoStatusQueued
	case TaskStatusInProgress:
		status = dto.VideoStatusInProgress
	case TaskStatusSuccess:
		status = dto.VideoStatusCompleted
	case TaskStatusFailure:
		status = dto.VideoStatusFailed
	default:
		status = dto.VideoStatusUnknown // Default fallback
	}
	return status
}

const (
	TaskStatusNotStart    TaskStatus = "NOT_START"
	TaskStatusDispatching TaskStatus = "DISPATCHING"
	TaskStatusSubmitted              = "SUBMITTED"
	TaskStatusQueued                 = "QUEUED"
	TaskStatusInProgress             = "IN_PROGRESS"
	TaskStatusFailure                = "FAILURE"
	TaskStatusSuccess                = "SUCCESS"
	TaskStatusUnknown                = "UNKNOWN"
)

type Task struct {
	ID         int64                 `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt  int64                 `json:"created_at" gorm:"index"`
	UpdatedAt  int64                 `json:"updated_at"`
	TaskID     string                `json:"task_id" gorm:"type:varchar(191);index"` // 第三方id，不一定有/ song id\ Task id
	Platform   constant.TaskPlatform `json:"platform" gorm:"type:varchar(30);index"` // 平台
	UserId     int                   `json:"user_id" gorm:"index"`
	Group      string                `json:"group" gorm:"type:varchar(50)"` // 修正计费用
	ChannelId  int                   `json:"channel_id" gorm:"index"`
	Quota      int                   `json:"quota"`
	Action     string                `json:"action" gorm:"type:varchar(40);index"` // 任务类型, song, lyrics, description-mode
	Status     TaskStatus            `json:"status" gorm:"type:varchar(20);index"` // 任务状态
	FailReason string                `json:"fail_reason"`
	SubmitTime int64                 `json:"submit_time" gorm:"index"`
	StartTime  int64                 `json:"start_time" gorm:"index"`
	FinishTime int64                 `json:"finish_time" gorm:"index"`
	Progress   string                `json:"progress" gorm:"type:varchar(20);index"`
	Properties Properties            `json:"properties" gorm:"type:json"`
	Username   string                `json:"username,omitempty" gorm:"-"`
	// 禁止返回给用户，内部可能包含key等隐私信息
	PrivateData TaskPrivateData `json:"-" gorm:"column:private_data;type:json"`
	Data        json.RawMessage `json:"data" gorm:"type:json"`
}

func (t *Task) SetData(data any) {
	b, _ := common.Marshal(data)
	t.Data = json.RawMessage(b)
}

func (t *Task) GetData(v any) error {
	return common.Unmarshal(t.Data, &v)
}

type Properties struct {
	Input             string `json:"input"`
	UpstreamModelName string `json:"upstream_model_name,omitempty"`
	OriginModelName   string `json:"origin_model_name,omitempty"`
}

func (m *Properties) Scan(val interface{}) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		*m = Properties{}
		return nil
	}
	return common.Unmarshal(bytesValue, m)
}

func (m Properties) Value() (driver.Value, error) {
	if m == (Properties{}) {
		return nil, nil
	}
	return common.Marshal(m)
}

// 任务私有数据统一存 JSON 列；Seedance 素材 ID 和落盘重试次数也在这里。
// 这些字段不会直接返回给用户，避免泄露上游临时文件信息。
type TaskPrivateData struct {
	Key                        string          `json:"key,omitempty"`
	UpstreamTaskID             string          `json:"upstream_task_id,omitempty"` // 上游真实 task ID
	ResultURL                  string          `json:"result_url,omitempty"`       // 任务成功后的结果 URL（视频地址等）
	PublicBaseURL              string          `json:"public_base_url,omitempty"`  // 异步媒体上传结果的公开访问前缀
	PendingRequest             json.RawMessage `json:"pending_request,omitempty"`
	MiniMaxH3FrameIDs          []string        `json:"minimax_h3_frame_ids,omitempty"`
	MiniMaxH3ReferenceVideoIDs []string        `json:"minimax_h3_reference_video_ids,omitempty"`
	// AutoDL result uploads retry across polling cycles. Stored in the existing JSON column.
	AutoDLResultUploadFailures    int      `json:"autodl_result_upload_failures,omitempty"`
	MiniMaxH3UpscaleTaskID        string   `json:"minimax_h3_upscale_task_id,omitempty"`
	MiniMaxH3UpscaleStatus        string   `json:"minimax_h3_upscale_status,omitempty"`
	MiniMaxH3UpscaleURL           string   `json:"minimax_h3_upscale_url,omitempty"`
	MiniMaxH3PersistFailures      int      `json:"minimax_h3_persist_failures,omitempty"`
	MiniMaxH3OutputShortEdge      int      `json:"minimax_h3_output_short_edge,omitempty"`
	MiniMaxH3TaskType             string   `json:"minimax_h3_task_type,omitempty"`
	SeedanceMediaIDs              []string `json:"seedance_media_ids,omitempty"`
	SeedanceResultPersistFailures int      `json:"seedance_result_persist_failures,omitempty"`
	NewAPIVideoBaseURL            string   `json:"allrouter_video_base_url,omitempty"`          // 提交时钉住的上游根地址，编辑渠道后仍用它
	NewAPIVideoOutputFormat       string   `json:"allrouter_video_output_format,omitempty"`     // 落盘后的 mp4 或 mov，播放时按它找文件
	NewAPIVideoTotalTokens        int      `json:"allrouter_video_total_tokens,omitempty"`      // Seedance 实际总用量，缺省时保留预扣
	NewAPIVideoCompletionTokens   int      `json:"allrouter_video_completion_tokens,omitempty"` // Seedance 输出用量
	// 计费上下文：用于异步退款/差额结算（轮询阶段读取）
	BillingSource           string              `json:"billing_source,omitempty"` // "wallet" 或 "subscription"
	TokenUsageSettled       bool                `json:"token_usage_settled,omitempty"`
	SubscriptionId          int                 `json:"subscription_id,omitempty"`           // 订阅 ID，用于订阅退款
	SubscriptionRequestId   string              `json:"subscription_request_id,omitempty"`   // 预扣记录 request_id
	SubscriptionPreConsumed int64               `json:"subscription_pre_consumed,omitempty"` // 初始预扣量
	TokenId                 int                 `json:"token_id,omitempty"`                  // 令牌 ID，用于令牌额度退款
	BillingContext          *TaskBillingContext `json:"billing_context,omitempty"`           // 计费参数快照（用于轮询阶段重新计算）
	// New async wallet tasks persist the funding split so terminal refunds and
	// adjustments preserve reward/paid balance semantics.
	WalletQuotaBreakdownRecorded    bool `json:"wallet_quota_breakdown_recorded,omitempty"`
	WalletRewardUsed                int  `json:"wallet_reward_used,omitempty"`
	WalletPaidUsed                  int  `json:"wallet_paid_used,omitempty"`
	ConsumeRebateSettled            bool `json:"consume_rebate_settled,omitempty"`
	ProviderProfitSettled           bool `json:"provider_profit_settled,omitempty"`
	ProviderCostReservationReleased bool `json:"provider_cost_reservation_released,omitempty"`
	// Billing settlement is a small two-phase state machine for asynchronous
	// tasks.  Funding (wallet/subscription) and token quota are persisted
	// independently because the two stores cannot be committed atomically.  If
	// the token write fails after funding succeeds, a later poll can retry only
	// the uncommitted side instead of charging funding twice.
	BillingSettlementPending       bool `json:"billing_settlement_pending,omitempty"`
	BillingSettlementTarget        int  `json:"billing_settlement_target,omitempty"`
	BillingSettlementFundingAmount int  `json:"billing_settlement_funding_amount,omitempty"`
	BillingSettlementTokenAmount   int  `json:"billing_settlement_token_amount,omitempty"`
	BillingSettlementFundingDone   bool `json:"billing_settlement_funding_done,omitempty"`
	BillingSettlementTokenDone     bool `json:"billing_settlement_token_done,omitempty"`
	BillingRefunded                bool `json:"billing_refunded,omitempty"`
}

// MiniMaxH3RequestedShortEdge returns the requested final output resolution.
// BillingContext is retained as a fallback for tasks created before the
// dedicated field was introduced.
func (t *Task) MiniMaxH3RequestedShortEdge() int {
	if t != nil && t.PrivateData.MiniMaxH3OutputShortEdge > 0 {
		return t.PrivateData.MiniMaxH3OutputShortEdge
	}
	if t != nil && t.PrivateData.BillingContext != nil &&
		strings.EqualFold(strings.TrimSpace(t.PrivateData.BillingContext.Resolution), "1536P") {
		return 1536
	}
	return 768
}

const miniMaxH3QueueLockKey int64 = 0x4d4d4833
const miniMaxH3MySQLLockName = "allrouter:minimax_h3_queue"

var miniMaxH3QueueMutex sync.Mutex

// TaskBillingContext 记录任务提交时的计费参数，以便轮询阶段可以重新计算额度。
type TaskBillingContext struct {
	ModelPrice                       float64            `json:"model_price,omitempty"`       // 模型单价
	GroupRatio                       float64            `json:"group_ratio,omitempty"`       // 分组倍率
	ModelRatio                       float64            `json:"model_ratio,omitempty"`       // 模型倍率
	OtherRatios                      map[string]float64 `json:"other_ratios,omitempty"`      // 附加倍率（时长、分辨率等）
	OriginModelName                  string             `json:"origin_model_name,omitempty"` // 模型名称，必须为OriginModelName
	ProviderId                       int                `json:"provider_id,omitempty"`
	ProviderPricingId                int                `json:"provider_pricing_id,omitempty"`
	ProviderPublicModel              string             `json:"provider_public_model,omitempty"`
	ProviderBaseModel                string             `json:"provider_base_model,omitempty"`
	PerCallBilling                   bool               `json:"per_call_billing,omitempty"` // 按次计费：跳过轮询阶段的差额结算
	BillingMode                      string             `json:"billing_mode,omitempty"`
	BillingUnit                      string             `json:"billing_unit,omitempty"`
	Resolution                       string             `json:"resolution,omitempty"`
	UnitPrice                        float64            `json:"unit_price,omitempty"`
	UnitCount                        float64            `json:"unit_count,omitempty"`
	OutputCount                      int                `json:"output_count,omitempty"`
	BaseQuota                        int                `json:"base_quota,omitempty"`
	ProviderBaseQuota                int                `json:"provider_base_quota,omitempty"`
	ProviderUserQuota                int                `json:"provider_user_quota,omitempty"`
	ProviderOwnerUserId              int                `json:"provider_owner_user_id,omitempty"`
	ProviderOwnerReservedQuota       int                `json:"provider_owner_reserved_quota,omitempty"`
	ProviderOwnerReservedRewardQuota int                `json:"provider_owner_reserved_reward_quota,omitempty"`
	WalletPaidOnly                   bool               `json:"wallet_paid_only,omitempty"`

	MainSiteDiscount *types.MainSiteDiscount `json:"main_site_discount,omitempty"`
}

// GetUpstreamTaskID 获取上游真实 task ID（用于与 provider 通信）
// 旧数据没有 UpstreamTaskID 时，TaskID 本身就是上游 ID
func (t *Task) GetUpstreamTaskID() string {
	if t.PrivateData.UpstreamTaskID != "" {
		return t.PrivateData.UpstreamTaskID
	}
	return t.TaskID
}

// GetResultURL 获取任务结果 URL（视频地址等）
// 新数据存在 PrivateData.ResultURL 中；旧数据回退到 FailReason（历史兼容）
func (t *Task) GetResultURL() string {
	if t.PrivateData.ResultURL != "" {
		return t.PrivateData.ResultURL
	}
	return t.FailReason
}

// GenerateTaskID 生成对外暴露的 task_xxxx 格式 ID
func GenerateTaskID() string {
	key, _ := common.GenerateRandomCharsKey(32)
	return "task_" + key
}

func (p *TaskPrivateData) Scan(val interface{}) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		return nil
	}
	return common.Unmarshal(bytesValue, p)
}

func (p TaskPrivateData) Value() (driver.Value, error) {
	if reflect.DeepEqual(p, TaskPrivateData{}) {
		return nil, nil
	}
	return common.Marshal(p)
}

// SyncTaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type SyncTaskQueryParams struct {
	Platform       constant.TaskPlatform
	ChannelID      string
	TaskID         string
	UserID         string
	Action         string
	Status         string
	StartTimestamp int64
	EndTimestamp   int64
	UserIDs        []int
}

func InitTask(platform constant.TaskPlatform, relayInfo *commonRelay.RelayInfo) *Task {
	properties := Properties{}
	privateData := TaskPrivateData{}
	if relayInfo != nil && relayInfo.ChannelMeta != nil {
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeGemini ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeVertexAi {
			privateData.Key = relayInfo.ChannelMeta.ApiKey
		}
		if relayInfo.UpstreamModelName != "" {
			properties.UpstreamModelName = relayInfo.UpstreamModelName
		}
		if relayInfo.OriginModelName != "" {
			properties.OriginModelName = relayInfo.OriginModelName
		}
	}

	// 使用预生成的公开 ID（如果有），否则新生成
	taskID := ""
	if relayInfo.TaskRelayInfo != nil && relayInfo.TaskRelayInfo.PublicTaskID != "" {
		taskID = relayInfo.TaskRelayInfo.PublicTaskID
	} else {
		taskID = GenerateTaskID()
	}

	t := &Task{
		TaskID:      taskID,
		UserId:      relayInfo.UserId,
		Group:       relayInfo.UsingGroup,
		SubmitTime:  time.Now().Unix(),
		Status:      TaskStatusNotStart,
		Progress:    "0%",
		ChannelId:   relayInfo.ChannelId,
		Platform:    platform,
		Properties:  properties,
		PrivateData: privateData,
	}
	return t
}

func TaskGetAllUserTask(userId int, startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB.Where("user_id = ?", userId)

	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Omit("channel_id").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func TaskGetAllTasks(startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetTimedOutUnfinishedTasks(cutoffUnix int64, limit int) []*Task {
	var tasks []*Task
	err := DB.Where("progress != ?", "100%").
		Where("(status < ? OR (status > ? AND status < ?) OR status > ?)",
			TaskStatusFailure, TaskStatusFailure, TaskStatusSuccess, TaskStatusSuccess).
		Where("(action IS NULL OR action != ? OR status NOT IN ?)",
			constant.TaskActionMiniMaxH3Generate,
			[]TaskStatus{TaskStatusNotStart, TaskStatusDispatching}).
		Where("submit_time < ?", cutoffUnix).
		Order("submit_time").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

func GetAllUnFinishSyncTasks(limit int) []*Task {
	var tasks []*Task
	var err error
	// get all tasks progress is not 100%
	err = DB.Where("progress != ?", "100%").
		Where("((status < ? OR (status > ? AND status < ?) OR status > ?) OR (action = ? AND status = ?))",
			TaskStatusFailure, TaskStatusFailure, TaskStatusSuccess, TaskStatusSuccess,
			constant.TaskActionMiniMaxH3Upscale,
			TaskStatusSuccess).
		Where("(action IS NULL OR action != ? OR status NOT IN ?)",
			constant.TaskActionMiniMaxH3Generate,
			[]TaskStatus{TaskStatusNotStart, TaskStatusDispatching}).
		Limit(limit).
		Order("id").
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// GetTerminalTasksForBillingRecovery returns terminal tasks whose durable
// private-data checkpoint may need asynchronous billing recovery.  The
// billing checkpoint is stored inside the JSON private_data column; querying
// JSON operators would require database-specific syntax (and would not work
// consistently on SQLite/MySQL/PostgreSQL), so this helper scans terminal
// rows in portable, bounded batches and lets the caller inspect the decoded
// TaskPrivateData value in Go.
//
// Rows are read in ascending primary-key order and the scan stops once limit
// pending candidates have been collected or the terminal table is exhausted.
// A batch is deliberately larger than the normal polling limit so a handful of
// ordinary terminal rows cannot hide an older pending checkpoint.
func GetTerminalTasksForBillingRecovery(limit int) ([]*Task, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	if limit <= 0 {
		limit = 100
	}
	const batchSize = 500
	result := make([]*Task, 0, limit)
	var lastID int64
	for {
		var batch []*Task
		query := DB.Where("status IN ?", []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).
			Where("id > ?", lastID).
			Order("id asc").
			Limit(batchSize).
			Find(&batch)
		if query.Error != nil {
			return result, query.Error
		}
		if len(batch) == 0 {
			break
		}
		for _, task := range batch {
			if task == nil || !task.PrivateData.BillingSettlementPending {
				continue
			}
			result = append(result, task)
			if len(result) >= limit {
				return result, nil
			}
		}
		lastID = batch[len(batch)-1].ID
		if len(batch) < batchSize {
			break
		}
	}
	return result, nil
}

// ClaimMiniMaxH3UpscaleRecoveryTask finds a recently completed 1536P source
// task that an older gateway instance finalized before chaining its upscale.
// The action transition is a cross-instance claim: only one current instance
// can move a source row into the recoverable upscale sentinel state.
func ClaimMiniMaxH3UpscaleRecoveryTask(cutoffUnix int64) (*Task, error) {
	const candidateLimit = 1000
	sourceActions := []string{
		constant.TaskActionMiniMaxH3Generate,
		constant.TaskActionTextGenerate,
		constant.TaskActionFirstTailGenerate,
		constant.TaskActionReferenceGenerate,
	}
	var candidates []*Task
	if err := DB.Where("action IN ? AND status = ? AND created_at >= ?",
		sourceActions, TaskStatusSuccess, cutoffUnix).
		// 转发来的视频已是最终成品，不能占住原生超分恢复的候选名额。
		Where("platform IS NULL OR platform <> ?", constant.TaskPlatformNewAPIVideo).
		Order("id DESC").
		Limit(candidateLimit).
		Find(&candidates).Error; err != nil {
		return nil, err
	}

	for _, task := range candidates {
		if !constant.IsMiniMaxH3Model(task.Properties.OriginModelName) ||
			strings.TrimSpace(task.PrivateData.MiniMaxH3UpscaleTaskID) != "" {
			continue
		}
		requestedShortEdge := task.MiniMaxH3RequestedShortEdge()
		// Older AutoDL instances persisted the dedicated field as 768 even when
		// the authoritative billing snapshot was 1536P. Limit this compatibility
		// override to AutoDL source actions so explicit modern values retain their
		// normal precedence everywhere else.
		if task.Action != constant.TaskActionMiniMaxH3Generate &&
			task.PrivateData.BillingContext != nil &&
			strings.EqualFold(strings.TrimSpace(task.PrivateData.BillingContext.Resolution), "1536P") {
			requestedShortEdge = 1536
		}
		if requestedShortEdge != 1536 {
			continue
		}

		sourceAction := task.Action
		task.Action = constant.TaskActionMiniMaxH3Upscale
		task.Progress = "90%"
		task.FinishTime = 0
		task.PrivateData.MiniMaxH3OutputShortEdge = 1536
		task.PrivateData.MiniMaxH3UpscaleStatus = "recovering_source"
		result := DB.Model(&Task{}).
			Where("id = ? AND action = ? AND status = ?", task.ID, sourceAction, TaskStatusSuccess).
			Updates(map[string]any{
				"action":       task.Action,
				"progress":     task.Progress,
				"finish_time":  task.FinishTime,
				"private_data": task.PrivateData,
			})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected > 0 {
			return task, nil
		}
	}
	return nil, nil
}

// ClaimMiniMaxH3Tasks atomically reserves available MiniMax-H3 execution slots.
func ClaimMiniMaxH3Tasks(maxConcurrency int) ([]*Task, error) {
	if maxConcurrency <= 0 {
		return nil, nil
	}

	miniMaxH3QueueMutex.Lock()
	defer miniMaxH3QueueMutex.Unlock()

	if common.UsingMySQL {
		var claimed []*Task
		err := DB.Connection(func(conn *gorm.DB) error {
			var acquired int
			if err := conn.Raw("SELECT GET_LOCK(?, 10)", miniMaxH3MySQLLockName).Scan(&acquired).Error; err != nil {
				return fmt.Errorf("lock MiniMax-H3 queue: %w", err)
			}
			if acquired != 1 {
				return errors.New("timed out locking MiniMax-H3 queue")
			}
			defer func() {
				_ = conn.Exec("SELECT RELEASE_LOCK(?)", miniMaxH3MySQLLockName).Error
			}()

			return conn.Transaction(func(tx *gorm.DB) error {
				var err error
				claimed, err = claimMiniMaxH3TasksInTransaction(tx, maxConcurrency)
				return err
			})
		})
		return claimed, err
	}

	claimed := make([]*Task, 0)
	err := DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingPostgreSQL {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", miniMaxH3QueueLockKey).Error; err != nil {
				return fmt.Errorf("lock MiniMax-H3 queue: %w", err)
			}
		}
		var claimErr error
		claimed, claimErr = claimMiniMaxH3TasksInTransaction(tx, maxConcurrency)
		return claimErr
	})
	return claimed, err
}

func claimMiniMaxH3TasksInTransaction(tx *gorm.DB, maxConcurrency int) ([]*Task, error) {
	activeStatuses := []TaskStatus{
		TaskStatusDispatching,
		TaskStatusSubmitted,
		TaskStatusQueued,
		TaskStatusInProgress,
	}
	var active int64
	if err := tx.Model(&Task{}).
		Where("action = ? AND status IN ?", constant.TaskActionMiniMaxH3Generate, activeStatuses).
		Count(&active).Error; err != nil {
		return nil, err
	}
	available := maxConcurrency - int(active)
	if available <= 0 {
		return nil, nil
	}

	claimed := make([]*Task, 0, available)
	query := tx.Where("action = ? AND status = ?", constant.TaskActionMiniMaxH3Generate, TaskStatusNotStart).
		Order("submit_time, id").
		Limit(available)
	if common.UsingPostgreSQL {
		query = query.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
	}
	if err := query.Find(&claimed).Error; err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	reserved := claimed[:0]
	for _, task := range claimed {
		result := tx.Model(&Task{}).
			Where("id = ? AND status = ?", task.ID, TaskStatusNotStart).
			Updates(map[string]any{
				"status":     TaskStatusDispatching,
				"progress":   "5%",
				"start_time": now,
			})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 1 {
			task.Status = TaskStatusDispatching
			task.Progress = "5%"
			task.StartTime = now
			reserved = append(reserved, task)
		}
	}
	return reserved, nil
}

func GetStaleMiniMaxH3DispatchingTasks(cutoffUnix int64, limit int) ([]*Task, error) {
	var tasks []*Task
	err := DB.Where("action = ? AND status = ? AND start_time > 0 AND start_time < ?",
		constant.TaskActionMiniMaxH3Generate, TaskStatusDispatching, cutoffUnix).
		Order("start_time, id").
		Limit(limit).
		Find(&tasks).Error
	return tasks, err
}

func GetByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskId(userId int, taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("user_id = ? and task_id = ?", userId, taskId).
		First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskIds(userId int, taskIds []any) ([]*Task, error) {
	if len(taskIds) == 0 {
		return nil, nil
	}
	var task []*Task
	var err error
	err = DB.Where("user_id = ? and task_id in (?)", userId, taskIds).
		Find(&task).Error
	if err != nil {
		return nil, err
	}
	return task, nil
}

func (Task *Task) Insert() error {
	var err error
	err = DB.Create(Task).Error
	return err
}

// 快照用于判断任务是否真的发生变化；Seedance 重试次数也必须纳入。
// 若漏掉该字段，重试次数变化不会触发落库，失败重试会失效。
type taskSnapshot struct {
	Action                        string
	Status                        TaskStatus
	Progress                      string
	StartTime                     int64
	FinishTime                    int64
	FailReason                    string
	ResultURL                     string
	AutoDLResultUploadFailures    int
	MiniMaxH3UpscaleTaskID        string
	MiniMaxH3UpscaleStatus        string
	MiniMaxH3UpscaleURL           string
	MiniMaxH3PersistFailures      int
	SeedanceResultPersistFailures int
	NewAPIVideoOutputFormat       string // 与私有数据一起比较，避免格式变更被快照漏掉
	NewAPIVideoTotalTokens        int    // 用量没进快照就不会被持久化
	NewAPIVideoCompletionTokens   int    // 输出用量没进快照就不会被持久化
	Data                          json.RawMessage
}

func (s taskSnapshot) Equal(other taskSnapshot) bool {
	return s.Action == other.Action &&
		s.Status == other.Status &&
		s.Progress == other.Progress &&
		s.StartTime == other.StartTime &&
		s.FinishTime == other.FinishTime &&
		s.FailReason == other.FailReason &&
		s.ResultURL == other.ResultURL &&
		s.AutoDLResultUploadFailures == other.AutoDLResultUploadFailures &&
		s.MiniMaxH3UpscaleTaskID == other.MiniMaxH3UpscaleTaskID &&
		s.MiniMaxH3UpscaleStatus == other.MiniMaxH3UpscaleStatus &&
		s.MiniMaxH3UpscaleURL == other.MiniMaxH3UpscaleURL &&
		s.MiniMaxH3PersistFailures == other.MiniMaxH3PersistFailures &&
		// 注意：漏掉这些字段会导致落盘失败重试次数或用量无法持久化。
		s.SeedanceResultPersistFailures == other.SeedanceResultPersistFailures &&
		s.NewAPIVideoOutputFormat == other.NewAPIVideoOutputFormat && // 格式变化也要写回
		s.NewAPIVideoTotalTokens == other.NewAPIVideoTotalTokens && // 总用量变化也要写回
		s.NewAPIVideoCompletionTokens == other.NewAPIVideoCompletionTokens && // 输出用量变化也要写回
		bytes.Equal(s.Data, other.Data)
}

// 读取私有字段生成快照，但 PrivateData 本身不会返回给用户。
func (t *Task) Snapshot() taskSnapshot {
	return taskSnapshot{
		Action:                        t.Action,
		Status:                        t.Status,
		Progress:                      t.Progress,
		StartTime:                     t.StartTime,
		FinishTime:                    t.FinishTime,
		FailReason:                    t.FailReason,
		ResultURL:                     t.PrivateData.ResultURL,
		AutoDLResultUploadFailures:    t.PrivateData.AutoDLResultUploadFailures,
		MiniMaxH3UpscaleTaskID:        t.PrivateData.MiniMaxH3UpscaleTaskID,
		MiniMaxH3UpscaleStatus:        t.PrivateData.MiniMaxH3UpscaleStatus,
		MiniMaxH3UpscaleURL:           t.PrivateData.MiniMaxH3UpscaleURL,
		MiniMaxH3PersistFailures:      t.PrivateData.MiniMaxH3PersistFailures,
		SeedanceResultPersistFailures: t.PrivateData.SeedanceResultPersistFailures,
		NewAPIVideoOutputFormat:       t.PrivateData.NewAPIVideoOutputFormat,     // 从私有数据抄到快照
		NewAPIVideoTotalTokens:        t.PrivateData.NewAPIVideoTotalTokens,      // 从私有数据抄到快照
		NewAPIVideoCompletionTokens:   t.PrivateData.NewAPIVideoCompletionTokens, // 从私有数据抄到快照
		Data:                          t.Data,
	}
}

func (Task *Task) Update() error {
	var err error
	err = DB.Save(Task).Error
	return err
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus.
//
// Uses Model().Select("*").Updates() instead of Save() because GORM's Save
// falls back to INSERT ON CONFLICT when the WHERE-guarded UPDATE matches
// zero rows, which silently bypasses the CAS guard.
func (t *Task) UpdateWithStatus(fromStatus TaskStatus) (bool, error) {
	result := DB.Model(t).Where("status = ?", fromStatus).Select("*").Updates(t)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// PersistMiniMaxH3UpscaleSubmission durably records the chained task before
// the generic polling write runs. SUCCESS acts as a compatibility sentinel:
// old instances stop polling it, while current instances explicitly include
// incomplete minimaxH3Upscale actions in GetAllUnFinishSyncTasks.
func (t *Task) PersistMiniMaxH3UpscaleSubmission() (bool, error) {
	if t == nil || t.ID <= 0 || strings.TrimSpace(t.PrivateData.MiniMaxH3UpscaleTaskID) == "" {
		return false, errors.New("MiniMax-H3 upscale task is incomplete")
	}
	allowedStatuses := []TaskStatus{
		TaskStatusNotStart,
		TaskStatusDispatching,
		TaskStatusSubmitted,
		TaskStatusQueued,
		TaskStatusInProgress,
		TaskStatusSuccess,
	}
	result := DB.Model(&Task{}).
		Where("id = ?", t.ID).
		Where("status IN ?", allowedStatuses).
		Updates(map[string]any{
			"action":       constant.TaskActionMiniMaxH3Upscale,
			"status":       TaskStatusSuccess,
			"progress":     "90%",
			"finish_time":  0,
			"private_data": t.PrivateData,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// TaskBulkUpdate performs an unconditional bulk UPDATE by upstream task_id strings.
// Same caveats as TaskBulkUpdateByID — no CAS guard.
func TaskBulkUpdate(taskIds []string, params map[string]any) error {
	if len(taskIds) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("task_id in (?)", taskIds).
		Updates(params).Error
}

// TaskBulkUpdateByID performs an unconditional bulk UPDATE by primary key IDs.
// WARNING: This function has NO CAS (Compare-And-Swap) guard — it will overwrite
// any concurrent status changes. DO NOT use in billing/quota lifecycle flows
// (e.g., timeout, success, failure transitions that trigger refunds or settlements).
// For status transitions that involve billing, use Task.UpdateWithStatus() instead.
func TaskBulkUpdateByID(ids []int64, params map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("id in (?)", ids).
		Updates(params).Error
}

type TaskQuotaUsage struct {
	Mode  string  `json:"mode"`
	Count float64 `json:"count"`
}

// TaskCountAllTasks returns total tasks that match the given query params (admin usage)
func TaskCountAllTasks(queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// TaskCountAllUserTask returns total tasks for given user
func TaskCountAllUserTask(userId int, queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{}).Where("user_id = ?", userId)
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
func (t *Task) ToOpenAIVideo() *dto.OpenAIVideo {
	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = t.TaskID
	openAIVideo.Status = t.Status.ToVideoStatus()
	openAIVideo.Model = t.Properties.OriginModelName
	openAIVideo.SetProgressStr(t.Progress)
	openAIVideo.CreatedAt = t.CreatedAt
	openAIVideo.CompletedAt = t.UpdatedAt
	openAIVideo.SetMetadata("url", t.GetResultURL())
	return openAIVideo
}
