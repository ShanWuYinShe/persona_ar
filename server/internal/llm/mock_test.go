package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMockClientCompleteDefaultAndCustom(t *testing.T) {
	m := NewMockClient()
	got, err := m.Complete(context.Background(), []Message{{Role: RoleUser, Content: "你好"}}, nil)
	if err != nil {
		t.Fatalf("Mock Complete 默认: 期望无 error，实际 %v", err)
	}
	want := "【大模型思索后微笑着倾听】我收到你的心语了：“你好”，无论在哪个维度，我都在这里陪伴着你哦！ <emotion:JOY> <action:WAVE> <expr:SMILE>"
	if got != want {
		t.Fatalf("Mock Complete 默认回复: 期望 %q，实际 %q", want, got)
	}

	// 无消息时取空串拼接，仍返回模板回复。
	got, err = m.Complete(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("Mock Complete 空消息: 期望无 error，实际 %v", err)
	}
	if !strings.Contains(got, "我收到你的心语了：“”") {
		t.Fatalf("Mock Complete 空消息: 期望模板含空引号，实际 %q", got)
	}

	m.SetResponse("自定义回复")
	got, err = m.Complete(context.Background(), []Message{{Role: RoleUser, Content: "任意"}}, nil)
	if err != nil || got != "自定义回复" {
		t.Fatalf("Mock SetResponse 后 Complete: 期望 自定义回复/nil，实际 %q/%v", got, err)
	}

	// SetResponse("") 清空后回退默认模板（实现以 customResponse 非空判定）。
	m.SetResponse("")
	got, err = m.Complete(context.Background(), []Message{{Role: RoleUser, Content: "你好"}}, nil)
	if err != nil || got != want {
		t.Fatalf("Mock SetResponse(空) 后 Complete: 期望回退默认回复，实际 %q/%v", got, err)
	}
}

func TestMockClientFailure(t *testing.T) {
	m := NewMockClient()
	m.SetResponse("不会返回")
	m.SetFailure(true)

	got, err := m.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
	if got != "" {
		t.Fatalf("Mock 失败时 Complete 返回值: 期望空字符串，实际 %q", got)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Mock 失败时 Complete error: 期望 context.DeadlineExceeded，实际 %v", err)
	}

	chunks := 0
	err = m.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks++
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Mock 失败时 Stream error: 期望 context.DeadlineExceeded，实际 %v", err)
	}
	if chunks != 0 {
		t.Fatalf("Mock 失败时 Stream onChunk 次数: 期望 0，实际 %d", chunks)
	}

	if err := m.TestConnection(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Mock 失败时 TestConnection: 期望 context.DeadlineExceeded，实际 %v", err)
	}

	// 关掉失败后恢复正常。
	m.SetFailure(false)
	got, err = m.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
	if err != nil || got != "不会返回" {
		t.Fatalf("Mock 恢复后 Complete: 期望 不会返回/nil，实际 %q/%v", got, err)
	}
	if err := m.TestConnection(context.Background()); err != nil {
		t.Fatalf("Mock 恢复后 TestConnection: 期望 nil，实际 %v", err)
	}
}

func TestMockClientStream(t *testing.T) {
	m := NewMockClient()
	m.SetResponse("hello brave world")
	var chunks []string
	err := m.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks = append(chunks, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("Mock Stream: 期望无 error，实际 %v", err)
	}
	// 实现按 Fields 切词、每词补一个尾随空格后回调。
	want := []string{"hello ", "brave ", "world "}
	if len(chunks) != len(want) {
		t.Fatalf("Mock Stream 分片: 期望 %q，实际 %q", want, chunks)
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Fatalf("Mock Stream 分片[%d]: 期望 %q，实际 %q（全量 %q）", i, want[i], chunks[i], chunks)
		}
	}
	if got := strings.Join(chunks, ""); got != "hello brave world " {
		t.Fatalf("Mock Stream 拼接: 期望 %q，实际 %q", "hello brave world ", got)
	}
}

func TestMockClientStreamOnChunkError(t *testing.T) {
	m := NewMockClient()
	m.SetResponse("one two three")
	sentinel := errors.New("stop-consuming")
	calls := 0
	err := m.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		calls++
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Mock Stream onChunk 出错: 期望哨兵 error，实际 %v", err)
	}
	if calls != 1 {
		t.Fatalf("Mock Stream onChunk 调用次数: 期望 1，实际 %d", calls)
	}
}
