package llm

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

type Manager struct {
	currentClient Client
	currentConfig ProviderConfig
	mu            sync.RWMutex
	quota         CallQuotaBackend
	quotaLogMu    sync.Mutex
	quotaLastLog  time.Time
}

var DefaultManager *Manager

func init() {
	DefaultManager = NewManager()
}

func NewManager() *Manager {
	cfg := ProviderConfig{
		Provider: config.Settings.LLMProvider,
		BaseURL:  config.Settings.LLMBaseURL,
		APIKey:   config.Settings.LLMAPIKey,
		Model:    config.Settings.LLMModel,
	}

	m := &Manager{
		currentConfig: cfg,
		quota:         newDailyCallQuota(),
	}
	m.currentClient = m.createClient(cfg)
	return m
}

func (m *Manager) createClient(cfg ProviderConfig) Client {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	apiKey := strings.TrimSpace(cfg.APIKey)
	if provider == "" || provider == "mock" || provider == "builtin" || provider == "heuristic" || (apiKey == "" && provider != "ollama") {
		return nil
	}

	return NewOpenAICompatibleClient(cfg.BaseURL, apiKey, cfg.Model)
}

func (m *Manager) Configure(cfg ProviderConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.currentConfig = cfg
	m.currentClient = m.createClient(cfg)
}

func (m *Manager) GetClient() Client {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.currentClient
}

func (m *Manager) GetConfig() ProviderConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	// 返回副本且脱敏部分 APIKey
	cfg := m.currentConfig
	if len(cfg.APIKey) > 8 {
		cfg.APIKey = cfg.APIKey[:4] + "...." + cfg.APIKey[len(cfg.APIKey)-4:]
	}
	return cfg
}

func (m *Manager) TestConnection(ctx context.Context, cfg ProviderConfig) error {
	client := m.createClient(cfg)
	if client == nil {
		return nil
	}
	return client.TestConnection(ctx)
}

func (m *Manager) IsHeuristicMode() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.currentClient == nil
}

// SetQuotaBackend 切换共享配额实现；nil 回退进程内计数器。
func (m *Manager) SetQuotaBackend(quota CallQuotaBackend) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if quota == nil {
		quota = newDailyCallQuota()
	}
	m.quota = quota
}

// TryAcquireCall 在发起一次外部 LLM 调用前消耗该用户当日名额。
// 返回 false 表示当日配额已耗尽，调用方应直接走启发式引擎；
// 未初始化配额（手工构造的 Manager）或未配置上限时放行。
func (m *Manager) TryAcquireCall(userID string) bool {
	return m.TryAcquireCallContext(context.Background(), userID)
}

// TryAcquireCallContext 与 TryAcquireCall 相同，但允许共享后端沿用请求取消与超时。
func (m *Manager) TryAcquireCallContext(ctx context.Context, userID string) bool {
	if m == nil {
		return true
	}
	m.mu.RLock()
	quota := m.quota
	m.mu.RUnlock()
	if quota == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	userLimit, globalLimit := 300, 1000
	if config.Settings != nil {
		if config.Settings.LLMDailyCallsPerUser > 0 {
			userLimit = config.Settings.LLMDailyCallsPerUser
		}
		if config.Settings.LLMDailyCallsGlobal > 0 {
			globalLimit = config.Settings.LLMDailyCallsGlobal
		}
	}
	allowed, err := quota.AcquireDaily(ctx, userID, userLimit, globalLimit)
	if err != nil {
		// 共享配额不可用时不放行外部调用，避免 Redis 故障放大 LLM 成本；调用方会走启发式回退。
		m.logQuotaError(err)
		return false
	}
	return allowed
}

func (m *Manager) logQuotaError(err error) {
	m.quotaLogMu.Lock()
	defer m.quotaLogMu.Unlock()
	if time.Since(m.quotaLastLog) < 30*time.Second {
		return
	}
	m.quotaLastLog = time.Now()
	log.Printf("[LLM配额] 共享配额检查失败，拒绝本次外部调用并回退启发式: %v", err)
}
