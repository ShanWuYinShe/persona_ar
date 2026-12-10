package persona

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
)

// newTestMemoryManager 在 t.TempDir() 下新建一个干净的 MemoryManager，
// 避免污染 DefaultMemoryManager 的真实存储文件。
func newTestMemoryManager(t *testing.T) (*MemoryManager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "memories.json")
	return NewMemoryManager(path), path
}

func memoryContents(items []model.MemoryItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Content)
	}
	return out
}

func containsContent(contents []string, want string) bool {
	for _, c := range contents {
		if c == want {
			return true
		}
	}
	return false
}

// TestMemoryManager_AddGetDelete 覆盖基础增删查：字段一致、按角色过滤、
// 删除后不可见、删除不存在的 ID/用户返回 false。
func TestMemoryManager_AddGetDelete(t *testing.T) {
	mgr, path := newTestMemoryManager(t)

	if got := mgr.GetStoragePath(); got != path {
		t.Fatalf("GetStoragePath() = %q, 期望 %q", got, path)
	}
	// 全新用户没有任何记忆（默认记忆只属于 user_default）。
	if got := mgr.GetMemories("u1", "hoshino", 0); len(got) != 0 {
		t.Fatalf("新建管理器后 GetMemories(u1) 应为空, 实际 %d 条: %v", len(got), memoryContents(got))
	}

	item := mgr.AddMemory("u1", "hoshino", "指挥官喜欢吃草莓蛋糕", MemoryCategoryUserFact, 3)
	if item.ID == "" {
		t.Fatalf("AddMemory 返回的 ID 不应为空")
	}
	if item.UserID != "u1" || item.PersonaID != "hoshino" || item.Category != MemoryCategoryUserFact || item.Content != "指挥官喜欢吃草莓蛋糕" || item.Importance != 3 {
		t.Fatalf("AddMemory 返回字段与入参不一致: %+v", item)
	}

	other := mgr.AddMemory("u1", "other-persona", "另一角色的记忆", MemoryCategorySharedMoment, 5)

	// 按 personaID 过滤：hoshino 只能取到自己的条目。
	hoshino := mgr.GetMemories("u1", "hoshino", 0)
	if len(hoshino) != 1 || hoshino[0].ID != item.ID || hoshino[0].Content != item.Content || hoshino[0].Category != item.Category || hoshino[0].Importance != item.Importance {
		t.Fatalf("GetMemories(hoshino) = %+v, 期望仅含刚写入的条目 %+v", hoshino, item)
	}

	// personaID 传空时取该用户全部角色的记忆。
	if all := mgr.GetMemories("u1", "", 0); len(all) != 2 {
		t.Fatalf("GetMemories(personaID=\"\") 应为 2 条, 实际 %d 条", len(all))
	}

	// 删除已存在条目返回 true 且之后取不到。
	if !mgr.DeleteMemory("u1", item.ID) {
		t.Fatalf("DeleteMemory(已存在 ID) 应返回 true")
	}
	if got := mgr.GetMemories("u1", "hoshino", 0); len(got) != 0 {
		t.Fatalf("删除后 GetMemories(hoshino) 应为空, 实际 %v", memoryContents(got))
	}
	// 再次删除同一 ID、删除不存在用户/ID 均返回 false。
	if mgr.DeleteMemory("u1", item.ID) {
		t.Fatalf("重复 DeleteMemory(同一 ID) 应返回 false")
	}
	if mgr.DeleteMemory("no-such-user", other.ID) {
		t.Fatalf("DeleteMemory(不存在的用户) 应返回 false")
	}
	if mgr.DeleteMemory("u1", "mem_nonexistent") {
		t.Fatalf("DeleteMemory(不存在的 ID) 应返回 false")
	}
}

