package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// newFakeClockRateLimiter 构造假时钟限流器，返回的 advance 闭包用于快进假时钟。
func newFakeClockRateLimiter(cfg RateLimitConfig) (*rateLimiter, func(time.Duration)) {
	current := time.Unix(1700000000, 0)
	rl := newRateLimiter(cfg)
	rl.now = func() time.Time { return current }
	return rl, func(d time.Duration) { current = current.Add(d) }
}

// newRateLimitTestRouter 构造带限流中间件的测试路由（中间件全局挂载，以便验证豁免逻辑）。
func newRateLimitTestRouter(rl *rateLimiter) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(rl.handler())
	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "healthy"}) })
	r.GET("/api/v1/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	return r
}

func doRateLimitRequest(r *gin.Engine, path, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRateLimitBurstThen429(t *testing.T) {
	rl, _ := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 3})
	r := newRateLimitTestRouter(rl)

	for i := 0; i < 3; i++ {
		w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("突发额度内第 %d 次请求应 200，实际 %d：%s", i+1, w.Code, w.Body.String())
		}
	}

	w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("超过 burst 应回 429，实际 %d：%s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 响应应为 JSON：%v", err)
	}
	if body["error"] != "rate_limited" {
		t.Fatalf("429 body.error 应为 rate_limited，实际 %v", body["error"])
	}
	retryMs, ok := body["retry_after_ms"].(float64)
	if !ok || retryMs < 1 {
		t.Fatalf("retry_after_ms 应为正数，实际 %v", body["retry_after_ms"])
	}
	retryAfter, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After 应为 >=1 的秒数，实际 %q", w.Header().Get("Retry-After"))
	}
}

func TestRateLimitRefillsAfterTimeAdvance(t *testing.T) {
	rl, advance := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 2})
	r := newRateLimitTestRouter(rl)

	// 用尽突发额度
	for i := 0; i < 2; i++ {
		w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("额度内第 %d 次请求应 200，实际 %d", i+1, w.Code)
		}
	}
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("额度用尽后应 429，实际 %d", w.Code)
	}

	// 快进 1 秒应恢复一个令牌
	advance(time.Second)
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusOK {
		t.Fatalf("快进 1 秒后应恢复额度并回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("恢复的额度用尽后应再次 429，实际 %d", w.Code)
	}
}

func TestRateLimitPerIPIsolation(t *testing.T) {
	rl, _ := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 2})
	r := newRateLimitTestRouter(rl)

	// IP-A 用尽额度后被限
	for i := 0; i < 2; i++ {
		if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusOK {
			t.Fatalf("IP-A 第 %d 次请求应 200，实际 %d", i+1, w.Code)
		}
	}
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("IP-A 超额应 429，实际 %d", w.Code)
	}

	// 不同 IP 分桶互不影响：IP-B 仍有额度
	if w := doRateLimitRequest(r, "/api/v1/ping", "2.2.2.2:1000", nil); w.Code != http.StatusOK {
		t.Fatalf("IP-B 首次请求应 200，实际 %d", w.Code)
	}
}

func TestRateLimitExemptsHealthzAndWebSocketUpgrade(t *testing.T) {
	rl, _ := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 1})
	r := newRateLimitTestRouter(rl)

	// 用尽唯一的突发额度（假时钟冻结，不会补充）
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusOK {
		t.Fatalf("首次普通请求应 200，实际 %d", w.Code)
	}

	// /healthz 不限流
	for i := 0; i < 3; i++ {
		if w := doRateLimitRequest(r, "/healthz", "1.1.1.1:1000", nil); w.Code != http.StatusOK {
			t.Fatalf("第 %d 次 /healthz 应 200，实际 %d", i+1, w.Code)
		}
	}

	// WebSocket 升级请求不限流（Connection: Upgrade 与 Sec-WebSocket-Protocol 两种形态）
	for i := 0; i < 3; i++ {
		headers := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket"}
		if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", headers); w.Code != http.StatusOK {
			t.Fatalf("第 %d 次 WS 升级请求应 200，实际 %d", i+1, w.Code)
		}
	}
	headers := map[string]string{"Sec-WebSocket-Protocol": "graphql-ws"}
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", headers); w.Code != http.StatusOK {
		t.Fatalf("带 Sec-WebSocket-Protocol 的请求应 200，实际 %d", w.Code)
	}

	// 普通请求仍被限流（豁免请求不消耗也不恢复普通额度）
	if w := doRateLimitRequest(r, "/api/v1/ping", "1.1.1.1:1000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("豁免请求之后普通请求仍应 429，实际 %d", w.Code)
	}
}

// fillRateLimitBuckets 以假时钟当前时刻为 n 个互不相同的 IP 各建一个桶（每 IP 一次 take 调用的内部填充，不走 HTTP），并返回首个填充 IP 供后续复用。
func fillRateLimitBuckets(t *testing.T, rl *rateLimiter, n int) string {
	t.Helper()
	now := rl.now()
	first := ""
	for i := 0; i < n; i++ {
		ip := fmt.Sprintf("203.0.%d.%d", i/256, i%256)
		if i == 0 {
			first = ip
		}
		if ok, _ := rl.take(ip, now); !ok {
			t.Fatalf("填充第 %d 个桶（ip=%s）应成功，实际被拒", i+1, ip)
		}
	}
	return first
}

