package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Host string
	Port string
	// StorageBackend file（默认，单实例本地文件）| postgres（共享业务库）。
	StorageBackend string
	// DatabaseURL 仅 postgres 模式使用；禁止写入仓库或日志。
	DatabaseURL string
	// SharedStateBackend memory（默认，进程内）| redis（多实例共享限流/配额）。
	SharedStateBackend string
	// RedisURL 仅 redis 模式使用；RedisKeyPrefix 隔离不同部署的键空间。
	RedisURL       string
	RedisKeyPrefix string
	LLMProvider    string
	LLMAPIKey      string
	LLMBaseURL     string
	// LLMMaxTokens 单次补全的 max_tokens。推理型模型会先把预算花在思考上，
	// 过小会导致 content 为空，因此默认给到 1024。
	LLMMaxTokens int
	// LLMTimeoutSeconds 单次 LLM 调用超时（秒）。推理型模型响应更长，可调大。
	LLMTimeoutSeconds int
	LLMModel          string

	// ===== 语音合成（TTS）配置 =====
	// TTSProvider 合成供应商：edge（默认，微软 Edge 在线神经网络语音，免费无需 key）| openai | disabled
	TTSProvider string
	// TTSProxy Edge websocket 连接代理（如 http://127.0.0.1:7890），空=直连（仍会读取进程环境变量代理）
	TTSProxy string
	// TTSEdgeFormat Edge 输出格式：mp3-hq（默认 96kbps）| mp3（48kbps）
	TTSEdgeFormat string
	TTSEnabled    bool
	TTSVoice      string
	// TTSVoiceMale 未知人设且 gender=male 时的默认音色（TTS_VOICE_MALE）
	TTSVoiceMale string
	// TTSVoiceFemale 未知人设且 gender 非 male 时的默认音色（TTS_VOICE_FEMALE）
	TTSVoiceFemale string

	// ===== OpenAI 兼容 /audio/speech 配置（可选，TTS_PROVIDER=openai 时生效）=====
	TTSBaseURL     string
	TTSAPIKey      string
	TTSModel       string
	TTSOpenAIVoice string

	// ===== 服务端安全与防滥用配置 =====
	// AllowClientLLMConfig 客户端是否可通过 /llm/config、/asr/config 修改服务端模型配置；
	// 默认 false（锁定为部署方配置），仅本地开发需要时打开，开启时接口会记录 warn 日志。
	AllowClientLLMConfig bool
	// MaxRequestBytes /api/v1 请求体上限（字节），超限回 413；ASR 上传走更大的音频上限。
	MaxRequestBytes int
	// MaxMessageRunes 聊天/视觉/语音接口 message/prompt 的字符上限，超限回 400。
	MaxMessageRunes int
	// ChatRateLimitPerMinute 每客户端（IP+user_id）每分钟令牌补充量，配合突发桶防刷。
	ChatRateLimitPerMinute int
	// ChatRateLimitBurst 每客户端令牌桶容量（允许瞬时突发请求数）。
	ChatRateLimitBurst int
	// LLMDailyCallsPerUser 每用户每日外部 LLM 调用配额，超限回退启发式（按 UTC 日重置）。
	LLMDailyCallsPerUser int
	// LLMDailyCallsGlobal 全局每日外部 LLM 调用配额（最终成本闸门）：随机 user_id 也不能绕过，超限同样回退启发式。
	LLMDailyCallsGlobal int

	// ===== 账号与计费（billing）=====
	// SignupBonusFen 注册赠送余额（分）。
	SignupBonusFen int
	// LLMPriceInputFenPer1K 每 1K 输入 token 价格（分）。
	LLMPriceInputFenPer1K float64
	// LLMPriceOutputFenPer1K 每 1K 输出 token 价格（分）。
	LLMPriceOutputFenPer1K float64
	// AuthSecret JWT 风格 token 的 HMAC 密钥；未设置则首次启动生成并持久化到账单目录（0600）。
	AuthSecret string
	// AdminToken 管理接口凭证（X-Admin-Token）；未配置时管理接口回 503。
	AdminToken string
	// AdminTokens 多管理员凭证：逗号分隔的 name:token（可选）；ADMIN_TOKEN 继续作为默认 "admin"。
	AdminTokens string
	// BillingDir 账单数据目录；空则用进程工作目录下 data/billing。
	BillingDir string
	// VisionEstTokensPerImage 视觉请求预授权时每张图片估算的输入 token 数。
	VisionEstTokensPerImage int

	// ===== 支付渠道（微信 H5 / 支付宝手机网站 / Mock）===== 未配置的渠道 enabled=false，仅 Mock 联调开关独立。
	WechatPayAppID                 string
	WechatPayMchID                 string
	WechatPaySerialNo              string
	WechatPayPrivateKeyPath        string
	WechatPayAPIv3Key              string
	WechatPayPlatformPublicKeyPath string
	WechatPayPlatformPublicKey     string // 平台公钥 PEM 明文（与 _PATH 二选一，PATH 优先）
	WechatPayNotifyURL             string
	WechatPayRefundNotifyURL       string
	WechatPayAPIBase               string
	AlipayAppID                    string
	AlipayPrivateKeyPath           string
	AlipayPublicKeyPath            string
	AlipayNotifyURL                string
	AlipayGateway                  string
	AlipayReturnURL                string
	AlipayRefundNotifyURL          string
	PayMockEnabled                 bool
	PayOrderTTLSeconds             int
	// InviteBonusFen 邀请人返利（分）；InviteWelcomeFen 被邀请人见面礼（分）；CheckinBonusFen 每日签到奖励（分）。
	InviteBonusFen   int
	InviteWelcomeFen int
	CheckinBonusFen  int

	// ===== 会员（vip30 月卡）=====
	// VIPMonthPriceFen 月卡价格（分）；VIPDiscountPercent 会员调用折扣百分比（50=半价）。
	VIPMonthPriceFen   int
	VIPDiscountPercent int
}

