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

// TestLoadConfigPayDefaults 验证支付渠道 env 的默认值与非法回退（Mock 默认关、TTL 默认 900 秒、网关默认官方地址）。
func TestLoadConfigPayDefaults(t *testing.T) {
	for _, key := range []string{"PAY_MOCK_ENABLED", "PAY_ORDER_TTL_SECONDS", "WECHAT_PAY_API_BASE", "ALIPAY_GATEWAY", "INVITE_BONUS_FEN", "INVITE_WELCOME_FEN", "CHECKIN_BONUS_FEN"} {
		t.Setenv(key, "")
	}
	cfg := LoadConfig()
	if cfg.InviteBonusFen != 100 || cfg.InviteWelcomeFen != 50 || cfg.CheckinBonusFen != 10 {
		t.Errorf("增长激励 env 默认应为 100/50/10，实际 %d/%d/%d", cfg.InviteBonusFen, cfg.InviteWelcomeFen, cfg.CheckinBonusFen)
	}
	if cfg.PayMockEnabled || cfg.PayOrderTTLSeconds != 900 {
		t.Errorf("支付默认应为 Mock 关、TTL 900，实际 mock=%v ttl=%d", cfg.PayMockEnabled, cfg.PayOrderTTLSeconds)
	}
	if cfg.WechatPayAPIBase != "https://api.mch.weixin.qq.com" || cfg.AlipayGateway != "https://openapi.alipay.com/gateway.do" {
		t.Errorf("渠道网关默认不符：wechat=%s alipay=%s", cfg.WechatPayAPIBase, cfg.AlipayGateway)
	}
	t.Setenv("PAY_ORDER_TTL_SECONDS", "abc")
	t.Setenv("PAY_MOCK_ENABLED", "notabool")
	cfg = LoadConfig()
	if cfg.PayMockEnabled || cfg.PayOrderTTLSeconds != 900 {
		t.Errorf("非法支付 env 应回退默认，实际 mock=%v ttl=%d", cfg.PayMockEnabled, cfg.PayOrderTTLSeconds)
	}
}