// TestMemoryManager_GetMemories_SortAndLimit 覆盖 GetMemories 的排序
// （importance 降序）与 limit 截断。用互不相同的 importance 保证确定性，
// 不依赖同一秒内 timestamp 相同情况下的次序。
func TestMemoryManager_GetMemories_SortAndLimit(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	mgr.AddMemory("u1", "hoshino", "低重要记忆", MemoryCategoryUserFact, 1)
	mgr.AddMemory("u1", "hoshino", "高重要记忆", MemoryCategoryUserFact, 5)
	mgr.AddMemory("u1", "hoshino", "中重要记忆", MemoryCategoryUserFact, 3)

	all := mgr.GetMemories("u1", "hoshino", 0)
	wantOrder := []string{"高重要记忆", "中重要记忆", "低重要记忆"}
	if got := memoryContents(all); fmt.Sprint(got) != fmt.Sprint(wantOrder) {
		t.Fatalf("GetMemories 应按 importance 降序 %v, 实际 %v", wantOrder, got)
	}

	limited := mgr.GetMemories("u1", "hoshino", 2)
	if got := memoryContents(limited); fmt.Sprint(got) != fmt.Sprint(wantOrder[:2]) {
		t.Fatalf("GetMemories(limit=2) 应为 %v, 实际 %v", wantOrder[:2], got)
	}

	// limit<=0 表示不限条数（实现只在 limit>0 时截断）。
	if got := mgr.GetMemories("u1", "hoshino", -1); len(got) != 3 {
		t.Fatalf("GetMemories(limit=-1) 应返回全部 3 条, 实际 %d 条", len(got))
	}
}

// TestMemoryManager_AddMemory_Deduplication_SameContent 覆盖同内容去重语义：
// 相同 UserID+PersonaID+Category+Content 连写多次只保留 1 条、原 ID 不变、
// importance 取较大值，且 GetMemories / RecallRelevantMemories 不出现重复句子。
// 不断言 Timestamp 严格变大（同秒内会 flaky），只断言不早于首次写入。
func TestMemoryManager_AddMemory_Deduplication_SameContent(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	first := mgr.AddMemory("u1", "hoshino", "重复写入的内容", MemoryCategoryUserFact, 3)
	second := mgr.AddMemory("u1", "hoshino", "重复写入的内容", MemoryCategoryUserFact, 5)

	if second.ID != first.ID {
		t.Fatalf("同内容去重后应保留原 ID %q, 实际返回 %q", first.ID, second.ID)
	}
	if second.Importance != 5 {
		t.Fatalf("去重后 importance 应取较大值 5, 实际 %d", second.Importance)
	}
	if second.Timestamp < first.Timestamp {
		t.Fatalf("去重后 Timestamp 应刷新为不早于首次写入, first=%v second=%v", first.Timestamp, second.Timestamp)
	}
	got := mgr.GetMemories("u1", "hoshino", 0)
	if len(got) != 1 {
		t.Fatalf("同内容写入 2 次后应为 1 条, 实际 %d 条: %v", len(got), memoryContents(got))
	}
	if got[0].ID != first.ID || got[0].Importance != 5 {
		t.Fatalf("落库条目应保留原 ID 且 importance 为较大值, 实际 %+v", got[0])
	}

	// 再以更低 importance 重写：仍为 1 条，importance 不下降。
	third := mgr.AddMemory("u1", "hoshino", "重复写入的内容", MemoryCategoryUserFact, 2)
	if third.ID != first.ID || third.Importance != 5 {
		t.Fatalf("低 importance 重写应保留原条目且 importance 仍为 5, 实际 %+v", third)
	}
	if got := mgr.GetMemories("u1", "hoshino", 0); len(got) != 1 {
		t.Fatalf("低 importance 重写后仍应为 1 条, 实际 %d 条: %v", len(got), memoryContents(got))
	}

	// 召回也不应出现重复句子。
	recalled := mgr.RecallRelevantMemories("u1", "hoshino", "重复写入的内容", 0)
	count := 0
	for _, c := range memoryContents(recalled) {
		if c == "重复写入的内容" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("RecallRelevantMemories 中目标内容应只出现 1 次, 实际 %d 次: %v", count, memoryContents(recalled))
	}
}