var Settings *Config

func init() {
	Settings = LoadConfig()
}

// NormalizedStorageBackend 返回规范化后的后端名；空配置默认 file。
func (c *Config) NormalizedStorageBackend() string {
	if c == nil {
		return "file"
	}
	backend := strings.ToLower(strings.TrimSpace(c.StorageBackend))
	if backend == "" {
		return "file"
	}
	return backend
}

func (c *Config) UsesPostgresStorage() bool {
	return c.NormalizedStorageBackend() == "postgres"
}

func (c *Config) NormalizedSharedStateBackend() string {
	if c == nil {
		return "memory"
	}
	backend := strings.ToLower(strings.TrimSpace(c.SharedStateBackend))
	if backend == "" {
		return "memory"
	}
	return backend
}

func LoadConfig() *Config {
	host := getEnv("HOST", "0.0.0.0")
	port := getEnv("PORT", "8000")
	storageBackend := strings.ToLower(strings.TrimSpace(getEnv("STORAGE_BACKEND", "file")))
	databaseURL := getEnv("DATABASE_URL", "")
	sharedStateBackend := strings.ToLower(strings.TrimSpace(getEnv("SHARED_STATE_BACKEND", "memory")))
	redisURL := getEnv("REDIS_URL", "")
	redisKeyPrefix := getEnv("REDIS_KEY_PREFIX", "persona_ar:")
	llmProvider := getEnv("LLM_PROVIDER", "mock")
	llmAPIKey := getEnv("LLM_API_KEY", "")
	llmBaseURL := getEnv("LLM_BASE_URL", "https://api.openai.com")
	llmModel := getEnv("LLM_MODEL", "gpt-4o-mini")
	llmMaxTokens := getEnvInt("LLM_MAX_TOKENS", 1024)
	llmTimeoutSeconds := getEnvInt("LLM_TIMEOUT_SECONDS", 25)
	allowClientLLMConfig := getEnvBool("ALLOW_CLIENT_LLM_CONFIG", false)
	maxRequestBytes := getEnvInt("MAX_REQUEST_BYTES", 8388608)
	maxMessageRunes := getEnvInt("MAX_MESSAGE_RUNES", 2000)
	chatRateLimitPerMinute := getEnvInt("CHAT_RATE_LIMIT_PER_MINUTE", 30)
	chatRateLimitBurst := getEnvInt("CHAT_RATE_LIMIT_BURST", 10)
	llmDailyCallsPerUser := getEnvInt("LLM_DAILY_CALLS_PER_USER", 300)
	llmDailyCallsGlobal := getEnvInt("LLM_DAILY_CALLS_GLOBAL", 1000)
	signupBonusFen := getEnvInt("SIGNUP_BONUS_FEN", 100)
	llmPriceInputFenPer1K := getEnvFloat("LLM_PRICE_INPUT_FEN_PER_1K", 0.2)
	llmPriceOutputFenPer1K := getEnvFloat("LLM_PRICE_OUTPUT_FEN_PER_1K", 0.6)
	authSecret := getEnv("AUTH_SECRET", "")
	adminToken := getEnv("ADMIN_TOKEN", "")
	adminTokens := getEnv("ADMIN_TOKENS", "")
	billingDir := getEnv("BILLING_DIR", "")
	visionEstTokensPerImage := getEnvInt("VISION_EST_TOKENS_PER_IMAGE", 1500)
	wechatPayAppID := getEnv("WECHAT_PAY_APP_ID", "")
	wechatPayMchID := getEnv("WECHAT_PAY_MCH_ID", "")
	wechatPaySerialNo := getEnv("WECHAT_PAY_SERIAL_NO", "")
	wechatPayPrivateKeyPath := getEnv("WECHAT_PAY_PRIVATE_KEY_PATH", "")
	wechatPayAPIv3Key := getEnv("WECHAT_PAY_API_V3_KEY", "")
	wechatPayPlatformPublicKeyPath := getEnv("WECHAT_PAY_PLATFORM_PUBLIC_KEY_PATH", "")
	wechatPayPlatformPublicKey := getEnv("WECHAT_PLATFORM_PUBLIC_KEY", "")
	wechatPayNotifyURL := getEnv("WECHAT_PAY_NOTIFY_URL", "")
	wechatPayRefundNotifyURL := getEnv("WECHAT_PAY_REFUND_NOTIFY_URL", "")
	wechatPayAPIBase := getEnv("WECHAT_PAY_API_BASE", "https://api.mch.weixin.qq.com")
	alipayAppID := getEnv("ALIPAY_APP_ID", "")
	alipayPrivateKeyPath := getEnv("ALIPAY_PRIVATE_KEY_PATH", "")
	alipayPublicKeyPath := getEnv("ALIPAY_PUBLIC_KEY_PATH", "")
	alipayNotifyURL := getEnv("ALIPAY_NOTIFY_URL", "")
	alipayGateway := getEnv("ALIPAY_GATEWAY", "https://openapi.alipay.com/gateway.do")
	alipayReturnURL := getEnv("ALIPAY_RETURN_URL", "")
	alipayRefundNotifyURL := getEnv("ALIPAY_REFUND_NOTIFY_URL", "")
	payMockEnabled := getEnvBool("PAY_MOCK_ENABLED", false)
	payOrderTTLSeconds := getEnvInt("PAY_ORDER_TTL_SECONDS", 900)
	inviteBonusFen := getEnvInt("INVITE_BONUS_FEN", 100)
	inviteWelcomeFen := getEnvInt("INVITE_WELCOME_FEN", 50)
	checkinBonusFen := getEnvInt("CHECKIN_BONUS_FEN", 10)
	vipMonthPriceFen := getEnvInt("VIP_MONTH_PRICE_FEN", 1000)
	vipDiscountPercent := getEnvInt("VIP_DISCOUNT_PERCENT", 50)
	ttsEnabled := getEnvBool("TTS_ENABLED", true)
	ttsVoice := getEnv("TTS_VOICE", "zh-CN-XiaoyiNeural")
	ttsVoiceMale := getEnv("TTS_VOICE_MALE", "zh-CN-YunxiNeural")
	ttsVoiceFemale := getEnv("TTS_VOICE_FEMALE", "zh-CN-XiaoyiNeural")
	ttsProvider := strings.ToLower(getEnv("TTS_PROVIDER", "edge"))
	ttsProxy := getEnv("TTS_PROXY", "")
	ttsEdgeFormat := getEnv("TTS_EDGE_FORMAT", "mp3-hq")
	ttsBaseURL := getEnv("TTS_BASE_URL", "https://api.openai.com/v1")
	ttsAPIKey := getEnv("TTS_API_KEY", "")
	ttsModel := getEnv("TTS_MODEL", "tts-1")
	ttsOpenAIVoice := getEnv("TTS_OPENAI_VOICE", "alloy")

	return &Config{
		Host:                           host,
		Port:                           port,
		StorageBackend:                 storageBackend,
		DatabaseURL:                    databaseURL,
		SharedStateBackend:             sharedStateBackend,
		RedisURL:                       redisURL,
		RedisKeyPrefix:                 redisKeyPrefix,
		LLMProvider:                    llmProvider,
		LLMAPIKey:                      llmAPIKey,
		LLMBaseURL:                     llmBaseURL,
		LLMModel:                       llmModel,
		LLMMaxTokens:                   llmMaxTokens,
		LLMTimeoutSeconds:              llmTimeoutSeconds,
		AllowClientLLMConfig:           allowClientLLMConfig,
		MaxRequestBytes:                maxRequestBytes,
		MaxMessageRunes:                maxMessageRunes,
		ChatRateLimitPerMinute:         chatRateLimitPerMinute,
		ChatRateLimitBurst:             chatRateLimitBurst,
		LLMDailyCallsPerUser:           llmDailyCallsPerUser,
		LLMDailyCallsGlobal:            llmDailyCallsGlobal,
		SignupBonusFen:                 signupBonusFen,
		LLMPriceInputFenPer1K:          llmPriceInputFenPer1K,
		LLMPriceOutputFenPer1K:         llmPriceOutputFenPer1K,
		AuthSecret:                     authSecret,
		AdminToken:                     adminToken,
		AdminTokens:                    adminTokens,
		BillingDir:                     billingDir,
		VisionEstTokensPerImage:        visionEstTokensPerImage,
		WechatPayAppID:                 wechatPayAppID,
		WechatPayMchID:                 wechatPayMchID,
		WechatPaySerialNo:              wechatPaySerialNo,
		WechatPayPrivateKeyPath:        wechatPayPrivateKeyPath,
		WechatPayAPIv3Key:              wechatPayAPIv3Key,
		WechatPayPlatformPublicKeyPath: wechatPayPlatformPublicKeyPath,
		WechatPayPlatformPublicKey:     wechatPayPlatformPublicKey,
		WechatPayNotifyURL:             wechatPayNotifyURL,
		WechatPayRefundNotifyURL:       wechatPayRefundNotifyURL,
		WechatPayAPIBase:               wechatPayAPIBase,
		AlipayAppID:                    alipayAppID,
		AlipayPrivateKeyPath:           alipayPrivateKeyPath,
		AlipayPublicKeyPath:            alipayPublicKeyPath,
		AlipayNotifyURL:                alipayNotifyURL,
		AlipayGateway:                  alipayGateway,
		AlipayReturnURL:                alipayReturnURL,
		AlipayRefundNotifyURL:          alipayRefundNotifyURL,
		PayMockEnabled:                 payMockEnabled,
		PayOrderTTLSeconds:             payOrderTTLSeconds,
		InviteBonusFen:                 inviteBonusFen,
		InviteWelcomeFen:               inviteWelcomeFen,
		CheckinBonusFen:                checkinBonusFen,
		VIPMonthPriceFen:               vipMonthPriceFen,
		VIPDiscountPercent:             vipDiscountPercent,

		TTSProvider:    ttsProvider,
		TTSProxy:       ttsProxy,
		TTSEdgeFormat:  ttsEdgeFormat,
		TTSEnabled:     ttsEnabled,
		TTSVoice:       ttsVoice,
		TTSVoiceMale:   ttsVoiceMale,
		TTSVoiceFemale: ttsVoiceFemale,
		TTSBaseURL:     ttsBaseURL,
		TTSAPIKey:      ttsAPIKey,
		TTSModel:       ttsModel,
		TTSOpenAIVoice: ttsOpenAIVoice,
	}
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return defaultVal
	}
	return v
}

// getEnvFloat 读取浮点环境变量；解析失败或为负数时回退默认（0 表示免费价，允许但计费仍有最低 1 分）。
func getEnvFloat(key string, defaultVal float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return defaultVal
	}
	return v
}

func getEnvBool(key string, defaultVal bool) bool {
	if val := os.Getenv(key); val != "" {
		b, err := strconv.ParseBool(val)
		if err == nil {
			return b
		}
	}
	return defaultVal
}
