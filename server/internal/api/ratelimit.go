package api

import (
	"context"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// RateLimitBackend 是跨实例共享令牌桶的可选实现。
type RateLimitBackend interface {
	TakeToken(ctx context.Context, scope, key string, rps float64, burst int, idleTTL time.Duration) (bool, time.Duration, error)
}

var (
	rateLimitBackendMu sync.RWMutex
	rateLimitBackend   RateLimitBackend
	rateLimitLogMu     sync.Mutex
	rateLimitLastLog   time.Time
)

// SetRateLimitBackend 在路由注册前设置共享后端；nil 回退进程内令牌桶。
func SetRateLimitBackend(backend RateLimitBackend) {
	rateLimitBackendMu.Lock()
	rateLimitBackend = backend
	rateLimitBackendMu.Unlock()
}

func currentRateLimitBackend() RateLimitBackend {
	rateLimitBackendMu.RLock()
	defer rateLimitBackendMu.RUnlock()
	return rateLimitBackend
}

const (
	// maxRateLimitBuckets 令牌桶硬容量：map 中桶数量绝不超过该值，内存有确定上限。
	// 取 65536 而非旧的清理触发值 4096：单桶只有令牌数与两个时间戳，叠加 map 条目与 IP 字符串后
	// 也只是数百字节量级，65536 个桶约十 MB 量级（估算）、内存可接受；而 4096 在 10 分钟空闲窗口内
	// 很容易被合法的分散来源打满（CGNAT 地址池轮换、IPv6 临时地址、用户量较大等），误伤新用户。
	// 代价是极端洪水下新来源会被拒绝（见 take），换来内存硬上限。
	maxRateLimitBuckets = 65536
	// rateLimitIdleTTL 空闲桶存活时间：超过该时长未被访问的桶在清理时移除。
	rateLimitIdleTTL = 10 * time.Minute
)

// RateLimitConfig 按客户端 IP 限流的配置。
type RateLimitConfig struct {
	// RequestsPerSecond 每秒补充的令牌数（稳态速率）。
	RequestsPerSecond float64
	// Burst 桶容量，即允许的瞬时突发请求数。
	Burst int
	// ExemptPaths 不限流的路径（精确匹配，如 /healthz）。
	ExemptPaths []string
}

// tokenBucket 单个客户端 IP 的令牌桶。
type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// rateLimiter 按 IP 分桶；memory 模式用进程内 map，redis 模式委托共享后端并把本地 map 作为故障回退。
type rateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*tokenBucket
	rps         float64
	burst       int
	scope       string
	backend     RateLimitBackend
	exemptPaths map[string]struct{}
	now         func() time.Time
}

// newRateLimiter 按配置构造限流器；非正的速率/突发值回落到宽松默认值。
func newRateLimiter(cfg RateLimitConfig) *rateLimiter {
	rps := cfg.RequestsPerSecond
	if rps <= 0 {
		rps = 20
	}
	burst := cfg.Burst
	if burst <= 0 {
		burst = 40
	}
	exempt := make(map[string]struct{}, len(cfg.ExemptPaths))
	for _, p := range cfg.ExemptPaths {
		exempt[p] = struct{}{}
	}
	return &rateLimiter{
		buckets:     make(map[string]*tokenBucket),
		rps:         rps,
		burst:       burst,
		scope:       "global-ip",
		backend:     currentRateLimitBackend(),
		exemptPaths: exempt,
		now:         time.Now,
	}
}

// RateLimit 返回按客户端 IP 限流的中间件：有令牌放行，无令牌回 429 并带 Retry-After。
// /healthz 与 WebSocket 升级请求不限流：探针与长连接不是刷 chat/TTS 成本的主要入口。
func RateLimit(cfg RateLimitConfig) gin.HandlerFunc {
	return newRateLimiter(cfg).handler()
}

// handler 把限流器接入 gin 中间件链。
func (rl *rateLimiter) handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		if rl.isExempt(c) {
			c.Next()
			return
		}
		allowed, retryAfter := rl.takeContext(c.Request.Context(), c.ClientIP(), rl.now())
		if allowed {
			c.Next()
			return
		}
		retryAfterSec := int(math.Ceil(retryAfter.Seconds()))
		if retryAfterSec < 1 {
			retryAfterSec = 1
		}
		c.Header("Retry-After", strconv.Itoa(retryAfterSec))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":          "rate_limited",
			"retry_after_ms": int(math.Ceil(float64(retryAfter) / float64(time.Millisecond))),
		})
	}
}

// isExempt 判断请求是否豁免限流：配置中的路径、/healthz 以及 WebSocket 升级请求。
func (rl *rateLimiter) isExempt(c *gin.Context) bool {
	if c.Request.URL.Path == "/healthz" {
		return true
	}
	if _, ok := rl.exemptPaths[c.Request.URL.Path]; ok {
		return true
	}
	// WebSocket 升级请求：建连后不再走普通 HTTP 接口，升级本身不限流。
	if strings.Contains(strings.ToLower(c.GetHeader("Connection")), "upgrade") {
		return true
	}
	if c.GetHeader("Sec-WebSocket-Protocol") != "" {
		return true
	}
	return false
}

