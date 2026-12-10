package tts

import (
	"strconv"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
)

// allEmotionTypesForTest 与 model/schemas.go 中 EmotionType 的 9 个枚举值一一对应。
// Go 常量无法枚举，新增枚举时必须同步扩本表，否则精确韵律表会漏检：ProsodyFor 对
// 未知情绪回退 NEUTRAL 且不 panic，漏项不会自动暴露。
var allEmotionTypesForTest = []model.EmotionType{
	model.EmotionNeutral,
	model.EmotionJoy,
	model.EmotionShy,
	model.EmotionSad,
	model.EmotionSurprised,
	model.EmotionThinking,
	model.EmotionAngry,
	model.EmotionSleepy,
	model.EmotionConfident,
}

// mustParseProsodyPercent 解析测试期望的百分比字段（形如 "+6%" / "-12%"）。
// 用测试自己的解析而非包内 parsePercent，避免实现改格式时测试跟着改口径。
func mustParseProsodyPercent(t *testing.T, emotion model.EmotionType, affinity int, field, raw string) int {
	t.Helper()
	if !strings.HasSuffix(raw, "%") {
		t.Fatalf("情绪 %s 好感度 %d 的 %s=%q 应以 %% 结尾", emotion, affinity, field, raw)
	}
	value, err := strconv.Atoi(strings.TrimSuffix(raw, "%"))
	if err != nil {
		t.Fatalf("情绪 %s 好感度 %d 的 %s=%q 应为带符号整数加 %%: %v", emotion, affinity, field, raw, err)
	}
	return value
}

func mustParseProsodyPitch(t *testing.T, emotion model.EmotionType, affinity int, raw string) int {
	t.Helper()
	if !strings.HasSuffix(raw, "Hz") {
		t.Fatalf("情绪 %s 好感度 %d 的 Pitch=%q 应以 Hz 结尾", emotion, affinity, raw)
	}
	value, err := strconv.Atoi(strings.TrimSuffix(raw, "Hz"))
	if err != nil {
		t.Fatalf("情绪 %s 好感度 %d 的 Pitch=%q 应为带符号整数加 Hz: %v", emotion, affinity, raw, err)
	}
	return value
}

// TestProsodyForBaseTableAtZeroAffinity 精确锁定 emotionProsody 基础表（prosody.go:33-43）。
// 表被误改时本测试先红，迫使改表者同步更新期望并说明语音观感意图。
func TestProsodyForBaseTableAtZeroAffinity(t *testing.T) {
	want := map[model.EmotionType]Prosody{
		model.EmotionNeutral:   {Rate: "+0%", Pitch: "+0Hz", Volume: "+0%"},
		model.EmotionJoy:       {Rate: "+6%", Pitch: "+8Hz", Volume: "+2%"},
		model.EmotionShy:       {Rate: "-4%", Pitch: "+4Hz", Volume: "-6%"},
		model.EmotionSad:       {Rate: "-12%", Pitch: "-8Hz", Volume: "-8%"},
		model.EmotionSurprised: {Rate: "+8%", Pitch: "+12Hz", Volume: "+6%"},
		model.EmotionThinking:  {Rate: "-6%", Pitch: "-2Hz", Volume: "-2%"},
		model.EmotionAngry:     {Rate: "+10%", Pitch: "+2Hz", Volume: "+8%"},
		model.EmotionSleepy:    {Rate: "-18%", Pitch: "-10Hz", Volume: "-10%"},
		model.EmotionConfident: {Rate: "+2%", Pitch: "-2Hz", Volume: "+4%"},
	}
	if len(want) != len(allEmotionTypesForTest) {
		t.Fatalf("期望表 %d 项与枚举表 %d 项不一致，新增情绪需同步两处", len(want), len(allEmotionTypesForTest))
	}
	for _, emotion := range allEmotionTypesForTest {
		got := ProsodyFor(emotion, 0)
		if got != want[emotion] {
			t.Errorf("情绪 %s 好感度 0: 期望 %+v, 实际 %+v", emotion, want[emotion], got)
		}
	}
}

// TestProsodyForWithinClampRange 断言所有情绪在各好感度分档及边界外输入下，
// 结果都落在实现声明的 clamp 区间内：rate ±30% / pitch ±40Hz / volume ±30%（prosody.go:32,53-55）。
func TestProsodyForWithinClampRange(t *testing.T) {
	affinities := []int{-1000000, -100, -1, 0, 29, 30, 50, 69, 70, 99, 100, 1000, 1000000}
	for _, emotion := range allEmotionTypesForTest {
		for _, affinity := range affinities {
			got := ProsodyFor(emotion, affinity)
			rate := mustParseProsodyPercent(t, emotion, affinity, "Rate", got.Rate)
			pitch := mustParseProsodyPitch(t, emotion, affinity, got.Pitch)
			volume := mustParseProsodyPercent(t, emotion, affinity, "Volume", got.Volume)
			if rate < -30 || rate > 30 {
				t.Errorf("情绪 %s 好感度 %d: Rate=%d 超出 ±30%% 区间（完整结果 %+v）", emotion, affinity, rate, got)
			}
			if pitch < -40 || pitch > 40 {
				t.Errorf("情绪 %s 好感度 %d: Pitch=%d 超出 ±40Hz 区间（完整结果 %+v）", emotion, affinity, pitch, got)
			}
			if volume < -30 || volume > 30 {
				t.Errorf("情绪 %s 好感度 %d: Volume=%d 超出 ±30%% 区间（完整结果 %+v）", emotion, affinity, volume, got)
			}
		}
	}
}

