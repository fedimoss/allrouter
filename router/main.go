package router

import (
	"embed"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

func SetRouter(router *gin.Engine, buildFS embed.FS, indexPage []byte) {
	// Reject globally blacklisted source IPs after the top-level real-IP
	// resolver (installed by main) has populated Gin's trusted client IP.
	router.Use(middleware.ClientIPBlacklist())
	router.Use(middleware.TenantResolver())
	SetApiRouter(router)
	SetDashboardRouter(router)
	SetRelayRouter(router)
	SetVideoRouter(router)
	// 静态文件服务：/static 路径。问卷目录前的路径穿越拦截与文件响应头
	// 都只作用于 /static/questionnaire/，不影响其他静态资源与功能。
	router.Use(middleware.RejectQuestionnairePathTraversal())
	router.Use(middleware.QuestionnaireFileHeaders())
	router.Use(static.Serve("/static", static.LocalFile("static", false)))
	// Telegram Mini App 页面（在 SPA NoRoute 兜底之前注册）
	router.GET("/telegram/miniapp", controller.TelegramMiniAppPage)
	frontendBaseUrl := os.Getenv("FRONTEND_BASE_URL")
	if common.IsMasterNode && frontendBaseUrl != "" {
		frontendBaseUrl = ""
		common.SysLog("FRONTEND_BASE_URL is ignored on master node")
	}
	if frontendBaseUrl == "" {
		SetWebRouter(router, buildFS, indexPage)
	} else {
		frontendBaseUrl = strings.TrimSuffix(frontendBaseUrl, "/")
		router.NoRoute(func(c *gin.Context) {
			c.Set(middleware.RouteTagKey, "web")
			c.Redirect(http.StatusMovedPermanently, fmt.Sprintf("%s%s", frontendBaseUrl, c.Request.RequestURI))
		})
	}
}
