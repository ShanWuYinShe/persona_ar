package fileimport

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxJSONLLineBytes  = 16 * 1024 * 1024
	inviteCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
)

type memoryKey struct {
	userID    string
	personaID string
	category  string
	content   string
}

// Load 读取 deploy/data 布局的文件快照并完成严格校验。
// 任一已知文件存在但格式错误、金额/流水/订单不一致时直接失败，不生成可导入快照。
func Load(dataRoot string) (*Snapshot, error) {
	dataRoot = strings.TrimSpace(dataRoot)
	if dataRoot == "" {
		return nil, fmt.Errorf("data root 为空")
	}
	info, err := os.Stat(dataRoot)
	if err != nil {
		return nil, fmt.Errorf("读取 data root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("data root 不是目录: %s", dataRoot)
	}

	billingDir := filepath.Join(dataRoot, "billing")
	snapshot := &Snapshot{}
	loadedFiles := 0

	if data, ok, err := readOptional(filepath.Join(billingDir, "accounts.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var payload struct {
			Accounts []*Account `json:"accounts"`
		}
		if err := decodeStrict(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 accounts.json: %w", err)
		}
		for i, acc := range payload.Accounts {
			if acc == nil {
				return nil, fmt.Errorf("accounts.json 第 %d 个账号为空", i+1)
			}
			snapshot.Accounts = append(snapshot.Accounts, *acc)
		}
	}

	if data, ok, err := readOptional(filepath.Join(billingDir, "codes.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var payload struct {
			Codes []*RedeemCode `json:"codes"`
		}
		if err := decodeStrict(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 codes.json: %w", err)
		}
		for i, code := range payload.Codes {
			if code == nil {
				return nil, fmt.Errorf("codes.json 第 %d 个兑换码为空", i+1)
			}
			snapshot.RedeemCodes = append(snapshot.RedeemCodes, *code)
		}
	}

	if data, ok, err := readOptional(filepath.Join(billingDir, "orders.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var payload struct {
			Orders []*Order `json:"orders"`
		}
		if err := decodeStrict(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 orders.json: %w", err)
		}
		for i, order := range payload.Orders {
			if order == nil {
				return nil, fmt.Errorf("orders.json 第 %d 张订单为空", i+1)
			}
			cp := *order
			cp.Refunds = append([]RefundRecord(nil), order.Refunds...)
			snapshot.Orders = append(snapshot.Orders, cp)
		}
	}

	if data, ok, err := readOptional(filepath.Join(billingDir, "announcements.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var payload struct {
			Announcements []Announcement `json:"announcements"`
		}
		if err := decodeStrict(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 announcements.json: %w", err)
		}
		snapshot.Announcements = append(snapshot.Announcements, payload.Announcements...)
	}

	if data, ok, err := readOptional(filepath.Join(billingDir, "ledger.jsonl")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		entries, err := decodeJSONL[LedgerEntry](data)
		if err != nil {
			return nil, fmt.Errorf("解析 ledger.jsonl: %w", err)
		}
		snapshot.Ledger = entries
	}

	if data, ok, err := readOptional(filepath.Join(billingDir, "admin_audit.jsonl")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		entries, err := decodeJSONL[AdminAuditEntry](data)
		if err != nil {
			return nil, fmt.Errorf("解析 admin_audit.jsonl: %w", err)
		}
		snapshot.AdminAudit = entries
	}

	if data, ok, err := readOptional(filepath.Join(dataRoot, "memories.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var raw map[string][]MemoryItem
		if err := decodeStrict(data, &raw); err != nil {
			return nil, fmt.Errorf("解析 memories.json: %w", err)
		}
		if err := normalizeMemories(snapshot, raw); err != nil {
			return nil, err
		}
	}

	if data, ok, err := readOptional(filepath.Join(dataRoot, "user_states.json")); err != nil {
		return nil, err
	} else if ok {
		loadedFiles++
		var payload struct {
			UserStates        map[string]*UserState `json:"user_states"`
			UserActivePersona map[string]string     `json:"user_active_persona"`
		}
		if err := decodeStrict(data, &payload); err != nil {
			return nil, fmt.Errorf("解析 user_states.json: %w", err)
		}
		if err := normalizeUserStates(snapshot, payload.UserStates, payload.UserActivePersona); err != nil {
			return nil, err
		}
	}

	if loadedFiles == 0 {
		return nil, fmt.Errorf("data root 下没有可识别的文件存储数据: %s", dataRoot)
	}
	if err := validateSnapshot(snapshot); err != nil {
		return nil, err
	}
	snapshot.LoadReport = buildReport(snapshot)
	return snapshot, nil
}

func readOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return data, true, nil
	}
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("读取 %s: %w", path, err)
}

