package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelReaderHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)

	oldDB := model.DB
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	model.DB = db
	t.Cleanup(func() {
		model.DB = oldDB
	})

	channel := model.Channel{
		Type:           1,
		Key:            "short-key\nlong-private-credential-123456",
		Name:           "hidden-channel",
		Status:         common.ChannelStatusEnabled,
		Models:         "gpt-4o",
		Group:          "default",
		ChannelInfo:    model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
		Setting:        stringPtr(`{"proxy":"http://hidden-proxy","pass_through_body_enabled":true}`),
		OtherSettings:  `{"vertex_project_id":"hidden-project","upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride:  stringPtr(`{"k":"hidden-param"}`),
		HeaderOverride: stringPtr(`{"X-Key":"hidden-header"}`),
		OtherInfo:      `{"error":{"message":"dial tcp backend.test:8080: i/o timeout","address":"10.0.0.8"}}`,
	}
	require.NoError(t, db.Create(&channel).Error)
	return db
}

func channelReaderJSONRequest(t *testing.T, handler gin.HandlerFunc, method, path, body, id string, role int) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 1)
	ctx.Set("role", role)
	if id != "" {
		ctx.Params = gin.Params{{Key: "id", Value: id}}
	}
	ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}

func TestGetChannelHandlerHidesSensitiveConfigForAdmin(t *testing.T) {
	db := setupChannelReaderHandlerTestDB(t)
	var stored model.Channel
	require.NoError(t, db.First(&stored).Error)
	id := strconv.Itoa(stored.Id)

	adminBody := channelReaderJSONRequest(t, GetChannel, http.MethodGet, "/api/channel/"+id, "", id, common.RoleAdminUser)
	assert.NotContains(t, adminBody, "hidden-proxy")
	assert.NotContains(t, adminBody, "hidden-project")
	assert.NotContains(t, adminBody, "hidden-param")
	assert.NotContains(t, adminBody, "hidden-header")
	assert.NotContains(t, adminBody, "short-key")
	assert.NotContains(t, adminBody, "long-private-credential")
	assert.NotContains(t, adminBody, "backend.test")
	assert.NotContains(t, adminBody, "10.0.0.8")
	assert.Contains(t, adminBody, "pass_through_body_enabled")
	assert.Contains(t, adminBody, "pending-model")
	assert.Contains(t, adminBody, `"has_param_override":true`)

	rootBody := channelReaderJSONRequest(t, GetChannel, http.MethodGet, "/api/channel/"+id, "", id, common.RoleRootUser)
	assert.Contains(t, rootBody, "hidden-proxy")
	assert.Contains(t, rootBody, "hidden-header")
	assert.NotContains(t, rootBody, "short-key")
	assert.NotContains(t, rootBody, "backend.test")
}

func TestManageMultiKeysHandlerHidesShortAndFullKeys(t *testing.T) {
	db := setupChannelReaderHandlerTestDB(t)
	var stored model.Channel
	require.NoError(t, db.First(&stored).Error)

	body := channelReaderJSONRequest(t, ManageMultiKeys, http.MethodPost, "/api/channel/multi_key/manage",
		fmt.Sprintf(`{"channel_id":%d,"action":"get_key_status"}`, stored.Id), "", common.RoleAdminUser)
	assert.NotContains(t, body, "short-key")
	assert.NotContains(t, body, "long-private-credential")
	assert.Contains(t, body, `"key_preview":"****"`)
	assert.Contains(t, body, `"key_preview":"long****"`)
}
