package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestVolcEngineModelDiscoveryCreateAndEdit(t *testing.T) {
	// This handler also runs in isolation, without the application's main().
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"upstream-model"}]}`))
	}))
	t.Cleanup(upstream.Close)

	t.Run("create", func(t *testing.T) {
		body, err := common.Marshal(map[string]any{
			"type": constant.ChannelTypeVolcEngine, "base_url": upstream.URL, "key": "test-key",
		})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		FetchModels(c)
		require.Equal(t, http.StatusOK, recorder.Code)
		var result struct {
			Success bool     `json:"success"`
			Data    []string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.Equal(t, []string{"upstream-model"}, result.Data)
	})
	t.Run("edit", func(t *testing.T) {
		previousDB := model.DB
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		model.DB = db
		t.Cleanup(func() {
			model.DB = previousDB
			require.NoError(t, sqlDB.Close())
		})
		require.NoError(t, db.AutoMigrate(&model.Channel{}))
		channel := &model.Channel{
			Id: 42, Type: constant.ChannelTypeVolcEngine, BaseURL: &upstream.URL, Key: "test-key",
		}
		require.NoError(t, db.Create(channel).Error)
		router := gin.New()
		router.GET("/api/channel/fetch_models/:id", FetchUpstreamModels)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channel/fetch_models/42", nil))
		require.Equal(t, http.StatusOK, recorder.Code)
		var result struct {
			Success bool     `json:"success"`
			Data    []string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.Equal(t, []string{"upstream-model"}, result.Data)
	})
}
