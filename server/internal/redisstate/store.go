// Package redisstate 保存可丢失、可重建的共享运行态：令牌桶与 LLM 每日调用配额。
package redisstate

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const quotaTTL = 48 * time.Hour

var tokenBucketScript = redis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local rps = tonumber(ARGV[2])
local burst = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])

local values = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(values[1])
local ts = tonumber(values[2])
if tokens == nil then
  tokens = burst
  ts = now
end

local elapsed = now - ts
if elapsed < 0 then
  elapsed = 0
end
tokens = math.min(burst, tokens + elapsed * rps)

local allowed = 0
local retry_ms = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
else
  retry_ms = math.ceil((1 - tokens) / rps * 1000)
end

redis.call('HSET', key, 'tokens', tokens, 'ts', now)
redis.call('EXPIRE', key, ttl)
return {allowed, retry_ms}
`)

var dailyQuotaScript = redis.NewScript(`
local global_key = KEYS[1]
local user_key = KEYS[2]
local user_limit = tonumber(ARGV[1])
local global_limit = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])

if global_limit <= 0 and user_limit <= 0 then
  return {1, 0}
end

local global_count = tonumber(redis.call('GET', global_key) or '0')
local user_count = tonumber(redis.call('GET', user_key) or '0')

if global_limit > 0 and global_count >= global_limit then
  return {0, 1}
end
if user_limit > 0 and user_count >= user_limit then
  return {0, 2}
end

if global_limit > 0 then
  redis.call('INCR', global_key)
  redis.call('EXPIRE', global_key, ttl)
end
if user_limit > 0 then
  redis.call('INCR', user_key)
  redis.call('EXPIRE', user_key, ttl)
end
return {1, 0}
`)

// Store 是共享 Redis 运行态客户端；业务事实不应写入这里。
type Store struct {
	client *redis.Client
	prefix string
	now    func() time.Time
}

func Open(ctx context.Context, rawURL, prefix string) (*Store, error) {
	options, err := redis.ParseURL(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	// 限流/配额位于请求关键路径，默认超时要短于 go-redis 的 5 秒；URL 显式参数仍可覆盖。
	if options.DialTimeout == 0 {
		options.DialTimeout = time.Second
	}
	if options.ReadTimeout == 0 {
		options.ReadTimeout = 250 * time.Millisecond
	}
	if options.WriteTimeout == 0 {
		options.WriteTimeout = 250 * time.Millisecond
	}
	if options.PoolTimeout == 0 {
		options.PoolTimeout = 500 * time.Millisecond
	}
	client := redis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Store{
		client: client,
		prefix: normalizePrefix(prefix),
		now:    time.Now,
	}, nil
}

func normalizePrefix(prefix string) string {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), ":")
	if prefix == "" {
		prefix = "persona_ar"
	}
	return prefix + ":"
}

func (s *Store) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Close()
}

// Client 返回内部 Redis 客户端，供同模块的共享状态实现（如 Space Hub）复用连接池。
func (s *Store) Client() *redis.Client {
	if s == nil {
		return nil
	}
	return s.client
}

// Prefix 返回已规范化的键前缀（含末尾冒号）。
func (s *Store) Prefix() string {
	if s == nil {
		return normalizePrefix("")
	}
	return s.prefix
}

// TakeToken 原子消耗一个令牌；响应中的 RetryAfter 为距离下一个令牌可用的等待时间。
func (s *Store) TakeToken(
	ctx context.Context,
	scope, key string,
	rps float64,
	burst int,
	idleTTL time.Duration,
) (bool, time.Duration, error) {
	if s == nil || s.client == nil {
		return false, 0, fmt.Errorf("redis state store is closed")
	}
	if strings.TrimSpace(scope) == "" || key == "" || rps <= 0 || burst <= 0 {
		return false, 0, fmt.Errorf("invalid token bucket arguments")
	}
	ttlSeconds := int64(math.Ceil(idleTTL.Seconds()))
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	nowSeconds := float64(s.now().UnixNano()) / float64(time.Second)
	result, err := tokenBucketScript.Run(ctx, s.client,
		[]string{s.prefix + "ratelimit:" + scope + ":" + key},
		nowSeconds, rps, burst, ttlSeconds,
	).Result()
	if err != nil {
		return false, 0, err
	}
	allowed, retryMS, err := scriptPair(result)
	if err != nil {
		return false, 0, err
	}
	return allowed == 1, time.Duration(retryMS) * time.Millisecond, nil
}

// AcquireDaily 原子检查并消耗一次用户与全局两级日配额；任一不足都不会消耗另一级。
func (s *Store) AcquireDaily(ctx context.Context, userID string, userLimit, globalLimit int) (bool, error) {
	if s == nil || s.client == nil {
		return false, fmt.Errorf("redis state store is closed")
	}
	day := s.now().UTC().Format("2006-01-02")
	// 两个 key 使用同一 hash tag，兼容 Redis Cluster 的多 key Lua 脚本。
	quotaPrefix := s.prefix + "quota:{llm:" + day + "}:"
	globalKey := quotaPrefix + "global"
	userKey := quotaPrefix + "user:" + userID
	result, err := dailyQuotaScript.Run(ctx, s.client,
		[]string{globalKey, userKey},
		userLimit, globalLimit, int64(quotaTTL/time.Second),
	).Result()
	if err != nil {
		return false, err
	}
	allowed, _, err := scriptPair(result)
	if err != nil {
		return false, err
	}
	return allowed == 1, nil
}

func scriptPair(result any) (int64, int64, error) {
	values, ok := result.([]any)
	if !ok || len(values) != 2 {
		return 0, 0, fmt.Errorf("unexpected redis script result %T", result)
	}
	first, err := scriptInt(values[0])
	if err != nil {
		return 0, 0, err
	}
	second, err := scriptInt(values[1])
	if err != nil {
		return 0, 0, err
	}
	return first, second, nil
}

func scriptInt(value any) (int64, error) {
	switch v := value.(type) {
	case int64:
		return v, nil
	case string:
		return strconv.ParseInt(v, 10, 64)
	case []byte:
		return strconv.ParseInt(string(v), 10, 64)
	default:
		return 0, fmt.Errorf("unexpected redis script value %T", value)
	}
}
