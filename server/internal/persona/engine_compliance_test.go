package persona

import (
	"path/filepath"
	"testing"
)

func TestExportUserStatesSnapshotAndDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "states.json")
	e := NewEngine(path)
	e.mu.Lock()
	st := e.getOrCreateStateLocked("u1", "hoshino")
	st.History = append(st.History, map[string]string{"role": "user", "content": "你好"})
	e.saveToDiskLocked()
	e.mu.Unlock()
	_ = e.GetUserState("u2", "hoshino")

	states := e.ExportUserStates("u1")
	if len(states) != 1 || len(states[0].History) != 1 || states[0].History[0]["content"] != "你好" {
		t.Fatalf("应导出该用户的 1 个聊天状态及其 history，实际 %+v", states)
	}
	states[0].History[0]["content"] = "changed"
	if again := e.ExportUserStates("u1"); again[0].History[0]["content"] != "你好" {
		t.Fatalf("导出快照不应影响内部状态：%+v", again)
	}
	if len(e.ExportUserStates("u2")) != 1 {
		t.Fatalf("其他用户状态不应被清除")
	}
	if n := e.DeleteUserStates("u1"); n != 1 {
		t.Fatalf("应删除 1 个聊天状态，实际 %d", n)
	}
	if len(e.ExportUserStates("u1")) != 0 || len(e.ExportUserStates("u2")) != 1 {
		t.Fatalf("删除后只剩 u2 的状态")
	}
	if n := e.DeleteUserStates("u1"); n != 0 {
		t.Fatalf("重复删除应返回 0，实际 %d", n)
	}
	e2 := NewEngine(path)
	if len(e2.ExportUserStates("u1")) != 0 {
		t.Fatalf("重新加载后 u1 的状态应仍为空")
	}
	if len(e2.ExportUserStates("u2")) != 1 {
		t.Fatalf("重新加载后 u2 的状态应保留")
	}
}

func TestDeleteUserStatesClearsActivePersonaWithoutState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "states.json")
	e := NewEngine(path)
	if !e.SwitchUserPersona("u1", "luna") {
		t.Fatal("切换活跃角色失败")
	}
	if n := e.DeleteUserStates("u1"); n != 0 {
		t.Fatalf("尚无聊天状态时删除计数应为 0，实际 %d", n)
	}

	reloaded := NewEngine(path)
	if got := reloaded.GetActivePersonaID("u1"); got != "hoshino" {
		t.Fatalf("注销清理应持久化删除活跃角色选择，实际仍为 %q", got)
	}
}
