package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

// 身份隔离：对话/记忆/状态接口不得相信客户端 user_id，必须按登录账号隔离。
func TestPersonaDataBoundToAccountNotClientUserID(t *testing.T) {
	r, _ := setupBillingRouter(t)
	a := registerFull(t, r, "identitya", "")
	b := registerFull(t, r, "identityb", "")

	// 未登录不能凭 user_id 读取他人记忆。
	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/persona/memories?user_id="+a.Account.ID, "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录读记忆应 401，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/persona/status", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录读状态应 401，实际 %d", w.Code)
	}

	// A 写入记忆时故意传 user_id=user_default：应归到 A 的账号。
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/persona/memories", `{"user_id":"user_default","persona_id":"hoshino","content":"只属于A的记忆","category":"USER_FACT"}`, bearerHeader(a.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("A 写记忆应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var item struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &item)
	if item.UserID != a.Account.ID {
		t.Fatalf("记忆应归属账号 %s，实际 %q", a.Account.ID, item.UserID)
	}
	for _, m := range persona.DefaultMemoryManager.GetMemories("user_default", "", 0) {
		if strings.Contains(m.Content, "只属于A的记忆") {
			t.Fatal("不应再写入共享 user_default 记忆")
		}
	}

	// A 查（即使带旧 user_id 参数）仍能看到自己的记忆。
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/persona/memories?user_id=user_default&persona_id=hoshino", "", bearerHeader(a.Token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "只属于A的记忆") {
		t.Fatalf("A 应能读到自己的记忆，实际 %d：%s", w.Code, w.Body.String())
	}
	// B 即使传 A 的 user_id，也读不到 A 的记忆。
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/persona/memories?user_id="+a.Account.ID+"&persona_id=hoshino", "", bearerHeader(b.Token))
	if strings.Contains(w.Body.String(), "只属于A的记忆") {
		t.Fatalf("B 不应读到 A 的记忆：%s", w.Body.String())
	}
	// A 的 persona 状态包含其记忆，B 的（即使带 A 的 user_id）不含。
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/persona/status?user_id="+a.Account.ID+"&persona_id=hoshino", "", bearerHeader(b.Token))
	if strings.Contains(w.Body.String(), "只属于A的记忆") {
		t.Fatalf("B 的状态不应包含 A 的最近记忆：%s", w.Body.String())
	}

	// 聊天写入的聊天状态归属 A 账号，而不是客户端传的 user_default。
	sharedHistoryBefore := 0
	for _, st := range persona.DefaultEngine.ExportUserStates("user_default") {
		sharedHistoryBefore += len(st.History)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/chat/interact", `{"user_id":"user_default","persona_id":"hoshino","message":"你好"}`, bearerHeader(a.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("A 聊天应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := persona.DefaultEngine.ExportUserStates(a.Account.ID); len(got) == 0 {
		t.Fatal("聊天状态应归属 A 的账号")
	}
	sharedHistoryAfter := 0
	for _, st := range persona.DefaultEngine.ExportUserStates("user_default") {
		sharedHistoryAfter += len(st.History)
	}
	if sharedHistoryAfter != sharedHistoryBefore {
		t.Fatalf("不应再向共享 user_default 聊天状态写入历史（前 %d 条，后 %d 条）", sharedHistoryBefore, sharedHistoryAfter)
	}
}
