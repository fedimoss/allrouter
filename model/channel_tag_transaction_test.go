package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBatchSetChannelTagUsesUpdatedTags(t *testing.T) {
	setupModelListCacheTest(t)
	oldTag, newTag := "old-tag", "new-tag"
	priority, weight := int64(7), uint(23)
	channels := []Channel{
		{Name: "enabled", Status: common.ChannelStatusEnabled},
		{Name: "disabled", Status: common.ChannelStatusAutoDisabled},
		{Name: "unselected", Status: common.ChannelStatusEnabled},
	}
	for i := range channels {
		channel := &channels[i]
		channel.Models, channel.Group = "model-a,model-b", "default,second"
		channel.Tag, channel.Priority, channel.Weight = &oldTag, &priority, &weight
		require.NoError(t, DB.Create(channel).Error)
		require.NoError(t, channel.AddAbilities(DB))
	}
	ids := []int{channels[0].Id, channels[1].Id}
	for _, test := range []struct {
		name string
		tag  *string
	}{
		{name: "set tag", tag: &newTag},
		{name: "clear tag"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.ElementsMatch(t, []string{"model-a", "model-b"}, GetGroupEnabledModels("default"))
			require.NotEmpty(t, modelListCacheKeys(t, "model_list_cache:*"))
			require.NoError(t, BatchSetChannelTag(ids, test.tag))
			require.Empty(t, modelListCacheKeys(t, "model_list_cache:*"))
			for i, channel := range channels {
				wantTag := test.tag
				if i == 2 {
					wantTag = &oldTag
				}
				var stored Channel
				require.NoError(t, DB.First(&stored, channel.Id).Error)
				require.Equal(t, wantTag, stored.Tag, channel.Name)
				require.Equal(t, channel.Status, stored.Status, channel.Name)
				var abilities []Ability
				require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
				require.Len(t, abilities, 4)
				for _, ability := range abilities {
					require.Equal(t, wantTag, ability.Tag, channel.Name)
					require.Equal(t, channel.Status == common.ChannelStatusEnabled, ability.Enabled, channel.Name)
					require.Equal(t, channel.Priority, ability.Priority, channel.Name)
					require.Equal(t, weight, ability.Weight, channel.Name)
				}
			}
		})
	}
}

func TestBatchSetChannelTagRollsBackWhenAbilitiesFail(t *testing.T) {
	setupModelListCacheTest(t)
	oldTag, newTag := "old-tag", "new-tag"
	channel := Channel{Name: "rollback", Models: "model-a", Group: "default", Status: common.ChannelStatusEnabled, Tag: &oldTag}
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(DB))
	require.Equal(t, []string{"model-a"}, GetGroupEnabledModels("default"))
	cacheKeys := modelListCacheKeys(t, "model_list_cache:*")
	require.NotEmpty(t, cacheKeys)

	wantErr := errors.New("ability creation failed")
	const callbackName = "test:fail_channel_tag_abilities"
	require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "abilities" {
			tx.AddError(wantErr)
		}
	}))
	t.Cleanup(func() { require.NoError(t, DB.Callback().Create().Remove(callbackName)) })

	require.ErrorIs(t, BatchSetChannelTag([]int{channel.Id}, &newTag), wantErr)
	var stored Channel
	require.NoError(t, DB.First(&stored, channel.Id).Error)
	require.Equal(t, &oldTag, stored.Tag)
	var abilities []Ability
	require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 1)
	require.Equal(t, &oldTag, abilities[0].Tag)
	require.ElementsMatch(t, cacheKeys, modelListCacheKeys(t, "model_list_cache:*"))
}
