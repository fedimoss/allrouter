package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelCacheSafetyTest(t *testing.T) {
	t.Helper()

	oldDB := DB
	oldMemoryCache := common.MemoryCacheEnabled
	oldGroup2Model2Channels := group2model2channels
	oldChannelsIDM := channelsIDM

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))
	DB = db
	common.MemoryCacheEnabled = true
	group2model2channels = nil
	channelsIDM = nil

	t.Cleanup(func() {
		DB = oldDB
		common.MemoryCacheEnabled = oldMemoryCache
		group2model2channels = oldGroup2Model2Channels
		channelsIDM = oldChannelsIDM
	})
}

func TestInitChannelCacheRoutesGroupMissingFromAbilities(t *testing.T) {
	setupChannelCacheSafetyTest(t)
	require.NoError(t, DB.Create(&Channel{
		Id: 1, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default,extra", Models: "m",
	}).Error)

	require.NotPanics(t, InitChannelCache)
	assert.True(t, IsChannelEnabledForGroupModel("default", "m", 1))
	assert.True(t, IsChannelEnabledForGroupModel("extra", "m", 1))
}

func TestInitChannelCacheRoutesWhenAbilitiesQueryFails(t *testing.T) {
	setupChannelCacheSafetyTest(t)
	require.NoError(t, DB.Create(&Channel{
		Id: 1, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "m",
	}).Error)

	failed := false
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register("test:fail_abilities", func(db *gorm.DB) {
		if _, ok := db.Statement.Dest.(*[]*Ability); ok {
			failed = true
			_ = db.AddError(errors.New("abilities read failed"))
		}
	}))
	t.Cleanup(func() {
		require.NoError(t, DB.Callback().Query().Remove("test:fail_abilities"))
	})

	require.NotPanics(t, InitChannelCache)
	require.True(t, failed)
	assert.True(t, IsChannelEnabledForGroupModel("default", "m", 1))
}

func TestInitChannelCacheKeepsCacheWhenChannelsQueryFails(t *testing.T) {
	setupChannelCacheSafetyTest(t)
	require.NoError(t, DB.Create(&Channel{
		Id: 1, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "m",
	}).Error)
	InitChannelCache()
	require.True(t, IsChannelEnabledForGroupModel("default", "m", 1))

	failed := false
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register("test:fail_channels", func(db *gorm.DB) {
		if _, ok := db.Statement.Dest.(*[]*Channel); ok {
			failed = true
			_ = db.AddError(errors.New("channels read failed"))
		}
	}))
	t.Cleanup(func() {
		require.NoError(t, DB.Callback().Query().Remove("test:fail_channels"))
	})

	require.NotPanics(t, InitChannelCache)
	require.True(t, failed)
	assert.True(t, IsChannelEnabledForGroupModel("default", "m", 1))
}
