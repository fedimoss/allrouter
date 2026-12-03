package middleware

import (
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// 图片扩展名：仍然内联返回，保证管理端缩略图和预览可用。
var inlineQuestionnaireImageExts = map[string]struct{}{
	".jpg":  {},
	".jpeg": {},
	".png":  {},
	".gif":  {},
	".webp": {},
}

// 可下载文档扩展名：命中时强制浏览器下载，避免 PDF/文本/Office 内容内联渲染。
var downloadQuestionnaireFileExts = map[string]struct{}{
	".pdf":  {},
	".doc":  {},
	".docx": {},
	".xls":  {},
	".xlsx": {},
	".ppt":  {},
	".pptx": {},
	".zip":  {},
	".txt":  {},
	".md":   {},
	".csv":  {},
	".json": {},
}

// QuestionnaireFileHeaders 加固 /static/questionnaire/ 的直接访问：
// 所有文件加 nosniff，非图片文档强制 Content-Disposition: attachment，
// 浏览器不会把上传的文本/PDF/Office 内容当页面内联渲染。
// 注意：这是纵深防御，不是访问控制，文件本身仍然公开可读。
func QuestionnaireFileHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 只处理问卷上传目录，其他静态资源不受影响。
		if strings.HasPrefix(c.Request.URL.Path, "/static/questionnaire/") {
			header := c.Writer.Header()
			// 禁止浏览器根据内容猜 MIME，降低伪装文件被当 HTML 执行的风险。
			header.Set("X-Content-Type-Options", "nosniff")

			// 取小写扩展名，判断是图片还是可下载文档。
			ext := strings.ToLower(path.Ext(c.Request.URL.Path))
			_, isImage := inlineQuestionnaireImageExts[ext]
			_, isDownload := downloadQuestionnaireFileExts[ext]

			// 图片保持内联预览；白名单文档强制下载；目录/未知扩展名不处理。
			if !isImage && isDownload {
				header.Set("Content-Disposition", "attachment")
			}
		}
		c.Next()
	}
}