// TestMemoryManager_AddMemory_Deduplication_DifferentCategory 覆盖：
// 内容与 PersonaID 相同但 Category 不同视为不同记忆，不合并（应为 2 条）。
func TestMemoryManager_AddMemory_Deduplication_DifferentCategory(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	mgr.AddMemory("u1", "hoshino", "相同的内容不同的分类", MemoryCategoryUserFact, 3)
	mgr.AddMemory("u1", "hoshino", "相同的内容不同的分类", MemoryCategoryEmotionalPromise, 3)

	got := mgr.GetMemories("u1", "hoshino", 0)
	if len(got) != 2 {
		t.Fatalf("不同 Category 的相同内容应保留 2 条, 实际 %d 条: %v", len(got), memoryContents(got))
	}
}

// TestMemoryManager_AddMemory_Deduplication_DifferentPersona 覆盖：
// 同 userID、内容与 Category 相同但 PersonaID 不同视为不同记忆，不合并（应为 2 条）。
func TestMemoryManager_AddMemory_Deduplication_DifferentPersona(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	mgr.AddMemory("u1", "hoshino", "相同的内容不同的角色", MemoryCategoryUserFact, 3)
	mgr.AddMemory("u1", "other-persona", "相同的内容不同的角色", MemoryCategoryUserFact, 3)

	got := mgr.GetMemories("u1", "", 0)
	if len(got) != 2 {
		t.Fatalf("不同 PersonaID 的相同内容应保留 2 条, 实际 %d 条: %v", len(got), memoryContents(got))
	}
}

// TestMemoryManager_ExtractPreferenceFromDialogue_Deduplication 为集成型用例：
// 同一句偏好连续抽取 3 次，规范化文本完全相同，记忆里只应有 1 条。
// 注：抽取正则要求捕获组至少 2 字（[\p{Han}\w]{2,15}），单字「猫」不匹配，
// 故用同义的「我喜欢猫咪」→「指挥官喜欢：猫咪。」验证同一去重路径。
func TestMemoryManager_ExtractPreferenceFromDialogue_Deduplication(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	var firstID string
	for i := 0; i < 3; i++ {
		item := mgr.ExtractPreferenceFromDialogue("u1", "hoshino", "我喜欢猫咪")
		if item == nil {
			t.Fatalf("第 %d 次抽取「我喜欢猫咪」不应返回 nil", i+1)
		}
		if item.Content != "指挥官喜欢：猫咪。" {
			t.Fatalf("抽取内容应为规范化文本「指挥官喜欢：猫咪。」, 实际 %q", item.Content)
		}
		if i == 0 {
			firstID = item.ID
		} else if item.ID != firstID {
			t.Fatalf("重复抽取应返回原条目 ID %q, 第 %d 次实际 %q", firstID, i+1, item.ID)
		}
	}
	got := mgr.GetMemories("u1", "hoshino", 0)
	if len(got) != 1 {
		t.Fatalf("同一句偏好抽取 3 次后应只保留 1 条, 实际 %d 条: %v", len(got), memoryContents(got))
	}
	if got[0].Content != "指挥官喜欢：猫咪。" {
		t.Fatalf("落库内容应为「指挥官喜欢：猫咪。」, 实际 %q", got[0].Content)
	}
}

// TestMemoryManager_AddMemory_NoLimitEviction_CurrentBehavior 记录当前实现：
// AddMemory 没有每用户条数上限、也没有淘汰策略，写入多少保留多少。
// 这是已知遗留（见 PR 正文）；上限/淘汰若后续实现，本用例会失败以提示补断言。
func TestMemoryManager_AddMemory_NoLimitEviction_CurrentBehavior(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	const total = 120
	for i := 0; i < total; i++ {
		mgr.AddMemory("u1", "hoshino", fmt.Sprintf("批量记忆条目%d", i), MemoryCategoryUserFact, i%6)
	}

	got := mgr.GetMemories("u1", "hoshino", 0)
	if len(got) != total {
		t.Fatalf("当前实现无上限/不淘汰: 期望保留全部 %d 条, 实际 %d 条", total, len(got))
	}
	if contents := memoryContents(got); !containsContent(contents, "批量记忆条目0") || !containsContent(contents, fmt.Sprintf("批量记忆条目%d", total-1)) {
		t.Fatalf("首尾条目都不应被淘汰, 首条存在=%v 末条存在=%v", containsContent(contents, "批量记忆条目0"), containsContent(contents, fmt.Sprintf("批量记忆条目%d", total-1)))
	}
}

