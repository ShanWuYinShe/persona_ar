package persona

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
	"github.com/ShanWuYinShe/persona_ar/server/internal/tts"
)

// newVoiceCaptureEngine 构造使用内存假合成器的人设引擎：捕获每轮合成实际使用的音色，
// 并让记忆与用户状态都落到临时目录，避免污染真实数据文件。
func newVoiceCaptureEngine(t *testing.T) (*Engine, *[]string) {
	t.Helper()

	oldSynth := tts.DefaultSynthesizer
	t.Cleanup(func() { tts.DefaultSynthesizer = oldSynth })
	oldMemory := DefaultMemoryManager
	t.Cleanup(func() { DefaultMemoryManager = oldMemory })
	DefaultMemoryManager = NewMemoryManager(filepath.Join(t.TempDir(), "memories.json"))

	captured := &[]string{}
	tts.DefaultSynthesizer = tts.New(tts.Options{
		Enabled:    true,
		Voice:      "zh-CN-XiaoyiNeural",
		Provider:   "edge",
		EdgeFormat: "mp3-hq",
		CacheDir:   t.TempDir(),
		SynthFunc: func(_ context.Context, req tts.SynthRequest) ([]byte, error) {
			*captured = append(*captured, req.Voice)
			data := append([]byte{255, 251, 144, 68}, make([]byte, 4096)...)
			return data, nil
		},
	})
	return NewEngine(filepath.Join(t.TempDir(), "user_states.json")), captured
}

func lastCapturedVoice(t *testing.T, captured *[]string) string {
	t.Helper()
	if len(*captured) == 0 {
		t.Fatalf("假合成器未被调用，无法断言音色")
	}
	return (*captured)[len(*captured)-1]
}

// TestChatWithPersonaVoiceResolution 验证 Chat 的音色解析优先级端到端：
// 注册表人设沿用自身 Voice、未知人设按 gender 取默认、显式合法 voice 最高优先。
func TestChatWithPersonaVoiceResolution(t *testing.T) {
	cases := []struct {
		name      string
		personaID string
		voice     string
		gender    string
		want      string
	}{
		{"注册表人设沿用自身音色", "luna", "", "", "zh-CN-XiaoxiaoNeural"},
		{"注册表人设优先于性别默认", "luna", "", "male", "zh-CN-XiaoxiaoNeural"},
		{"显式合法音色优先于人设", "luna", "zh-CN-YunxiNeural", "female", "zh-CN-YunxiNeural"},
		{"显式不合法音色回退人设且不报错", "luna", "bad-voice", "male", "zh-CN-XiaoxiaoNeural"},
		{"未知人设 gender=male 取男声默认", "some_new_char", "", "male", "zh-CN-YunxiNeural"},
		{"未知人设 gender 大写 MALE", "some_new_char", "", "MALE", "zh-CN-YunxiNeural"},
		{"未知人设 gender=female 取女声默认", "some_new_char", "", "female", "zh-CN-XiaoyiNeural"},
		{"未知人设 gender 为空取女声默认", "some_new_char", "", "", "zh-CN-XiaoyiNeural"},
		{"未知人设显式合法音色优先", "some_new_char", "en-US-GuyNeural", "female", "en-US-GuyNeural"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 每例使用全新的假合成器与缓存目录：相同文本+音色会命中磁盘缓存，
			// 若共用同一合成器，重复用例不会再调用假合成函数，捕获会缺失。
			eng, captured := newVoiceCaptureEngine(t)
			before := len(*captured)
			resp, err := eng.ChatWithPersonaVoice(context.Background(), "voice_user", tc.personaID, "你好呀", tc.voice, tc.gender, "", "")
			if err != nil {
				t.Fatalf("ChatWithPersonaVoice 出错: %v", err)
			}
			if resp.AudioBase64 == nil {
				t.Fatalf("期望返回音频，实际为 nil")
			}
			if len(*captured) != before+1 {
				t.Fatalf("期望合成一次，实际捕获 %d 次", len(*captured)-before)
			}
			if got := lastCapturedVoice(t, captured); got != tc.want {
				t.Errorf("音色 = %q, 期望 %q", got, tc.want)
			}
		})
	}
}

// TestTouchAndVisionVoiceResolution 验证 Touch 与 Vision 两条路径同样走请求级音色解析。
func TestTouchAndVisionVoiceResolution(t *testing.T) {
	eng, captured := newVoiceCaptureEngine(t)

	if _, err := eng.TouchWithPersonaVoice("touch_user", "some_new_char", "", "male", "", "", model.TouchPartHead); err != nil {
		t.Fatalf("TouchWithPersonaVoice 出错: %v", err)
	}
	if got := lastCapturedVoice(t, captured); got != "zh-CN-YunxiNeural" {
		t.Errorf("Touch 未知人设 male 音色 = %q, 期望 zh-CN-YunxiNeural", got)
	}

	if _, err := eng.TouchWithPersonaVoice("touch_user", "hoshino", "", "male", "", "", model.TouchPartHead); err != nil {
		t.Fatalf("TouchWithPersonaVoice 出错: %v", err)
	}
	if got := lastCapturedVoice(t, captured); got != "zh-CN-XiaoyiNeural" {
		t.Errorf("Touch 注册表人设音色 = %q, 期望 zh-CN-XiaoyiNeural", got)
	}

	resp, err := eng.VisionChatWithPersonaVoice(context.Background(), "vision_user", "some_new_char", "看看我桌面", "ZmFrZQ==", "", "female", "", "")
	if err != nil {
		t.Fatalf("VisionChatWithPersonaVoice 出错: %v", err)
	}
	if resp.AudioBase64 == nil {
		t.Fatalf("Vision 期望返回音频，实际为 nil")
	}
	if got := lastCapturedVoice(t, captured); got != "zh-CN-XiaoyiNeural" {
		t.Errorf("Vision 未知人设 female 音色 = %q, 期望 zh-CN-XiaoyiNeural", got)
	}
}
