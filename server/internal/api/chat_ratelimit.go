package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

// chatRateLimiter 按 IP 主键的令牌桶：user_id 只进限流日志、不进桶键，
// 否则客户端每次换随机 user_id 就能绕过限流。与全局 IP 限流（ratelimit.go）叠加：
// 全局防单 IP 洪水，本限流对聊天四接口收更紧的突发额度，防高频刷接口烧 LLM 与 TTS 成本。
// memory 模式桶在进程内；redis 模式使用同 scope 的共享令牌桶，Redis 故障时回退本地桶。
type chatRateLimiter struct {
	mu              sync.Mutex
	buckets         map[string]*tokenBucket
	refillPerSecond float64
	burst           int
	scope           string
	backend         RateLimitBackend
	label           string
	now             func() time.Time
}

func newChatRateLimiter(perMinute, burst int) *chatRateLimiter {
	return newChatRateLimiterWithScope("chat", perMinute, burst)
}

func newChatRateLimiterWithScope(scope string, perMinute, burst int) *chatRateLimiter {
	if perMinute <= 0 {
		perMinute = 30
	}
	if burst <= 0 {
		burst = 10
	}
	return &chatRateLimiter{
		buckets:         make(map[string]*tokenBucket),
		refillPerSecond: float64(perMinute) / 60,
		burst:           burst,
		scope:           scope,
		backend:         currentRateLimitBackend(),
		now:             time.Now,
	}
}

func chatRateLimiterFromSettings() *chatRateLimiter {
	perMinute, burst := 30, 10
	if config.Settings != nil {
		perMinute = config.Settings.ChatRateLimitPerMinute
		burst = config.Settings.ChatRateLimitBurst
	}
	return newChatRateLimiter(perMinute, burst)
}

// handler 先读出请求体提取 user_id（并回填，供后续 handler 正常绑定；user_id 只用于限流日志），再按 IP 取令牌。
// 请求体在此之前已被 LimitRequestBody 包 MaxBytesReader，读失败按超限回 413；
// user_id 缺失或不可解析时日志记 user_default；实际用户数据归属由 handler 按登录账号的 account_id 决定。
func (l *chatRateLimiter) handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := "user_default"
		if c.Request.Body != nil {
			data, err := io.ReadAll(c.Request.Body)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"detail": "请求体过大"})
				return
			}
			c.Request.Body = io.NopCloser(bytes.NewReader(data))
			c.Request.ContentLength = int64(len(data))
			var probe struct {
				UserID string `json:"user_id"`
			}
			if json.Unmarshal(data, &probe) == nil && strings.TrimSpace(probe.UserID) != "" {
				userID = strings.TrimSpace(probe.UserID)
			}
		}
		allowed, retryAfter := l.takeContext(c.Request.Context(), c.ClientIP(), l.now())
		if allowed {
			c.Next()
			return
		}
		retryAfterSec := int(math.Ceil(retryAfter.Seconds()))
		if retryAfterSec < 1 {
			retryAfterSec = 1
		}
		label := l.label
		if label == "" {
			label = "聊天限流"
		}
		log.Printf("[%s] IP=%s user_id=%s 触发 IP 限流，%ds 后重试", label, c.ClientIP(), userID, retryAfterSec)
		c.Header("Retry-After", strconv.Itoa(retryAfterSec))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":          "rate_limited",
			"retry_after_ms": int(math.Ceil(float64(retryAfter) / float64(time.Millisecond))),
		})
	}
}

// take 与全局限流器同语义：按流逝时间补令牌封顶 burst；桶数达硬容量先清闲桶，仍满则拒绝新 key。
func (l *chatRateLimiter) take(key string, now time.Time) (bool, time.Duration) {
	return l.takeContext(context.Background(), key, now)
}

func (l *chatRateLimiter) takeContext(ctx context.Context, key string, now time.Time) (bool, time.Duration) {
	if l.backend != nil {
		allowed, retryAfter, err := l.backend.TakeToken(
			ctx, l.scope, key, l.refillPerSecond, l.burst, rateLimitIdleTTL,
		)
		if err == nil {
			return allowed, retryAfter
		}
		logRateLimitBackendError(l.scope, err)
	}
	return l.takeLocal(key, now)
}

func (l *chatRateLimiter) takeLocal(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxRateLimitBuckets {
			for k, old := range l.buckets {
				if now.Sub(old.lastSeen) > rateLimitIdleTTL {
					delete(l.buckets, k)
				}
			}
		}
		if len(l.buckets) >= maxRateLimitBuckets {
			return false, time.Second
		}
		b = &tokenBucket{tokens: float64(l.burst), lastRefill: now, lastSeen: now}
		l.buckets[key] = b
	}
	if elapsed := now.Sub(b.lastRefill); elapsed > 0 {
		b.tokens += elapsed.Seconds() * l.refillPerSecond
		if b.tokens > float64(l.burst) {
			b.tokens = float64(l.burst)
		}
		b.lastRefill = now
	}
	b.lastSeen = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.refillPerSecond * float64(time.Second))
}
