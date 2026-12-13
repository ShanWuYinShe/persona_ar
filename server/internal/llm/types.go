package llm

import "context"

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

type Message struct {
	Role     Role   `json:"role"`
	Content  string `json:"content"`
	ImageURL string `json:"image_url,omitempty"`
}

type ChatOptions struct {
	Temperature float32 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
}

type Client interface {
	Complete(ctx context.Context, messages []Message, opts *ChatOptions) (string, error)
	Stream(ctx context.Context, messages []Message, opts *ChatOptions, onChunk func(chunk string) error) error
	TestConnection(ctx context.Context) error
}

// Usage 一次外部 LLM 调用的 token 用量（服务端计费结算用）。
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	Reported         bool // 上游是否真实返回了 usage；false 时调用方按字符数估算
}

// UsageClient 可选接口：能回报真实 token 用量的客户端。引擎优先用它结算，缺失时按字符/4 估算。
type UsageClient interface {
	CompleteWithUsage(ctx context.Context, messages []Message, opts *ChatOptions) (string, Usage, error)
	StreamWithUsage(ctx context.Context, messages []Message, opts *ChatOptions, onChunk func(chunk string) error) (Usage, error)
}

type ProviderConfig struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
	Model    string `json:"model"`
}