// seedRecallMemories 写入三条主题互不重叠的记忆，故意让强相关条目重要性最低，
// 用以证明召回中相关性（2-gram 重叠*10）能压过重要性差距。
func seedRecallMemories(t *testing.T, mgr *MemoryManager) {
	t.Helper()
	mgr.AddMemory("u1", "hoshino", "指挥官喜欢吃草莓蛋糕", MemoryCategoryUserFact, 1)
	mgr.AddMemory("u1", "hoshino", "指挥官正在上海出差", MemoryCategoryUserFact, 5)
	mgr.AddMemory("u1", "hoshino", "指挥官周末喜欢打篮球", MemoryCategorySharedMoment, 4)
}

func TestMemoryManager_RecallRelevantMemories_RelatedFirst(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	seedRecallMemories(t, mgr)

	recalled := mgr.RecallRelevantMemories("u1", "hoshino", "草莓蛋糕真好吃啊", 0)
	if len(recalled) != 3 {
		t.Fatalf("RecallRelevantMemories 应返回全部 3 条排序结果, 实际 %d 条", len(recalled))
	}
	if recalled[0].Content != "指挥官喜欢吃草莓蛋糕" {
		t.Fatalf("强相关条目应排第一, 实际第一条为 %q (全部: %v)", recalled[0].Content, memoryContents(recalled))
	}

	// limit 截断只保留排序最靠前者。
	top1 := mgr.RecallRelevantMemories("u1", "hoshino", "草莓蛋糕真好吃啊", 1)
	if len(top1) != 1 || top1[0].Content != "指挥官喜欢吃草莓蛋糕" {
		t.Fatalf("RecallRelevantMemories(limit=1) 应仅为草莓蛋糕条目, 实际 %+v", top1)
	}
}

// TestMemoryManager_RecallRelevantMemories_UnrelatedFallsBackToImportance 记录当前实现：
// 与任意记忆都无 2-gram 重叠时不做过滤（不返回空），而是按 importance 降序返回全部。
func TestMemoryManager_RecallRelevantMemories_UnrelatedFallsBackToImportance(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	seedRecallMemories(t, mgr)

	recalled := mgr.RecallRelevantMemories("u1", "hoshino", "今天月亮真圆啊", 0)
	if len(recalled) != 3 {
		t.Fatalf("无关消息下当前实现不滤除任何条目, 期望 3 条, 实际 %d 条", len(recalled))
	}
	// 无重叠时分数即 importance：上海出差(5) > 篮球(4) > 草莓蛋糕(1)。
	wantOrder := []string{"指挥官正在上海出差", "指挥官周末喜欢打篮球", "指挥官喜欢吃草莓蛋糕"}
	if got := memoryContents(recalled); fmt.Sprint(got) != fmt.Sprint(wantOrder) {
		t.Fatalf("无关消息应回退到 importance 降序 %v, 实际 %v", wantOrder, got)
	}
}

