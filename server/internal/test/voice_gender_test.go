package test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
)

// 假合成器（见 tts_test.go 的 fakeAudioFor）把音色指纹写进音频字节，
// 因此解码音频后搜索音色名即可断言请求实际使用的音色。

func audioFingerprintVoice(t *testing.T, audio *string, want string) {
	t.Helper()
	data := decodeAudio(t, audio)
	if !strings.Contains(string(data), want) {
		t.Errorf("合成音频指纹里找不到音色 %q（前 128 字节: %q）", want, string(data[:min(len(data), 128)]))
	}
}

func postJSON(t *testing.T, r http.Handler, path string, payload interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化请求失败: %v", err)
	}
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", path, bytes.NewBuffer(data))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST %s 返回 %d: %s", path, w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

// TestChatVoiceGenderResolution 验证 /chat/interact 的 voice/gender 契约：
// 未知人设按性别取默认、注册表人设沿用自身音色、显式合法 voice 最高优先、非法 voice 不报错。
func TestChatVoiceGenderResolution(t *testing.T) {
	r := setupTestRouter()
	cases := []struct {
		name string
		req  model.ChatRequest
		want string
	}{
		{"未知人设男声默认", model.ChatRequest{UserID: "vg_user_1", PersonaID: "some_new_char", Message: "你好", Gender: "male"}, "zh-CN-YunxiNeural"},
		{"未知人设女声默认", model.ChatRequest{UserID: "vg_user_2", PersonaID: "some_new_char", Message: "你好", Gender: "female"}, "zh-CN-XiaoyiNeural"},
		{"注册表人设沿用自身音色", model.ChatRequest{UserID: "vg_user_3", PersonaID: "luna", Message: "你好"}, "zh-CN-XiaoxiaoNeural"},
		{"显式音色优先于人设", model.ChatRequest{UserID: "vg_user_4", PersonaID: "luna", Message: "你好", Voice: "zh-CN-YunxiNeural"}, "zh-CN-YunxiNeural"},
		{"非法音色回退人设不报错", model.ChatRequest{UserID: "vg_user_5", PersonaID: "luna", Message: "你好", Voice: "bad-voice"}, "zh-CN-XiaoxiaoNeural"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := postJSON(t, r, "/api/v1/chat/interact", tc.req)
			var resp model.ChatResponse
			if err := json.Unmarshal(body, &resp); err != nil {
				t.Fatalf("解码响应失败: %v", err)
			}
			audioFingerprintVoice(t, resp.AudioBase64, tc.want)
		})
	}
}

// TestVoiceVisionTouchVoiceGenderResolution 验证 voice/vision/touch 三条路径同样解析请求音色。
func TestVoiceVisionTouchVoiceGenderResolution(t *testing.T) {
	r := setupTestRouter()

	prompt := "你好呀"
	body := postJSON(t, r, "/api/v1/voice/interact", model.VoiceInteractRequest{
		UserID: "vg_voice_user", PersonaID: "some_new_char", TextPrompt: &prompt, Gender: "male",
	})
	var chatResp model.ChatResponse
	if err := json.Unmarshal(body, &chatResp); err != nil {
		t.Fatalf("解码 voice 响应失败: %v", err)
	}
	audioFingerprintVoice(t, chatResp.AudioBase64, "zh-CN-YunxiNeural")

	body = postJSON(t, r, "/api/v1/vision/interact", model.VisionInteractRequest{
		UserID: "vg_vision_user", PersonaID: "some_new_char", Message: "看看", ImageBase64: "ZmFrZQ==", Gender: "female",
	})
	if err := json.Unmarshal(body, &chatResp); err != nil {
		t.Fatalf("解码 vision 响应失败: %v", err)
	}
	audioFingerprintVoice(t, chatResp.AudioBase64, "zh-CN-XiaoyiNeural")

	body = postJSON(t, r, "/api/v1/persona/touch", model.TouchRequest{
		UserID: "vg_touch_user", PersonaID: "some_new_char", Part: model.TouchPartHead, Voice: "en-US-GuyNeural", Gender: "female",
	})
	var touchResp model.TouchResponse
	if err := json.Unmarshal(body, &touchResp); err != nil {
		t.Fatalf("解码 touch 响应失败: %v", err)
	}
	audioFingerprintVoice(t, touchResp.AudioBase64, "en-US-GuyNeural")
}

// TestWebSocketContinuousVoiceGenderQuery 验证连麦通道从 query 解析 voice/gender：
// 未知人设 + gender=male 时，该轮回复应使用男声默认音色合成。
func TestWebSocketContinuousVoiceGenderQuery(t *testing.T) {
	r := setupTestRouter()
	server := httptest.NewServer(r)
	defer server.Close()

	u, _ := url.Parse(server.URL)
	u.Scheme = "ws"
	u.Path = "/api/v1/ws/continuous"
	q := u.Query()
	q.Set("user_id", "vg_ws_user")
	q.Set("persona_id", "some_new_char")
	q.Set("gender", "male")
	u.RawQuery = q.Encode()

	ws, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		t.Fatalf("dial websocket 失败: %v", err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))

	var readyFrame map[string]interface{}
	if err := ws.ReadJSON(&readyFrame); err != nil {
		t.Fatalf("read ready frame 失败: %v", err)
	}

	if err := ws.WriteJSON(map[string]interface{}{
		"type":       "text_message",
		"persona_id": "some_new_char",
		"text":       "你好呀",
	}); err != nil {
		t.Fatalf("发送 text_message 失败: %v", err)
	}

	for {
		var frame map[string]json.RawMessage
		if err := ws.ReadJSON(&frame); err != nil {
			t.Fatalf("读取帧失败: %v", err)
		}
		var typ string
		_ = json.Unmarshal(frame["type"], &typ)
		switch typ {
		case "thinking_start", "stream_chunk":
			continue
		case "response_complete":
			var audio *string
			if raw, ok := frame["audio_base64"]; ok && string(raw) != "null" {
				_ = json.Unmarshal(raw, &audio)
			}
			audioFingerprintVoice(t, audio, "zh-CN-YunxiNeural")
			return
		default:
			t.Fatalf("unexpected frame type: %v", typ)
		}
	}
}

