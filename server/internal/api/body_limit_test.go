package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newLimitedTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(LimitRequestBody())
	// 普通 JSON 接口
	r.POST("/api/v1/echo", func(c *gin.Context) {
		var body map[string]any
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
			return
		}
		c.JSON(http.StatusOK, body)
	})
	// 语音识别上传接口（更大的音频上限）
	r.POST("/api/v1/asr/transcribe", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func TestLimitRequestBodyAllowsNormalJSON(t *testing.T) {
	r := newLimitedTestRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/echo", bytes.NewReader([]byte(`{"message":"你好"}`)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("正常 JSON 请求应通过，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestLimitRequestBodyRejectsOversizedJSON(t *testing.T) {
	r := newLimitedTestRouter()
	body := bytes.Repeat([]byte("a"), int(maxJSONBodyBytes)+1)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/echo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限 JSON 应回 413，实际 %d", w.Code)
	}
}

func TestLimitRequestBodyAllowsAudioUpload(t *testing.T) {
	r := newLimitedTestRouter()
	// 2 MiB：超过 JSON 上限但低于音频上限
	body := bytes.Repeat([]byte("a"), 2<<20)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/asr/transcribe", bytes.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("音频接口应放行 2MiB 请求，实际 %d", w.Code)
	}
}