func TestMemoryManager_RecallRelevantMemories_EmptyMessageAndEmptyStore(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)

	if got := mgr.RecallRelevantMemories("u1", "hoshino", "任意消息", 0); len(got) != 0 {
		t.Fatalf("无任何记忆时召回应为空, 实际 %v", memoryContents(got))
	}

	seedRecallMemories(t, mgr)
	// 空消息走 GetMemories 的 importance 降序回退，并受 limit 截断。
	recalled := mgr.RecallRelevantMemories("u1", "hoshino", "", 2)
	wantOrder := []string{"指挥官正在上海出差", "指挥官周末喜欢打篮球"}
	if got := memoryContents(recalled); fmt.Sprint(got) != fmt.Sprint(wantOrder) {
		t.Fatalf("空消息召回(limit=2) 应为 %v, 实际 %v", wantOrder, got)
	}
}

// TestMemoryManager_ExtractPreferenceFromDialogue 覆盖实现支持的三种句式
// （喜欢/称呼/约定）及不支持的情况：无偏好句与「我讨厌…」均返回 nil。
// 「讨厌」句式当前未被正则覆盖，是已知遗留（见 PR 正文），此处锁定当前行为。
func TestMemoryManager_ExtractPreferenceFromDialogue(t *testing.T) {
	tests := []struct {
		name       string
		message    string
		wantNil    bool
		wantSub    string // 抽取内容应包含的子串（捕获组）
		category   string
		importance int
	}{
		{
			name: "喜欢", message: "我很喜欢草莓蛋糕", wantSub: "草莓蛋糕",
			category: MemoryCategoryUserFact, importance: 4,
		},
		{
			name: "最喜欢", message: "我最喜欢打篮球", wantSub: "打篮球",
			category: MemoryCategoryUserFact, importance: 4,
		},
		{
			name: "称呼", message: "叫我小星星", wantSub: "小星星",
			category: MemoryCategoryUserFact, importance: 5,
		},
		{
			name: "约定", message: "记住每天晚上要一起看星星", wantSub: "每天晚上要一起看星星",
			category: MemoryCategoryEmotionalPromise, importance: 5,
		},
		{
			name: "讨厌句式当前不支持", message: "我讨厌香菜", wantNil: true,
		},
		{
			name: "无偏好", message: "今天天气怎么样", wantNil: true,
		},
		{
			name: "空消息", message: "", wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, _ := newTestMemoryManager(t)
			item := mgr.ExtractPreferenceFromDialogue("u1", "hoshino", tt.message)

			if tt.wantNil {
				if item != nil {
					t.Fatalf("消息 %q 期望返回 nil, 实际抽取到 %+v", tt.message, item)
				}
				if got := mgr.GetMemories("u1", "hoshino", 0); len(got) != 0 {
					t.Fatalf("返回 nil 时不应落库任何记忆, 实际 %v", memoryContents(got))
				}
				return
			}

			if item == nil {
				t.Fatalf("消息 %q 期望抽取到偏好, 实际返回 nil", tt.message)
			}
			if item.Category != tt.category || item.Importance != tt.importance {
				t.Fatalf("消息 %q 抽取 category/importance = %s/%d, 期望 %s/%d", tt.message, item.Category, item.Importance, tt.category, tt.importance)
			}
			if !strings.Contains(item.Content, tt.wantSub) {
				t.Fatalf("消息 %q 抽取内容 %q 应包含捕获组 %q", tt.message, item.Content, tt.wantSub)
			}
			// 抽取结果应同时落库，可被 GetMemories 取到。
			got := mgr.GetMemories("u1", "hoshino", 0)
			if len(got) != 1 || got[0].ID != item.ID {
				t.Fatalf("抽取结果应落库 1 条且 ID 一致, 实际 %+v", got)
			}
		})
	}
}

// TestMemoryManager_Persistence 覆盖持久化：同一 storagePath 新建管理器
// 仍能读回此前写入（及删除后状态、落盘文件存在）。
func TestMemoryManager_Persistence(t *testing.T) {
	mgr, path := newTestMemoryManager(t)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("NewMemoryManager 应已在 storagePath 落盘文件, stat 错误: %v", err)
	}

	kept := mgr.AddMemory("u1", "hoshino", "要保留的记忆", MemoryCategoryUserFact, 4)
	dropped := mgr.AddMemory("u1", "hoshino", "要删除的记忆", MemoryCategorySharedMoment, 2)
	if !mgr.DeleteMemory("u1", dropped.ID) {
		t.Fatalf("删除待删条目应成功")
	}

	reopened := NewMemoryManager(path)
	got := reopened.GetMemories("u1", "hoshino", 0)
	if len(got) != 1 || got[0].ID != kept.ID || got[0].Content != kept.Content || got[0].Category != kept.Category || got[0].Importance != kept.Importance {
		t.Fatalf("重开管理器后应仅剩保留条目 %+v, 实际 %+v", kept, got)
	}
}

