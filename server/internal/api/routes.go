package api

import (
	"errors"
	"net/http"
	"runtime"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/asr"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
	"github.com/ShanWuYinShe/persona_ar/server/internal/tts"
)

// ServerVersion 可在构建阶段通过 -ldflags "-X .../api.ServerVersion=v2.1.0" 注入
var ServerVersion = "2.1.0-dev"

// BuildCommit 构建阶段注入的提交号（未注入时为 dev），用于核对线上跑的到底是哪次提交
var BuildCommit = "dev"

// serviceStartedAt 进程启动时刻，用于健康探针上报运行时长
var serviceStartedAt = time.Now()

func RegisterRoutes(r *gin.Engine) {
	// HTTP 指标中间件需在所有路由注册前挂载。
	r.Use(metricsMiddleware())
	// 健康检查探针
	r.GET("/healthz", func(c *gin.Context) {
		llmMode := "external"
		if llm.DefaultManager.IsHeuristicMode() {
			llmMode = "heuristic"
		}
		c.JSON(http.StatusOK, gin.H{
			"status":               "healthy",
			"service":              "persona-ar-brain-go",
			"version":              ServerVersion,
			"build_commit":         BuildCommit,
			"go_version":           runtime.Version(),
			"uptime_seconds":       int64(time.Since(serviceStartedAt).Seconds()),
			"llm_mode":             llmMode,
			"tts_provider":         tts.DefaultSynthesizer.Provider(),
			"asr_provider":         asr.DefaultManager.GetConfig().Provider,
			"storage_backend":      config.Settings.NormalizedStorageBackend(),
			"shared_state_backend": config.Settings.NormalizedSharedStateBackend(),
		})
	})

	// 管理后台单页（无登录，数据请求各自带管理员 Token）
	r.GET("/admin", handleAdminPage)

	// 所有 v1 接口统一限制请求体大小（ASR 上传走更大的音频上限）并按客户端 IP 限流
	apiV1 := r.Group("/api/v1", LimitRequestBody(), RateLimit(defaultRateLimitConfig()))
	{
		// 聊天/触摸/视觉/语音四接口额外受 IP 主键令牌桶限流（CHAT_RATE_LIMIT_*，user_id 只进日志防随机绕过），超限回 429。
		chatLimiter := chatRateLimiterFromSettings()

		// 1. 对话交互
		apiV1.POST("/chat/interact", chatLimiter.handler(), billingGateMiddleware(), handleChatInteract)

		// 2. 语音/对讲交互
		apiV1.POST("/voice/interact", chatLimiter.handler(), billingGateMiddleware(), handleVoiceInteract)

		// 3. 触碰互动
		apiV1.GET("/announcements", handleActiveAnnouncements)

		apiV1.POST("/persona/touch", chatLimiter.handler(), requireLoginMiddleware(), handlePersonaTouch)

		// 4. 角色状态与记忆
		apiV1.GET("/persona/status", requireLoginMiddleware(), handlePersonaStatus)

		// 5. 切换当前角色伙伴
		apiV1.POST("/persona/switch", requireLoginMiddleware(), handlePersonaSwitch)

		// 6. 重置当前角色记忆与好感
		apiV1.POST("/persona/reset", requireLoginMiddleware(), handlePersonaReset)

		// 7. 实景多模态视觉交互 (摄像头物理画面交融)
		apiV1.POST("/vision/interact", chatLimiter.handler(), billingGateMiddleware(), handleVisionInteract)
	}

	// 账号认证（单独 IP 限流防撞库/批量注册）与管理员接口
	authLimiter := newChatRateLimiterWithScope("auth", 10, 10)
	authLimiter.label = "认证限流"
	RegisterAuthRoutes(apiV1, authLimiter)
	RegisterMembershipRoutes(apiV1)
	paySvc := newPayService()
	r.GET("/metrics", func(c *gin.Context) { handleMetrics(c, paySvc) })
	RegisterAdminRoutes(apiV1, paySvc)
	RegisterPayRoutes(apiV1, paySvc)

	// 注册商城工坊、大模型配置、语音识别 (ASR) 与全双工 WebSocket
	RegisterStoreRoutes(apiV1)
	RegisterLLMRoutes(apiV1)
	RegisterASRRoutes(apiV1)
	RegisterWebSocketRoutes(apiV1)
	RegisterSpaceRoutes(apiV1)
}

// messageExceedsLimit 按 MAX_MESSAGE_RUNES 校验聊天类文本长度，超限回 400 并返回 true。
func messageExceedsLimit(c *gin.Context, text string) bool {
	limit := 2000
	if config.Settings != nil && config.Settings.MaxMessageRunes > 0 {
		limit = config.Settings.MaxMessageRunes
	}
	if utf8.RuneCountInString(text) > limit {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "消息内容过长"})
		return true
	}
	return false
}

