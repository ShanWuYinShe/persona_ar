package space

import (
	"encoding/json"
	"errors"
	"time"
)

// 对战 v1 规则：固定伤害、短冷却、格挡减伤；胜负由服务端裁定后广播。
const (
	// BattleMaxHP 满血血量。
	BattleMaxHP = 100
	// BattleAttackDamage 每次普通攻击的基础伤害。
	BattleAttackDamage = 14
	// BattleAttackCooldown 两次攻击之间的最小间隔。
	BattleAttackCooldown = 900 * time.Millisecond
	// BattleGuardDuration 格挡减伤持续时间。
	BattleGuardDuration = 2 * time.Second
	// BattleGuardCooldown 两次格挡之间的最小间隔。
	BattleGuardCooldown = 5 * time.Second
)

// 对战相关错误。
var (
	ErrBattleNotHost          = errors.New("只有房主可以开始或结束对战")
	ErrBattleAlreadyActive    = errors.New("对战已经开始")
	ErrBattleNotActive        = errors.New("对战尚未开始")
	ErrBattleNotEnoughPlayers = errors.New("房间至少需要 2 名成员才能开始对战")
	ErrBattleCooldown         = errors.New("技能冷却中，请稍候")
	ErrBattleInvalidTarget    = errors.New("攻击目标无效")
	ErrBattleTargetDead       = errors.New("目标已经倒下")
	ErrBattleDefeated         = errors.New("你已经倒下，无法行动")
	ErrBattleUnknownAction    = errors.New("不支持的对战动作")
)

// BattleState 房间对战状态；Active 为 false 表示上一局已结束。
type BattleState struct {
	Active    bool           `json:"active"`
	StartedAt int64          `json:"started_at"`
	EndedAt   int64          `json:"ended_at,omitempty"`
	WinnerID  string         `json:"winner_id,omitempty"`
	HPs       map[string]int `json:"hps"`
}

func (b *BattleState) clone() *BattleState {
	if b == nil {
		return nil
	}
	copy := *b
	copy.HPs = make(map[string]int, len(b.HPs))
	for id, hp := range b.HPs {
		copy.HPs[id] = hp
	}
	return &copy
}

// BattleMessage 对战下行帧：started / hit / down / ended / guard。
type BattleMessage struct {
	Type     string         `json:"type"`
	Kind     string         `json:"kind"`
	RoomID   string         `json:"room_id"`
	FromID   string         `json:"from_id,omitempty"`
	FromName string         `json:"from_name,omitempty"`
	TargetID string         `json:"target_id,omitempty"`
	Action   string         `json:"action,omitempty"`
	Damage   int            `json:"damage,omitempty"`
	HPs      map[string]int `json:"hps"`
	WinnerID string         `json:"winner_id,omitempty"`
	At       int64          `json:"at"`
}

func battleHPs(r *room) map[string]int {
	hps := make(map[string]int, len(r.participants))
	for id, p := range r.participants {
		hps[id] = p.battleHP
	}
	return hps
}

func battleAliveCount(r *room) int {
	alive := 0
	for _, p := range r.participants {
		if p.battleAlive {
			alive++
		}
	}
	return alive
}

func battleLastAliveID(r *room) string {
	for _, p := range orderedParticipants(r) {
		if p.battleAlive {
			return p.id
		}
	}
	return ""
}

func (h *Hub) broadcastBattleLocked(r *room, msg *BattleMessage) {
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, p := range orderedParticipants(r) {
		deliver(p, payload)
	}
}

// StartBattle 由房主发起：所有在场成员满血入场。
func (h *Hub) StartBattle(roomID, byID string) (*BattleMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	p := r.participants[byID]
	if p == nil {
		return nil, ErrParticipantNotFound
	}
	if !p.isHost {
		return nil, ErrBattleNotHost
	}
	if r.battle != nil && r.battle.Active {
		return nil, ErrBattleAlreadyActive
	}
	if len(r.participants) < 2 {
		return nil, ErrBattleNotEnoughPlayers
	}

	now := h.now().UnixMilli()
	for _, q := range r.participants {
		q.battleHP = BattleMaxHP
		q.battleAlive = true
		q.guardUntil = 0
		q.nextAttackAt = 0
		q.nextGuardAt = 0
	}
	r.battle = &BattleState{Active: true, StartedAt: now, HPs: battleHPs(r)}

	msg := &BattleMessage{
		Type:     "battle",
		Kind:     "started",
		RoomID:   r.id,
		FromID:   p.id,
		FromName: p.displayName,
		HPs:      battleHPs(r),
		At:       now,
	}
	h.broadcastBattleLocked(r, msg)
	return msg, nil
}

