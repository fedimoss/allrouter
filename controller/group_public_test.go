package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetUserGroupsAnonymousDoesNotQueryUsers(t *testing.T) {
	previousDB, previousMode := model.DB, gin.Mode()
	model.DB = nil
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() {
		model.DB = previousDB
		gin.SetMode(previousMode)
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/user/groups", nil)
	require.NotPanics(t, func() { GetUserGroups(c) })
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"success":true`)
}
