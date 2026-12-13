package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

const (
	// maxAudioBodyBytes 语音识别上传上限：兼容 16k/48k 单声道 30 秒左右的 wav，
	// 始终不低于普通 JSON 的 MAX_REQUEST_BYTES，避免音频接口被通用上限误伤。
	maxAudioBodyBytes int64 = 32 << 20 // 32 MiB
	// defaultMaxRequestBytes MAX_REQUEST_BYTES 未配置/非法时的默认请求体上限（8 MiB）。
	defaultMaxRequestBytes int64 = 8388608
)

// requestBodyLimit 读取普通 JSON 接口的请求体上限（MAX_REQUEST_BYTES，非法值回退默认）。
func requestBodyLimit() int64 {
	if config.Settings != nil && config.Settings.MaxRequestBytes > 0 {
		return int64(config.Settings.MaxRequestBytes)
	}
	return defaultMaxRequestBytes
}

// LimitRequestBody 限制请求体大小，避免超大 JSON 直接撑爆内存。
// 有 Content-Length 时在进入 handler 前直接回 413；分块传输则用 MaxBytesReader 兜底（读取超限即报错）。
func LimitRequestBody() gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := requestBodyLimit()
		if strings.HasPrefix(c.Request.URL.Path, "/api/v1/asr/transcribe") && limit < maxAudioBodyBytes {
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