// TestMemoryManager_ContextPromptFragment 覆盖上下文片段：无记忆返回空串，
// 有记忆时包含记忆内容；内部走召回，至多拼接 4 条（按重要性优先）。
func TestMemoryManager_ContextPromptFragment(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)

	if frag := mgr.GetContextPromptFragment("u1", "hoshino"); frag != "" {
		t.Fatalf("无记忆时 GetContextPromptFragment 应为空串, 实际 %q", frag)
	}
	if frag := mgr.GetContextPromptFragmentWithRecall("u1", "hoshino", "草莓蛋糕"); frag != "" {
		t.Fatalf("无记忆时 GetContextPromptFragmentWithRecall 应为空串, 实际 %q", frag)
	}

	mgr.AddMemory("u1", "hoshino", "指挥官喜欢吃草莓蛋糕", MemoryCategoryUserFact, 3)
	if frag := mgr.GetContextPromptFragment("u1", "hoshino"); !strings.Contains(frag, "指挥官喜欢吃草莓蛋糕") {
		t.Fatalf("片段应包含记忆内容, 实际 %q", frag)
	}

	// 召回版：按当前消息相关性拼装时也应包含强相关条目。
	mgr.AddMemory("u1", "hoshino", "指挥官正在上海出差", MemoryCategoryUserFact, 5)
	frag := mgr.GetContextPromptFragmentWithRecall("u1", "hoshino", "草莓蛋糕真好吃啊")
	if !strings.Contains(frag, "指挥官喜欢吃草莓蛋糕") {
		t.Fatalf("带召回的片段应包含强相关内容, 实际 %q", frag)
	}
}

func TestMemoryManager_ContextPromptFragment_LimitFour(t *testing.T) {
	mgr, _ := newTestMemoryManager(t)
	for i := 1; i <= 6; i++ {
		mgr.AddMemory("u1", "hoshino", fmt.Sprintf("unique-memory-%d", i), MemoryCategoryUserFact, i)
	}

	frag := mgr.GetContextPromptFragment("u1", "hoshino")
	for _, must := range []string{"unique-memory-6", "unique-memory-5", "unique-memory-4", "unique-memory-3"} {
		if !strings.Contains(frag, must) {
			t.Fatalf("片段至多 4 条且应含重要性最高的 %s, 实际 %q", must, frag)
		}
	}
	for _, mustNot := range []string{"unique-memory-2", "unique-memory-1"} {
		if strings.Contains(frag, mustNot) {
			t.Fatalf("片段不应包含重要性最低的 %s, 实际 %q", mustNot, frag)
		}
	}
}

