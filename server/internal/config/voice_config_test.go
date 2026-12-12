package config

import "testing"

// TestLoadConfigGenderVoiceDefaults 验证 TTS_VOICE_MALE / TTS_VOICE_FEMALE 的默认值与覆盖，
// 且原 TTS_VOICE 语义不变。
func TestLoadConfigGenderVoiceDefaults(t *testing.T) {
	t.Setenv("TTS_VOICE", "zh-CN-XiaoxiaoNeural")
	t.Setenv("TTS_VOICE_MALE", "")
	t.Setenv("TTS_VOICE_FEMALE", "")
	cfg := LoadConfig()
	if cfg.TTSVoiceMale != "zh-CN-YunxiNeural" {
		t.Errorf("TTS_VOICE_MALE 未设置时 = %q, 期望默认 zh-CN-YunxiNeural", cfg.TTSVoiceMale)
	}
	if cfg.TTSVoiceFemale != "zh-CN-XiaoyiNeural" {
		t.Errorf("TTS_VOICE_FEMALE 未设置时 = %q, 期望默认 zh-CN-XiaoyiNeural", cfg.TTSVoiceFemale)
	}
	if cfg.TTSVoice != "zh-CN-XiaoxiaoNeural" {
		t.Errorf("TTS_VOICE = %q, 期望保持原值 zh-CN-XiaoxiaoNeural", cfg.TTSVoice)
	}

	t.Setenv("TTS_VOICE_MALE", "zh-CN-YunjianNeural")
	t.Setenv("TTS_VOICE_FEMALE", "zh-CN-XiaohanNeural")
	cfg = LoadConfig()
	if cfg.TTSVoiceMale != "zh-CN-YunjianNeural" {
		t.Errorf("TTS_VOICE_MALE 覆盖后 = %q, 期望 zh-CN-YunjianNeural", cfg.TTSVoiceMale)
	}
	if cfg.TTSVoiceFemale != "zh-CN-XiaohanNeural" {
		t.Errorf("TTS_VOICE_FEMALE 覆盖后 = %q, 期望 zh-CN-XiaohanNeural", cfg.TTSVoiceFemale)
	}
}
