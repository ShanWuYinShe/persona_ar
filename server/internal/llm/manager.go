package llm

import (
	"context"
	"strings"
	"sync"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

type Manager struct {
	currentClient Client
	currentConfig ProviderConfig
	mu            sync.RWMutex
	quota         *dailyCallQuota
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

// TryAcquireCall 在发起一次外部 LLM 调用前消耗该用户当日名额。
// 返回 false 表示当日配额已耗尽，调用方应直接走启发式引擎；
// 未初始化配额（手工构造的 Manager）或未配置上限时放行。
func (m *Manager) TryAcquireCall(userID string) bool {
	if m == nil || m.quota == nil {
		return true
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
	return m.quota.tryAcquire(userID, userLimit, globalLimit)
}
