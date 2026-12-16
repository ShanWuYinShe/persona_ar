package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

func TestAccountExportAndDeletionEndpoints(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	user := registerFull(t, r, "complianceapi", "")

	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/export", "", bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("导出应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var exp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &exp)
	if exp["account"] == nil || exp["ledger"] == nil || exp["membership"] == nil {
		t.Fatalf("导出应包含 account/ledger/membership：%s", w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"wrong-pass"}`, bearerHeader(user.Token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("密码错误应 401，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123"}`, bearerHeader(user.Token))
	if w.Code != http.StatusConflict {
		t.Fatalf("有余额应 409，实际 %d：%s", w.Code, w.Body.String())
	}
	if w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/balance", `{"username":"complianceapi","balance_fen":0}`, admin); w.Code != http.StatusOK {
		t.Fatalf("清零失败 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123"}`, bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("注销应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(user.Token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("注销后旧 token 应 401，实际 %d", w.Code)
	}
}
func TestAccountExportIncludesMemoriesAndChatStates(t *testing.T) {
	r, _ := setupBillingRouter(t)
	user := registerFull(t, r, "complianceexport", "")
	persona.DefaultMemoryManager.AddMemory(user.Account.ID, "hoshino", "喜欢无糖可乐", "USER_FACT", 3)
	persona.DefaultMemoryManager.AddMemory("another-user", "hoshino", "别人的记忆", "USER_FACT", 2)
	state := persona.DefaultEngine.GetUserState(user.Account.ID, "hoshino")
	if state == nil {
		t.Fatal("应能创建聊天状态")
	}
	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/export", "", bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("导出应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var exp struct {
		Memories []struct {
			Content string `json:"content"`
		} `json:"memories"`
		ChatStates []struct {
			PersonaID string              `json:"persona_id"`
			History   []map[string]string `json:"history"`
		} `json:"chat_states"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &exp); err != nil {
		t.Fatalf("导出 JSON 解析失败：%v", err)
	}
	if len(exp.Memories) != 1 || exp.Memories[0].Content != "喜欢无糖可乐" {
		t.Fatalf("导出应只含本人的 1 条记忆，实际 %+v", exp.Memories)
	}
	if len(exp.ChatStates) != 1 || exp.ChatStates[0].PersonaID != "hoshino" || exp.ChatStates[0].History == nil {
		t.Fatalf("导出应含本人聊天状态（含 history 字段），实际 %+v", exp.ChatStates)
	}
	if strings.Contains(w.Body.String(), "别人的记忆") {
		t.Fatal("导出不应包含其他用户的记忆")
	}
}

func TestDeleteAccountForfeitClearsMemoriesAndChatStates(t *testing.T) {
	r, _ := setupBillingRouter(t)
	user := registerFull(t, r, "complianceforfeit", "")
	persona.DefaultMemoryManager.AddMemory(user.Account.ID, "hoshino", "待删除的记忆", "USER_FACT", 2)
	persona.DefaultMemoryManager.AddMemory(user.Account.ID, "hoshino", "第二条待删除记忆", "SHARED_MOMENT", 2)
	persona.DefaultEngine.GetUserState(user.Account.ID, "hoshino")
	w := doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123"}`, bearerHeader(user.Token))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "requires_forfeit_confirmation") {
		t.Fatalf("有余额未确认放弃应 409 且带确认标记，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123","confirm_forfeit":true}`, bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("确认放弃后应可注销，实际 %d：%s", w.Code, w.Body.String())
	}
	var res struct {
		ClearedMemories   int `json:"cleared_memories"`
		ClearedChatStates int `json:"cleared_chat_states"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.ClearedMemories != 2 || res.ClearedChatStates != 1 {
		t.Fatalf("注销应清理 2 条记忆与 1 个聊天状态，实际 %s（err=%v）", w.Body.String(), err)
	}
	if got := persona.DefaultMemoryManager.GetMemories(user.Account.ID, "", 0); len(got) != 0 {
		t.Fatalf("注销后应无长期记忆，仍有 %d 条", len(got))
	}
	if got := persona.DefaultEngine.ExportUserStates(user.Account.ID); len(got) != 0 {
		t.Fatalf("注销后应无聊天状态，仍有 %d 个", len(got))
	}
}
