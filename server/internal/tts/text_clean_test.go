package tts

import (
	"strings"
	"testing"
)

// cleanTextCase 是一例 CleanText 期望：分类对应 text_clean.go 的处理顺序
// （剥标签 → 去舞台说明/颜文字 → 去 emoji 与符号 → 省略号/波浪号归一 → 压缩空白 → 截断）。
// 期望值均按实现语义实测锁定，不是按直觉猜测。
type cleanTextCase struct {
	name            string
	input           string
	want            string
	skipIdempotency bool
}

var cleanTextCases = []cleanTextCase{
	// 空输入：TrimSpace 为空直接返回空串（text_clean.go:55-57）。
	{name: "空串", input: "", want: ""},
	{name: "纯空白", input: " \n\t ", want: ""},

	// 普通文本与英数混排保持不变。
	{name: "普通中文不变", input: "你好世界", want: "你好世界"},
	{name: "英数混排不变", input: "123 abc 你好", want: "123 abc 你好"},
	{name: "句末感叹号保留", input: "好！", want: "好！"},
	{name: "内部标点保留", input: "你好；世界：朋友、伙伴", want: "你好；世界：朋友、伙伴"},

	// 空白压缩：首尾修剪、连续空白（含换行/制表）压成单个空格。
	{name: "首尾空白与多空格压缩", input: "  你好   世界  ", want: "你好 世界"},
	{name: "换行制表转空格", input: "你好\n世界\t朋友", want: "你好 世界 朋友"},
	{name: "句号后空格去除", input: "你好。 世界", want: "你好。世界"},

	// 剥离 <...> 标签（reTTSXMLTag，text_clean.go:12,60）。
	{name: "剥离情绪标签对", input: "<emotion:JOY>你好</emotion>", want: "你好"},
	{name: "剥离动作标签前缀", input: "<action:WAVE>挥手你好", want: "挥手你好"},

	// 命中关键词的括号舞台说明整段删除（reTTSStageDirection，text_clean.go:16,61）。
	{name: "全角括号小声删除", input: "你好（小声）朋友", want: "你好朋友"},
	{name: "半角括号小声删除", input: "你好(小声)朋友", want: "你好朋友"},
	{name: "对讲机旁白删除", input: "你好（对讲机传来温和的声音）朋友", want: "你好朋友"},
	{name: "方括号叹气删除", input: "你好【叹气】世界", want: "你好世界"},
	{name: "中括号动作删除", input: "你好[动作]世界", want: "你好世界"},
	{name: "轻笑括号删除", input: "你好（轻笑）世界", want: "你好世界"},

	// 未命中舞台关键词且含汉字/ ASCII字母数字的括号保留语义
	// （removeNonSemanticParens，text_clean.go:89-100）。
	{name: "有语义全角括号保留", input: "你好（真的吗）朋友", want: "你好（真的吗）朋友"},
	{name: "有语义半角括号保留", input: "你好(真的)朋友", want: "你好(真的)朋友"},

	// 纯符号/颜文字括号删除（reTTSSymbolParen 与 removeNonSemanticParens）。
	{name: "颜文字括号删除", input: "你好(^_^)朋友", want: "你好朋友"},
	{name: "混合符号颜文字删除", input: "你好(｡･ω･｡)朋友", want: "你好朋友"},
	{name: "空括号删除", input: "你好（）世界", want: "你好世界"},

	// emoji / Symbol 类字符 / 零宽与控制字符在逐字符过滤时丢弃（filterTTSRunes）。
	{name: "emoji 删除", input: "你好😊朋友✨", want: "你好朋友"},
	{name: "装饰符号删除", input: "你好♪朋友★", want: "你好朋友"},
	{name: "零宽连接符删除", input: "你好\u200d世界", want: "你好世界"},
	{name: "控制字符删除", input: "你好\x01世界", want: "你好世界"},

	// Markdown 装饰符删除（reTTSMarkdown 只删 * # ` 三个字符）。
	{name: "加粗星号删除", input: "**你好**世界", want: "你好世界"},
	{name: "标题井号与反引号删除", input: "# 标题`代码`", want: "标题代码"},

	// 省略号归一为单个 …，波浪号转为逗号（在符号过滤前转换，text_clean.go:65-68）。
	{name: "中文省略号归一", input: "你好……世界", want: "你好…世界"},
	{name: "英文省略号归一", input: "你好...世界", want: "你好…世界"},
	{name: "半角波浪号转逗号", input: "你好~~~世界", want: "你好，世界"},
	{name: "全角波浪号转逗号", input: "你好～～世界", want: "你好，世界"},

	// 头尾修剪标点集合为「，、；：…」（text_clean.go:78），句号不在集合内。
	{name: "首尾逗号去除", input: "，你好，", want: "你好"},
	{name: "首部顿号去除尾部句号保留", input: "、、你好。", want: "你好。"},
	{name: "首尾省略号去除", input: "…你好…", want: "你好"},
	{name: "尾部省略号归一后去除", input: "嗯……", want: "嗯"},
	{name: "尾部波浪号转逗号后去除", input: "嗯~", want: "嗯"},

	// 无任何可朗读字符（字母/数字）时返回空串，调用方据此跳过合成。
	{name: "纯标点返回空", input: "！！！", want: ""},
	{name: "纯 emoji 返回空", input: "😊✨", want: ""},
	{name: "仅剩舞台说明返回空", input: "（小声）", want: ""},

	// 已知非幂等：标点两侧同时有空格时，reTTSSpaceAroundPunct 的单趟替换
	// 只吃掉标点前的一侧空格（「你好 ， 世界」→「你好， 世界」），
	// 第二趟才吃掉标点后的空格。故本例期望锁定首趟输出，且跳过幂等断言；
	// 详见 PR「遗留」。其余用例均应满足 CleanText(CleanText(x)) == CleanText(x)。
	{name: "标点两侧空格仅首趟去前侧（非幂等）", input: "你好 ， 世界", want: "你好， 世界", skipIdempotency: true},
}

