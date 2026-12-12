package tts

import (
	"regexp"
	"strings"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

// DefaultMaleVoice 性别默认男声（config 的 TTS_VOICE_MALE 默认值保持一致）。
const DefaultMaleVoice = "zh-CN-YunxiNeural"

// DefaultFemaleVoice 性别默认女声（与 config 的 TTS_VOICE / TTS_VOICE_FEMALE 默认值保持一致）。
const DefaultFemaleVoice = "zh-CN-XiaoyiNeural"

// maxVoiceNameLen 音色名长度上限；超长视为不合法，按未指定处理。
const maxVoiceNameLen = 64

// voiceNamePattern Edge 音色名形状：语言-地区-名称+Neural，如 zh-CN-XiaoyiNeural、zh-TW-HsiaoYuNeural。
var voiceNamePattern = regexp.MustCompile(`^[a-z]{2,3}-[A-Z]{2,4}-[A-Za-z0-9]+Neural$`)

// IsValidVoice 判断音色名是否合法；前后空白会被去掉，空串与超长一律不合法。
func IsValidVoice(name string) bool {
	v := strings.TrimSpace(name)
	if v == "" || len(v) > maxVoiceNameLen {
		return false
	}
	return voiceNamePattern.MatchString(v)
}

// ResolveVoiceWithDefaults 按优先级解析本次请求的音色（纯函数）：
//  1. 请求的 voice 非空且合法时用它；
//  2. 否则用传入的人设音色 personaVoice（调用方负责按注册表人设传入，未知人设传空）；
//  3. 否则 gender=male（大小写不敏感）用 maleVoice，其余（female/空/未知）用 femaleVoice。
//
// 不合法的 voice 按未指定处理而不是报错，保证旧客户端与脏数据不会让请求失败。
func ResolveVoiceWithDefaults(voice, gender, personaVoice, maleVoice, femaleVoice string) string {
	if v := strings.TrimSpace(voice); IsValidVoice(v) {
		return v
	}
	if pv := strings.TrimSpace(personaVoice); pv != "" {
		return pv
	}
	if strings.EqualFold(strings.TrimSpace(gender), "male") {
		if mv := strings.TrimSpace(maleVoice); mv != "" {
			return mv
		}
		return DefaultMaleVoice
	}
	if fv := strings.TrimSpace(femaleVoice); fv != "" {
		return fv
	}
	return DefaultFemaleVoice
}

// ResolveVoice 使用配置（TTS_VOICE_MALE / TTS_VOICE_FEMALE）里的性别默认音色解析请求的音色。
func ResolveVoice(voice, gender, personaVoice string) string {
	maleVoice, femaleVoice := DefaultMaleVoice, DefaultFemaleVoice
	if config.Settings != nil {
		if strings.TrimSpace(config.Settings.TTSVoiceMale) != "" {
			maleVoice = config.Settings.TTSVoiceMale
		}
		if strings.TrimSpace(config.Settings.TTSVoiceFemale) != "" {
			femaleVoice = config.Settings.TTSVoiceFemale
		}
	}
	return ResolveVoiceWithDefaults(voice, gender, personaVoice, maleVoice, femaleVoice)
}