// TestSortMemoriesByPriority_Deterministic 直测三键排序：
// importance 降序 → timestamp 降序 → ID 升序，并验证确定性——
// 同一批条目以任意输入顺序多次调用，结果序列完全一致。
// 覆盖同分同秒（importance/timestamp 相同、仅 ID 不同）场景，
// 这正是同一秒内多次写入时的常见形态。
func TestSortMemoriesByPriority_Deterministic(t *testing.T) {
	// 输入故意乱序：mem_e/mem_d 为低分同秒组，mem_a/mem_c 为高分同秒组，
	// mem_b 高分但 timestamp 更旧，应排在同秒组之后。
	base := []model.MemoryItem{
		{ID: "mem_e", Importance: 3, Timestamp: 999, Content: "e"},
		{ID: "mem_b", Importance: 5, Timestamp: 200, Content: "b"},
		{ID: "mem_c", Importance: 5, Timestamp: 300, Content: "c"},
		{ID: "mem_d", Importance: 3, Timestamp: 999, Content: "d"},
		{ID: "mem_a", Importance: 5, Timestamp: 300, Content: "a"},
	}
	wantIDs := []string{"mem_a", "mem_c", "mem_b", "mem_d", "mem_e"}

	idsOf := func(items []model.MemoryItem) []string {
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it.ID)
		}
		return out
	}
	copyOf := func(items []model.MemoryItem) []model.MemoryItem {
		out := make([]model.MemoryItem, len(items))
		copy(out, items)
		return out
	}

	// 基线：逐项断言全序结果。
	sorted := copyOf(base)
	sortMemoriesByPriority(sorted)
	if got := idsOf(sorted); fmt.Sprint(got) != fmt.Sprint(wantIDs) {
		t.Fatalf("三键排序结果应为 %v, 实际 %v", wantIDs, got)
	}
	// 相邻元素逐对复核三键次序（双保险，避免仅靠期望序列掩盖比较器写反）。
	for i := 0; i+1 < len(sorted); i++ {
		a, b := sorted[i], sorted[i+1]
		ordered := a.Importance > b.Importance ||
			(a.Importance == b.Importance && a.Timestamp > b.Timestamp) ||
			(a.Importance == b.Importance && a.Timestamp == b.Timestamp && a.ID < b.ID)
		if !ordered {
			t.Fatalf("相邻元素违反三键次序: [%d]=%+v 不应排在 [%d]=%+v 之前", i, a, i+1, b)
		}
	}

	// 确定性：反转、旋转等固定打乱 + 固定种子洗牌多次，结果必须完全一致。
	permutations := [][]model.MemoryItem{
		{base[4], base[3], base[2], base[1], base[0]}, // 反转
		{base[2], base[3], base[4], base[0], base[1]}, // 左旋 2
		{base[1], base[0], base[4], base[3], base[2]}, // 两两交换
	}
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 50; i++ {
		shuffled := copyOf(base)
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		permutations = append(permutations, shuffled)
	}
	for idx, perm := range permutations {
		got := copyOf(perm)
		sortMemoriesByPriority(got)
		if ids := idsOf(got); fmt.Sprint(ids) != fmt.Sprint(wantIDs) {
			t.Fatalf("第 %d 次打乱输入 (输入 %v) 排序结果应为 %v, 实际 %v", idx, idsOf(perm), wantIDs, ids)
		}
	}
}

// TestMemoryManager_PersistFailureDoesNotPanic 覆盖落盘失败分支：
// storagePath 的父目录位置被普通文件占用时，os.MkdirAll 必然失败，
// saveToDiskUnsafe 所有失败分支均为静默返回（不 panic、不打日志），
// 内存态仍完整可用。构造阶段 loadOrInit 同样走该失败路径，一并断言。
func TestMemoryManager_PersistFailureDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "data")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatalf("占位文件写入失败: %v", err)
	}

	// 构造不 panic（panic 会直接让本用例失败，此处无需 recover 断言）。
	mgr := NewMemoryManager(filepath.Join(blocker, "memories.json"))
	if mgr == nil {
		t.Fatalf("落盘路径不可用时 NewMemoryManager 不应返回 nil")
	}

	item := mgr.AddMemory("u1", "hoshino", "落盘失败也要保留的记忆", MemoryCategoryUserFact, 4)
	if item.ID == "" || item.Content != "落盘失败也要保留的记忆" {
		t.Fatalf("落盘失败时 AddMemory 仍应返回条目, 实际 %+v", item)
	}

	got := mgr.GetMemories("u1", "hoshino", 0)
	if len(got) != 1 || got[0].ID != item.ID || got[0].Content != item.Content {
		t.Fatalf("落盘失败时内存态应仍可读到该条目, 实际 %+v", got)
	}
}