// TestDynamicPersonaNameDescPassthrough 验证下载角色（注册表外 persona_id）携带
// persona_name/persona_desc 时：请求正常返回且音色仍按 voice/gender 解析
// （动态人设 Voice 留空）；超长字段截断不报错；注册表人设不受动态字段影响。
func TestDynamicPersonaNameDescPassthrough(t *testing.T) {
	r := setupTestRouter()

	body := postJSON(t, r, "/api/v1/chat/interact", model.ChatRequest{
		UserID: "dyn_http_user", PersonaID: "new_download_char", Message: "你好",
		Gender: "male", PersonaName: "小葵", PersonaDesc: "温柔体贴的邻家学姐，会做饭",
	})
	var chatResp model.ChatResponse
	if err := json.Unmarshal(body, &chatResp); err != nil {
		t.Fatalf("解码 chat 响应失败: %v", err)
	}
	if chatResp.Text == "" {
		t.Errorf("期望非空回复文本")
	}
	audioFingerprintVoice(t, chatResp.AudioBase64, "zh-CN-YunxiNeural")

	body = postJSON(t, r, "/api/v1/chat/interact", model.ChatRequest{
		UserID: "dyn_http_user2", PersonaID: "new_download_char", Message: "你好",
		PersonaName: strings.Repeat("角", 200), PersonaDesc: strings.Repeat("设", 400),
	})
	if err := json.Unmarshal(body, &chatResp); err != nil {
		t.Fatalf("解码超长字段响应失败: %v", err)
	}
	audioFingerprintVoice(t, chatResp.AudioBase64, "zh-CN-XiaoyiNeural")

	body = postJSON(t, r, "/api/v1/chat/interact", model.ChatRequest{
		UserID: "dyn_http_user3", PersonaID: "luna", Message: "你好",
		Gender: "male", PersonaName: "假冒露娜", PersonaDesc: "完全不同的设定",
	})
	if err := json.Unmarshal(body, &chatResp); err != nil {
		t.Fatalf("解码注册表人设响应失败: %v", err)
	}
	audioFingerprintVoice(t, chatResp.AudioBase64, "zh-CN-XiaoxiaoNeural")

	body = postJSON(t, r, "/api/v1/persona/touch", model.TouchRequest{
		UserID: "dyn_touch_user", PersonaID: "new_download_char", Part: model.TouchPartHead,
		Voice: "en-US-GuyNeural", PersonaName: "小葵", PersonaDesc: "温柔学姐",
	})
	var touchResp model.TouchResponse
	if err := json.Unmarshal(body, &touchResp); err != nil {
		t.Fatalf("解码 touch 响应失败: %v", err)
	}
	audioFingerprintVoice(t, touchResp.AudioBase64, "en-US-GuyNeural")
}

// TestWebSocketContinuousDynamicPersonaQuery 验证连麦通道的 persona_name/persona_desc query：
// 注册表外 persona_id 携带人设字段时，该轮回复正常返回且音色仍按 gender 默认解析。
func TestWebSocketContinuousDynamicPersonaQuery(t *testing.T) {
	r := setupTestRouter()
	server := httptest.NewServer(r)
	defer server.Close()

	u, _ := url.Parse(server.URL)
	u.Scheme = "ws"
	u.Path = "/api/v1/ws/continuous"
	q := u.Query()
	q.Set("user_id", "dyn_ws_user")
	q.Set("persona_id", "new_download_char")
	q.Set("gender", "male")
	q.Set("persona_name", "小葵")
	q.Set("persona_desc", "温柔学姐，会做饭")
	u.RawQuery = q.Encode()

	ws, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		t.Fatalf("dial websocket 失败: %v", err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))

	var readyFrame map[string]interface{}
	if err := ws.ReadJSON(&readyFrame); err != nil {
		t.Fatalf("read ready frame 失败: %v", err)
	}

	if err := ws.WriteJSON(map[string]interface{}{
		"type":       "text_message",
		"persona_id": "new_download_char",
		"text":       "你好呀",
	}); err != nil {
		t.Fatalf("发送 text_message 失败: %v", err)
	}

	for {
		var frame map[string]json.RawMessage
		if err := ws.ReadJSON(&frame); err != nil {
			t.Fatalf("读取帧失败: %v", err)
		}
		var typ string
		_ = json.Unmarshal(frame["type"], &typ)
		switch typ {
		case "thinking_start", "stream_chunk":
			continue
		case "response_complete":
			var audio *string
			if raw, ok := frame["audio_base64"]; ok && string(raw) != "null" {
				_ = json.Unmarshal(raw, &audio)
			}
			audioFingerprintVoice(t, audio, "zh-CN-YunxiNeural")
			return
		default:
			t.Fatalf("unexpected frame type: %v", typ)
		}
	}
}
