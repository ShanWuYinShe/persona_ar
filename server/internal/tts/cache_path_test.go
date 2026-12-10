package tts

import (
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
)

// newCachePathTestSynthesizer 构造仅用于路径计算的合成器：CachePath 只算路径不写磁盘，
// CacheDir 只作为路径前缀（t.TempDir 保证不与真实缓存目录混淆）。
func newCachePathTestSynthesizer(t *testing.T, opts Options) (*Synthesizer, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "tts_cache")
	opts.CacheDir = root
	return New(opts), root
}

func newEdgeCacheTestSynthesizer(t *testing.T) (*Synthesizer, string) {
	t.Helper()
	return newCachePathTestSynthesizer(t, Options{
		Enabled:    true,
		Voice:      "zh-CN-XiaoyiNeural",
		Provider:   "edge",
		EdgeFormat: "mp3-hq",
	})
}

// TestCachePathDeterministicAndStructure 锁定路径结构：
// <CacheDir>/v2/<provider>/<format>/<sha256>.mp3（synthesizer.go:255-258,285-293）。
// 同输入两次调用必须完全一致；文件名应为 64 位十六进制 sha256 加 .mp3 后缀。
func TestCachePathDeterministicAndStructure(t *testing.T) {
	s, root := newEdgeCacheTestSynthesizer(t)
	first := s.CachePath("你好世界", "voice-a", model.EmotionJoy, 50)
	second := s.CachePath("你好世界", "voice-a", model.EmotionJoy, 50)
	if first == "" {
		t.Fatalf("非空文本的缓存路径不应为空串")
	}
	if first != second {
		t.Fatalf("同输入两次 CachePath 不一致: 第一次 %q, 第二次 %q", first, second)
	}
	wantDir := filepath.Join(root, CacheVersion, "edge", "mp3-hq")
	if dir := filepath.Dir(first); dir != wantDir {
		t.Fatalf("缓存目录层级不符: 期望 %q, 实际 %q（完整路径 %q）", wantDir, dir, first)
	}
	if !strings.Contains(first, filepath.Join(CacheVersion, "edge", "mp3-hq")) {
		t.Fatalf("路径 %q 应包含版本/provider/format 层级 %q", first, filepath.Join(CacheVersion, "edge", "mp3-hq"))
	}
	base := filepath.Base(first)
	if !strings.HasSuffix(base, ".mp3") {
		t.Fatalf("缓存文件名 %q 应以 .mp3 结尾", base)
	}
	hexPart := strings.TrimSuffix(base, ".mp3")
	decoded, err := hex.DecodeString(hexPart)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("缓存文件名 %q 去掉 .mp3 后应为 64 位十六进制 sha256, 解码长度=%d err=%v", base, len(decoded), err)
	}
}

// TestCachePathDistinguishesKeyInputs 缓存键必须区分文本/音色/情绪/好感度档位：
// 任一维度变化都应得到不同文件，避免串音（key = sha256(voice|emotion|rate|pitch|volume|text)，
// 见 synthesizer.go:280-288）。注意好感度按 30/70/100 分档（见 TestCachePathAffinityTiers），
// 故此处用跨档的好感度变化（0 → 100）断言不同。
func TestCachePathDistinguishesKeyInputs(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	base := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, 0)
	if base == "" {
		t.Fatalf("基准路径不应为空串")
	}
	variants := map[string]string{
		"文本变化":  s.CachePath("你好朋友", "voice-a", model.EmotionNeutral, 0),
		"音色变化":  s.CachePath("你好世界", "voice-b", model.EmotionNeutral, 0),
		"情绪变化":  s.CachePath("你好世界", "voice-a", model.EmotionJoy, 0),
		"好感度跨档": s.CachePath("你好世界", "voice-a", model.EmotionNeutral, 100),
	}
	for name, got := range variants {
		if got == "" {
			t.Errorf("%s: 路径不应为空串", name)
			continue
		}
		if got == base {
			t.Errorf("%s: 路径应与基准 %q 不同, 实际同为 %q", name, base, got)
		}
	}

	// 输出格式不同时文件内容跟随目录层级隔离，完整路径必须不同（文件名哈希本身不含 format）。
	sMP3, _ := newCachePathTestSynthesizer(t, Options{Enabled: true, Voice: "voice-a", Provider: "edge", EdgeFormat: "mp3"})
	gotMP3 := sMP3.CachePath("你好世界", "voice-a", model.EmotionNeutral, 0)
	if filepath.Dir(gotMP3) == filepath.Dir(base) {
		t.Errorf("格式 mp3 与 mp3-hq 目录不应相同: 基准目录 %q, 实际 %q", filepath.Dir(base), filepath.Dir(gotMP3))
	}
	if gotMP3 == base {
		t.Errorf("格式变化后完整路径应不同, 实际同为 %q", gotMP3)
	}
}