// take 为 ip 尝试取一个令牌：成功返回 true；失败返回距下一个令牌可用的等待时长。
func (rl *rateLimiter) take(ip string, now time.Time) (bool, time.Duration) {
	return rl.takeContext(context.Background(), ip, now)
}

func (rl *rateLimiter) takeContext(ctx context.Context, ip string, now time.Time) (bool, time.Duration) {
	if rl.backend != nil {
		allowed, retryAfter, err := rl.backend.TakeToken(
			ctx, rl.scope, ip, rl.rps, rl.burst, rateLimitIdleTTL,
		)
		if err == nil {
			return allowed, retryAfter
		}
		logRateLimitBackendError(rl.scope, err)
	}
	return rl.takeLocal(ip, now)
}

func (rl *rateLimiter) takeLocal(ip string, now time.Time) (bool, time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, ok := rl.buckets[ip]
	if !ok {
		// 新 IP 需要新建桶。桶数达硬容量时先清理空闲桶；清理后仍满则拒绝该新来源、
		// 不为它建桶（由 handler 回 429），保证内存硬上限。
		// 这里刻意不淘汰任何活跃桶：淘汰老用户桶会让攻击者用大量新 IP 把老桶挤掉，
		// 被挤掉的用户下次请求就等于拿到一个新的满额度桶，限额被变相重置、等于放宽限流；
		// 拒绝新来源只牺牲极端洪水场景下的新连接（空闲桶随 TTL 清理后即可恢复），
		// 已有桶的 IP 不受影响、照常补充令牌判定。随机/LRU 淘汰活跃桶即属此类，不采用。
		if len(rl.buckets) >= maxRateLimitBuckets {
			rl.cleanupLocked(now)
		}
		if len(rl.buckets) >= maxRateLimitBuckets {
			return false, time.Second
		}
		b = &tokenBucket{tokens: float64(rl.burst), lastRefill: now, lastSeen: now}
		rl.buckets[ip] = b
	}
	// 按流逝时间补充令牌，封顶为桶容量。
	if elapsed := now.Sub(b.lastRefill); elapsed > 0 {
		b.tokens += elapsed.Seconds() * rl.rps
		if b.tokens > float64(rl.burst) {
			b.tokens = float64(rl.burst)
		}
		b.lastRefill = now
	}
	b.lastSeen = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / rl.rps * float64(time.Second))
}

func logRateLimitBackendError(scope string, err error) {
	rateLimitLogMu.Lock()
	defer rateLimitLogMu.Unlock()
	if time.Since(rateLimitLastLog) < 30*time.Second {
		return
	}
	rateLimitLastLog = time.Now()
	log.Printf("[限流] 共享后端不可用 scope=%s，已回退进程内令牌桶: %v", scope, err)
}

// cleanupLocked 移除空闲超时（rateLimitIdleTTL 内无访问）的桶，调用方须持有 mu。
func (rl *rateLimiter) cleanupLocked(now time.Time) {
	for ip, b := range rl.buckets {
		if now.Sub(b.lastSeen) > rateLimitIdleTTL {
			delete(rl.buckets, ip)
		}
	}
}

// bucketCount 返回当前桶数量，仅供同包测试观察内存清理效果。
func (rl *rateLimiter) bucketCount() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

// defaultRateLimitConfig 从环境变量读取默认限流参数，非法值回落默认值。
// 默认 20 req/s、突发 40：正常单机调试连点远低于此，公开部署后可挡住 chat/TTS 刷量。
func defaultRateLimitConfig() RateLimitConfig {
	rps := 20.0
	if v := os.Getenv("RATE_LIMIT_RPS"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			rps = f
		}
	}
	burst := 40
	if v := os.Getenv("RATE_LIMIT_BURST"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			burst = n
		}
	}
	return RateLimitConfig{RequestsPerSecond: rps, Burst: burst}
}

// TrustedProxiesFromEnv 从环境变量 RATE_LIMIT_TRUSTED_PROXIES 读取 gin 可信代理列表（逗号分隔）。
// ClientIP() 只在请求来自可信代理时才采信 X-Forwarded-For：默认信任所有代理会被伪造 IP 绕过限流，
// 不信任任何代理时经同机 nginx 反代的所有用户都会共用 127.0.0.1 桶。未设置时默认信任回环（同机反代形态）；
// 显式设为 none 或空字符串时返回 nil（不信任任何代理，直接用 RemoteAddr）。线上跑在 Cloudflare 等
// 反代后面时，必须把真实回源 IP 段写入该变量，否则要么限流被绕过、要么所有人共用一个桶。
func TrustedProxiesFromEnv() []string {
	v, ok := os.LookupEnv("RATE_LIMIT_TRUSTED_PROXIES")
	if !ok {
		return []string{"127.0.0.1", "::1"}
	}
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return nil
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
