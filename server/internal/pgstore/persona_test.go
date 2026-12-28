package pgstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

func TestPostgresPersonaMemoryStore(t *testing.T) {
	st, _ := testStore(t)
	clock := time.Unix(1_800_000_000, 0)
	st.now = func() time.Time { return clock }

	mgrA := persona.NewMemoryManagerWithStore(st)
	mgrB := persona.NewMemoryManagerWithStore(st)

	first := mgrA.AddMemory("acct_a", "hoshino", "喜欢草莓蛋糕", persona.MemoryCategoryUserFact, 3)
	if first.ID == "" || first.UserID != "acct_a" || first.PersonaID != "hoshino" {
		t.Fatalf("首次写入记忆不符合预期: %+v", first)
	}
	clock = clock.Add(time.Minute)
	duplicate := mgrB.AddMemory("acct_a", "hoshino", "喜欢草莓蛋糕", persona.MemoryCategoryUserFact, 5)
	if duplicate.ID != first.ID || duplicate.Importance != 5 || duplicate.Timestamp <= first.Timestamp {
		t.Fatalf("重复写入应更新同一记忆的 importance/timestamp: first=%+v duplicate=%+v", first, duplicate)
	}

	mgrB.AddMemory("acct_a", "hoshino", "一起看过晚霞", persona.MemoryCategorySharedMoment, 4)
	mgrB.AddMemory("acct_a", "luna", "另一个角色的记忆", persona.MemoryCategoryUserFact, 5)
	mgrB.AddMemory("acct_b", "hoshino", "其他账号的记忆", persona.MemoryCategoryUserFact, 5)

	got := mgrA.GetMemories("acct_a", "hoshino", 0)
	if len(got) != 2 || got[0].Content != "喜欢草莓蛋糕" || got[1].Content != "一起看过晚霞" {
		t.Fatalf("persona 过滤或排序不符合预期: %+v", got)
	}
	if all := mgrA.GetMemories("acct_a", "", 0); len(all) != 3 {
		t.Fatalf("未指定 persona 应返回该账号全部 3 条记忆，实际 %d", len(all))
	}
	if limited := mgrA.GetMemories("acct_a", "hoshino", 1); len(limited) != 1 || limited[0].ID != got[0].ID {
		t.Fatalf("limit 未返回最高优先级记忆: %+v", limited)
	}

	var count int
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM memories WHERE user_id=$1 AND content=$2`,
		"acct_a", "喜欢草莓蛋糕",
	).Scan(&count); err != nil || count != 1 {
		t.Fatalf("数据库内去重后应有且仅有一条记忆: count=%d err=%v", count, err)
	}
	if _, err := st.Pool().Exec(context.Background(), `
		INSERT INTO memories (id, user_id, persona_id, category, content, importance, ts)
		VALUES ('manual_dup', 'acct_a', 'hoshino', $1, $2, 1, 0)`,
		persona.MemoryCategoryUserFact, "喜欢草莓蛋糕",
	); err == nil {
		t.Fatal("唯一索引应拒绝绕过应用层写入的同内容记忆")
	} else {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
			t.Fatalf("重复记忆应返回唯一约束冲突，实际: %v", err)
		}
	}

	if !mgrA.DeleteMemory("acct_a", first.ID) {
		t.Fatal("删除存在的记忆应返回 true")
	}
	if mgrA.DeleteMemory("acct_a", first.ID) {
		t.Fatal("重复删除记忆应返回 false")
	}
	if n := mgrB.DeleteUserMemories("acct_a"); n != 2 {
		t.Fatalf("删除账号记忆应返回剩余 2 条，实际 %d", n)
	}
	if left := mgrA.GetMemories("acct_a", "", 0); len(left) != 0 {
		t.Fatalf("账号记忆应全部删除，剩余 %+v", left)
	}
	if other := mgrA.GetMemories("acct_b", "hoshino", 0); len(other) != 1 {
		t.Fatalf("删除操作不应影响其他账号，剩余 %+v", other)
	}
}

func TestPostgresPersonaMemoryConcurrentDedupe(t *testing.T) {
	st, _ := testStore(t)
	st.now = func() time.Time { return time.Unix(1_800_000_100, 0) }

	const workers = 20
	type result struct {
		id  string
		err error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			item, err := st.UpsertMemory(
				"acct_concurrent", "hoshino", "并发的同一记忆", persona.MemoryCategoryUserFact, workers,
			)
			results <- result{id: item.ID, err: err}
		}()
	}
	wg.Wait()
	close(results)

	distinct := make(map[string]struct{})
	for result := range results {
		if result.err != nil {
			t.Fatalf("并发写入失败: %v", result.err)
		}
		if result.id != "" {
			distinct[result.id] = struct{}{}
		}
	}
	if len(distinct) != 1 {
		t.Fatalf("20 个并发重复写入应返回同一个记忆 ID，实际 %d 个: %v", len(distinct), distinct)
	}
	mgr := persona.NewMemoryManagerWithStore(st)
	got := mgr.GetMemories("acct_concurrent", "hoshino", 0)
	if len(got) != 1 || got[0].Importance != workers {
		t.Fatalf("并发去重后应只有一条且保留最大 importance: %+v", got)
	}
}

func TestPostgresPersonaStateStore(t *testing.T) {
	st, _ := testStore(t)
	engA := persona.NewEngineWithStore(st)
	engB := persona.NewEngineWithStore(st)

	defaultTurn, err := st.ApplyTurn("acct_default", "hoshino", persona.StateTurnUpdate{
		AffinityDelta:    3,
		UserMessage:      "第一次触摸",
		AssistantMessage: "回应",
	})
	if err != nil {
		t.Fatalf("首次不设置心情的状态更新失败: %v", err)
	}
	if defaultTurn.Mood != "好奇而轻快" {
		t.Fatalf("首次触摸应继承文件后端的默认心情，实际 %+v", defaultTurn)
	}

	if got := engA.GetActivePersonaID("acct_state"); got != "hoshino" {
		t.Fatalf("默认活跃角色应为 hoshino，实际 %q", got)
	}
	if !engA.SwitchUserPersona("acct_state", "luna") {
		t.Fatal("切换到注册表角色应成功")
	}
	if got := engB.GetActivePersonaID("acct_state"); got != "luna" {
		t.Fatalf("另一引擎实例应读到刚保存的活跃角色 luna，实际 %q", got)
	}
	if engA.SwitchUserPersona("acct_state", "missing") {
		t.Fatal("不存在的角色不应切换成功")
	}

	state := engA.GetUserState("acct_state", "")
	if state.PersonaID != "luna" || state.Affinity != 15 || state.Mood != "好奇而轻快" {
		t.Fatalf("空 persona 应返回活跃角色的默认状态: %+v", state)
	}
	updated, err := st.ApplyTurn("acct_state", "luna", persona.StateTurnUpdate{
		AffinityDelta:    4,
		Mood:             "认真思索",
		SetMood:          true,
		UserMessage:      "第一轮",
		AssistantMessage: "回应",
	})
	if err != nil {
		t.Fatalf("写入对话状态失败: %v", err)
	}
	if updated.Affinity != 19 || updated.Mood != "认真思索" || updated.DialogueCount != 1 || len(updated.History) != 2 {
		t.Fatalf("对话状态更新不符合预期: %+v", updated)
	}
	updated, err = st.ApplyTurn("acct_state", "luna", persona.StateTurnUpdate{
		AffinityDelta:    1,
		UserMessage:      "触摸",
		AssistantMessage: "回应",
	})
	if err != nil {
		t.Fatalf("第二次更新对话状态失败: %v", err)
	}
	if updated.Affinity != 20 || updated.Mood != "认真思索" || updated.DialogueCount != 2 {
		t.Fatalf("SetMood=false 应保留原心情并继续累加: %+v", updated)
	}
	loaded := engB.GetUserState("acct_state", "luna")
	if loaded.Affinity != updated.Affinity || loaded.Mood != updated.Mood ||
		loaded.DialogueCount != updated.DialogueCount || len(loaded.History) != 4 {
		t.Fatalf("另一引擎实例应读到同一状态: %+v", loaded)
	}

	engA.ResetUserState("acct_state")
	if got := engA.ExportUserStates("acct_state"); len(got) != 0 {
		t.Fatalf("重置后活跃角色状态应被删除: %+v", got)
	}

	if _, err := st.ApplyTurn("acct_state", "hoshino", persona.StateTurnUpdate{AffinityDelta: 1}); err != nil {
		t.Fatalf("写入 hoshino 状态失败: %v", err)
	}
	if _, err := st.ApplyTurn("acct_state", "luna", persona.StateTurnUpdate{AffinityDelta: 2}); err != nil {
		t.Fatalf("写入 luna 状态失败: %v", err)
	}
	exported := engB.ExportUserStates("acct_state")
	if len(exported) != 2 || exported[0].PersonaID != "hoshino" || exported[1].PersonaID != "luna" {
		t.Fatalf("导出状态应按 persona 排序并包含两个角色: %+v", exported)
	}
	if n := engA.DeleteUserStates("acct_state"); n != 2 {
		t.Fatalf("注销清理应删除 2 个 persona 状态，实际 %d", n)
	}
	if got := engB.ExportUserStates("acct_state"); len(got) != 0 {
		t.Fatalf("注销清理后不应残留状态: %+v", got)
	}
	if engB.GetActivePersonaID("acct_state") != "hoshino" {
		t.Fatal("注销清理应同时删除活跃角色选择")
	}
}

func TestPostgresPersonaStateConcurrentTurns(t *testing.T) {
	st, _ := testStore(t)
	eng := persona.NewEngineWithStore(st)

	const workers = 30
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := st.ApplyTurn("acct_turns", "hoshino", persona.StateTurnUpdate{
				AffinityDelta:    1,
				UserMessage:      fmt.Sprintf("user-%d", i),
				AssistantMessage: fmt.Sprintf("assistant-%d", i),
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发状态更新失败: %v", err)
		}
	}

	state := eng.GetUserState("acct_turns", "hoshino")
	if state.Affinity != 15+workers || state.DialogueCount != workers {
		t.Fatalf("并发更新丢失计数或羁绊: %+v", state)
	}
	if len(state.History) != 40 {
		t.Fatalf("历史应收敛到最近 40 条，实际 %d", len(state.History))
	}
	for i := 0; i < len(state.History); i += 2 {
		if state.History[i]["role"] != "user" || state.History[i+1]["role"] != "assistant" {
			t.Fatalf("并发更新后历史轮次顺序损坏: %+v", state.History[i:i+2])
		}
	}
}
