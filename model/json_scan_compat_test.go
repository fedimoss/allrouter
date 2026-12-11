package model

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestJSONScannersAcceptBytesAndStrings(t *testing.T) {
	channel := ChannelInfo{IsMultiKey: true, MultiKeySize: 2}
	properties := Properties{Input: "prompt", OriginModelName: "custom-model", UpstreamModelName: "upstream"}
	privateData := TaskPrivateData{UpstreamTaskID: "upstream-task", MiniMaxH3FrameIDs: []string{"frame"},
		PendingRequest: json.RawMessage(`{"stream":false,"temperature":0}`)}
	channelJSON, err := common.Marshal(channel)
	require.NoError(t, err)
	propertiesJSON, err := common.Marshal(properties)
	require.NoError(t, err)
	privateJSON, err := common.Marshal(privateData)
	require.NoError(t, err)
	for _, asString := range []bool{false, true} {
		convert := func(data []byte) any {
			if asString {
				return string(data)
			}
			return data
		}
		var storedChannel ChannelInfo
		require.NoError(t, storedChannel.Scan(convert(channelJSON)))
		require.Equal(t, channel, storedChannel)
		var storedProperties Properties
		require.NoError(t, storedProperties.Scan(convert(propertiesJSON)))
		require.Equal(t, properties, storedProperties)
		var storedPrivate TaskPrivateData
		require.NoError(t, storedPrivate.Scan(convert(privateJSON)))
		require.Equal(t, privateData, storedPrivate)
	}
	// Preserve the existing serialized write format and empty-value contracts.
	value, err := channel.Value()
	require.NoError(t, err)
	require.Equal(t, channelJSON, value)
	value, err = properties.Value()
	require.NoError(t, err)
	require.Equal(t, propertiesJSON, value)
	value, err = privateData.Value()
	require.NoError(t, err)
	require.Equal(t, privateJSON, value)
	value, err = (Properties{}).Value()
	require.NoError(t, err)
	require.Nil(t, value)
	value, err = (TaskPrivateData{}).Value()
	require.NoError(t, err)
	require.Nil(t, value)
	require.NoError(t, properties.Scan(nil))
	require.Equal(t, Properties{}, properties)
	require.NoError(t, privateData.Scan(nil))
	require.Equal(t, "upstream-task", privateData.UpstreamTaskID)
	require.Error(t, channel.Scan(nil))
	for _, scanner := range []interface{ Scan(any) error }{&channel, &properties, &privateData} {
		require.Error(t, scanner.Scan("invalid JSON"))
	}
}

func TestJSONScannersReadHistoricalSQLiteText(t *testing.T) {
	truncateTables(t)
	task := &Task{TaskID: "historical-text", Properties: Properties{Input: "original"}}
	insertTask(t, task)
	require.NoError(t, DB.Model(task).Updates(map[string]any{
		"properties":   `{"input":"historical","origin_model_name":"custom-model"}`,
		"private_data": `{"upstream_task_id":"historical-upstream","minimax_h3_frame_ids":["frame"]}`,
	}).Error)
	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	require.Equal(t, "historical", stored.Properties.Input)
	require.Equal(t, "custom-model", stored.Properties.OriginModelName)
	require.Equal(t, "historical-upstream", stored.PrivateData.UpstreamTaskID)
	require.Equal(t, []string{"frame"}, stored.PrivateData.MiniMaxH3FrameIDs)
}
