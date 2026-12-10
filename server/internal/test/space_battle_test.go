package test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

// spaceBattleHPs 从 battle 帧断言并取回 hps 全量血量（客户端 SpaceBattleMessage.hps）。
func spaceBattleHPs(t *testing.T, label string, frame map[string]any) map[string]any {
	t.Helper()
	spaceAssertKeys(t, label, frame, "type", "kind", "room_id", "hps", "at")
	hps, ok := frame["hps"].(map[string]any)
	if !ok || len(hps) == 0 {
		t.Fatalf("%s 的 hps 应为非空对象: %#v", label, frame["hps"])
	}
	return hps
}

func spaceBattleHP(t *testing.T, label string, frame map[string]any, participantID string, want int) {
	t.Helper()
	hps := spaceBattleHPs(t, label, frame)
	got, ok := hps[participantID].(float64)
	if !ok {
		t.Fatalf("%s 的 hps 缺少 %s: %#v", label, participantID, hps)
	}
	if int(got) != want {
		t.Fatalf("%s 的 hps[%s] = %v，期望 %d", label, participantID, got, want)
	}
}

func spaceReadBattleKind(t *testing.T, conn *websocket.Conn, wantKind string) map[string]any {
	t.Helper()
	return spaceReadWSUntil(t, conn, func(frame map[string]any) bool {
		return frame["type"] == "battle" && frame["kind"] == wantKind
	}, "battle 帧 kind="+wantKind)
}

