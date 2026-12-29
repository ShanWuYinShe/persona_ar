package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ShanWuYinShe/persona_ar/server/internal/redisstate"
)

const (
	redisSpaceLockTTL        = 10 * time.Second
	redisSpaceLockWait       = 2 * time.Second
	redisSpaceOpTimeout      = 3 * time.Second
	redisSpacePresenceTTL    = 45 * time.Second
	redisSpaceHeartbeatEvery = 15 * time.Second
)

var redisUnlockScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`)

type redisSpaceEvent struct {
	Kind    string          `json:"kind"`
	RoomID  string          `json:"room_id"`
	ConnID  string          `json:"conn_id,omitempty"`
	Targets []string        `json:"targets,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type redisUserIndex struct {
	RoomID        string `json:"room_id"`
	ParticipantID string `json:"participant_id"`
}

type redisPoseThrottle struct {
	last    time.Time
	pending []byte
	timer   *time.Timer
}

// RedisHub 把房间事实放在 Redis，每个实例只保留本地 WebSocket 队列；
// 状态变化通过 Pub/Sub 唤醒各实例生成个性化快照并投递。
type RedisHub struct {
	cfg     Config
	now     func() time.Time
	client  *redis.Client
	prefix  string
	eventCh string
	pubsub  *redis.PubSub
	stop    chan struct{}
	once    sync.Once
	wg      sync.WaitGroup

	localMu sync.Mutex
	local   map[string]map[string]*redisSubscription // roomID -> connID -> sub

	poseMu sync.Mutex
	poses  map[string]*redisPoseThrottle // roomID+participantID

	errMu      sync.Mutex
	lastErrLog time.Time
}

func NewRedisHub(ctx context.Context, store *redisstate.Store, cfg Config) (*RedisHub, error) {
	if store == nil || store.Client() == nil {
		return nil, fmt.Errorf("space redis store 未初始化")
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = defaultSweepInterval
	}
	if cfg.EmptyRoomTTL < 0 {
		cfg.EmptyRoomTTL = defaultEmptyRoomTTL
	}
	nowFn := time.Now
	if cfg.Clock != nil {
		nowFn = cfg.Clock
	}
	prefix := store.Prefix()
	hub := &RedisHub{
		cfg:     cfg,
		now:     nowFn,
		client:  store.Client(),
		prefix:  prefix,
		eventCh: prefix + "{space}:events",
		stop:    make(chan struct{}),
		local:   make(map[string]map[string]*redisSubscription),
		poses:   make(map[string]*redisPoseThrottle),
	}
	pubsub := hub.client.Subscribe(ctx, hub.eventCh)
	if _, err := pubsub.Receive(ctx); err != nil {
		_ = pubsub.Close()
		return nil, fmt.Errorf("订阅 Space Redis 频道: %w", err)
	}
	hub.pubsub = pubsub
	hub.wg.Add(2)
	go hub.eventLoop()
	go hub.sweepLoop()
	return hub, nil
}

func (h *RedisHub) Close() {
	if h == nil {
		return
	}
	h.once.Do(func() {
		h.localMu.Lock()
		subs := make([]*redisSubscription, 0)
		for _, roomSubs := range h.local {
			for _, sub := range roomSubs {
				subs = append(subs, sub)
			}
		}
		h.localMu.Unlock()
		for _, sub := range subs {
			sub.close()
		}
		close(h.stop)
		_ = h.pubsub.Close()
		h.wg.Wait()
	})
}

func (h *RedisHub) sweepLoop() {
	defer h.wg.Done()
	ticker := time.NewTicker(h.cfg.SweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-ticker.C:
			h.Sweep()
		}
	}
}

// Sweep 清理超时离线在线标记（实例崩溃遗留）及空房间 TTL。
func (h *RedisHub) Sweep() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	index, err := h.client.HGetAll(ctx, h.indexKey()).Result()
	if err != nil {
		h.logBackendError("sweep index", err)
		return
	}
	for _, roomID := range sortedRoomIDs(index) {
		if err := h.sweepRoom(ctx, roomID); err != nil && !errors.Is(err, ErrRoomNotFound) {
			h.logBackendError("sweep room "+roomID, err)
		}
	}
}

