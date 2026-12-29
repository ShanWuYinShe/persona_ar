package space

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

func (h *RedisHub) withGlobalLock(ctx context.Context, fn func() error) error {
	token, err := h.acquireLock(ctx, "index")
	if err != nil {
		return h.backendError("acquire global lock", err)
	}
	defer h.releaseLock("index", token)
	return fn()
}

func (h *RedisHub) withRoomLock(ctx context.Context, roomID string, fn func() error) error {
	name := "room:" + roomID
	token, err := h.acquireLock(ctx, name)
	if err != nil {
		return h.backendError("acquire room lock", err)
	}
	defer h.releaseLock(name, token)
	return fn()
}

func (h *RedisHub) CreateRoom(displayName, personaID string) *Session {
	session, _ := h.CreateRoomWithUser(displayName, personaID, "")
	return session
}

func (h *RedisHub) CreateRoomWithUser(displayName, personaID, userID string) (*Session, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	userID = strings.TrimSpace(userID)

	var session *Session
	err := h.withGlobalLock(ctx, func() error {
		occupied, err := h.userDeployed(ctx, userID)
		if err != nil {
			return err
		}
		if occupied {
			return ErrUserAlreadyDeployed
		}
		roomID, err := h.newRoomID(ctx)
		if err != nil {
			return err
		}
		code, err := h.newRoomCode(ctx)
		if err != nil {
			return err
		}

		temp := h.tempHub()
		r := &room{id: roomID, code: code, participants: make(map[string]*participant)}
		host := temp.newParticipantLocked(r, displayName, personaID, userID, true)
		r.hostID = host.id
		temp.addParticipantLocked(r, host)
		fields := map[string]string{
			redisRoomField(r.id):   "1",
			redisCodeField(r.code): r.id,
		}
		if userID != "" {
			fields[redisUserField(userID)] = encodeUserIndex(r.id, host.id)
		}
		if err := h.saveRoomWithIndex(ctx, r, fields, nil); err != nil {
			return err
		}
		session = &Session{
			RoomID:   r.id,
			Code:     r.code,
			HostID:   host.id,
			SelfID:   host.id,
			Snapshot: temp.snapshotLocked(r, host.id),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return session, nil
}

func (h *RedisHub) JoinRoom(code, displayName, personaID string) (*Session, error) {
	return h.JoinRoomWithUser(code, displayName, personaID, "")
}

func (h *RedisHub) JoinRoomWithUser(code, displayName, personaID, userID string) (*Session, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	userID = strings.TrimSpace(userID)
	code = strings.ToUpper(strings.TrimSpace(code))

	var session *Session
	err := h.withGlobalLock(ctx, func() error {
		occupied, err := h.userDeployed(ctx, userID)
		if err != nil {
			return err
		}
		if occupied {
			return ErrUserAlreadyDeployed
		}
		roomID, err := h.client.HGet(ctx, h.indexKey(), redisCodeField(code)).Result()
		if errors.Is(err, redis.Nil) {
			return ErrCodeNotFound
		}
		if err != nil {
			return h.backendError("lookup room code", err)
		}

		return h.withRoomLock(ctx, roomID, func() error {
			r, err := h.loadRoom(ctx, roomID)
			if errors.Is(err, ErrRoomNotFound) {
				if err := h.client.HDel(ctx, h.indexKey(), redisCodeField(code)).Err(); err != nil {
					return h.backendError("remove stale room code", err)
				}
				return ErrCodeNotFound
			}
			if err != nil {
				return err
			}
			temp := h.tempHub(r)
			p := temp.newParticipantLocked(r, displayName, personaID, userID, false)
			temp.addParticipantLocked(r, p)
			if r.battle != nil && r.battle.Active && r.battle.Practice {
				p.battleHP = BattleMaxHP
				p.battleAlive = true
			}
			fields := map[string]string{}
			if userID != "" {
				fields[redisUserField(userID)] = encodeUserIndex(r.id, p.id)
			}
			if err := h.saveRoomWithIndex(ctx, r, fields, nil); err != nil {
				return err
			}
			session = &Session{
				RoomID:   r.id,
				Code:     r.code,
				HostID:   r.hostID,
				SelfID:   p.id,
				Snapshot: temp.snapshotLocked(r, p.id),
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	h.publishSnapshot(session.RoomID)
	return session, nil
}

func (h *RedisHub) LeaveRoom(roomID, participantID string) error {
	ctx, cancel := h.opContext()
	defer cancel()
	removed, err := h.removeParticipant(ctx, roomID, participantID, "", false)
	if err != nil {
		return err
	}
	if !removed {
		return ErrParticipantNotFound
	}
	return nil
}

func (h *RedisHub) removeParticipantForConnection(roomID, participantID, connID string) error {
	ctx, cancel := h.opContext()
	defer cancel()
	_, err := h.removeParticipant(ctx, roomID, participantID, connID, false)
	return err
}

func (h *RedisHub) removeParticipant(
	ctx context.Context,
	roomID, participantID, expectedConnID string,
	requireMissingPresence bool,
) (bool, error) {
	var (
		removed      bool
		battleUpdate *BattleMessage
		connID       string
		userID       string
	)
	err := h.withGlobalLock(ctx, func() error {
		return h.withRoomLock(ctx, roomID, func() error {
			r, err := h.loadRoom(ctx, roomID)
			if err != nil {
				return err
			}
			p := r.participants[participantID]
			if p == nil {
				return ErrParticipantNotFound
			}
			connID = participantConnID(p)
			if expectedConnID != "" && connID != expectedConnID {
				return nil
			}
			if requireMissingPresence {
				exists, err := h.client.Exists(ctx, h.presenceKey(roomID, participantID)).Result()
				if err != nil {
					return h.backendError("check presence", err)
				}
				if exists > 0 {
					return nil
				}
			}
			userID = p.userID
			beforeBattle := r.battle.clone()
			temp := h.tempHub(r)
			if err := temp.LeaveRoom(roomID, participantID); err != nil {
				return err
			}
			if beforeBattle != nil && beforeBattle.Active && r.battle != nil &&
				!r.battle.Active && !beforeBattle.Practice {
				endedAt := r.battle.EndedAt
				if endedAt == 0 {
					endedAt = h.now().UnixMilli()
				}
				battleUpdate = &BattleMessage{
					Type:     "battle",
					Kind:     "ended",
					RoomID:   r.id,
					HPs:      r.battle.HPs,
					WinnerID: r.battle.WinnerID,
					Practice: beforeBattle.Practice,
					At:       endedAt,
				}
			}
			var fieldsToDelete []string
			if userID != "" {
				ok, err := h.userIndexMatches(ctx, userID, roomID, participantID)
				if err != nil {
					return err
				}
				if ok {
					fieldsToDelete = append(fieldsToDelete, redisUserField(userID))
				}
			}
			if err := h.saveRoomWithIndex(ctx, r, nil, fieldsToDelete); err != nil {
				return err
			}
			if connID != "" {
				if err := h.compareDelete(ctx, h.presenceKey(roomID, participantID), connID); err != nil {
					return h.backendError("delete presence", err)
				}
			}
			removed = true
			return nil
		})
	})
	if err != nil {
		return false, err
	}
	if removed {
		h.clearPoseThrottle(roomID, participantID)
		h.publishKick(roomID, connID)
		if battleUpdate != nil {
			h.publishBattle(roomID, battleUpdate)
		}
		h.publishSnapshot(roomID)
	}
	return removed, nil
}

func (h *RedisHub) Calibrate(roomID, participantID string, a, b Point) (*CalibrateResult, error) {
	baseline := DistanceMeters(a.X, a.Z, b.X, b.Z)
	if math.IsNaN(baseline) || math.IsInf(baseline, 0) || baseline < MinBaselineMeters {
		return nil, ErrBaselineTooShort
	}
	ctx, cancel := h.opContext()
	defer cancel()
	var result *CalibrateResult
	err := h.withRoomLock(ctx, roomID, func() error {
		r, err := h.loadRoom(ctx, roomID)
		if err != nil {
			return err
		}
		temp := h.tempHub(r)
		result, err = temp.Calibrate(roomID, participantID, a, b)
		if err != nil {
			return err
		}
		return h.saveRoom(ctx, r)
	})
	if err != nil {
		return nil, err
	}
	h.publishSnapshot(roomID)
	return result, nil
}

func (h *RedisHub) Snapshot(roomID, selfID string) (*RoomSnapshot, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	r, err := h.loadRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	return h.tempHub(r).snapshotLocked(r, selfID), nil
}

func (h *RedisHub) CheckParticipant(roomID, participantID string) error {
	ctx, cancel := h.opContext()
	defer cancel()
	r, err := h.loadRoom(ctx, roomID)
	if err != nil {
		return err
	}
	if r.participants[participantID] == nil {
		return ErrParticipantNotFound
	}
	return nil
}

func (h *RedisHub) Subscribe(roomID, participantID string) (*Subscription, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	var (
		oldConnID string
		connID    = "c_" + randomHex(16)
		snapshot  *RoomSnapshot
	)
	err := h.withRoomLock(ctx, roomID, func() error {
		r, err := h.loadRoom(ctx, roomID)
		if err != nil {
			return err
		}
		p := r.participants[participantID]
		if p == nil {
			return ErrParticipantNotFound
		}
		oldConnID = participantConnID(p)
		p.connID = connID
		p.send = make(chan []byte, 1)
		snapshot = h.tempHub(r).snapshotLocked(r, participantID)
		if err := h.client.Set(ctx, h.presenceKey(roomID, participantID),
			connID, redisSpacePresenceTTL).Err(); err != nil {
			return h.backendError("set presence", err)
		}
		return h.saveRoom(ctx, r)
	})
	if err != nil {
		return nil, err
	}

	messages := make(chan []byte, SendBufferSize)
	rs := &redisSubscription{
		hub:           h,
		roomID:        roomID,
		participantID: participantID,
		connID:        connID,
		messages:      messages,
		stopHeartbeat: make(chan struct{}),
	}
	sub := &Subscription{messages: messages, hooks: rs}
	h.registerLocal(rs)
	if payload, err := json.Marshal(ReadyMessage{Type: "ready", SelfID: participantID, Snapshot: snapshot}); err == nil {
		messages <- payload
	}
	h.publishKick(roomID, oldConnID)
	h.publishSnapshot(roomID)
	return sub, nil
}

func (h *RedisHub) UpdatePose(roomID, participantID string, x, z, yaw float64, stance string) error {
	if math.IsNaN(x) || math.IsNaN(z) || math.IsNaN(yaw) ||
		math.IsInf(x, 0) || math.IsInf(z, 0) || math.IsInf(yaw, 0) {
		return ErrInvalidPose
	}
	ctx, cancel := h.opContext()
	defer cancel()
	var payload []byte
	err := h.withRoomLock(ctx, roomID, func() error {
		r, err := h.loadRoom(ctx, roomID)
		if err != nil {
			return err
		}
		p := r.participants[participantID]
		if p == nil {
			return ErrParticipantNotFound
		}
		p.x = clampCoordinate(x)
		p.z = clampCoordinate(z)
		p.yaw = WrapDegrees(yaw)
		p.stance = NormalizeStance(stance)
		p.hasPose = true
		p.updatedAt = h.now().UnixMilli()
		payload, err = marshalPoseMessage(r, p)
		if err != nil {
			return err
		}
		return h.saveRoom(ctx, r)
	})
	if err != nil {
		return err
	}
	h.broadcastPoseThrottled(roomID, participantID, payload)
	return nil
}

func marshalPoseMessage(r *room, p *participant) ([]byte, error) {
	x, z, yaw := p.x, p.z, p.yaw
	if roomX, roomZ, roomYaw, ok := p.roomPose(); ok {
		x, z, yaw = roundTo(roomX, 4), roundTo(roomZ, 4), roundTo(roomYaw, 2)
	}
	return json.Marshal(PoseMessage{
		Type:          "pose",
		ParticipantID: p.id,
		X:             x,
		Z:             z,
		Yaw:           yaw,
		Stance:        p.stance,
		UpdatedAt:     p.updatedAt,
	})
}

func (h *RedisHub) broadcastPoseThrottled(roomID, participantID string, payload []byte) {
	key := roomID + "\x00" + participantID
	now := h.now()
	h.poseMu.Lock()
	state := h.poses[key]
	if state == nil {
		state = &redisPoseThrottle{}
		h.poses[key] = state
	}
	if state.last.IsZero() || now.Sub(state.last) >= PoseMinInterval {
		if state.timer != nil {
			state.timer.Stop()
			state.timer = nil
		}
		state.last = now
		state.pending = nil
		h.poseMu.Unlock()
		h.publishDeliver(roomID, nil, payload)
		return
	}
	state.pending = append([]byte(nil), payload...)
	if state.timer == nil {
		delay := PoseMinInterval - now.Sub(state.last)
		state.timer = time.AfterFunc(delay, func() { h.flushPoseThrottle(key, roomID) })
	}
	h.poseMu.Unlock()
}

func (h *RedisHub) flushPoseThrottle(key, roomID string) {
	h.poseMu.Lock()
	state := h.poses[key]
	if state == nil {
		h.poseMu.Unlock()
		return
	}
	payload := state.pending
	state.pending = nil
	state.timer = nil
	state.last = h.now()
	h.poseMu.Unlock()
	if len(payload) > 0 {
		h.publishDeliver(roomID, nil, payload)
	}
}

func (h *RedisHub) Interact(roomID, fromID, targetID, kind string) (*InteractionMessage, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	var message *InteractionMessage
	err := h.withRoomLock(ctx, roomID, func() error {
		r, err := h.loadRoom(ctx, roomID)
		if err != nil {
			return err
		}
		message, err = h.tempHub(r).Interact(roomID, fromID, targetID, kind)
		return err
	})
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	h.publishDeliver(roomID, []string{fromID, targetID}, payload)
	return message, nil
}

func (h *RedisHub) mutateBattle(
	roomID string,
	mutate func(*Hub, string) (*BattleMessage, error),
) (*BattleMessage, error) {
	ctx, cancel := h.opContext()
	defer cancel()
	var message *BattleMessage
	err := h.withRoomLock(ctx, roomID, func() error {
		r, err := h.loadRoom(ctx, roomID)
		if err != nil {
			return err
		}
		message, err = mutate(h.tempHub(r), roomID)
		if err != nil {
			return err
		}
		return h.saveRoom(ctx, r)
	})
	if err != nil {
		return nil, err
	}
	h.publishBattle(roomID, message)
	return message, nil
}

func (h *RedisHub) StartBattle(roomID, byID string) (*BattleMessage, error) {
	return h.mutateBattle(roomID, func(temp *Hub, roomID string) (*BattleMessage, error) {
		return temp.StartBattle(roomID, byID)
	})
}

func (h *RedisHub) BattleAction(roomID, fromID, targetID, action string) (*BattleMessage, error) {
	return h.mutateBattle(roomID, func(temp *Hub, roomID string) (*BattleMessage, error) {
		return temp.BattleAction(roomID, fromID, targetID, action)
	})
}

func (h *RedisHub) EndBattle(roomID, byID string) (*BattleMessage, error) {
	return h.mutateBattle(roomID, func(temp *Hub, roomID string) (*BattleMessage, error) {
		return temp.EndBattle(roomID, byID)
	})
}

func (h *RedisHub) publishBattle(roomID string, message *BattleMessage) {
	if message == nil {
		return
	}
	payload, err := json.Marshal(message)
	if err == nil {
		h.publishDeliver(roomID, nil, payload)
	}
}

func (h *RedisHub) saveRoomWithIndex(
	ctx context.Context,
	r *room,
	setFields map[string]string,
	deleteFields []string,
) error {
	data, err := encodeRoom(r)
	if err != nil {
		return h.backendError("encode room", err)
	}
	_, err = h.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, h.roomKey(r.id), data, 0)
		if len(setFields) > 0 {
			args := make([]any, 0, len(setFields)*2)
			for field, value := range setFields {
				args = append(args, field, value)
			}
			pipe.HSet(ctx, h.indexKey(), args...)
		}
		if len(deleteFields) > 0 {
			args := make([]string, len(deleteFields))
			copy(args, deleteFields)
			pipe.HDel(ctx, h.indexKey(), args...)
		}
		return nil
	})
	if err != nil {
		return h.backendError("save room and index", err)
	}
	return nil
}

func (h *RedisHub) userDeployed(ctx context.Context, userID string) (bool, error) {
	if strings.TrimSpace(userID) == "" {
		return false, nil
	}
	value, err := h.client.HGet(ctx, h.indexKey(), redisUserField(userID)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, h.backendError("read user deployment index", err)
	}
	var item redisUserIndex
	if err := json.Unmarshal([]byte(value), &item); err != nil {
		return false, h.backendError("decode user deployment index", err)
	}
	r, err := h.loadRoom(ctx, item.RoomID)
	if errors.Is(err, ErrRoomNotFound) || (err == nil && r.participants[item.ParticipantID] == nil) {
		if err := h.client.HDel(ctx, h.indexKey(), redisUserField(userID)).Err(); err != nil {
			return false, h.backendError("remove stale user deployment", err)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (h *RedisHub) userIndexMatches(ctx context.Context, userID, roomID, participantID string) (bool, error) {
	value, err := h.client.HGet(ctx, h.indexKey(), redisUserField(userID)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, h.backendError("read user deployment index", err)
	}
	var item redisUserIndex
	if err := json.Unmarshal([]byte(value), &item); err != nil {
		return false, h.backendError("decode user deployment index", err)
	}
	return item.RoomID == roomID && item.ParticipantID == participantID, nil
}

func encodeUserIndex(roomID, participantID string) string {
	data, _ := json.Marshal(redisUserIndex{RoomID: roomID, ParticipantID: participantID})
	return string(data)
}

func (h *RedisHub) newRoomID(ctx context.Context) (string, error) {
	for i := 0; i < 100; i++ {
		id := "r_" + randomHex(6)
		exists, err := h.client.HExists(ctx, h.indexKey(), redisRoomField(id)).Result()
		if err != nil {
			return "", h.backendError("check room id", err)
		}
		if !exists {
			return id, nil
		}
	}
	return "r_" + randomHex(12), nil
}

func (h *RedisHub) newRoomCode(ctx context.Context) (string, error) {
	for i := 0; i < 200; i++ {
		code := randomCode(6)
		exists, err := h.client.HExists(ctx, h.indexKey(), redisCodeField(code)).Result()
		if err != nil {
			return "", h.backendError("check room code", err)
		}
		if !exists {
			return code, nil
		}
	}
	return "", h.backendError("generate room code", errors.New("room code exhausted"))
}
