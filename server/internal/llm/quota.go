package llm

import (
	"context"
	"log"
	"sync"
	"time"
)

// CallQuotaBackend 是外部 LLM 每日两级调用配额的存储抽象。
type CallQuotaBackend interface {
	AcquireDaily(ctx context.Context, userID string, userLimit, globalLimit int) (bool, error)
}

// quotaEntry 某主体（单个用户或全局）当日的外部 LLM 调用计数。
type quotaEntry struct {
	day    string // UTC 日期（2006-01-02），与当前日不一致时计数清零
	count  int
	logged bool // 该类超限当日只 warn 一次，避免每个超限请求都刷一条日志
}

// dailyCallQuota 每用户每日 + 全局每日两级外部 LLM 调用配额（内存回退实现）：
// 进程重启清零，按 UTC 日自然重置；仅 SHARED_STATE_BACKEND=memory 时使用，
// Redis 共享实现见 internal/redisstate。
// per-user 配额防单个账号烧钱（userID 为登录账号 id，客户端传的 user_id 不再生效），
// 全局配额是最终成本闸门；共享配额说明见 docs/architecture/multi-instance.md。
type dailyCallQuota struct {
	mu     sync.Mutex
	counts map[string]*quotaEntry
	global *quotaEntry
	now    func() time.Time
}

func newDailyCallQuota() *dailyCallQuota {
	return &dailyCallQuota{counts: make(map[string]*quotaEntry), global: &quotaEntry{}, now: time.Now}
}

func (q *dailyCallQuota) AcquireDaily(_ context.Context, userID string, userLimit, globalLimit int) (bool, error) {
	return q.tryAcquire(userID, userLimit, globalLimit), nil
}

// tryAcquire 尝试消耗一次当日调用名额（全局配额先判）：任一配额超限都返回 false，
// 全局与单用户两类超限各自每天最多记录一条 warn 日志（不含任何密钥信息）。
func (q *dailyCallQuota) tryAcquire(userID string, userLimit, globalLimit int) bool {
	if q == nil {
		return true
	}
	day := q.now().UTC().Format("2006-01-02")
	q.mu.Lock()
	defer q.mu.Unlock()

	if globalLimit > 0 {
		if q.global == nil {
			q.global = &quotaEntry{}
		}
		if q.global.day != day {
			q.global = &quotaEntry{day: day}
		}
		if q.global.count >= globalLimit {
			if !q.global.logged {
				q.global.logged = true
				log.Printf("[LLM配额] 全局今日外部 LLM 调用已达每日上限 %d，后续请求直接走启发式引擎", globalLimit)
			}
			return false
		}
	}

	if userLimit > 0 {
		entry, ok := q.counts[userID]
		if !ok || entry.day != day {
			entry = &quotaEntry{day: day}
			q.counts[userID] = entry
		}
		if entry.count >= userLimit {
			if !entry.logged {
				entry.logged = true
				log.Printf("[LLM配额] 用户 %s 今日外部 LLM 调用已达每日上限 %d，后续请求直接走启发式引擎", userID, userLimit)
			}
			return false
		}
		entry.count++
	}

	if globalLimit > 0 {
		q.global.count++
	}
	return true
}
