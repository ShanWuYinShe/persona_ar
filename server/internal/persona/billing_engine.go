package persona

import (
	"context"
	"log"
	"unicode/utf8"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
)

// InsufficientBalanceError 余额不足以承担预授权估算费用：HTTP 层映射 402，WS 映射错误帧。
type InsufficientBalanceError struct{ BalanceFen int64 }

func (e *InsufficientBalanceError) Error() string { return "余额不足" }

// estimateTokens 按字符数/4 估算 token 数（上游未回报 usage 时的兜底口径）。
func estimateTokens(text string) int {
	n := utf8.RuneCountInString(text)
	if n <= 0 {
		return 0
	}
	return (n + 3) / 4
}

func visionEstTokensPerImage() int {
	if config.Settings != nil && config.Settings.VisionEstTokensPerImage > 0 {
		return config.Settings.VisionEstTokensPerImage
	}
	return 1500
}

// estimatePromptTokens 估算输入 token：文本字符/4，加上每张图片的固定估算（视觉防绕过）。
func estimatePromptTokens(messages []llm.Message) int {
	total := 0
	for _, m := range messages {
		total += estimateTokens(m.Content)
		if m.ImageURL != "" {
			total += visionEstTokensPerImage()
		}
	}
	return total
}

func maxTokensOf(opts *llm.ChatOptions) int {
	if opts != nil && opts.MaxTokens > 0 {
		return opts.MaxTokens
	}
	return 300
}

// preauthorizeLLM 调用外部 LLM 前的余额预授权：估算费用大于余额直接拒绝，绝不先调用后欠费。
// 无账号（引擎直调）跳过——生产 HTTP/WS 入口已由闸门中间件强制要求登录账号。
func preauthorizeLLM(accountID string, messages []llm.Message, opts *llm.ChatOptions) error {
	if accountID == "" {
		return nil
	}
	estCost := billing.EstimateCostFen(estimatePromptTokens(messages), maxTokensOf(opts))
	balance, ok := billing.DefaultStore.CheckAfford(accountID, estCost)
	if !ok {
		return &InsufficientBalanceError{BalanceFen: balance}
	}
	return nil
}

func balanceOf(accountID string) int64 {
	if accountID == "" {
		return 0
	}
	b, _ := billing.DefaultStore.Balance(accountID)
	return b
}

// settleLLMCharge 按用量结算并返回结算后余额；结算失败只记日志并回当前余额，不阻断回复。
func settleLLMCharge(accountID string, usage llm.Usage) int64 {
	if accountID == "" {
		return 0
	}
	_, balanceAfter, _, err := billing.DefaultStore.SettleLLMCharge(accountID, billing.NewRequestID(), llm.DefaultManager.GetConfig().Model, usage.PromptTokens, usage.CompletionTokens)
	if err != nil {
		log.Printf("[billing] 结算失败 account=%s err=%v", accountID, err)
		return balanceOf(accountID)
	}
	return balanceAfter
}

// completeWithBilling 预授权后完成一次补全并回报用量：优先真实 usage，缺失时按字符估算补全。
func completeWithBilling(ctx context.Context, client llm.Client, messages []llm.Message, opts *llm.ChatOptions, accountID string) (string, llm.Usage, error) {
	if err := preauthorizeLLM(accountID, messages, opts); err != nil {
		return "", llm.Usage{}, err
	}
	if uc, ok := client.(llm.UsageClient); ok {
		text, usage, err := uc.CompleteWithUsage(ctx, messages, opts)
		if err == nil && !usage.Reported {
			usage.PromptTokens = estimatePromptTokens(messages)
			usage.CompletionTokens = estimateTokens(text)
		}
		return text, usage, err
	}
	text, err := client.Complete(ctx, messages, opts)
	usage := llm.Usage{PromptTokens: estimatePromptTokens(messages), CompletionTokens: estimateTokens(text)}
	return text, usage, err
}
