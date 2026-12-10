package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	// maxJSONBodyBytes 普通 JSON 请求体上限：对话/状态/配置这类接口的正常请求都在几十 KB 量级。
	maxJSONBodyBytes int64 = 1 << 20 // 1 MiB
	// maxAudioBodyBytes 语音识别上传上限：兼容 16k/48k 单声道 30 秒左右的 wav。
	maxAudioBodyBytes int64 = 32 << 20 // 32 MiB
)

// LimitRequestBody 限制请求体大小，避免超大 JSON 直接撑爆内存。
// 有 Content-Length 时在进入 handler 前直接回 413；分块传输则用 MaxBytesReader 兜底（读取超限即报错）。
func LimitRequestBody() gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := maxJSONBodyBytes
		if strings.HasPrefix(c.Request.URL.Path, "/api/v1/asr/transcribe") {
			limit = maxAudioBodyBytes
		}
		if c.Request.ContentLength > limit {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"detail": "请求体过大"})
			return
		}
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
