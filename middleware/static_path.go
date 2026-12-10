package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// 问卷静态资源目录前缀；只拦截这个目录，避免影响其他静态资源。
const questionnaireStaticPrefix = "/static/questionnaire/"

// RejectQuestionnairePathTraversal 在 gin-contrib/static 之前执行，
// 只保护问卷上传目录。gin-contrib/static 的 Exists() 会把 URL 路径拼到
// 静态根目录上做 os.Stat，含 .. 的路径可能逃逸到项目根目录，从而泄露
// 服务器上任意文件是否存在。把拦截范围限制在 /static/questionnaire/，
// 其他静态路径完全不受影响。
func RejectQuestionnairePathTraversal() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 只有问卷目录下的路径才做穿越检查，其他静态路径直接放行。
		if strings.HasPrefix(c.Request.URL.Path, questionnaireStaticPrefix) &&
			hasPathTraversal(c.Request.URL.Path) {
			// 统一返回 404，避免攻击者区分路径是否存在。
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	}
}

// hasPathTraversal 判断路径中是否包含 .. 段或反斜杠。
func hasPathTraversal(path string) bool {
	// URL.Path 已经由 Go 解码，%2e%2e 也会在这里变成 ..。
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." || strings.Contains(segment, "\\") {
			return true
		}
	}
	return false
}