// TestSpaceBattleWebSocketFlow 锁定对战 WS 帧契约，与客户端 SpaceModels.kt 的
// SpaceBattleMessage（room_id/from_id/from_name/target_id/action/damage/practice/
// dummy_hp/hps/winner_id/at）逐字段对齐：hub 单测（battle_test.go）只验证裁定结果，
// 本测试用真实 WS 连接证明服务端真的按这组字段名广播。
func TestSpaceBattleWebSocketFlow(t *testing.T) {
	// 用可控时钟替代真实等待：冷却/格挡窗推进全凭 clock.Advance，本用例其余断言只读帧字段、不量真实时间。
	clock := newSpaceFakeClock()
	server := newSpaceTestServerWithClock(t, clock.Now)

	var created spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "小林",
		"persona_id":   "hoshino",
	}, &created); status != http.StatusOK {
		t.Fatalf("创建房间失败: %d", status)
	}
	var joined spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/join", map[string]any{
		"code":         created.Code,
		"display_name": "阿澈",
		"persona_id":   "luna",
	}, &joined); status != http.StatusOK {
		t.Fatalf("加入房间失败: %d", status)
	}
	roomID, hostID, guestID := created.RoomID, created.SelfID, joined.SelfID

	hostConn := spaceDialWS(t, server, roomID, hostID)
	spaceReadWSType(t, hostConn, "ready")
	guestConn := spaceDialWS(t, server, roomID, guestID)
	spaceReadWSType(t, guestConn, "ready")

	// 两人房间开局：房主 battle_start → 双方收到 kind=started 且各满血（竞技模式无 practice/dummy_hp）。
	if err := hostConn.WriteJSON(map[string]any{"type": "battle_start"}); err != nil {
		t.Fatalf("发送 battle_start 失败: %v", err)
	}
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", hostConn}, {"访客", guestConn}} {
		frame := spaceReadBattleKind(t, tc.conn, "started")
		spaceBattleHP(t, tc.label+" started 帧", frame, hostID, space.BattleMaxHP)
		spaceBattleHP(t, tc.label+" started 帧", frame, guestID, space.BattleMaxHP)
		if frame["room_id"] != roomID || frame["from_id"] != hostID {
			t.Fatalf("%s started 帧 room_id/from_id 错误: %#v", tc.label, frame)
		}
		if frame["practice"] == true {
			t.Fatalf("两人竞技开局不应带 practice=true: %#v", frame)
		}
	}

	// 普通攻击：房主 attack 访客 → 双方收到 kind=hit，伤害与血量取服务端常量（battle.go）。
	if err := hostConn.WriteJSON(map[string]any{
		"type": "battle_action", "action": "attack", "target_id": guestID,
	}); err != nil {
		t.Fatalf("发送攻击失败: %v", err)
	}
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", hostConn}, {"访客", guestConn}} {
		frame := spaceReadBattleKind(t, tc.conn, "hit")
		spaceAssertKeys(t, tc.label+" hit 帧", frame, "from_id", "from_name", "target_id", "action", "damage")
		if frame["from_id"] != hostID || frame["target_id"] != guestID || frame["action"] != "attack" {
			t.Fatalf("%s hit 帧 from/target/action 错误: %#v", tc.label, frame)
		}
		if got := frame["damage"].(float64); int(got) != space.BattleAttackDamage {
			t.Fatalf("%s hit 帧 damage = %v，期望 %d", tc.label, got, space.BattleAttackDamage)
		}
		spaceBattleHP(t, tc.label+" hit 帧", frame, guestID, space.BattleMaxHP-space.BattleAttackDamage)
		spaceBattleHP(t, tc.label+" hit 帧", frame, hostID, space.BattleMaxHP)
	}

	// 冷却（battle.go：now < nextAttackAt 返回 ErrBattleCooldown，WS 层只回发送者 error 帧、不广播）：
	// 紧接着再 attack 同一目标 → 房主收到 type=error 且 detail 为冷却文案；访客不收到新的 battle 帧，
	// 用访客随后 guard 帧的第一帧性证明（若冷却误广播 hit，访客第一帧会是 hit 且血量再掉）。
	// 本用例经 Config.Clock 注入可控时钟且开局后未推进，时刻冻结：立即再攻必然仍在冷却内被拒，确定性成立。
	// 格挡后需越过 900ms 冷却再攻，见下方时钟推进（不再真实 sleep）。
	if err := hostConn.WriteJSON(map[string]any{
		"type": "battle_action", "action": "attack", "target_id": guestID,
	}); err != nil {
		t.Fatalf("发送冷却期攻击失败: %v", err)
	}
	errFrame := spaceReadWSType(t, hostConn, "error")
	if !strings.Contains(errFrame["detail"].(string), "冷却") {
		t.Fatalf("冷却期攻击应收到冷却 error 帧: %#v", errFrame)
	}

	// 格挡：访客 guard → 双方收到 kind=guard，血量不变。
	if err := guestConn.WriteJSON(map[string]any{
		"type": "battle_action", "action": "guard",
	}); err != nil {
		t.Fatalf("发送格挡失败: %v", err)
	}
	guestGuard := spaceReadWSType(t, guestConn, "battle")
	if guestGuard["kind"] != "guard" {
		t.Fatalf("访客第一帧 battle 应为 guard（冷却攻击不应广播 hit）: %#v", guestGuard)
	}
	spaceBattleHP(t, "访客 guard 帧", guestGuard, guestID, space.BattleMaxHP-space.BattleAttackDamage)
	hostGuard := spaceReadBattleKind(t, hostConn, "guard")
	if hostGuard["from_id"] != guestID || hostGuard["action"] != "guard" {
		t.Fatalf("房主 guard 帧 from/action 错误: %#v", hostGuard)
	}
	spaceBattleHP(t, "房主 guard 帧", hostGuard, guestID, space.BattleMaxHP-space.BattleAttackDamage)

	// 越过攻击冷却（900ms）但仍在格挡窗（2s）内再攻：伤害减半（battle.go：damage /= 2）。
	// 时钟推进 1s：距 guard 约 1s < 2s 格挡窗、且 > 900ms 攻击冷却，零真实等待。
	clock.Advance(time.Second)
	if err := hostConn.WriteJSON(map[string]any{
		"type": "battle_action", "action": "attack", "target_id": guestID,
	}); err != nil {
		t.Fatalf("发送格挡后攻击失败: %v", err)
	}
	guardedDamage := space.BattleAttackDamage / 2
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", hostConn}, {"访客", guestConn}} {
		frame := spaceReadBattleKind(t, tc.conn, "hit")
		if got := frame["damage"].(float64); int(got) != guardedDamage {
			t.Fatalf("%s 格挡后 hit 帧 damage = %v，期望减半 %d: %#v", tc.label, got, guardedDamage, frame)
		}
		spaceBattleHP(t, tc.label+" 格挡后 hit 帧", frame, guestID, space.BattleMaxHP-space.BattleAttackDamage-guardedDamage)
	}

	// 结束：房主 battle_end → 双方收到 kind=ended，手动结束无 winner_id（battle.go EndBattle 置空）。
	if err := hostConn.WriteJSON(map[string]any{"type": "battle_end"}); err != nil {
		t.Fatalf("发送 battle_end 失败: %v", err)
	}
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", hostConn}, {"访客", guestConn}} {
		frame := spaceReadBattleKind(t, tc.conn, "ended")
		spaceBattleHP(t, tc.label+" ended 帧", frame, guestID, space.BattleMaxHP-space.BattleAttackDamage-guardedDamage)
		if frame["winner_id"] == hostID || frame["winner_id"] == guestID {
			t.Fatalf("手动结束不应带胜者 winner_id: %#v", frame)
		}
	}

	// 单人练习：另建单房开局 → practice=true、dummy_hp 满血；攻击忽略目标打到木桩。
	var solo spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "单人",
		"persona_id":   "hoshino",
	}, &solo); status != http.StatusOK {
		t.Fatalf("创建单人房间失败: %d", status)
	}
	soloConn := spaceDialWS(t, server, solo.RoomID, solo.SelfID)
	spaceReadWSType(t, soloConn, "ready")
	if err := soloConn.WriteJSON(map[string]any{"type": "battle_start"}); err != nil {
		t.Fatalf("发送单人 battle_start 失败: %v", err)
	}
	started := spaceReadBattleKind(t, soloConn, "started")
	spaceAssertKeys(t, "练习 started 帧", started, "practice", "dummy_hp")
	if started["practice"] != true {
		t.Fatalf("单人开局应进入练习模式: %#v", started)
	}
	if got := started["dummy_hp"].(float64); int(got) != space.BattleMaxHP {
		t.Fatalf("木桩初始 dummy_hp = %v，期望 %d", got, space.BattleMaxHP)
	}
	spaceBattleHP(t, "练习 started 帧", started, solo.SelfID, space.BattleMaxHP)

	if err := soloConn.WriteJSON(map[string]any{
		"type": "battle_action", "action": "attack",
	}); err != nil {
		t.Fatalf("发送练习攻击失败: %v", err)
	}
	hit := spaceReadBattleKind(t, soloConn, "hit")
	spaceAssertKeys(t, "练习 hit 帧", hit, "practice", "dummy_hp", "damage")
	if hit["practice"] != true {
		t.Fatalf("练习 hit 帧应带 practice=true: %#v", hit)
	}
	if got := hit["damage"].(float64); int(got) != space.BattleAttackDamage {
		t.Fatalf("练习 hit 帧 damage = %v，期望 %d", got, space.BattleAttackDamage)
	}
	if got := hit["dummy_hp"].(float64); int(got) != space.BattleMaxHP-space.BattleAttackDamage {
		t.Fatalf("练习 hit 帧 dummy_hp = %v，期望 %d", got, space.BattleMaxHP-space.BattleAttackDamage)
	}
	spaceBattleHP(t, "练习 hit 帧", hit, solo.SelfID, space.BattleMaxHP)

	if err := soloConn.WriteJSON(map[string]any{"type": "battle_end"}); err != nil {
		t.Fatalf("发送练习 battle_end 失败: %v", err)
	}
	ended := spaceReadBattleKind(t, soloConn, "ended")
	if ended["practice"] != true {
		t.Fatalf("练习 ended 帧应带 practice=true: %#v", ended)
	}
}
