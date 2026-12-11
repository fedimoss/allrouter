package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func TestUnfinishedTaskQueriesPreserveCustomWorkflow(t *testing.T) {
	truncateTables(t)
	statuses := []TaskStatus{TaskStatusNotStart, TaskStatusDispatching, TaskStatusSubmitted,
		TaskStatusQueued, TaskStatusInProgress, TaskStatusFailure, TaskStatusSuccess,
		TaskStatusUnknown, "", "A_CUSTOM", "Z_CUSTOM", "FAILURE-extra", "SUCCESS-extra"}
	for _, status := range statuses {
		for _, action := range []string{"", "ordinary", constant.TaskActionMiniMaxH3Generate, constant.TaskActionMiniMaxH3Upscale} {
			for _, progress := range []string{"0%", "95%", "100%"} {
				for _, submitted := range []int64{10, 100, 101} {
					insertTask(t, &Task{TaskID: fmt.Sprintf("%s/%s/%s/%d", status, action, progress, submitted),
						Status: status, Action: action, Progress: progress, SubmitTime: submitted})
				}
			}
		}
	}
	// Historical nullable rows must keep the same SQL three-valued logic.
	for _, column := range []string{"status", "action", "progress"} {
		task := &Task{TaskID: "null-" + column, Status: TaskStatusInProgress, Action: "ordinary", Progress: "50%", SubmitTime: 5}
		insertTask(t, task)
		require.NoError(t, DB.Model(task).Update(column, nil).Error)
	}
	for _, limit := range []int{-1, 0, 1, 17, 2000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var expectedSync, expectedTimeout []*Task
			require.NoError(t, DB.Where("progress != ?", "100%").
				Where("(status NOT IN ? OR (action = ? AND status = ?))",
					[]TaskStatus{TaskStatusFailure, TaskStatusSuccess}, constant.TaskActionMiniMaxH3Upscale, TaskStatusSuccess).
				Where("(action IS NULL OR action != ? OR status NOT IN ?)", constant.TaskActionMiniMaxH3Generate,
					[]TaskStatus{TaskStatusNotStart, TaskStatusDispatching}).
				Limit(limit).Order("id").Find(&expectedSync).Error)
			require.Equal(t, expectedSync, GetAllUnFinishSyncTasks(limit))
			require.NoError(t, DB.Where("progress != ?", "100%").
				Where("status NOT IN ?", []TaskStatus{TaskStatusFailure, TaskStatusSuccess}).
				Where("(action IS NULL OR action != ? OR status NOT IN ?)", constant.TaskActionMiniMaxH3Generate,
					[]TaskStatus{TaskStatusNotStart, TaskStatusDispatching}).
				Where("submit_time < ?", 100).Order("submit_time").Limit(limit).Find(&expectedTimeout).Error)
			require.Equal(t, expectedTimeout, GetTimedOutUnfinishedTasks(100, limit))
		})
	}
}
