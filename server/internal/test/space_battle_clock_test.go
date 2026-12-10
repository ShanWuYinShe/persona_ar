package test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

// newSpaceTestServerWithClock 与 newSpaceTestServer 相同（独立 Hub、替换 DefaultHub 并在 Cleanup 恢复），
// 只是额外把 clock 注入 Hub 的 Config.Clock；clock 为 nil 时 NewHub 回退真实时钟，行为与生产一致。
func newSpaceTestServerWithClock(t *testing.T, clock func() time.Time) *httptest.Server {
	t.Helper()
	router := setupTestRouter()
	hub := space.NewHub(space.Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour, Clock: clock})
	original := space.DefaultHub
	space.DefaultHub = hub
	t.Cleanup(func() {
		space.DefaultHub = original
		hub.Close()
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server
}

// spaceFakeClock 是对战测试用的可控时钟：Now 读当前时刻，Advance 把时刻往前推。
// Hub 在多条连接 goroutine 里读时钟，故用互斥锁保护；测试推进多少全凭 Advance，零真实等待。
type spaceFakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newSpaceFakeClock() *spaceFakeClock {
	return &spaceFakeClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *spaceFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *spaceFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// spaceClockBattle 是 spaceClockSetupBattle 建好的对战房间：房主 + 若干访客及各自的 WS 连接。
type spaceClockBattle struct {
	roomID     string
	hostID     string
	guestIDs   []string
	hostConn   *websocket.Conn
	guestConns []*websocket.Conn
}

// spaceClockSetupBattle 用可控时钟建房（房主 + numGuests 名访客）、连 WS 并等 ready，
// 再由房主开战并让所有连接读到 started 帧，返回可直接测动作的房间。
func spaceClockSetupBattle(t *testing.T, clock *spaceFakeClock, numGuests int) spaceClockBattle {
	t.Helper()
	server := newSpaceTestServerWithClock(t, clock.Now)

	var created spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "小林",
		"persona_id":   "hoshino",
	}, &created); status != http.StatusOK {
		t.Fatalf("创建房间失败: %d", status)
	}
	result := spaceClockBattle{roomID: created.RoomID, hostID: created.SelfID}
	sessions := []spaceSessionWire{created}
	guests := []struct{ name, persona string }{{"阿澈", "luna"}, {"小满", "hoshino"}, {"老周", "luna"}}
	for i := 0; i < numGuests; i++ {
		var joined spaceSessionWire
		if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/join", map[string]any{
			"code":         created.Code,
			"display_name": guests[i].name,
			"persona_id":   guests[i].persona,
		}, &joined); status != http.StatusOK {
			t.Fatalf("访客加入房间失败: %d", status)
		}
		sessions = append(sessions, joined)
		result.guestIDs = append(result.guestIDs, joined.SelfID)
	}

	conns := make([]*websocket.Conn, 0, len(sessions))
	for _, s := range sessions {
		conn := spaceDialWS(t, server, s.RoomID, s.SelfID)
		spaceReadWSType(t, conn, "ready")
		conns = append(conns, conn)
	}
	result.hostConn = conns[0]
	result.guestConns = conns[1:]

	spaceClockSend(t, result.hostConn, map[string]any{"type": "battle_start"})
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", result.hostConn}, {"访客", result.guestConns[0]}} {
		started := spaceReadBattleKind(t, tc.conn, "started")
		if started["room_id"] != result.roomID || started["from_id"] != result.hostID {
			t.Fatalf("%s started 帧 room_id/from_id 错误: %#v", tc.label, started)
		}
		spaceBattleHP(t, tc.label+" started 帧", started, result.hostID, space.BattleMaxHP)
	}
	for _, conn := range result.guestConns[1:] {
		spaceReadBattleKind(t, conn, "started")
	}
	return result
}

func spaceClockSend(t *testing.T, conn *websocket.Conn, payload map[string]any) {
	t.Helper()
	if err := conn.WriteJSON(payload); err != nil {
		t.Fatalf("发送 WS 消息失败: %v", err)
	}
}

// spaceClockAttack 从 fromConn 发一次 attack；targetID 为空时不带 target_id（练习模式用）。
func spaceClockAttack(t *testing.T, fromConn *websocket.Conn, targetID string) {
	t.Helper()
	payload := map[string]any{"type": "battle_action", "action": "attack"}
	if targetID != "" {
		payload["target_id"] = targetID
	}
	spaceClockSend(t, fromConn, payload)
}

func spaceClockIntField(t *testing.T, label string, frame map[string]any, key string) int {
	t.Helper()
	v, ok := frame[key].(float64)
	if !ok {
		t.Fatalf("%s 的字段 %s 应为数字: %#v", label, key, frame[key])
	}
	return int(v)
}