// TestProsodyForAffinityTiers 锁定 affinityProsody 的分档语义（prosody.go:59-77）：
// 好感度 <30 / 30-69 / 70-99 / >=100 四档，档位值直接作为 Rate 与 Pitch 的加成（0/1/2/3），
// Volume 加成恒为 +0%。即好感度越高语速越快、音调略高（「更亲近、更愿意说话」），
// 但同档内变化不产生任何韵律变化——这是刻意设计，避免缓存 key 因好感度逐点变化而碎片化。
func TestProsodyForAffinityTiers(t *testing.T) {
	// 代表值按档位取值：0 档取负值与 0-29，1 档取 30/50/69，2 档取 70/99，3 档取 100 与超大值。
	orderedAffinities := []int{-100, -1, 0, 29, 30, 50, 69, 70, 99, 100, 1000}
	for _, emotion := range allEmotionTypesForTest {
		base := ProsodyFor(emotion, 0)
		baseRate := mustParseProsodyPercent(t, emotion, 0, "Rate", base.Rate)
		basePitch := mustParseProsodyPitch(t, emotion, 0, base.Pitch)
		prevRate, prevPitch := baseRate, basePitch
		for _, affinity := range orderedAffinities {
			got := ProsodyFor(emotion, affinity)
			rate := mustParseProsodyPercent(t, emotion, affinity, "Rate", got.Rate)
			pitch := mustParseProsodyPitch(t, emotion, affinity, got.Pitch)
			if rate < prevRate || pitch < prevPitch {
				t.Errorf("情绪 %s 好感度 %d: Rate/Pitch 应随好感度非递减，先前=(%d,%d) 实际=(%d,%d)，完整结果 %+v", emotion, affinity, prevRate, prevPitch, rate, pitch, got)
			}
			prevRate, prevPitch = rate, pitch
			if got.Volume != base.Volume {
				t.Errorf("情绪 %s 好感度 %d: Volume 应恒等于基础值 %q（好感度不改音量），实际 %q", emotion, affinity, base.Volume, got.Volume)
			}
		}
		// 档位边界的精确增量：跨 30/70/100 各 +1，加成与档位序号相等。
		boundaries := []struct{ affinity, wantBonus int }{{0, 0}, {29, 0}, {30, 1}, {69, 1}, {70, 2}, {99, 2}, {100, 3}}
		for _, b := range boundaries {
			got := ProsodyFor(emotion, b.affinity)
			rate := mustParseProsodyPercent(t, emotion, b.affinity, "Rate", got.Rate)
			pitch := mustParseProsodyPitch(t, emotion, b.affinity, got.Pitch)
			if rate != baseRate+b.wantBonus || pitch != basePitch+b.wantBonus {
				t.Errorf("情绪 %s 好感度 %d: 期望 Rate/Pitch 在基础值上 +%d（基础=(%d,%d)），实际=(%d,%d)，完整结果 %+v", emotion, b.affinity, b.wantBonus, baseRate, basePitch, rate, pitch, got)
			}
		}
	}
}

// TestProsodyForExtremeAffinity 沿用 0 与 100 两档：负值按 0 档、超大值按 3 档处理，
// 不 panic 且不越 clamp 区间（区间断言在 TestProsodyForWithinClampRange）。
func TestProsodyForExtremeAffinity(t *testing.T) {
	for _, emotion := range allEmotionTypesForTest {
		if got, want := ProsodyFor(emotion, -999999), ProsodyFor(emotion, 0); got != want {
			t.Errorf("情绪 %s 好感度 -999999: 期望与好感度 0 相同 %+v, 实际 %+v", emotion, want, got)
		}
		if got, want := ProsodyFor(emotion, 999999), ProsodyFor(emotion, 100); got != want {
			t.Errorf("情绪 %s 好感度 999999: 期望与好感度 100 相同 %+v, 实际 %+v", emotion, want, got)
		}
	}
}

// TestProsodyForUnknownEmotionFallsBackToNeutral 未知/空情绪回退 NEUTRAL 基础表
// （prosody.go:47-50），好感度加成规则不变。
func TestProsodyForUnknownEmotionFallsBackToNeutral(t *testing.T) {
	for _, emotion := range []model.EmotionType{model.EmotionType("UNKNOWN"), model.EmotionType("")} {
		for _, affinity := range []int{0, 30, 100} {
			got := ProsodyFor(emotion, affinity)
			want := ProsodyFor(model.EmotionNeutral, affinity)
			if got != want {
				t.Errorf("情绪 %q 好感度 %d: 期望回退 NEUTRAL 的 %+v, 实际 %+v", emotion, affinity, want, got)
			}
		}
	}
}

// TestProsodyForDeterministic 纯函数确定性：相同输入重复调用结果一致。
func TestProsodyForDeterministic(t *testing.T) {
	for _, emotion := range allEmotionTypesForTest {
		first := ProsodyFor(emotion, 70)
		second := ProsodyFor(emotion, 70)
		if first != second {
			t.Errorf("情绪 %s 好感度 70 两次调用不一致: 第一次 %+v, 第二次 %+v", emotion, first, second)
		}
	}
}
