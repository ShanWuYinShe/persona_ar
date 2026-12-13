package config

import "testing"

// TestLoadConfigGuardDefaults 验证安全/防滥用环境变量的默认值、覆盖与非法回退。
func TestLoadConfigGuardDefaults(t *testing.T) {
	for _, key := range []string{"ALLOW_CLIENT_LLM_CONFIG", "MAX_REQUEST_BYTES", "MAX_MESSAGE_RUNES", "CHAT_RATE_LIMIT_PER_MINUTE", "CHAT_RATE_LIMIT_BURST", "LLM_DAILY_CALLS_PER_USER", "LLM_DAILY_CALLS_GLOBAL"} {
		t.Setenv(key, "")
	}
	cfg := LoadConfig()
	if cfg.AllowClientLLMConfig {
		t.Errorf("ALLOW_CLIENT_LLM_CONFIG 默认应为 false")
	}
	if cfg.MaxRequestBytes != 8388608 || cfg.MaxMessageRunes != 2000 || cfg.ChatRateLimitPerMinute != 30 || cfg.ChatRateLimitBurst != 10 || cfg.LLMDailyCallsPerUser != 300 || cfg.LLMDailyCallsGlobal != 1000 {
		t.Errorf("默认值不符: MaxRequestBytes=%d MaxMessageRunes=%d PerMinute=%d Burst=%d Daily=%d Global=%d", cfg.MaxRequestBytes, cfg.MaxMessageRunes, cfg.ChatRateLimitPerMinute, cfg.ChatRateLimitBurst, cfg.LLMDailyCallsPerUser, cfg.LLMDailyCallsGlobal)
	}

	t.Setenv("ALLOW_CLIENT_LLM_CONFIG", "true")
	t.Setenv("MAX_REQUEST_BYTES", "1024")
	t.Setenv("MAX_MESSAGE_RUNES", "10")
	t.Setenv("CHAT_RATE_LIMIT_PER_MINUTE", "60")
	t.Setenv("CHAT_RATE_LIMIT_BURST", "3")
	t.Setenv("LLM_DAILY_CALLS_PER_USER", "7")
	t.Setenv("LLM_DAILY_CALLS_GLOBAL", "9")
	cfg = LoadConfig()
	if !cfg.AllowClientLLMConfig || cfg.MaxRequestBytes != 1024 || cfg.MaxMessageRunes != 10 || cfg.ChatRateLimitPerMinute != 60 || cfg.ChatRateLimitBurst != 3 || cfg.LLMDailyCallsPerUser != 7 || cfg.LLMDailyCallsGlobal != 9 {
		t.Errorf("覆盖值不符: %+v", cfg)
	}

	// 非法值回退默认，严防误配出 0 上限把服务整体锁死。
	t.Setenv("ALLOW_CLIENT_LLM_CONFIG", "notabool")
	t.Setenv("MAX_REQUEST_BYTES", "abc")
	t.Setenv("MAX_MESSAGE_RUNES", "0")
	t.Setenv("CHAT_RATE_LIMIT_PER_MINUTE", "-5")
	cfg = LoadConfig()
	if cfg.AllowClientLLMConfig || cfg.MaxRequestBytes != 8388608 || cfg.MaxMessageRunes != 2000 || cfg.ChatRateLimitPerMinute != 30 {
		t.Errorf("非法值应回退默认: allow=%v bytes=%d runes=%d perMinute=%d", cfg.AllowClientLLMConfig, cfg.MaxRequestBytes, cfg.MaxMessageRunes, cfg.ChatRateLimitPerMinute)
	}
}