func decodeStrict(data []byte, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("发现多个顶层 JSON 值")
		}
		return err
	}
	return nil
}

func decodeJSONL[T any](data []byte) ([]T, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []T{}, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), maxJSONLLineBytes)
	out := make([]T, 0)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var item T
		if err := decodeStrict(line, &item); err != nil {
			return nil, fmt.Errorf("第 %d 行: %w", lineNo, err)
		}
		out = append(out, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func normalizeMemories(snapshot *Snapshot, raw map[string][]MemoryItem) error {
	users := make([]string, 0, len(raw))
	for userID := range raw {
		users = append(users, userID)
	}
	sort.Strings(users)

	idKeys := make(map[string]memoryKey)
	groupIndex := make(map[memoryKey]int)
	for _, mapUserID := range users {
		if strings.TrimSpace(mapUserID) == "" {
			return fmt.Errorf("memories.json 含空 user_id")
		}
		for _, item := range raw[mapUserID] {
			if item.ID == "" {
				return fmt.Errorf("memories.json 中 user_id=%s 存在空记忆 ID", mapUserID)
			}
			if item.UserID != "" && item.UserID != mapUserID {
				return fmt.Errorf("memories.json 记忆 %s 的 user_id 与所属 map key 不一致", item.ID)
			}
			item.UserID = mapUserID
			key := memoryKey{
				userID:    item.UserID,
				personaID: item.PersonaID,
				category:  item.Category,
				content:   item.Content,
			}
			if previous, ok := idKeys[item.ID]; ok && previous != key {
				return fmt.Errorf("memories.json 记忆 ID %s 对应了不同内容", item.ID)
			}
			idKeys[item.ID] = key
			if idx, ok := groupIndex[key]; ok {
				if item.Importance > snapshot.Memories[idx].Importance {
					snapshot.Memories[idx].Importance = item.Importance
				}
				if item.Timestamp > snapshot.Memories[idx].Timestamp {
					snapshot.Memories[idx].Timestamp = item.Timestamp
				}
				snapshot.LoadReport.MergedMemoryDuplicates++
				continue
			}
			groupIndex[key] = len(snapshot.Memories)
			snapshot.Memories = append(snapshot.Memories, item)
		}
	}
	return nil
}

func normalizeUserStates(snapshot *Snapshot, states map[string]*UserState, active map[string]string) error {
	keys := make([]string, 0, len(states))
	for key := range states {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	seen := make(map[string]struct{})
	for _, mapKey := range keys {
		state := states[mapKey]
		if state == nil {
			return fmt.Errorf("user_states.json 中 %s 的状态为空", mapKey)
		}
		if state.UserID == "" || state.PersonaID == "" {
			return fmt.Errorf("user_states.json 中 %s 缺少 user_id 或 persona_id", mapKey)
		}
		if mapKey != state.UserID+"_"+state.PersonaID {
			return fmt.Errorf("user_states.json 中 %s 与状态内 user_id/persona_id 不一致", mapKey)
		}
		composite := state.UserID + "\x00" + state.PersonaID
		if _, ok := seen[composite]; ok {
			return fmt.Errorf("user_states.json 存在重复的用户/角色状态")
		}
		seen[composite] = struct{}{}
		cp := *state
		if cp.History == nil {
			cp.History = make([]map[string]string, 0)
		} else {
			cp.History = append([]map[string]string(nil), state.History...)
		}
		snapshot.UserStates = append(snapshot.UserStates, cp)
	}

	users := make([]string, 0, len(active))
	for userID := range active {
		users = append(users, userID)
	}
	sort.Strings(users)
	for _, userID := range users {
		if userID == "" {
			return fmt.Errorf("user_states.json 的 user_active_persona 含空 user_id")
		}
		snapshot.ActivePersonas = append(snapshot.ActivePersonas, ActivePersona{
			UserID:    userID,
			PersonaID: active[userID],
		})
	}
	return nil
}

func validateSnapshot(snapshot *Snapshot) error {
	if err := validateAccountsAndLedger(snapshot); err != nil {
		return err
	}
	if err := validateCodes(snapshot.RedeemCodes); err != nil {
		return err
	}
	if err := validateOrders(snapshot.Orders); err != nil {
		return err
	}
	if err := validateAudit(snapshot.AdminAudit); err != nil {
		return err
	}
	if err := validateAnnouncements(snapshot.Announcements); err != nil {
		return err
	}
	if err := validateMemories(snapshot.Memories); err != nil {
		return err
	}
	if err := validateUserStates(snapshot.UserStates, snapshot.ActivePersonas); err != nil {
		return err
	}
	return nil
}

func validateAccountsAndLedger(snapshot *Snapshot) error {
	seenID := make(map[string]struct{})
	seenUsername := make(map[string]struct{})
	seenInvite := make(map[string]struct{})
	for i := range snapshot.Accounts {
		acc := &snapshot.Accounts[i]
		if acc.ID == "" || acc.Username == "" {
			return fmt.Errorf("accounts[%d] 缺少 id 或 username", i)
		}
		if _, ok := seenID[acc.ID]; ok {
			return fmt.Errorf("accounts.json 存在重复账号 ID")
		}
		seenID[acc.ID] = struct{}{}
		if _, ok := seenUsername[acc.Username]; ok {
			return fmt.Errorf("accounts.json 存在重复用户名")
		}
		seenUsername[acc.Username] = struct{}{}
		if acc.PasswordHash == "" {
			return fmt.Errorf("accounts[%d] 缺少 password_hash", i)
		}
		if acc.CreatedAt.IsZero() {
			return fmt.Errorf("accounts[%d] 缺少 created_at", i)
		}
		if acc.BalanceFen < 0 || acc.CheckinStreak < 0 {
			return fmt.Errorf("accounts[%d] 余额或签到次数为负数", i)
		}
		if acc.TokenVersion <= 0 {
			acc.TokenVersion = 1
			snapshot.LoadReport.RepairedTokenVersions++
		}
		acc.InviteCode = strings.ToUpper(strings.TrimSpace(acc.InviteCode))
		if acc.InviteCode == "" || hasKey(seenInvite, acc.InviteCode) {
			code, err := generateInviteCode(seenInvite)
			if err != nil {
				return err
			}
			acc.InviteCode = code
			snapshot.LoadReport.RepairedInviteCodes++
		}
		seenInvite[acc.InviteCode] = struct{}{}
	}

	running := make(map[string]int64)
	for i, entry := range snapshot.Ledger {
		if entry.TS.IsZero() {
			return fmt.Errorf("ledger[%d] 缺少 ts", i)
		}
		if entry.AccountID == "" || entry.Type == "" {
			return fmt.Errorf("ledger[%d] 缺少 account_id 或 type", i)
		}
		if entry.BalanceAfter < 0 || entry.CostFen < 0 || entry.OverdraftFen < 0 ||
			entry.PromptTokens < 0 || entry.CompletionTokens < 0 {
			return fmt.Errorf("ledger[%d] 含非法负数", i)
		}
		next := running[entry.AccountID] + entry.DeltaFen
		if next < 0 {
			return fmt.Errorf("ledger[%d] 累计余额为负数", i)
		}
		if entry.BalanceAfter != next {
			return fmt.Errorf("ledger[%d] balance_after=%d 与累计余额 %d 不一致",
				i, entry.BalanceAfter, next)
		}
		running[entry.AccountID] = next
	}
	for i, acc := range snapshot.Accounts {
		if got := running[acc.ID]; got != acc.BalanceFen {
			return fmt.Errorf("accounts[%d] balance_fen=%d 与流水累计 %d 不一致",
				i, acc.BalanceFen, got)
		}
	}
	return nil
}

func validateCodes(codes []RedeemCode) error {
	seen := make(map[string]struct{})
	for i, code := range codes {
		if code.Code == "" || code.AmountFen <= 0 || code.CreatedAt.IsZero() {
			return fmt.Errorf("codes[%d] 缺少 code/amount_fen/created_at", i)
		}
		if _, ok := seen[code.Code]; ok {
			return fmt.Errorf("codes.json 存在重复兑换码")
		}
		seen[code.Code] = struct{}{}
	}
	return nil
}

func validateOrders(orders []Order) error {
	orderIDs := make(map[string]struct{})
	tradeKeys := make(map[string]struct{})
	refundIDs := make(map[string]struct{})
	for i := range orders {
		order := &orders[i]
		if order.ID == "" || order.AccountID == "" || order.Provider == "" || order.AmountFen <= 0 {
			return fmt.Errorf("orders[%d] 缺少关键字段或金额非法", i)
		}
		if _, ok := orderIDs[order.ID]; ok {
			return fmt.Errorf("orders.json 存在重复订单 ID")
		}
		orderIDs[order.ID] = struct{}{}
		if order.CreatedAt.IsZero() || order.ExpiresAt.IsZero() || !order.ExpiresAt.After(order.CreatedAt) {
			return fmt.Errorf("orders[%d] 创建/过期时间非法", i)
		}
		switch order.Status {
		case "pending", "paid", "closed", "failed":
		default:
			return fmt.Errorf("orders[%d] 状态非法", i)
		}
		if order.Status == "paid" && order.PaidAt == nil {
			return fmt.Errorf("orders[%d] 已付订单缺少 paid_at", i)
		}
		if order.Status != "paid" && order.PaidAt != nil {
			return fmt.Errorf("orders[%d] 非已付订单却含 paid_at", i)
		}
		if order.ProviderTradeNo != "" {
			key := order.Provider + "\x00" + order.ProviderTradeNo
			if _, ok := tradeKeys[key]; ok {
				return fmt.Errorf("orders.json 存在重复渠道流水号")
			}
			tradeKeys[key] = struct{}{}
		}
		if order.RefundedFen < 0 || order.RefundedFen > order.AmountFen {
			return fmt.Errorf("orders[%d] refunded_fen 非法", i)
		}

		var successFen, processingFen int64
		for j := range order.Refunds {
			rec := &order.Refunds[j]
			if rec.RefundNo == "" || rec.AmountFen <= 0 || rec.CreatedAt.IsZero() {
				return fmt.Errorf("orders[%d].refunds[%d] 缺少关键字段或金额非法", i, j)
			}
			if _, ok := refundIDs[rec.RefundNo]; ok {
				return fmt.Errorf("orders.json 存在重复退款号")
			}
			refundIDs[rec.RefundNo] = struct{}{}
			switch rec.Status {
			case "processing":
				processingFen += rec.AmountFen
			case "success":
				successFen += rec.AmountFen
				if rec.FinishedAt == nil {
					return fmt.Errorf("orders[%d].refunds[%d] 成功退款缺少 finished_at", i, j)
				}
			case "failed":
				if rec.FinishedAt == nil {
					return fmt.Errorf("orders[%d].refunds[%d] 失败退款缺少 finished_at", i, j)
				}
			default:
				return fmt.Errorf("orders[%d].refunds[%d] 状态非法", i, j)
			}
		}
		if successFen != order.RefundedFen {
			return fmt.Errorf("orders[%d] refunded_fen 与成功退款合计不一致", i)
		}
		if successFen+processingFen > order.AmountFen {
			return fmt.Errorf("orders[%d] 成功与处理中退款合计超过订单金额", i)
		}
	}
	return nil
}

func validateAudit(entries []AdminAuditEntry) error {
	for i, entry := range entries {
		if entry.TS.IsZero() || entry.Actor == "" || entry.Action == "" {
			return fmt.Errorf("admin_audit[%d] 缺少 ts/actor/action", i)
		}
	}
	return nil
}

func validateAnnouncements(items []Announcement) error {
	seen := make(map[string]struct{})
	for i, item := range items {
		if item.ID == "" || item.Title == "" || item.Body == "" || item.CreatedAt.IsZero() {
			return fmt.Errorf("announcements[%d] 缺少关键字段", i)
		}
		if _, ok := seen[item.ID]; ok {
			return fmt.Errorf("announcements.json 存在重复公告 ID")
		}
		seen[item.ID] = struct{}{}
		if item.StartsAt != nil && item.EndsAt != nil && !item.EndsAt.After(*item.StartsAt) {
			return fmt.Errorf("announcements[%d] 生效时间区间非法", i)
		}
	}
	return nil
}

func validateMemories(items []MemoryItem) error {
	seen := make(map[string]struct{})
	for i, item := range items {
		if item.ID == "" || item.UserID == "" {
			return fmt.Errorf("memories[%d] 缺少 id 或 user_id", i)
		}
		if _, ok := seen[item.ID]; ok {
			return fmt.Errorf("memories 中存在重复记忆 ID")
		}
		seen[item.ID] = struct{}{}
	}
	return nil
}

func validateUserStates(states []UserState, active []ActivePersona) error {
	seenStates := make(map[string]struct{})
	for i, state := range states {
		if state.UserID == "" || state.PersonaID == "" {
			return fmt.Errorf("user_states[%d] 缺少 user_id 或 persona_id", i)
		}
		key := state.UserID + "\x00" + state.PersonaID
		if _, ok := seenStates[key]; ok {
			return fmt.Errorf("user_states 存在重复的用户/角色状态")
		}
		seenStates[key] = struct{}{}
	}
	seenActive := make(map[string]struct{})
	for i, item := range active {
		if item.UserID == "" {
			return fmt.Errorf("active_personas[%d] 缺少 user_id", i)
		}
		if _, ok := seenActive[item.UserID]; ok {
			return fmt.Errorf("active_personas 存在重复 user_id")
		}
		seenActive[item.UserID] = struct{}{}
	}
	return nil
}

func generateInviteCode(seen map[string]struct{}) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		raw := make([]byte, 8)
		if _, err := io.ReadFull(rand.Reader, raw); err != nil {
			return "", fmt.Errorf("生成邀请码失败: %w", err)
		}
		code := make([]byte, 8)
		for i, b := range raw {
			code[i] = inviteCodeAlphabet[int(b)%len(inviteCodeAlphabet)]
		}
		if _, exists := seen[string(code)]; !exists {
			return string(code), nil
		}
	}
	return "", fmt.Errorf("生成唯一邀请码失败")
}

