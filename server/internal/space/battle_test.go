package space

import (
	"testing"
	"time"
)

func newBattleFixture(t *testing.T) (*Hub, *Session, *Session) {
	t.Helper()
	h := newTestHub(t)
	host := h.CreateRoom("房主", "hoshino")
	guest, err := h.JoinRoom(host.Code, "访客", "luna")
	if err != nil {
		t.Fatalf("访客加入失败: %v", err)
	}
	return h, host, guest
}

func TestBattleStartRules(t *testing.T) {
	h, host, guest := newBattleFixture(t)

	if _, err := h.StartBattle(host.RoomID, guest.SelfID); err != ErrBattleNotHost {
		t.Fatalf("非房主开始对战应失败，got %v", err)
	}
	msg, err := h.StartBattle(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatalf("房主开始对战失败: %v", err)
	}
	if msg.Kind != "started" || msg.HPs[host.SelfID] != BattleMaxHP || msg.HPs[guest.SelfID] != BattleMaxHP {
		t.Fatalf("初始对战状态异常: %+v", msg)
	}
	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != ErrBattleAlreadyActive {
		t.Fatalf("重复开始应失败，got %v", err)
	}
}

func TestBattleNeedsTwoPlayers(t *testing.T) {
	h := newTestHub(t)
	solo := h.CreateRoom("单人", "hoshino")
	if _, err := h.StartBattle(solo.RoomID, solo.SelfID); err != ErrBattleNotEnoughPlayers {
		t.Fatalf("单人房间开始对战应失败，got %v", err)
	}
}

func TestBattleAttackCooldownAndGuard(t *testing.T) {
	h, host, guest := newBattleFixture(t)
	base := time.Unix(1_700_000_000, 0)
	h.now = func() time.Time { return base }
	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("开始对战失败: %v", err)
	}

	msg, err := h.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack")
	if err != nil {
		t.Fatalf("攻击失败: %v", err)
	}
	if msg.Damage != BattleAttackDamage || msg.HPs[guest.SelfID] != BattleMaxHP-BattleAttackDamage {
		t.Fatalf("伤害结算异常: %+v", msg)
	}
	if _, err := h.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack"); err != ErrBattleCooldown {
		t.Fatalf("冷却期内攻击应失败，got %v", err)
	}

	h.now = func() time.Time { return base.Add(BattleAttackCooldown + time.Second) }
	guard, err := h.BattleAction(host.RoomID, guest.SelfID, "", "guard")
	if err != nil || guard.Kind != "guard" {
		t.Fatalf("格挡失败: %v %+v", err, guard)
	}
	if _, err := h.BattleAction(host.RoomID, guest.SelfID, "", "guard"); err != ErrBattleCooldown {
		t.Fatalf("格挡冷却应生效，got %v", err)
	}
	msg, err = h.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack")
	if err != nil {
		t.Fatalf("格挡期内攻击失败: %v", err)
	}
	if msg.Damage != BattleAttackDamage/2 {
		t.Fatalf("格挡应减半伤害，got %d", msg.Damage)
	}

	h.now = func() time.Time { return base.Add(30 * time.Second) }
	if _, err := h.BattleAction(host.RoomID, host.SelfID, host.SelfID, "attack"); err != ErrBattleInvalidTarget {
		t.Fatalf("攻击自己应失败，got %v", err)
	}
	if _, err := h.BattleAction(host.RoomID, host.SelfID, "p_missing", "attack"); err != ErrBattleInvalidTarget {
		t.Fatalf("攻击不存在目标应失败，got %v", err)
	}
}

func TestBattleEndsWithWinner(t *testing.T) {
	h, host, guest := newBattleFixture(t)
	base := time.Unix(1_700_000_000, 0)
	h.now = func() time.Time { return base }
	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("开始对战失败: %v", err)
	}

	var last *BattleMessage
	for i := 0; i < 20; i++ {
		h.now = func() time.Time { return base.Add(time.Duration(i) * (BattleAttackCooldown + time.Second)) }
		msg, err := h.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack")
		if err != nil {
			t.Fatalf("第 %d 次攻击失败: %v", i, err)
		}
		last = msg
		if msg.Kind == "ended" {
			break
		}
	}
	if last == nil || last.Kind != "ended" {
		t.Fatalf("对战应结束，last=%+v", last)
	}
	if last.WinnerID != host.SelfID {
		t.Fatalf("胜者应为房主，got %s", last.WinnerID)
	}
	if _, err := h.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack"); err != ErrBattleNotActive {
		t.Fatalf("结束后攻击应失败，got %v", err)
	}
}

func TestBattleEndAndLeaveCleanup(t *testing.T) {
	h, host, guest := newBattleFixture(t)
	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("开始对战失败: %v", err)
	}
	if _, err := h.EndBattle(host.RoomID, guest.SelfID); err != ErrBattleNotHost {
		t.Fatalf("非房主结束对战应失败，got %v", err)
	}
	if _, err := h.EndBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("房主结束对战失败: %v", err)
	}

	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("再次开始对战失败: %v", err)
	}
	if err := h.LeaveRoom(host.RoomID, guest.SelfID); err != nil {
		t.Fatalf("访客离开失败: %v", err)
	}
	snapshot, err := h.Snapshot(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if snapshot.Battle == nil || snapshot.Battle.Active || snapshot.Battle.WinnerID != host.SelfID {
		t.Fatalf("访客离开后对战应结束且房主获胜，got %+v", snapshot.Battle)
	}
}