// TestCachePathAffinityTiers 好感度在同档内共享缓存、跨档才分开：
// affinityProsody 按 <30 / 30-69 / 70-99 / >=100 分档且同档韵律完全相同（prosody.go:59-61），
// 注释明确写了这是为了避免缓存 key 因好感度连续变化而碎片化。因此不能断言「好感度任意变化路径都不同」，
// 应断言同档相同、跨档不同；负值属 0 档、100 以上属最高档。
func TestCachePathAffinityTiers(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	sameTier := [][2]int{{0, 29}, {30, 69}, {70, 99}, {100, 1000}, {-50, 0}}
	for _, pair := range sameTier {
		first := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, pair[0])
		second := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, pair[1])
		if first != second {
			t.Errorf("好感度 %d 与 %d 同档应共享缓存路径, 实际 %q != %q", pair[0], pair[1], first, second)
		}
	}
	crossTier := [][2]int{{29, 30}, {69, 70}, {99, 100}, {0, 100}}
	for _, pair := range crossTier {
		first := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, pair[0])
		second := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, pair[1])
		if first == second {
			t.Errorf("好感度 %d 与 %d 跨档应得到不同缓存路径, 实际同为 %q", pair[0], pair[1], first)
		}
	}
}

// TestCachePathUsesCleanedText key 使用清洗后的文本（synthesizer.go:262-272）：
// 仅空白/emoji/舞台说明/markdown 等会被 CleanText 抹平的差异，应得到相同路径。
func TestCachePathUsesCleanedText(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	pairs := []struct{ name, first, second string }{
		{name: "仅首尾与内部空白差异", first: "你好 世界", second: "  你好   世界  "},
		{name: "仅尾部 emoji 差异", first: "你好", second: "你好😊✨"},
		{name: "仅舞台说明差异", first: "你好朋友", second: "你好（小声）朋友"},
		{name: "仅 markdown 装饰差异", first: "你好世界", second: "**你好**世界"},
	}
	for _, pair := range pairs {
		firstPath := s.CachePath(pair.first, "voice-a", model.EmotionNeutral, 0)
		secondPath := s.CachePath(pair.second, "voice-a", model.EmotionNeutral, 0)
		if firstPath == "" || secondPath == "" {
			t.Errorf("%s: 路径不应为空串, 实际 first=%q second=%q", pair.name, firstPath, secondPath)
			continue
		}
		if firstPath != secondPath {
			t.Errorf("%s: 文本 %q 与 %q 清洗后相同, 路径应一致, 实际 %q != %q", pair.name, pair.first, pair.second, firstPath, secondPath)
		}
	}
}

// TestCachePathEmptyAfterCleanReturnsEmpty 清洗后为空的文本返回空路径（synthesizer.go:263-266），
// 与 Synthesize 跳过合成的口径一致。
func TestCachePathEmptyAfterCleanReturnsEmpty(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	for _, text := range []string{"", "   ", "！！！", "😊✨", "（小声）"} {
		if got := s.CachePath(text, "voice-a", model.EmotionNeutral, 0); got != "" {
			t.Errorf("文本 %q 清洗后为空, 期望空路径, 实际 %q", text, got)
		}
	}
}

// TestCachePathAllEmotionsDistinct 同文本/音色/好感度下，9 种已知情绪两两路径不同：
// 即使两种情绪韵律相同，key 中也含情绪字符串本身（synthesizer.go:287-288）。
func TestCachePathAllEmotionsDistinct(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	seen := make(map[string]model.EmotionType, len(allEmotionTypesForTest))
	for _, emotion := range allEmotionTypesForTest {
		path := s.CachePath("你好世界", "voice-a", emotion, 0)
		if path == "" {
			t.Fatalf("情绪 %s 的路径不应为空串", emotion)
		}
		if prev, ok := seen[path]; ok {
			t.Errorf("情绪 %s 与 %s 路径碰撞: 同为 %q", emotion, prev, path)
		}
		seen[path] = emotion
	}
}

// TestGetCachePathMatchesNeutralZeroAffinity GetCachePath 是固定 NEUTRAL+好感度 0 的简化入口
// （synthesizer.go:275-278），应与 CachePath(text, voice, NEUTRAL, 0) 完全一致，
// 包括空文本时同为空串。
func TestGetCachePathMatchesNeutralZeroAffinity(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	got := s.GetCachePath("你好世界", "voice-a")
	want := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, 0)
	if got != want {
		t.Fatalf("GetCachePath 应等于 CachePath(NEUTRAL, 0): 期望 %q, 实际 %q", want, got)
	}
	if emptyGot, emptyWant := s.GetCachePath("", "voice-a"), s.CachePath("", "voice-a", model.EmotionNeutral, 0); emptyGot != emptyWant {
		t.Fatalf("空文本时 GetCachePath 应等于 CachePath(NEUTRAL, 0): 期望 %q, 实际 %q", emptyWant, emptyGot)
	}
}