// spaceClockAssertHit 断言一帧 battle hit 的 from/target/action/damage 与目标血量（客户端契约字段）。
func spaceClockAssertHit(t *testing.T, label string, frame map[string]any, fromID, targetID string, wantDamage, wantTargetHP int) {
	t.Helper()
	if frame["kind"] != "hit" || frame["from_id"] != fromID || frame["target_id"] != targetID || frame["action"] != "attack" {
		t.Fatalf("%s 应为 hit 且 from/target/action 正确: %#v", label, frame)
	}
	if got := spaceClockIntField(t, label, frame, "damage"); got != wantDamage {
		t.Fatalf("%s damage = %d，期望 %d: %#v", label, got, wantDamage, frame)
	}
	spaceBattleHP(t, label, frame, targetID, wantTargetHP)
}

// TestSpaceBattleClockCooldown 用可控时钟确定性覆盖攻击冷却（battle.go：900ms）：
// 冷却内再攻只给攻击者回 error 帧、不广播 hit；时钟越过冷却后攻击成功且血量再降 14。
func TestSpaceBattleClockCooldown(t *testing.T) {
	clock := newSpaceFakeClock()
	b := spaceClockSetupBattle(t, clock, 1)
	guestID := b.guestIDs[0]
	guest := b.guestConns[0]

	// 第一次攻击：双方收到 hit，访客 100 - 14 = 86。
	spaceClockAttack(t, b.hostConn, guestID)
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", b.hostConn}, {"访客", guest}} {
		frame := spaceReadBattleKind(t, tc.conn, "hit")
		spaceClockAssertHit(t, tc.label+" 第一次 hit 帧", frame, b.hostID, guestID, space.BattleAttackDamage, space.BattleMaxHP-space.BattleAttackDamage)
	}

	// 时钟前进 100ms（仍在 900ms 冷却内）再攻击：房主收到冷却 error 帧。
	clock.Advance(100 * time.Millisecond)
	spaceClockAttack(t, b.hostConn, guestID)
	errFrame := spaceReadWSType(t, b.hostConn, "error")
	if detail, _ := errFrame["detail"].(string); !strings.Contains(detail, "冷却") {
		t.Fatalf("冷却期攻击应收到冷却 error 帧: %#v", errFrame)
	}

	// 再前进 1s（累计 1.1s，越过冷却）：攻击成功，访客血量再降 14 到 72。
	// 访客下一帧 battle 直接读第一帧断言：若冷却期攻击误广播 hit，这里会多出一帧把血量对不上。
	clock.Advance(time.Second)
	spaceClockAttack(t, b.hostConn, guestID)
	hostFrame := spaceReadBattleKind(t, b.hostConn, "hit")
	spaceClockAssertHit(t, "房主 第二次 hit 帧", hostFrame, b.hostID, guestID, space.BattleAttackDamage, space.BattleMaxHP-2*space.BattleAttackDamage)
	guestFrame := spaceReadWSType(t, guest, "battle")
	spaceClockAssertHit(t, "访客 第二次 hit 帧（冷却期攻击不应先广播）", guestFrame, b.hostID, guestID, space.BattleAttackDamage, space.BattleMaxHP-2*space.BattleAttackDamage)
}

// TestSpaceBattleClockGuardWindow 用可控时钟覆盖格挡窗口（battle.go：格挡 2s 内伤害减半）：
// 访客格挡后 1s 内挨打只掉 7；时钟越过格挡窗后挨打恢复全伤 14。
func TestSpaceBattleClockGuardWindow(t *testing.T) {
	clock := newSpaceFakeClock()
	b := spaceClockSetupBattle(t, clock, 1)
	guestID := b.guestIDs[0]
	guest := b.guestConns[0]

	// 访客格挡：双方收到 kind=guard 且血量不额外变化（都还是满血）。
	spaceClockSend(t, guest, map[string]any{"type": "battle_action", "action": "guard"})
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", b.hostConn}, {"访客", guest}} {
		frame := spaceReadBattleKind(t, tc.conn, "guard")
		if frame["from_id"] != guestID || frame["action"] != "guard" {
			t.Fatalf("%s guard 帧 from/action 错误: %#v", tc.label, frame)
		}
		spaceBattleHP(t, tc.label+" guard 帧", frame, guestID, space.BattleMaxHP)
	}

	// 前进 1s（仍在 2s 格挡窗内）：房主攻击伤害减半，访客 100 - 7 = 93。
	clock.Advance(time.Second)
	spaceClockAttack(t, b.hostConn, guestID)
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", b.hostConn}, {"访客", guest}} {
		frame := spaceReadBattleKind(t, tc.conn, "hit")
		spaceClockAssertHit(t, tc.label+" 格挡中 hit 帧", frame, b.hostID, guestID, space.BattleAttackDamage/2, space.BattleMaxHP-space.BattleAttackDamage/2)
	}

	// 再前进 5s（越过 2s 格挡窗）：房主攻击恢复全伤 14，访客 93 - 14 = 79。
	clock.Advance(5 * time.Second)
	spaceClockAttack(t, b.hostConn, guestID)
	for _, tc := range []struct {
		label string
		conn  *websocket.Conn
	}{{"房主", b.hostConn}, {"访客", guest}} {
		frame := spaceReadBattleKind(t, tc.conn, "hit")
		spaceClockAssertHit(t, tc.label+" 格挡过期 hit 帧", frame, b.hostID, guestID, space.BattleAttackDamage, space.BattleMaxHP-space.BattleAttackDamage/2-space.BattleAttackDamage)
	}
}