// writeChatEngineError 统一聊天三接口的引擎错误：余额不足映射 402，其余 500。
func writeChatEngineError(c *gin.Context, err error) {
	var insufficient *persona.InsufficientBalanceError
	if errors.As(err, &insufficient) {
		writeInsufficientBalance(c, insufficient.BalanceFen)
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"detail": err.Error()})
}

func handleChatInteract(c *gin.Context) {
	var req model.ChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	// 引擎用户 id 必须取自已登录账号（billingGateMiddleware 已写入 account_id），忽略客户端 user_id，避免跨账号共享聊天历史与好感度。
	userID := c.GetString("account_id")

	if messageExceedsLimit(c, req.Message) {
		return
	}

	resp, err := persona.DefaultEngine.ChatWithPersonaVoice(c.Request.Context(), userID, req.PersonaID, req.Message, req.Voice, req.Gender, req.PersonaName, req.PersonaDesc)
	if err != nil {
		writeChatEngineError(c, err)
		return
	}

	c.Header("X-Balance-Fen", strconv.FormatInt(resp.BalanceFen, 10))
	c.JSON(http.StatusOK, resp)
}

func handleVoiceInteract(c *gin.Context) {
	var req model.VoiceInteractRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id

	msg := "指挥官在吗？"
	if req.TextPrompt != nil && *req.TextPrompt != "" {
		msg = *req.TextPrompt
	} else if req.AudioBase64 != nil && *req.AudioBase64 != "" {
		msg = "（对讲机传来指挥官温和的呼吸与声音）"
	}

	if messageExceedsLimit(c, msg) {
		return
	}

	resp, err := persona.DefaultEngine.ChatWithPersonaVoice(c.Request.Context(), userID, req.PersonaID, msg, req.Voice, req.Gender, req.PersonaName, req.PersonaDesc)
	if err != nil {
		writeChatEngineError(c, err)
		return
	}

	c.Header("X-Balance-Fen", strconv.FormatInt(resp.BalanceFen, 10))
	c.JSON(http.StatusOK, resp)
}

func handlePersonaTouch(c *gin.Context) {
	var req model.TouchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id

	resp, err := persona.DefaultEngine.TouchWithPersonaVoice(userID, req.PersonaID, req.Voice, req.Gender, req.PersonaName, req.PersonaDesc, req.Part)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"detail": err.Error()})
		return
	}

	c.JSON(http.StatusOK, resp)
}

func handlePersonaStatus(c *gin.Context) {
	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id
	activePid := c.Query("persona_id")
	if activePid == "" {
		activePid = persona.DefaultEngine.GetActivePersonaID(userID)
	}
	pDef, ok := persona.PersonaRegistry[activePid]
	if !ok {
		activePid = "hoshino"
		pDef = persona.PersonaRegistry[activePid]
	}

	state := persona.DefaultEngine.GetUserState(userID, activePid)
	memItems := persona.DefaultMemoryManager.GetMemories(userID, activePid, 3)
	recentMemories := make([]string, 0, len(memItems))
	for _, m := range memItems {
		recentMemories = append(recentMemories, m.Content)
	}
	if len(recentMemories) == 0 {
		recentMemories = []string{
			"刚刚从次元裂缝被投影到这个现实空间中",
			"在好奇地打量你的房间和身边的环境",
		}
	}

	status := model.PersonaStatus{
		PersonaID:      activePid,
		Name:           pDef.Name,
		RoleDesc:       pDef.RoleDesc,
		Affinity:       state.Affinity,
		AffinityLevel:  state.GetAffinityLevel(),
		Mood:           state.Mood,
		DialogueCount:  state.DialogueCount,
		RecentMemories: recentMemories,
	}

	c.JSON(http.StatusOK, status)
}

func handlePersonaSwitch(c *gin.Context) {
	var req model.SwitchPersonaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id

	if persona.DefaultEngine.SwitchUserPersona(userID, req.PersonaID) {
		c.JSON(http.StatusOK, gin.H{
			"status":          "ok",
			"current_persona": req.PersonaID,
		})
	} else {
		c.JSON(http.StatusNotFound, gin.H{"detail": "未找到指定角色模型"})
	}
}

func handlePersonaReset(c *gin.Context) {
	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id
	persona.DefaultEngine.ResetUserState(userID)

	c.JSON(http.StatusOK, gin.H{
		"status":  "ok",
		"message": "已重置好感度与对话记忆",
	})
}

func handleVisionInteract(c *gin.Context) {
	var req model.VisionInteractRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	userID := c.GetString("account_id") // 取自登录上下文，忽略客户端 user_id

	if messageExceedsLimit(c, req.Message) {
		return
	}

	resp, err := persona.DefaultEngine.VisionChatWithPersonaVoice(c.Request.Context(), userID, req.PersonaID, req.Message, req.ImageBase64, req.Voice, req.Gender, req.PersonaName, req.PersonaDesc)
	if err != nil {
		writeChatEngineError(c, err)
		return
	}

	c.Header("X-Balance-Fen", strconv.FormatInt(resp.BalanceFen, 10))
	c.JSON(http.StatusOK, resp)
}