// TestCachePathVoiceFallbackAndTrim voice 为空时回退合成器默认音色、非空时 TrimSpace 后入键
// （synthesizer.go:267-270）。
func TestCachePathVoiceFallbackAndTrim(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	defaultPath := s.CachePath("你好世界", "zh-CN-XiaoyiNeural", model.EmotionNeutral, 0)
	if got := s.CachePath("你好世界", "", model.EmotionNeutral, 0); got != defaultPath {
		t.Errorf("空 voice 应回退默认音色路径 %q, 实际 %q", defaultPath, got)
	}
	if got := s.CachePath("你好世界", "  zh-CN-XiaoyiNeural  ", model.EmotionNeutral, 0); got != defaultPath {
		t.Errorf("带空白的 voice 应裁剪后等同默认音色路径 %q, 实际 %q", defaultPath, got)
	}
}

// TestCachePathUnknownEmotionNormalizedToNeutral 未知/空情绪入键前归一为 NEUTRAL：
// 其韵律本就回退 NEUTRAL（cachePath 与 ProsodyFor 共用 normalizeEmotion 的同一份枚举），
// 故同文本/音色/好感度下未知情绪必须与 NEUTRAL 得到同一缓存路径，不再各存一份内容相同的音频
// （旧行为：哈希原始情绪串、路径不同，见 PR #101 遗留 2）。
func TestCachePathUnknownEmotionNormalizedToNeutral(t *testing.T) {
	s, _ := newEdgeCacheTestSynthesizer(t)
	if ProsodyFor(model.EmotionType("UNKNOWN"), 0) != ProsodyFor(model.EmotionNeutral, 0) {
		t.Fatalf("前置条件不成立: 未知情绪韵律应回退 NEUTRAL, 实际 %+v", ProsodyFor(model.EmotionType("UNKNOWN"), 0))
	}
	for _, emotion := range []model.EmotionType{model.EmotionType("UNKNOWN"), model.EmotionType("")} {
		for _, affinity := range []int{0, 30, 100} {
			neutral := s.CachePath("你好世界", "voice-a", model.EmotionNeutral, affinity)
			unknown := s.CachePath("你好世界", "voice-a", emotion, affinity)
			if unknown == "" || neutral == "" {
				t.Fatalf("情绪 %q 好感度 %d: 路径不应为空串, 未知=%q NEUTRAL=%q", emotion, affinity, unknown, neutral)
			}
			if unknown != neutral {
				t.Errorf("情绪 %q 好感度 %d: 应与 NEUTRAL 同路径, 未知=%q NEUTRAL=%q", emotion, affinity, unknown, neutral)
			}
		}
	}
}

// TestCachePathOpenAIIdentityInKey OpenAI 兼容模式下 key 额外含 BaseURL/Model/Voice
// （synthesizer.go:289-291），切换模型后不能复用旧音频。APIKey 仅填测试占位以触发 openai
// 分支（未配置时会回退 edge）；本测试不做任何合成调用，不联网。
func TestCachePathOpenAIIdentityInKey(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tts_cache")
	newOpenAI := func(modelName, openAIVoice string) *Synthesizer {
		return New(Options{
			Enabled:  true,
			Voice:    "voice-a",
			Provider: "openai",
			CacheDir: root,
			OpenAI: OpenAICompatibleConfig{
				BaseURL: "https://example.invalid/v1",
				APIKey:  "test-placeholder-key",
				Model:   modelName,
				Voice:   openAIVoice,
			},
		})
	}
	sA := newOpenAI("model-a", "voice-a")
	if sA.Provider() != "openai" {
		t.Fatalf("前置条件不成立: 配置完整时 Provider 应为 openai, 实际 %q", sA.Provider())
	}
	base := sA.CachePath("你好世界", "voice-a", model.EmotionNeutral, 0)
	if !strings.Contains(base, filepath.Join(CacheVersion, "openai")) {
		t.Fatalf("openai 路径 %q 应包含 provider 层级", base)
	}
	if other := newOpenAI("model-b", "voice-a").CachePath("你好世界", "voice-a", model.EmotionNeutral, 0); other == base {
		t.Errorf("OpenAI 模型变化后路径应不同, 实际同为 %q", other)
	}
	if other := newOpenAI("model-a", "voice-b").CachePath("你好世界", "voice-a", model.EmotionNeutral, 0); other == base {
		t.Errorf("OpenAI 音色变化后路径应不同, 实际同为 %q", other)
	}
	if other := newOpenAI("model-a", "voice-a").CachePath("你好世界", "voice-a", model.EmotionNeutral, 0); other != base {
		t.Errorf("OpenAI 身份完全相同应得到相同路径 %q, 实际 %q", base, other)
	}
}