// TestSpaceBattleClockArenaDownAndEnded 用可控时钟快速推进连击，补齐竞技致胜帧覆盖。
// battle.go 语义：目标血量归零时 kind=down；若场上仅剩 1 人存活，同一帧直接改判 kind=ended 并带 winner_id，
// 不会先发 down 再发 ended。因此本用例用 3 人房：首杀断言 down（无 winner_id、战斗继续），
// 次杀断言 ended 且 winner_id 为存活的房主；2 人房致命一击只发 ended，见 PR 遗留说明。
func TestSpaceBattleClockArenaDownAndEnded(t *testing.T) {
	clock := newSpaceFakeClock()
	b := spaceClockSetupBattle(t, clock, 2)
	firstID, secondID := b.guestIDs[0], b.guestIDs[1]
	firstConn, secondConn := b.guestConns[0], b.guestConns[1]

	// 房主连续攻击同一名访客：每次先把时钟推过 900ms 冷却，前 7 次普通 hit，血量按 14 递减。
	kill := func(targetID string, wantKind string, assertConns ...*websocket.Conn) map[string]any {
		t.Helper()
		for i := 1; i <= 7; i++ {
			// 每击前先推过冷却：第二次击杀的第一击同样要跨过上一击的冷却窗。
			clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
			spaceClockAttack(t, b.hostConn, targetID)
			frame := spaceReadBattleKind(t, b.hostConn, "hit")
			spaceClockAssertHit(t, "房主连击 hit 帧", frame, b.hostID, targetID, space.BattleAttackDamage, space.BattleMaxHP-i*space.BattleAttackDamage)
		}
		// 第 8 次：访客仅剩 2 点血，归零判负。
		clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
		spaceClockAttack(t, b.hostConn, targetID)
		final := spaceReadBattleKind(t, b.hostConn, wantKind)
		if final["from_id"] != b.hostID || final["target_id"] != targetID || final["action"] != "attack" {
			t.Fatalf("房主 %s 帧 from/target/action 错误: %#v", wantKind, final)
		}
		if got := spaceClockIntField(t, "房主 "+wantKind+" 帧", final, "damage"); got != space.BattleAttackDamage {
			t.Fatalf("房主 %s 帧 damage = %d，期望 %d: %#v", wantKind, got, space.BattleAttackDamage, final)
		}
		spaceBattleHP(t, "房主 "+wantKind+" 帧", final, targetID, 0)
		spaceBattleHP(t, "房主 "+wantKind+" 帧", final, b.hostID, space.BattleMaxHP)
		// 房主之外的每条连接（目标本人 + 另一名访客）都应收到同一终局帧；被击倒者的残留连接只按 kind 跳帧读取，不回绕。
		for _, conn := range assertConns {
			frame := spaceReadBattleKind(t, conn, wantKind)
			spaceBattleHP(t, "旁观连接 "+wantKind+" 帧", frame, targetID, 0)
		}
		return final
	}

	// 首杀第一名访客：仍有 2 人存活（房主 + 第二名访客），广播 kind=down 且无 winner_id。
	down := kill(firstID, "down", firstConn, secondConn)
	if wid, ok := down["winner_id"]; ok && wid != "" {
		t.Fatalf("首杀 down 帧不应带 winner_id: %#v", down)
	}
	spaceBattleHP(t, "第二名访客 down 帧", down, secondID, space.BattleMaxHP)

	// 再杀第二名访客：场上仅剩房主，同一击广播 kind=ended 且 winner_id 为房主。
	ended := kill(secondID, "ended", secondConn, firstConn)
	if ended["winner_id"] != b.hostID {
		t.Fatalf("ended 帧 winner_id 应为存活的房主 %s: %#v", b.hostID, ended)
	}
	spaceBattleHP(t, "ended 帧", ended, firstID, 0)
	spaceBattleHP(t, "ended 帧", ended, secondID, 0)

	// 结束后战斗已停：再攻击只回「对战尚未开始」error 帧，不再广播 hit。
	clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
	spaceClockAttack(t, b.hostConn, secondID)
	errFrame := spaceReadWSType(t, b.hostConn, "error")
	if detail, _ := errFrame["detail"].(string); !strings.Contains(detail, "尚未开始") {
		t.Fatalf("战后攻击应收到未开始 error 帧: %#v", errFrame)
	}
}

