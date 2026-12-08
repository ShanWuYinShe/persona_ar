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
	if msg.Practice || msg.DummyHP != 0 {
		t.Fatalf("两人及以上应保持竞技对战，不应进入练习模式: %+v", msg)
	}
	if _, err := h.StartBattle(host.RoomID, host.SelfID); err != ErrBattleAlreadyActive {
		t.Fatalf("重复开始应失败，got %v", err)
	}
}

func TestBattleSoloStartsPractice(t *testing.T) {
	h := newTestHub(t)
	solo := h.CreateRoom("单人", "hoshino")
	msg, err := h.StartBattle(solo.RoomID, solo.SelfID)
	if err != nil {
		t.Fatalf("单人房间开始练习失败: %v", err)
	}
	if msg.Kind != "started" || !msg.Practice {
		t.Fatalf("单人开局应进入练习模式: %+v", msg)
	}
	if msg.DummyHP != BattleMaxHP {
		t.Fatalf("训练木桩初始血量应为 %d，got %d", BattleMaxHP, msg.DummyHP)
	}
	if msg.HPs[solo.SelfID] != BattleMaxHP {
		t.Fatalf("练习模式自己仍应满血: %+v", msg.HPs)
	}
	snapshot, err := h.Snapshot(solo.RoomID, solo.SelfID)
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if snapshot.Battle == nil || !snapshot.Battle.Practice || snapshot.Battle.DummyHP != BattleMaxHP {
		t.Fatalf("快照应携带练习模式标记与木桩血量: %+v", snapshot.Battle)
	}
	if _, err := h.StartBattle(solo.RoomID, solo.SelfID); err != ErrBattleAlreadyActive {
		t.Fatalf("重复开始应失败，got %v", err)
	}
}

func TestPracticeAttackDummyAndReset(t *testing.T) {
	h := newTestHub(t)
	solo := h.CreateRoom("单人", "hoshino")
	base := time.Unix(1_700_000_000, 0)
	h.now = func() time.Time { return base }
	if _, err := h.StartBattle(solo.RoomID, solo.SelfID); err != nil {
		t.Fatalf("开始练习失败: %v", err)
	}

	// 练习模式忽略 target_id：空目标也直接结算到木桩。
	msg, err := h.BattleAction(solo.RoomID, solo.SelfID, "", "attack")
	if err != nil {
		t.Fatalf("攻击木桩失败: %v", err)
	}
	if msg.Kind != "hit" || !msg.Practice || msg.Damage != BattleAttackDamage {
		t.Fatalf("木桩受击帧异常: %+v", msg)
	}
	if msg.DummyHP != BattleMaxHP-BattleAttackDamage {
		t.Fatalf("木桩血量结算异常: got %d", msg.DummyHP)
	}
	if msg.HPs[solo.SelfID] != BattleMaxHP {
		t.Fatalf("练习模式不应扣自己的血: %+v", msg.HPs)
	}
	if _, err := h.BattleAction(solo.RoomID, solo.SelfID, "", "attack"); err != ErrBattleCooldown {
		t.Fatalf("攻击冷却应照常生效，got %v", err)
	}

	// 连续攻击到木桩归零：应广播 dummy_down 并重置为满血，对战保持进行中。
	var down *BattleMessage
	for i := 0; i < 30; i++ {
		h.now = func() time.Time {
			return base.Add(time.Duration(i+2) * (BattleAttackCooldown + time.Second))
		}
		msg, err := h.BattleAction(solo.RoomID, solo.SelfID, "p_ignored", "attack")
		if err != nil {
			t.Fatalf("第 %d 次攻击木桩失败: %v", i, err)
		}
		if msg.Kind == "dummy_down" {
			down = msg
			break
		}
		if msg.Kind == "ended" {
			t.Fatalf("练习模式不应自动结束: %+v", msg)
		}
	}
	if down == nil {
		t.Fatalf("木桩应在 30 次攻击内被击倒")
	}
	if down.DummyHP != BattleMaxHP {
		t.Fatalf("木桩倒地后应重置为 %d，got %d", BattleMaxHP, down.DummyHP)
	}
	snapshot, err := h.Snapshot(solo.RoomID, solo.SelfID)
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if snapshot.Battle == nil || !snapshot.Battle.Active || !snapshot.Battle.Practice {
		t.Fatalf("木桩重置后练习应继续: %+v", snapshot.Battle)
	}
}

func TestPracticeGuardAndHostEnd(t *testing.T) {
	h := newTestHub(t)
	solo := h.CreateRoom("单人", "hoshino")
	base := time.Unix(1_700_000_000, 0)
	h.now = func() time.Time { return base }
	if _, err := h.StartBattle(solo.RoomID, solo.SelfID); err != nil {
		t.Fatalf("开始练习失败: %v", err)
	}
	guard, err := h.BattleAction(solo.RoomID, solo.SelfID, "", "guard")
	if err != nil {
		t.Fatalf("练习模式格挡失败: %v", err)
	}
	if guard.Kind != "guard" || !guard.Practice {
		t.Fatalf("格挡帧异常: %+v", guard)
	}
	if guard.HPs[solo.SelfID] != BattleMaxHP {
		t.Fatalf("格挡不应改变自身血量: %+v", guard.HPs)
	}
	if _, err := h.BattleAction(solo.RoomID, solo.SelfID, "", "guard"); err != ErrBattleCooldown {
		t.Fatalf("格挡冷却应照常生效，got %v", err)
	}

	ended, err := h.EndBattle(solo.RoomID, solo.SelfID)
	if err != nil {
		t.Fatalf("房主结束练习失败: %v", err)
	}
	if ended.Kind != "ended" || ended.WinnerID != "" || !ended.Practice {
		t.Fatalf("练习结束帧异常: %+v", ended)
	}
	snapshot, err := h.Snapshot(solo.RoomID, solo.SelfID)
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if snapshot.Battle == nil || snapshot.Battle.Active || !snapshot.Battle.Practice {
		t.Fatalf("练习结束后 active 应为 false 且保留练习标记: %+v", snapshot.Battle)
	}
}

func TestPracticeStaysWhenPeerJoins(t *testing.T) {
	h := newTestHub(t)
	solo := h.CreateRoom("单人", "hoshino")
	if _, err := h.StartBattle(solo.RoomID, solo.SelfID); err != nil {
		t.Fatalf("开始练习失败: %v", err)
	}
	guest, err := h.JoinRoom(solo.Code, "访客", "luna")
	if err != nil {
		t.Fatalf("访客加入失败: %v", err)
	}
	// 第二人加入不自动切换模式：仍是练习，攻击继续打木桩。
	msg, err := h.BattleAction(solo.RoomID, solo.SelfID, guest.SelfID, "attack")
	if err != nil {
		t.Fatalf("练习中攻击失败: %v", err)
	}
	if !msg.Practice || msg.DummyHP != BattleMaxHP-BattleAttackDamage {
		t.Fatalf("第二人加入后应保持练习模式: %+v", msg)
	}
	if msg.HPs[guest.SelfID] != BattleMaxHP {
		t.Fatalf("练习模式不应伤害新加入成员: %+v", msg.HPs)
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
	if _, err := h.BattleAction(host.RoomID, host.SelfID, "", "attack"); err != ErrBattleInvalidTarget {
		t.Fatalf("竞技模式空目标应失败，got %v", err)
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
