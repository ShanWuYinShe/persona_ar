package asr

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMockProviderName(t *testing.T) {
	if got := NewHeuristicMockProvider(Config{}).Name(); got != "heuristic-mock" {
		t.Fatalf("期望 heuristic-mock（mock.go:19-21），实际 %q", got)
	}
}

func TestMockProviderTranscribeNonEmpty(t *testing.T) {
	// mock 按音频长度分三档随机选一句短语（mock.go:57-68），具体文本不确定，只断言非空且无 error。
	p := NewHeuristicMockProvider(Config{})
	cases := []struct {
		name string
		size int
	}{
		{"短音频", 100},
		{"中等音频", 40000},
		{"长音频", 100000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, err := p.Transcribe(context.Background(), make([]byte, tc.size), "a.wav")
			if err != nil {
				t.Fatalf("期望 err=nil，实际 %v", err)
			}
			if strings.TrimSpace(text) == "" {
				t.Fatalf("期望非空文本，实际 %q", text)
			}
		})
	}
}

func TestMockProviderEmptyAudio(t *testing.T) {
	// 与任务假设不同：实现对空音频返回 error（mock.go:24-26），按代码断言。
	p := NewHeuristicMockProvider(Config{})
	text, err := p.Transcribe(context.Background(), nil, "a.wav")
	if err == nil || !strings.Contains(err.Error(), "audio data is empty") {
		t.Fatalf("期望 audio data is empty，实际 text=%q err=%v", text, err)
	}
	if text != "" {
		t.Fatalf("期望文本为空，实际 %q", text)
	}
}

func TestMockProviderContextCancelled(t *testing.T) {
	// mock 内部 select 等待 50ms 或 ctx.Done（mock.go:29-33），已取消 ctx 应立即返回 ctx.Err()。
	p := NewHeuristicMockProvider(Config{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	text, err := p.Transcribe(ctx, []byte("audio"), "a.wav")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("期望 Canceled，实际 text=%q err=%v", text, err)
	}
	if text != "" {
		t.Fatalf("期望文本为空，实际 %q", text)
	}
}