func TestCleanText(t *testing.T) {
	for _, tc := range cleanTextCases {
		t.Run(tc.name, func(t *testing.T) {
			got := CleanText(tc.input)
			if got != tc.want {
				t.Fatalf("输入 %q: 期望 %q, 实际 %q", tc.input, tc.want, got)
			}
		})
	}
}

// TestCleanTextIdempotent 对幂等用例断言 CleanText(CleanText(x)) == CleanText(x)。
// 唯一跳过的是上面标注的「标点两侧空格」一例，其首趟行为在 TestCleanText 中单独锁定。
func TestCleanTextIdempotent(t *testing.T) {
	for _, tc := range cleanTextCases {
		if tc.skipIdempotency {
			continue
		}
		first := CleanText(tc.input)
		second := CleanText(first)
		if second != first {
			t.Errorf("用例「%s」输入 %q 不幂等: 首趟 %q, 二趟 %q", tc.name, tc.input, first, second)
		}
	}
}

// TestCleanTextTruncation 锁定超长截断（text_clean.go:84,152-173，上限 maxSynthRunes）：
// 截断点前 80 字内有句末标点时切到该标点；找不到时硬截断并补句号。
func TestCleanTextTruncation(t *testing.T) {
	t.Run("在句末标点处截断", func(t *testing.T) {
		input := strings.Repeat("你好世界。", 300)
		got := CleanText(input)
		if n := len([]rune(got)); n != maxSynthRunes {
			t.Fatalf("句末标点截断: 期望 %d 个 rune, 实际 %d 个, 前缀=%q", maxSynthRunes, n, firstRunes(got, 20))
		}
		if !strings.HasSuffix(got, "。") {
			t.Fatalf("句末标点截断: 期望以句号结尾, 实际结尾=%q", lastRunes(got, 20))
		}
	})
	t.Run("无句末标点时硬截断并补句号", func(t *testing.T) {
		input := strings.Repeat("你", maxSynthRunes+100)
		got := CleanText(input)
		// 实现特征：硬截断到上限后因全文无句末标点而追加「。」，故长度为上限 +1。
		if n := len([]rune(got)); n != maxSynthRunes+1 {
			t.Fatalf("硬截断: 期望 %d 个 rune（上限+补句号）, 实际 %d 个", maxSynthRunes+1, n)
		}
		if !strings.HasSuffix(got, "。") {
			t.Fatalf("硬截断: 期望以补上的句号结尾, 实际结尾=%q", lastRunes(got, 20))
		}
	})
}

func firstRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

func lastRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