func hasKey[T any](items map[string]T, key string) bool {
	_, ok := items[key]
	return ok
}

func buildReport(snapshot *Snapshot) Report {
	report := Report{
		MergedMemoryDuplicates: snapshot.LoadReport.MergedMemoryDuplicates,
		RepairedInviteCodes:    snapshot.LoadReport.RepairedInviteCodes,
		RepairedTokenVersions:  snapshot.LoadReport.RepairedTokenVersions,
	}
	report.Accounts = len(snapshot.Accounts)
	report.RedeemCodes = len(snapshot.RedeemCodes)
	report.Orders = len(snapshot.Orders)
	report.LedgerEntries = len(snapshot.Ledger)
	report.AdminAuditEntries = len(snapshot.AdminAudit)
	report.Announcements = len(snapshot.Announcements)
	report.Memories = len(snapshot.Memories)
	report.UserStates = len(snapshot.UserStates)
	report.ActivePersonas = len(snapshot.ActivePersonas)
	for _, order := range snapshot.Orders {
		report.Refunds += len(order.Refunds)
	}
	for _, acc := range snapshot.Accounts {
		report.TotalBalanceFen += acc.BalanceFen
	}
	for _, entry := range snapshot.Ledger {
		report.LedgerDeltaFen += entry.DeltaFen
	}
	return report
}