// BattleAction 处理攻击或格挡；冷却、目标合法性都由服务端裁定。
func (h *Hub) BattleAction(roomID, fromID, targetID, action string) (*BattleMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	p := r.participants[fromID]
	if p == nil {
		return nil, ErrParticipantNotFound
	}
	b := r.battle
	if b == nil || !b.Active {
		return nil, ErrBattleNotActive
	}
	if !p.battleAlive {
		return nil, ErrBattleDefeated
	}

	now := h.now().UnixMilli()
	switch action {
	case "guard":
		if now < p.nextGuardAt {
			return nil, ErrBattleCooldown
		}
		p.nextGuardAt = now + BattleGuardCooldown.Milliseconds()
		p.guardUntil = now + BattleGuardDuration.Milliseconds()
		b.HPs = battleHPs(r)
		msg := &BattleMessage{
			Type:     "battle",
			Kind:     "guard",
			RoomID:   r.id,
			FromID:   p.id,
			FromName: p.displayName,
			Action:   "guard",
			HPs:      battleHPs(r),
			At:       now,
		}
		h.broadcastBattleLocked(r, msg)
		return msg, nil
	case "attack":
		if now < p.nextAttackAt {
			return nil, ErrBattleCooldown
		}
		if targetID == "" || targetID == fromID {
			return nil, ErrBattleInvalidTarget
		}
		t := r.participants[targetID]
		if t == nil {
			return nil, ErrBattleInvalidTarget
		}
		if !t.battleAlive {
			return nil, ErrBattleTargetDead
		}

		damage := BattleAttackDamage
		if now < t.guardUntil {
			damage /= 2
		}
		p.nextAttackAt = now + BattleAttackCooldown.Milliseconds()
		t.battleHP -= damage
		if t.battleHP <= 0 {
			t.battleHP = 0
			t.battleAlive = false
		}
		b.HPs = battleHPs(r)

		kind := "hit"
		winnerID := ""
		if !t.battleAlive {
			kind = "down"
			if battleAliveCount(r) <= 1 {
				winnerID = battleLastAliveID(r)
				b.Active = false
				b.EndedAt = now
				b.WinnerID = winnerID
				kind = "ended"
			}
		}
		msg := &BattleMessage{
			Type:     "battle",
			Kind:     kind,
			RoomID:   r.id,
			FromID:   p.id,
			FromName: p.displayName,
			TargetID: t.id,
			Action:   "attack",
			Damage:   damage,
			HPs:      battleHPs(r),
			WinnerID: winnerID,
			At:       now,
		}
		h.broadcastBattleLocked(r, msg)
		return msg, nil
	default:
		return nil, ErrBattleUnknownAction
	}
}

// EndBattle 由房主提前结束对战（例如有人要离开房间）。
func (h *Hub) EndBattle(roomID, byID string) (*BattleMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	p := r.participants[byID]
	if p == nil {
		return nil, ErrParticipantNotFound
	}
	if !p.isHost {
		return nil, ErrBattleNotHost
	}
	b := r.battle
	if b == nil || !b.Active {
		return nil, ErrBattleNotActive
	}
	now := h.now().UnixMilli()
	b.Active = false
	b.EndedAt = now
	b.WinnerID = ""
	msg := &BattleMessage{
		Type:   "battle",
		Kind:   "ended",
		RoomID: r.id,
		FromID: p.id,
		HPs:    battleHPs(r),
		At:     now,
	}
	h.broadcastBattleLocked(r, msg)
	return msg, nil
}

// battleOnParticipantRemovedLocked 在成员退出后裁定对战胜负，避免战斗卡死。
func (h *Hub) battleOnParticipantRemovedLocked(r *room) {
	if r.battle == nil || !r.battle.Active {
		return
	}
	if battleAliveCount(r) > 1 {
		return
	}
	now := h.now().UnixMilli()
	winnerID := battleLastAliveID(r)
	r.battle.Active = false
	r.battle.EndedAt = now
	r.battle.WinnerID = winnerID
	r.battle.HPs = battleHPs(r)
	h.broadcastBattleLocked(r, &BattleMessage{
		Type:     "battle",
		Kind:     "ended",
		RoomID:   r.id,
		HPs:      battleHPs(r),
		WinnerID: winnerID,
		At:       now,
	})
}
