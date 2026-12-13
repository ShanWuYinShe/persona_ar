package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
)

// clientModelConfigForbiddenDetail 客户端改模型配置被拒时的统一文案（LLM 与 ASR 配置端点共用）。
const clientModelConfigForbiddenDetail = "服务端大模型由部署方配置，客户端不可修改"

// clientModelConfigAllowed 判断是否允许客户端通过 HTTP 修改服务端模型配置。
// 默认锁定（ALLOW_CLIENT_LLM_CONFIG=false）：服务端 LLM/ASR 只能由部署方经环境变量配置，
// 客户端无权读取 base_url/api_key 或改写配置（防 SSRF、盗用密钥额度、降级 mock）。
// 仅本地开发打开时仍记录 warn 日志，提醒不要在生产开启。
func clientModelConfigAllowed() bool {
	if config.Settings != nil && config.Settings.AllowClientLLMConfig {
		log.Printf("[安全警告] ALLOW_CLIENT_LLM_CONFIG=true，客户端可通过 HTTP 修改服务端模型配置，仅限本地开发，生产环境禁止开启")
		return true
	}
	return false
}

// llmConfigView GET /llm/config 的受限视图：只回 mode/provider/model，
// 绝不返回 base_url 与 api_key（哪怕脱敏），mode 与 /healthz 的 llm_mode 同口径。
func llmConfigView() gin.H {
	cfg := llm.DefaultManager.GetConfig()
	mode := "external"
	if llm.DefaultManager.IsHeuristicMode() {
		mode = "heuristic"
	}
	return gin.H{"mode": mode, "provider": cfg.Provider, "model": cfg.Model}
}

func RegisterLLMRoutes(rg *gin.RouterGroup) {
	group := rg.Group("/llm")
	{
		group.GET("/config", handleGetLLMConfig)
		group.POST("/config", handleSetLLMConfig)
		group.POST("/test", handleTestLLMConnection)
	}
}

func handleGetLLMConfig(c *gin.Context) {
	c.JSON(http.StatusOK, llmConfigView())
}

func handleSetLLMConfig(c *gin.Context) {
	if !clientModelConfigAllowed() {
		c.JSON(http.StatusForbidden, gin.H{"detail": clientModelConfigForbiddenDetail})
		return
	}

	var req llm.ProviderConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}

	llm.DefaultManager.Configure(req)
	c.JSON(http.StatusOK, gin.H{
		"status":  "ok",
		"message": "大模型服务配置已生效",
		"config":  llmConfigView(),
	})
}

func handleTestLLMConnection(c *gin.Context) {
	var req llm.ProviderConfig
	bindErr := c.ShouldBindJSON(&req)

	// 携带自定义 provider/base_url/api_key 的测试等于让服务端替客户端探测任意地址，默认锁定；
	// 不带自定义参数的测试只是探测部署方已配置的服务端点，允许。
	hasCustomConfig := strings.TrimSpace(req.Provider) != "" || strings.TrimSpace(req.BaseURL) != "" || strings.TrimSpace(req.APIKey) != ""
	if hasCustomConfig && !clientModelConfigAllowed() {
		c.JSON(http.StatusForbidden, gin.H{"detail": clientModelConfigForbiddenDetail})
		return
	}
	if bindErr != nil {
		// 如果未传参，则测试当前配置
		req = llm.DefaultManager.GetConfig()
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()

	err := llm.DefaultManager.TestConnection(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		// 错误响应与日志都不得回带 api_key：上游报错若恰好包含客户端提交的密钥片段，统一打码。
		msg := err.Error()
		if req.APIKey != "" {
			msg = strings.ReplaceAll(msg, req.APIKey, "***")
		}
		c.JSON(http.StatusBadGateway, gin.H{
			"status":     "error",
			"message":    msg,
			"latency_ms": latencyMs,
		})
		return
	}

	mode := "external"
	msg := "大模型 API 连通性测试成功"
	if req.Provider == "" || req.Provider == "mock" || req.Provider == "builtin" || req.Provider == "heuristic" || (req.APIKey == "" && req.Provider != "ollama") {
		mode = "heuristic"
		msg = "当前处于内置拟人情感引擎模式（无需外部 API Key）"
	}

	c.JSON(http.StatusOK, gin.H{
		"status":     "ok",
		"mode":       mode,
		"message":    msg,
		"latency_ms": latencyMs,
	})
}
