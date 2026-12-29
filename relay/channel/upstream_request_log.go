package channel

// 【临时诊断代码，排查完成后整体删除】
// 把实际发往上游的请求（URL、header、body）追加写入 {LogDir}/upstream-requests.log，
// 同时附带客户端原始请求体，便于对比协议转换前后的差异。
// 还原方式：删除本文件，并移除 api_request.go 中 DoApiRequest 里标注"临时诊断"的几行。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	common2 "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

const (
	upstreamRequestLogFileName = "upstream-requests.log"
	// 单个请求体落盘的最大字节数，超出截断，避免 base64 图片撑爆日志文件。
	upstreamRequestLogMaxBytes = 4 << 20
	// 错误响应体最多保留的字节数。
	upstreamResponseLogMaxBytes = 8 << 10
)

var upstreamRequestLogMu sync.Mutex

var upstreamRequestLogSensitiveHeaders = map[string]struct{}{
	"authorization":  {},
	"x-api-key":      {},
	"x-goog-api-key": {},
	"api-key":        {},
	"cookie":         {},
}

var upstreamRequestLogSensitiveQuery = map[string]struct{}{
	"key":          {},
	"api_key":      {},
	"access_token": {},
}

// captureUpstreamRequestBody 读尽即将发往上游的请求体，返回可重复读取的新 reader 和内容副本。
// 后续真正发出的请求使用新 reader，内容副本只用于落盘。
func captureUpstreamRequestBody(requestBody io.Reader) (io.Reader, []byte, error) {
	if requestBody == nil {
		return nil, nil, nil
	}
	data, err := io.ReadAll(requestBody)
	if err != nil {
		return nil, nil, err
	}
	return bytes.NewReader(data), data, nil
}

// logUpstreamRequest 把最终发往上游的请求写入日志文件。渠道测试请求不记录，避免噪音。
func logUpstreamRequest(c *gin.Context, info *common.RelayInfo, req *http.Request, upstreamBody []byte) {
	if info != nil && info.IsChannelTest {
		return
	}
	if common2.LogDir == nil || *common2.LogDir == "" {
		return
	}

	requestID := fmt.Sprintf("%v", c.Value(common2.RequestIdKey))
	var b strings.Builder
	fmt.Fprintf(&b, "===== %s request_id=%s =====\n", time.Now().Format("2006/01/02 15:04:05.000"), requestID)
	if c.Request != nil {
		fmt.Fprintf(&b, "client:   %s %s  ua=%q\n", c.Request.Method, c.Request.URL.Path, c.Request.UserAgent())
	}
	if info != nil {
		fmt.Fprintf(&b, "channel:  id=%d type=%d  relay_format=%s\n", info.ChannelId, info.ChannelType, info.RelayFormat)
		fmt.Fprintf(&b, "model:    %q -> %q\n", info.OriginModelName, info.UpstreamModelName)
	}
	fmt.Fprintf(&b, "upstream: %s %s\n", req.Method, maskUpstreamURLForLog(req.URL))
	fmt.Fprintf(&b, "headers:  %s\n", formatUpstreamHeadersForLog(req.Header))
	if clientBody := clientRequestBodyForLog(c); len(clientBody) > 0 {
		fmt.Fprintf(&b, "--- client request body (%d bytes) ---\n%s", len(clientBody), formatBodyForLog(clientBody))
	}
	fmt.Fprintf(&b, "--- upstream request body (%d bytes) ---\n%s", len(upstreamBody), formatBodyForLog(upstreamBody))
	appendUpstreamRequestLog(c, b.String())
}

// logUpstreamResponse 追加一行上游响应状态，便于把请求和结果对应起来。
// 非 2xx 响应同时把上游返回的错误体落盘，便于定位被拒的具体参数。
func logUpstreamResponse(c *gin.Context, info *common.RelayInfo, resp *http.Response) {
	if info != nil && info.IsChannelTest {
		return
	}
	if common2.LogDir == nil || *common2.LogDir == "" {
		return
	}
	status := 0
	var bodySnippet string
	if resp != nil {
		status = resp.StatusCode
		// 读出错误响应体后重建 resp.Body，保证下游错误处理仍能读到完整内容。
		if status >= 400 && resp.Body != nil {
			data, err := io.ReadAll(resp.Body)
			if err == nil {
				_ = resp.Body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(data))
				bodySnippet = string(data)
				if len(bodySnippet) > upstreamResponseLogMaxBytes {
					bodySnippet = bodySnippet[:upstreamResponseLogMaxBytes] + "... (truncated)"
				}
			}
		}
	}
	requestID := fmt.Sprintf("%v", c.Value(common2.RequestIdKey))
	line := fmt.Sprintf("--- upstream response: %d  request_id=%s ---\n", status, requestID)
	if bodySnippet != "" {
		line += bodySnippet + "\n"
	}
	appendUpstreamRequestLog(c, line+"\n")
}

// clientRequestBodyForLog 读取客户端原始请求体。只从已缓存的 BodyStorage 取，不触发重新读取。
func clientRequestBodyForLog(c *gin.Context) []byte {
	v, exists := c.Get(common2.KeyBodyStorage)
	if !exists || v == nil {
		return nil
	}
	storage, ok := v.(common2.BodyStorage)
	if !ok {
		return nil
	}
	body, err := storage.Bytes()
	if err != nil {
		return nil
	}
	return body
}

// formatBodyForLog 尽量以缩进 JSON 输出便于阅读；不是合法 JSON 或超限时退回原文并截断。
func formatBodyForLog(body []byte) string {
	if len(body) > upstreamRequestLogMaxBytes {
		return string(body[:upstreamRequestLogMaxBytes]) + "\n... (truncated, total " + strconv.Itoa(len(body)) + " bytes)\n"
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, body, "", "  "); err == nil {
		return pretty.String() + "\n"
	}
	return string(body) + "\n"
}

// maskUpstreamURLForLog 遮蔽 URL 中可能携带凭证的 query 参数。
func maskUpstreamURLForLog(u *url.URL) string {
	if u == nil {
		return ""
	}
	q := u.Query()
	for key := range q {
		if _, sensitive := upstreamRequestLogSensitiveQuery[strings.ToLower(key)]; sensitive {
			q[key] = []string{"***"}
		}
	}
	masked := *u
	masked.RawQuery = q.Encode()
	return masked.String()
}

// formatUpstreamHeadersForLog 按名称排序输出 header，凭证类 header 只保留名称。
func formatUpstreamHeadersForLog(h http.Header) string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		value := h.Get(name)
		if _, sensitive := upstreamRequestLogSensitiveHeaders[strings.ToLower(name)]; sensitive {
			value = "***"
		}
		parts = append(parts, name+"="+value)
	}
	return strings.Join(parts, "  ")
}

// appendUpstreamRequestLog 串行追加写入日志文件，失败只记录不影响请求。
func appendUpstreamRequestLog(c *gin.Context, content string) {
	upstreamRequestLogMu.Lock()
	defer upstreamRequestLogMu.Unlock()
	if err := os.MkdirAll(*common2.LogDir, 0o755); err != nil {
		logger.LogError(c, "upstream request log: mkdir failed: "+err.Error())
		return
	}
	path := filepath.Join(*common2.LogDir, upstreamRequestLogFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		logger.LogError(c, "upstream request log: open failed: "+err.Error())
		return
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		logger.LogError(c, "upstream request log: write failed: "+err.Error())
	}
}
