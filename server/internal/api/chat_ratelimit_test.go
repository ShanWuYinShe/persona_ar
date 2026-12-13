package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// TestChatRateLimiterTakeAndRefill 验证令牌桶：突发耗尽后拒绝，随时间补充后恢复，不同 key 互不干扰。
func TestChatRateLimiterTakeAndRefill(t *testing.T) {
	l := newChatRateLimiter(60, 3) // 每秒补 1 枚，桶容量 3
	now := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		if ok, _ := l.take("k1", now); !ok {
			t.Fatalf("第 %d 次取令牌应成功", i+1)
		}
	}
	ok, retry := l.take("k1", now)
	if ok || retry <= 0 {
		t.Fatalf("桶耗尽应拒绝并给出等待时长，实际 ok=%v retry=%v", ok, retry)
	}
	if ok, _ := l.take("k2", now); !ok {
		t.Fatalf("不同 key 不应受 k1 耗尽影响")
	}
	if ok, _ := l.take("k1", now.Add(2*time.Second)); !ok {
		t.Fatalf("等待 2 秒后应补满令牌并放行")
	}
}

// TestChatRateLimiterHandler429 验证中间件：超限回 429 带 Retry-After，且请求体被正确回填供 handler 绑定。
func TestChatRateLimiterHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	l := newChatRateLimiter(30, 2)
	r := gin.New()
	r.POST("/x", l.handler(), func(c *gin.Context) {
		var body map[string]interface{}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
			return
		}
		c.JSON(http.StatusOK, body)
	})

	post := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"user_id":"`+user+`","message":"hi"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	for i := 0; i < 2; i++ {
		w := post("user_a")
		if w.Code != http.StatusOK {
			t.Fatalf("第 %d 次请求应放行且能读到回填的请求体，实际 %d：%s", i+1, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "user_a") {
			t.Errorf("handler 应能绑定到回填请求体的 user_id，实际响应：%s", w.Body.String())
		}
	}
	w := post("user_a")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("突发耗尽后应回 429，实际 %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("429 响应应带 Retry-After 头")
	}
	// IP 为主键：同一测试 IP 下换 user_id 同样被限（防随机 user_id 绕过）。
	if w := post("user_b"); w.Code != http.StatusTooManyRequests {
		t.Errorf("同 IP 换 user_id 应同样被 429（IP 主键），实际 %d", w.Code)
	}
}