func TestRateLimitCleanupIdleBuckets(t *testing.T) {
	rl, advance := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1000, Burst: 1000})
	r := newRateLimitTestRouter(rl)

	// 直接调用内部 take 造满 maxRateLimitBuckets 个新鲜桶（不走 HTTP，避免起大量请求）
	fillRateLimitBuckets(t, rl, maxRateLimitBuckets)
	if got := rl.bucketCount(); got != maxRateLimitBuckets {
		t.Fatalf("清理前应有 %d 个桶，实际 %d", maxRateLimitBuckets, got)
	}

	// 快进超过空闲 TTL 后再来一个新 IP：触发清理，过期桶应全部移除，只剩新桶
	advance(11 * time.Minute)
	if w := doRateLimitRequest(r, "/api/v1/ping", "192.168.0.1:1000", nil); w.Code != http.StatusOK {
		t.Fatalf("新 IP 请求应 200，实际 %d", w.Code)
	}
	if got := rl.bucketCount(); got != 1 {
		t.Fatalf("空闲桶清理后应只剩 1 个新桶，实际 %d", got)
	}
}

func TestRateLimitHardCapRejectsNewIP(t *testing.T) {
	rl, advance := newFakeClockRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 1})
	r := newRateLimitTestRouter(rl)

	// 造满硬容量的新鲜桶（每 IP 一次请求、都在活跃期，cleanup 一个也删不掉）
	existingIP := fillRateLimitBuckets(t, rl, maxRateLimitBuckets)
	if got := rl.bucketCount(); got != maxRateLimitBuckets {
		t.Fatalf("填充后应有 %d 个桶，实际 %d", maxRateLimitBuckets, got)
	}

	// 新 IP 被拒：直接 take 返回 false 与 1 秒等待时长，且不为其建桶、桶数不超容量
	ok, retryAfter := rl.take("198.51.100.99", rl.now())
	if ok {
		t.Fatalf("桶打满时新 IP 应被拒（false），实际放行")
	}
	if retryAfter != time.Second {
		t.Fatalf("桶打满时新 IP 等待时长应为 1s，实际 %v", retryAfter)
	}
	if got := rl.bucketCount(); got != maxRateLimitBuckets {
		t.Fatalf("拒绝新 IP 后桶数应仍为 %d（不超容量、不为其建桶），实际 %d", maxRateLimitBuckets, got)
	}
	// HTTP 层同样回 429
	if w := doRateLimitRequest(r, "/api/v1/ping", "198.51.100.99:1000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("桶打满时新 IP 走 HTTP 应 429，实际 %d：%s", w.Code, w.Body.String())
	}

	// 已存在的 IP 在容量打满后仍正常限流、不被误伤：快进 1 秒补满令牌（rps=1、burst=1）后应放行
	advance(time.Second)
	if w := doRateLimitRequest(r, "/api/v1/ping", existingIP+":1000", nil); w.Code != http.StatusOK {
		t.Fatalf("容量打满后已有 IP 补令牌后应 200，实际 %d：%s", w.Code, w.Body.String())
	}

	// 推进超过空闲 TTL 后再来新 IP：cleanup 生效清除过期桶，新 IP 可以建桶并放行
	advance(11 * time.Minute)
	if w := doRateLimitRequest(r, "/api/v1/ping", "192.168.0.1:1000", nil); w.Code != http.StatusOK {
		t.Fatalf("空闲桶清理后新 IP 应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := rl.bucketCount(); got != 1 {
		t.Fatalf("空闲桶全部清理后应只剩 1 个新桶，实际 %d", got)
	}
}

func TestDefaultRateLimitConfigFromEnv(t *testing.T) {
	// 非法值回落默认值
	t.Setenv("RATE_LIMIT_RPS", "不是数字")
	t.Setenv("RATE_LIMIT_BURST", "-5")
	cfg := defaultRateLimitConfig()
	if cfg.RequestsPerSecond != 20 || cfg.Burst != 40 {
		t.Fatalf("非法环境变量应回落默认 20/40，实际 %v/%d", cfg.RequestsPerSecond, cfg.Burst)
	}

	// 合法值被采纳
	t.Setenv("RATE_LIMIT_RPS", "5.5")
	t.Setenv("RATE_LIMIT_BURST", "7")
	cfg = defaultRateLimitConfig()
	if cfg.RequestsPerSecond != 5.5 || cfg.Burst != 7 {
		t.Fatalf("合法环境变量应被采纳，实际 %v/%d", cfg.RequestsPerSecond, cfg.Burst)
	}
}

func TestTrustedProxiesFromEnv(t *testing.T) {
	t.Run("未设置回落回环默认", func(t *testing.T) {
		// t.Setenv 无法表达未设置：手动 Unsetenv 并在子测试结束时恢复原状
		old, had := os.LookupEnv("RATE_LIMIT_TRUSTED_PROXIES")
		_ = os.Unsetenv("RATE_LIMIT_TRUSTED_PROXIES")
		defer func() {
			if had {
				_ = os.Setenv("RATE_LIMIT_TRUSTED_PROXIES", old)
			} else {
				_ = os.Unsetenv("RATE_LIMIT_TRUSTED_PROXIES")
			}
		}()
		got := TrustedProxiesFromEnv()
		if want := []string{"127.0.0.1", "::1"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("未设置应返回回环默认 %v，实际 %v", want, got)
		}
	})

	t.Run("逗号分隔并trim", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "10.0.0.0/8, 192.168.1.1")
		got := TrustedProxiesFromEnv()
		if want := []string{"10.0.0.0/8", "192.168.1.1"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("逗号分隔并 trim 后应为 %v，实际 %v", want, got)
		}
	})

	t.Run("none不信任任何代理", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "none")
		if got := TrustedProxiesFromEnv(); got != nil {
			t.Fatalf("设为 none 应返回 nil，实际 %v", got)
		}
	})

	t.Run("空字符串不信任任何代理", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "")
		if got := TrustedProxiesFromEnv(); got != nil {
			t.Fatalf("设为空字符串应返回 nil，实际 %v", got)
		}
	})
}