func (h *RedisHub) sweepRoom(ctx context.Context, roomID string) error {
	r, err := h.loadRoom(ctx, roomID)
	if errors.Is(err, ErrRoomNotFound) {
		if err := h.client.HDel(ctx, h.indexKey(), redisRoomField(roomID)).Err(); err != nil {
			return h.backendError("remove stale room index", err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	for _, p := range orderedParticipants(r) {
		connID := participantConnID(p)
		if connID == "" {
			continue
		}
		if _, err := h.removeParticipant(ctx, roomID, p.id, connID, true); err != nil &&
			!errors.Is(err, ErrParticipantNotFound) && !errors.Is(err, ErrRoomNotFound) {
			return err
		}
	}

	r, err = h.loadRoom(ctx, roomID)
	if errors.Is(err, ErrRoomNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(r.participants) > 0 {
		return nil
	}
	if r.emptySince.IsZero() {
		if err := h.withRoomLock(ctx, roomID, func() error {
			current, err := h.loadRoom(ctx, roomID)
			if err != nil {
				return err
			}
			if len(current.participants) == 0 && current.emptySince.IsZero() {
				current.emptySince = h.now()
				return h.saveRoom(ctx, current)
			}
			return nil
		}); err != nil {
			return err
		}
		return nil
	}
	if h.now().Sub(r.emptySince) < h.cfg.EmptyRoomTTL {
		return nil
	}
	return h.deleteEmptyRoom(ctx, roomID)
}

func (h *RedisHub) deleteEmptyRoom(ctx context.Context, roomID string) error {
	return h.withGlobalLock(ctx, func() error {
		return h.withRoomLock(ctx, roomID, func() error {
			r, err := h.loadRoom(ctx, roomID)
			if errors.Is(err, ErrRoomNotFound) {
				return h.client.HDel(ctx, h.indexKey(), redisRoomField(roomID)).Err()
			}
			if err != nil {
				return err
			}
			if len(r.participants) > 0 || r.emptySince.IsZero() ||
				h.now().Sub(r.emptySince) < h.cfg.EmptyRoomTTL {
				return nil
			}
			_, err = h.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Del(ctx, h.roomKey(roomID))
				pipe.HDel(ctx, h.indexKey(), redisRoomField(roomID), redisCodeField(r.code))
				return nil
			})
			if err != nil {
				return h.backendError("delete empty room", err)
			}
			return nil
		})
	})
}

func (h *RedisHub) eventLoop() {
	defer h.wg.Done()
	ch := h.pubsub.Channel()
	for {
		select {
		case <-h.stop:
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			var event redisSpaceEvent
			if err := json.Unmarshal([]byte(msg.Payload), &event); err != nil {
				h.logBackendError("decode event", err)
				continue
			}
			h.handleEvent(event)
		}
	}
}

func (h *RedisHub) handleEvent(event redisSpaceEvent) {
	switch event.Kind {
	case "snapshot":
		for _, sub := range h.localSubs(event.RoomID) {
			snapshot, err := h.snapshotForConnection(event.RoomID, sub.participantID, sub.connID)
			if err != nil {
				if errors.Is(err, ErrSpaceUnavailable) {
					continue
				}
				sub.closeRemote()
				continue
			}
			payload, err := json.Marshal(SnapshotMessage{Type: "snapshot", Snapshot: snapshot})
			if err == nil {
				h.deliverConnector(event.RoomID, sub.connID, payload)
			}
		}
	case "kick":
		h.localMu.Lock()
		var target *redisSubscription
		for _, sub := range h.local[event.RoomID] {
			if sub.connID == event.ConnID {
				target = sub
				break
			}
		}
		h.localMu.Unlock()
		if target != nil {
			target.closeRemote()
		}
	case "deliver":
		h.deliverEvent(event.RoomID, event.Targets, event.Payload)
	}
}

func (h *RedisHub) publish(event redisSpaceEvent) {
	payload, err := json.Marshal(event)
	if err != nil {
		h.logBackendError("encode event", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), redisSpaceOpTimeout)
	defer cancel()
	if err := h.client.Publish(ctx, h.eventCh, payload).Err(); err != nil {
		h.logBackendError("publish event", err)
	}
}

func (h *RedisHub) publishSnapshot(roomID string) {
	h.publish(redisSpaceEvent{Kind: "snapshot", RoomID: roomID})
}

func (h *RedisHub) publishKick(roomID, connID string) {
	if connID != "" {
		h.publish(redisSpaceEvent{Kind: "kick", RoomID: roomID, ConnID: connID})
	}
}

func (h *RedisHub) publishDeliver(roomID string, targets []string, payload []byte) {
	h.publish(redisSpaceEvent{
		Kind:    "deliver",
		RoomID:  roomID,
		Targets: targets,
		Payload: append(json.RawMessage(nil), payload...),
	})
}

func (h *RedisHub) localSubs(roomID string) []*redisSubscription {
	h.localMu.Lock()
	defer h.localMu.Unlock()
	out := make([]*redisSubscription, 0, len(h.local[roomID]))
	for _, sub := range h.local[roomID] {
		out = append(out, sub)
	}
	return out
}

func (h *RedisHub) deliverEvent(roomID string, targets []string, payload []byte) {
	var allowed map[string]struct{}
	if len(targets) > 0 {
		allowed = make(map[string]struct{}, len(targets))
		for _, id := range targets {
			allowed[id] = struct{}{}
		}
	}
	h.localMu.Lock()
	defer h.localMu.Unlock()
	for _, sub := range h.local[roomID] {
		if allowed != nil {
			if _, ok := allowed[sub.participantID]; !ok {
				continue
			}
		}
		deliverBytes(sub.messages, payload)
	}
}

func (h *RedisHub) deliverConnector(roomID, connID string, payload []byte) bool {
	h.localMu.Lock()
	defer h.localMu.Unlock()
	sub := h.local[roomID][connID]
	if sub == nil {
		return false
	}
	deliverBytes(sub.messages, payload)
	return true
}

func deliverBytes(ch chan []byte, payload []byte) {
	select {
	case ch <- payload:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- payload:
	default:
	}
}

type redisSubscription struct {
	hub           *RedisHub
	roomID        string
	participantID string
	connID        string
	messages      chan []byte
	stopHeartbeat chan struct{}
	closeOnce     sync.Once
	stopOnce      sync.Once
}

func (s *redisSubscription) push(payload []byte) bool {
	return s.hub.deliverConnector(s.roomID, s.connID, payload)
}

func (s *redisSubscription) close() {
	s.closeOnce.Do(func() { s.hub.disconnect(s) })
}

func (s *redisSubscription) closeRemote() {
	s.closeOnce.Do(func() { s.hub.removeLocal(s) })
}

func (s *redisSubscription) stopHeartbeatLoop() {
	s.stopOnce.Do(func() { close(s.stopHeartbeat) })
}

func (h *RedisHub) registerLocal(sub *redisSubscription) {
	h.localMu.Lock()
	if h.local[sub.roomID] == nil {
		h.local[sub.roomID] = make(map[string]*redisSubscription)
	}
	h.local[sub.roomID][sub.connID] = sub
	h.localMu.Unlock()
	h.wg.Add(1)
	go h.heartbeatLoop(sub)
}

func (h *RedisHub) removeLocal(sub *redisSubscription) {
	h.localMu.Lock()
	if roomSubs := h.local[sub.roomID]; roomSubs != nil && roomSubs[sub.connID] == sub {
		delete(roomSubs, sub.connID)
		if len(roomSubs) == 0 {
			delete(h.local, sub.roomID)
		}
		close(sub.messages)
	}
	h.localMu.Unlock()
	sub.stopHeartbeatLoop()
	h.clearPoseThrottle(sub.roomID, sub.participantID)
}

func (h *RedisHub) heartbeatLoop(sub *redisSubscription) {
	defer h.wg.Done()
	ticker := time.NewTicker(redisSpaceHeartbeatEvery)
	defer ticker.Stop()
	for {
		select {
		case <-sub.stopHeartbeat:
			return
		case <-h.stop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), redisSpaceOpTimeout)
			err := h.client.Set(ctx, h.presenceKey(sub.roomID, sub.participantID),
				sub.connID, redisSpacePresenceTTL).Err()
			cancel()
			if err != nil {
				h.logBackendError("refresh presence", err)
			}
		}
	}
}

