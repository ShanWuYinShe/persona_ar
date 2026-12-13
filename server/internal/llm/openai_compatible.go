package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type OpenAICompatibleClient struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NormalizeOpenAIBaseURL 规范化 OpenAI 兼容 API 基地址：
// 仅当地址未携带路径（如 https://api.deepseek.com 或 http://localhost:11434）时补齐 /v1；
// 若已带明确版本/网关路径（如 /v1、/api/paas/v4、/api/v3、/v1beta/openai）则原样保留，避免拼接出无效的 /v4/v1。
func NormalizeOpenAIBaseURL(baseURL string) string {
	cleanBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanBaseURL == "" {
		return "https://api.openai.com/v1"
	}
	if parsed, err := url.Parse(cleanBaseURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		trimmedPath := strings.TrimRight(parsed.Path, "/")
		if trimmedPath == "" {
			return cleanBaseURL + "/v1"
		}
		return cleanBaseURL
	}
	if !strings.HasSuffix(cleanBaseURL, "/v1") {
		cleanBaseURL += "/v1"
	}
	return cleanBaseURL
}

func NewOpenAICompatibleClient(baseURL, apiKey, model string) *OpenAICompatibleClient {
	return &OpenAICompatibleClient{
		baseURL: NormalizeOpenAIBaseURL(baseURL),
		apiKey:  apiKey,
		model:   model,
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
		},
	}
}

func formatMessagesForOpenAI(messages []Message) []map[string]interface{} {
	formatted := make([]map[string]interface{}, 0, len(messages))
	for _, m := range messages {
		if m.ImageURL != "" {
			formatted = append(formatted, map[string]interface{}{
				"role": string(m.Role),
				"content": []map[string]interface{}{
					{"type": "text", "text": m.Content},
					{"type": "image_url", "image_url": map[string]string{"url": m.ImageURL}},
				},
			})
		} else {
			formatted = append(formatted, map[string]interface{}{
				"role":    string(m.Role),
				"content": m.Content,
			})
		}
	}
	return formatted
}

func (c *OpenAICompatibleClient) Complete(ctx context.Context, messages []Message, opts *ChatOptions) (string, error) {
	text, _, err := c.CompleteWithUsage(ctx, messages, opts)
	return text, err
}

// CompleteWithUsage 同 Complete，但额外回报上游返回的 usage。
func (c *OpenAICompatibleClient) CompleteWithUsage(ctx context.Context, messages []Message, opts *ChatOptions) (string, Usage, error) {
	temp := float32(0.7)
	maxTokens := 300
	if opts != nil {
		if opts.Temperature > 0 {
			temp = opts.Temperature
		}
		if opts.MaxTokens > 0 {
			maxTokens = opts.MaxTokens
		}
	}

	payload := map[string]interface{}{
		"model":       c.model,
		"messages":    formatMessagesForOpenAI(messages),
		"temperature": temp,
		"max_tokens":  maxTokens,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", Usage{}, fmt.Errorf("marshal payload failed: %w", err)
	}

	reqURL := c.baseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", Usage{}, fmt.Errorf("create request failed: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", Usage{}, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", Usage{}, fmt.Errorf("llm api error: code=%d, body=%s", resp.StatusCode, string(respBody))
	}

	var res struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", Usage{}, fmt.Errorf("decode response failed: %w", err)
	}

	if len(res.Choices) == 0 {
		return "", Usage{}, fmt.Errorf("empty choices from llm api")
	}

	usage := Usage{}
	if res.Usage != nil {
		usage.PromptTokens = res.Usage.PromptTokens
		usage.CompletionTokens = res.Usage.CompletionTokens
		usage.TotalTokens = res.Usage.TotalTokens
		if usage.CompletionTokens == 0 && usage.TotalTokens > usage.PromptTokens {
			usage.CompletionTokens = usage.TotalTokens - usage.PromptTokens
		}
		usage.Reported = usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.TotalTokens > 0
	}
	return strings.TrimSpace(res.Choices[0].Message.Content), usage, nil
}

func (c *OpenAICompatibleClient) Stream(ctx context.Context, messages []Message, opts *ChatOptions, onChunk func(chunk string) error) error {
	_, err := c.StreamWithUsage(ctx, messages, opts, onChunk)
	return err
}

// StreamWithUsage 同 Stream，但请求上游附带 usage 并回报（流结束 chunk 的 usage 字段）。
func (c *OpenAICompatibleClient) StreamWithUsage(ctx context.Context, messages []Message, opts *ChatOptions, onChunk func(chunk string) error) (Usage, error) {
	temp := float32(0.7)
	maxTokens := 300
	if opts != nil {
		if opts.Temperature > 0 {
			temp = opts.Temperature
		}
		if opts.MaxTokens > 0 {
			maxTokens = opts.MaxTokens
		}
	}

	payload := map[string]interface{}{
		"model":       c.model,
		"messages":    formatMessagesForOpenAI(messages),
		"temperature": temp,
		"max_tokens":  maxTokens,
		"stream":      true,
		"stream_options": map[string]interface{}{
			"include_usage": true,
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Usage{}, fmt.Errorf("marshal payload failed: %w", err)
	}

	reqURL := c.baseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return Usage{}, fmt.Errorf("create request failed: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Usage{}, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return Usage{}, fmt.Errorf("llm api error: code=%d, body=%s", resp.StatusCode, string(respBody))
	}

	var usage Usage
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				break
			}
			return Usage{}, fmt.Errorf("read stream line failed: %w", err)
		}

		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataPayload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataPayload == "[DONE]" {
			break
		}

		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}

		if err := json.Unmarshal([]byte(dataPayload), &chunk); err == nil {
			if chunk.Usage != nil {
				usage.PromptTokens = chunk.Usage.PromptTokens
				usage.CompletionTokens = chunk.Usage.CompletionTokens
				usage.TotalTokens = chunk.Usage.TotalTokens
				if usage.CompletionTokens == 0 && usage.TotalTokens > usage.PromptTokens {
					usage.CompletionTokens = usage.TotalTokens - usage.PromptTokens
				}
				usage.Reported = usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.TotalTokens > 0
			}
			if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
				if err := onChunk(chunk.Choices[0].Delta.Content); err != nil {
					return usage, err
				}
			}
		}
	}

	return usage, nil
}

func (c *OpenAICompatibleClient) TestConnection(ctx context.Context) error {
	testMessages := []Message{
		{Role: RoleUser, Content: "ping"},
	}
	opts := &ChatOptions{MaxTokens: 5, Temperature: 0.1}
	_, err := c.Complete(ctx, testMessages, opts)
	return err
}