// TestSpaceBattleClockPracticeDummyDown 用可控时钟推进连击，覆盖练习木桩归零帧（battle.go 最后一段）：
// 第 8 次攻击打掉木桩最后 2 点血 → kind=dummy_down、dummy_hp 重置回满血 100；再打一击验证从满血续降。
func TestSpaceBattleClockPracticeDummyDown(t *testing.T) {
	clock := newSpaceFakeClock()
	server := newSpaceTestServerWithClock(t, clock.Now)

	var solo spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "单人",
		"persona_id":   "hoshino",
	}, &solo); status != http.StatusOK {
		t.Fatalf("创建单人房间失败: %d", status)
	}
	soloConn := spaceDialWS(t, server, solo.RoomID, solo.SelfID)
	spaceReadWSType(t, soloConn, "ready")
	spaceClockSend(t, soloConn, map[string]any{"type": "battle_start"})
	started := spaceReadBattleKind(t, soloConn, "started")
	if started["practice"] != true {
		t.Fatalf("单人开局应进入练习模式: %#v", started)
	}
	if got := spaceClockIntField(t, "练习 started 帧", started, "dummy_hp"); got != space.BattleMaxHP {
		t.Fatalf("木桩初始 dummy_hp = %d，期望 %d", got, space.BattleMaxHP)
	}

	// 前 7 次攻击：每次先推过冷却，kind=hit，dummy_hp 从 100 按 14 递减到最后 2。
	for i := 1; i <= 7; i++ {
		if i > 1 {
			clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
		}
		spaceClockAttack(t, soloConn, "")
		frame := spaceReadBattleKind(t, soloConn, "hit")
		if frame["practice"] != true || frame["from_id"] != solo.SelfID || frame["action"] != "attack" {
			t.Fatalf("练习 hit 帧 practice/from/action 错误: %#v", frame)
		}
		if got := spaceClockIntField(t, "练习 hit 帧", frame, "damage"); got != space.BattleAttackDamage {
			t.Fatalf("练习 hit 帧 damage = %d，期望 %d: %#v", got, space.BattleAttackDamage, frame)
		}
		if got, want := spaceClockIntField(t, "练习 hit 帧", frame, "dummy_hp"), space.BattleMaxHP-i*space.BattleAttackDamage; got != want {
			t.Fatalf("第 %d 次练习攻击后 dummy_hp = %d，期望 %d: %#v", i, got, want, frame)
		}
		spaceBattleHP(t, "练习 hit 帧", frame, solo.SelfID, space.BattleMaxHP)
	}

	// 第 8 次：木桩仅剩 2 点血，归零后立即重置满血并广播 dummy_down。
	clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
	spaceClockAttack(t, soloConn, "")
	down := spaceReadBattleKind(t, soloConn, "dummy_down")
	if down["practice"] != true || down["from_id"] != solo.SelfID || down["action"] != "attack" {
		t.Fatalf("dummy_down 帧 practice/from/action 错误: %#v", down)
	}
	if got := spaceClockIntField(t, "dummy_down 帧", down, "damage"); got != space.BattleAttackDamage {
		t.Fatalf("dummy_down 帧 damage = %d，期望 %d: %#v", got, space.BattleAttackDamage, down)
	}
	if got := spaceClockIntField(t, "dummy_down 帧", down, "dummy_hp"); got != space.BattleMaxHP {
		t.Fatalf("dummy_down 后 dummy_hp 应重置为满血 %d，实际 %d: %#v", space.BattleMaxHP, got, down)
	}
	spaceBattleHP(t, "dummy_down 帧", down, solo.SelfID, space.BattleMaxHP)

	// 重置后继续攻击：从满血续降，dummy_hp = 100 - 14 = 86。
	clock.Advance(space.BattleAttackCooldown + 100*time.Millisecond)
	spaceClockAttack(t, soloConn, "")
	after := spaceReadBattleKind(t, soloConn, "hit")
	if got := spaceClockIntField(t, "重置后 hit 帧", after, "dummy_hp"); got != space.BattleMaxHP-space.BattleAttackDamage {
		t.Fatalf("重置后 hit 帧 dummy_hp = %d，期望 %d: %#v", got, space.BattleMaxHP-space.BattleAttackDamage, after)
	}
}
