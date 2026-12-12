package tts

import (
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

// TestIsValidVoice 覆盖音色名校验：合法形状、长度上限 64 与各类不合法形状。
func TestIsValidVoice(t *testing.T) {
	valid64 := "zh-CN-" + strings.Repeat("A", 52) + "Neural"
	tooLong65 := "zh-CN-" + strings.Repeat("A", 53) + "Neural"
	if len(valid64) != 64 || len(tooLong65) != 65 {
		t.Fatalf("构造的长度边界用例有误：valid64=%d tooLong65=%d", len(valid64), len(tooLong65))
	}
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"标准男声", "zh-CN-YunxiNeural", true},
		{"标准女声", "zh-CN-XiaoyiNeural", true},
		{"台区音色", "zh-TW-HsiaoYuNeural", true},
		{"英文音色", "en-US-GuyNeural", true},
		{"前后空白可接受", "  zh-CN-XiaoxiaoNeural  ", true},
		{"恰好 64 字符", valid64, true},
		{"空串", "", false},
		{"纯空白", "   ", false},
		{"缺少 Neural 后缀", "zh-CN-Xiaoyi", false},
		{"地区大写不合规", "zh-cn-XiaoyiNeural", false},
		{"语言小写不合规", "ZH-CN-XiaoyiNeural", false},
		{"缺少地区段", "zh-XiaoyiNeural", false},
		{"名称带连字符", "zh-CN-Xiao-YiNeural", false},
		{"超过 64 字符", tooLong65, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsValidVoice(tc.in); got != tc.want {
				t.Errorf("IsValidVoice(%q) = %v, 期望 %v", tc.in, got, tc.want)
			}
		})
	}
}

// TestResolveVoiceWithDefaults 覆盖契约优先级：显式合法 voice > 人设音色 > 性别默认。
func TestResolveVoiceWithDefaults(t *testing.T) {
	const (
		maleDefault   = "zh-CN-YunjianNeural"
		femaleDefault = "zh-CN-XiaohanNeural"
		personaVoice  = "zh-CN-XiaoxiaoNeural"
	)
	cases := []struct {
		name    string
		voice   string
		gender  string
		persona string
		want    string
	}{
		{"显式合法音色优先于人设与性别", "zh-CN-YunxiNeural", "male", personaVoice, "zh-CN-YunxiNeural"},
		{"显式音色带空白按裁剪后使用", "  zh-CN-YunxiNeural  ", "female", personaVoice, "zh-CN-YunxiNeural"},
		{"显式音色不合法时回退人设音色", "not-a-voice", "male", personaVoice, personaVoice},
		{"显式音色不合法且无人设时按性别取默认", "zh-CN-Xiaoyi", "male", "", maleDefault},
		{"无显式音色时用人设音色", "", "male", personaVoice, personaVoice},
		{"未知人设且 gender=male", "", "male", "", maleDefault},
		{"gender 大小写不敏感 Male", "", "Male", "", maleDefault},
		{"gender 大小写不敏感 MALE", "", "MALE", "", maleDefault},
		{"未知人设且 gender=female", "", "female", "", femaleDefault},
		{"未知人设且 gender 为空", "", "", "", femaleDefault},
		{"未知人设且 gender 未知归女声默认", "", "other", "", femaleDefault},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveVoiceWithDefaults(tc.voice, tc.gender, tc.persona, maleDefault, femaleDefault)
			if got != tc.want {
				t.Errorf("ResolveVoiceWithDefaults(%q,%q,%q) = %q, 期望 %q", tc.voice, tc.gender, tc.persona, got, tc.want)
			}
		})
	}
}

// TestResolveVoiceUsesConfigDefaults 验证便捷入口读取 config 里的性别默认音色，
// 且性别默认缺失时回退常量默认（不返回空串）。
func TestResolveVoiceUsesConfigDefaults(t *testing.T) {
	oldMale, oldFemale := config.Settings.TTSVoiceMale, config.Settings.TTSVoiceFemale
	t.Cleanup(func() {
		config.Settings.TTSVoiceMale = oldMale
		config.Settings.TTSVoiceFemale = oldFemale
	})

	config.Settings.TTSVoiceMale = "zh-CN-YunjianNeural"
	config.Settings.TTSVoiceFemale = "zh-CN-XiaohanNeural"
	if got := ResolveVoice("", "male", ""); got != "zh-CN-YunjianNeural" {
		t.Errorf("ResolveVoice male = %q, 期望配置值 zh-CN-YunjianNeural", got)
	}
	if got := ResolveVoice("", "", ""); got != "zh-CN-XiaohanNeural" {
		t.Errorf("ResolveVoice 空 gender = %q, 期望配置值 zh-CN-XiaohanNeural", got)
	}

	config.Settings.TTSVoiceMale = ""
	config.Settings.TTSVoiceFemale = ""
	if got := ResolveVoice("", "male", ""); got != DefaultMaleVoice {
		t.Errorf("ResolveVoice male 未配置 = %q, 期望常量默认 %q", got, DefaultMaleVoice)
	}
	if got := ResolveVoice("", "female", ""); got != DefaultFemaleVoice {
		t.Errorf("ResolveVoice female 未配置 = %q, 期望常量默认 %q", got, DefaultFemaleVoice)
	}
}
