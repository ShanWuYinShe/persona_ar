package billing

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// AdminAuditEntry 管理后台操作审计条目（追加写 admin_audit.jsonl）。
type AdminAuditEntry struct {
	TS     time.Time `json:"ts"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

func (s *Store) auditPath() string { return s.dir + "/admin_audit.jsonl" }

// AppendAdminAudit 追加一条操作审计（不记录任何管理员令牌/密码）。
func (s *Store) AppendAdminAudit(actor, action, target, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := AdminAuditEntry{TS: s.now(), Actor: actor, Action: action, Target: target, Detail: detail}
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(s.auditPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Sync()
	_ = f.Close()
}

// AdminAuditLog 返回最近 limit 条审计（时间倒序）。
func (s *Store) AdminAuditLog(limit int) []AdminAuditEntry {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []AdminAuditEntry{}
	f, err := os.Open(s.auditPath())
	if err != nil {
		return out
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var e AdminAuditEntry
		if json.Unmarshal([]byte(strings.TrimSpace(scanner.Text())), &e) == nil {
			out = append(out, e)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