func (h *RedisHub) disconnect(sub *redisSubscription) {
	h.removeLocal(sub)
	if err := h.removeParticipantForConnection(sub.roomID, sub.participantID, sub.connID); err != nil &&
		!errors.Is(err, ErrRoomNotFound) && !errors.Is(err, ErrParticipantNotFound) {
		h.logBackendError("disconnect participant", err)
	}
}

func (h *RedisHub) opContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), redisSpaceOpTimeout)
}

func (h *RedisHub) indexKey() string {
	return h.prefix + "{space}:index"
}

func (h *RedisHub) roomKey(roomID string) string {
	return h.prefix + "{space}:room:" + roomID
}

func (h *RedisHub) lockKey(name string) string {
	return h.prefix + "{space}:lock:" + name
}

func (h *RedisHub) presenceKey(roomID, participantID string) string {
	return h.prefix + "{space}:presence:" + roomID + ":" + participantID
}

func (h *RedisHub) acquireLock(ctx context.Context, name string) (string, error) {
	token := randomHex(16)
	key := h.lockKey(name)
	deadline := time.Now().Add(redisSpaceLockWait)
	for {
		ok, err := h.client.SetNX(ctx, key, token, redisSpaceLockTTL).Result()
		if err != nil {
			return "", err
		}
		if ok {
			return token, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("space lock busy: %s", name)
		}
		timer := time.NewTimer(15 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func (h *RedisHub) releaseLock(name, token string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = redisUnlockScript.Run(ctx, h.client, []string{h.lockKey(name)}, token).Err()
}

func (h *RedisHub) logBackendError(op string, err error) {
	h.errMu.Lock()
	defer h.errMu.Unlock()
	if time.Since(h.lastErrLog) < 30*time.Second {
		return
	}
	h.lastErrLog = time.Now()
	log.Printf("[Space Redis] %s 失败: %v", op, err)
}

func (h *RedisHub) backendError(op string, err error) error {
	h.logBackendError(op, err)
	return ErrSpaceUnavailable
}

type storedRoom struct {
	ID           string              `json:"id"`
	Code         string              `json:"code"`
	HostID       string              `json:"host_id"`
	Participants []storedParticipant `json:"participants"`
	NextSeq      uint64              `json:"next_seq"`
	EmptySince   time.Time           `json:"empty_since"`
	Battle       *BattleState        `json:"battle,omitempty"`
}

type storedParticipant struct {
	ID             string  `json:"id"`
	DisplayName    string  `json:"display_name"`
	PersonaID      string  `json:"persona_id"`
	UserID         string  `json:"user_id"`
	IsHost         bool    `json:"is_host"`
	Seq            uint64  `json:"seq"`
	X              float64 `json:"x"`
	Z              float64 `json:"z"`
	Yaw            float64 `json:"yaw"`
	Stance         string  `json:"stance"`
	HasPose        bool    `json:"has_pose"`
	UpdatedAt      int64   `json:"updated_at"`
	CalA           Point   `json:"cal_a"`
	CalB           Point   `json:"cal_b"`
	HasCalibration bool    `json:"has_calibration"`
	ConnID         string  `json:"conn_id"`
	BattleHP       int     `json:"battle_hp"`
	BattleAlive    bool    `json:"battle_alive"`
	GuardUntil     int64   `json:"guard_until"`
	NextAttackAt   int64   `json:"next_attack_at"`
	NextGuardAt    int64   `json:"next_guard_at"`
}

func encodeRoom(r *room) ([]byte, error) {
	stored := storedRoom{
		ID:         r.id,
		Code:       r.code,
		HostID:     r.hostID,
		NextSeq:    r.nextSeq,
		EmptySince: r.emptySince,
		Battle:     r.battle.clone(),
	}
	for _, p := range orderedParticipants(r) {
		stored.Participants = append(stored.Participants, storedParticipant{
			ID:             p.id,
			DisplayName:    p.displayName,
			PersonaID:      p.personaID,
			UserID:         p.userID,
			IsHost:         p.isHost,
			Seq:            p.seq,
			X:              p.x,
			Z:              p.z,
			Yaw:            p.yaw,
			Stance:         p.stance,
			HasPose:        p.hasPose,
			UpdatedAt:      p.updatedAt,
			CalA:           p.calA,
			CalB:           p.calB,
			HasCalibration: p.hasCalibration,
			ConnID:         participantConnID(p),
			BattleHP:       p.battleHP,
			BattleAlive:    p.battleAlive,
			GuardUntil:     p.guardUntil,
			NextAttackAt:   p.nextAttackAt,
			NextGuardAt:    p.nextGuardAt,
		})
	}
	return json.Marshal(stored)
}

func decodeRoom(data []byte) (*room, error) {
	var stored storedRoom
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}
	r := &room{
		id:           stored.ID,
		code:         stored.Code,
		hostID:       stored.HostID,
		participants: make(map[string]*participant, len(stored.Participants)),
		nextSeq:      stored.NextSeq,
		emptySince:   stored.EmptySince,
		battle:       stored.Battle.clone(),
	}
	for _, saved := range stored.Participants {
		p := &participant{
			id:             saved.ID,
			displayName:    saved.DisplayName,
			personaID:      saved.PersonaID,
			userID:         saved.UserID,
			isHost:         saved.IsHost,
			seq:            saved.Seq,
			x:              saved.X,
			z:              saved.Z,
			yaw:            saved.Yaw,
			stance:         saved.Stance,
			hasPose:        saved.HasPose,
			updatedAt:      saved.UpdatedAt,
			calA:           saved.CalA,
			calB:           saved.CalB,
			hasCalibration: saved.HasCalibration,
			battleHP:       saved.BattleHP,
			battleAlive:    saved.BattleAlive,
			guardUntil:     saved.GuardUntil,
			nextAttackAt:   saved.NextAttackAt,
			nextGuardAt:    saved.NextGuardAt,
		}
		if saved.ConnID != "" {
			p.send = make(chan []byte, 1)
			p.connID = saved.ConnID
		}
		r.participants[p.id] = p
	}
	return r, nil
}

func participantConnID(p *participant) string {
	return p.connID
}

func (h *RedisHub) tempHub(rooms ...*room) *Hub {
	roomMap := make(map[string]*room, len(rooms))
	codeMap := make(map[string]string, len(rooms))
	for _, r := range rooms {
		roomMap[r.id] = r
		codeMap[r.code] = r.id
	}
	return &Hub{
		cfg:   h.cfg,
		now:   h.now,
		rooms: roomMap,
		codes: codeMap,
	}
}

func (h *RedisHub) loadRoom(ctx context.Context, roomID string) (*room, error) {
	data, err := h.client.Get(ctx, h.roomKey(roomID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrRoomNotFound
	}
	if err != nil {
		return nil, h.backendError("load room", err)
	}
	r, err := decodeRoom(data)
	if err != nil {
		return nil, h.backendError("decode room", err)
	}
	h.tempHub(r).recomputeTransformsLocked(r)
	return r, nil
}

func (h *RedisHub) saveRoom(ctx context.Context, r *room) error {
	data, err := encodeRoom(r)
	if err != nil {
		return h.backendError("encode room", err)
	}
	if err := h.client.Set(ctx, h.roomKey(r.id), data, 0).Err(); err != nil {
		return h.backendError("save room", err)
	}
	return nil
}

func (h *RedisHub) snapshotForConnection(roomID, participantID, connID string) (*RoomSnapshot, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	r, err := h.loadRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	p := r.participants[participantID]
	if p == nil || participantConnID(p) != connID {
		return nil, ErrParticipantNotFound
	}
	return h.tempHub(r).snapshotLocked(r, participantID), nil
}

func (h *RedisHub) clearPoseThrottle(roomID, participantID string) {
	key := roomID + "\x00" + participantID
	h.poseMu.Lock()
	state := h.poses[key]
	if state != nil && state.timer != nil {
		state.timer.Stop()
	}
	delete(h.poses, key)
	h.poseMu.Unlock()
}

func sortedRoomIDs(index map[string]string) []string {
	out := make([]string, 0)
	for field, value := range index {
		if strings.HasPrefix(field, "room:") && value != "" {
			out = append(out, strings.TrimPrefix(field, "room:"))
		}
	}
	sort.Strings(out)
	return out
}

func redisUserField(userID string) string {
	return "user:" + userID
}

func redisCodeField(code string) string {
	return "code:" + strings.ToUpper(strings.TrimSpace(code))
}

func redisRoomField(roomID string) string {
	return "room:" + roomID
}

func (h *RedisHub) compareDelete(ctx context.Context, key, expected string) error {
	_, err := redisUnlockScript.Run(ctx, h.client, []string{key}, expected).Result()
	return err
}
