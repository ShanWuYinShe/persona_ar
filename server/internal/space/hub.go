// Package space 实现 Persona AR 共享空间（Space 协议 v1）的服务端状态管理。
//
// 房间坐标系由房主提交的两个校准点 A、B 定义：A 映射到 (0,0)，B 映射到 (0,d)，
// d 是这两点在房主本地坐标系中的物理距离。其他参与者在各自本地坐标系中轻触同一对
// 物理点，服务端据此求解「本地 -> 房间」的二维相似变换（旋转 + 缩放 + 平移），
// 使所有成员能在同一张物理桌面上共享位置与朝向。
package space

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// MinBaselineMeters 校准基线的最小长度（米），短于此距离无法稳定求解相似变换。
	MinBaselineMeters = 0.15
	// MaxCoordinateMeters 位姿坐标绝对值上限（米），超出部分会被裁剪。
	MaxCoordinateMeters = 50.0
	// SendBufferSize 每个 WebSocket 连接的消息缓冲区容量。
	SendBufferSize = 64
	// PoseMinInterval 单个参与者位姿广播的最小间隔，即 10Hz 节流。
	PoseMinInterval = 100 * time.Millisecond
	// StanceStanding 站立姿态。
	StanceStanding = "STANDING"
	// StanceSitting 坐姿。
	StanceSitting = "SITTING"
	// QualityBaselineMeters 校准质量评估的基线归一化长度（米）。
	QualityBaselineMeters = 0.30
	// MaxScaleDeviation 尺度偏差容忍上限：|s-1| 超过该值即判定校准无效。
	MaxScaleDeviation = 0.25
	// MinScale / MaxScale 相似变换允许的尺度区间。
	MinScale = 0.75
	MaxScale = 1.33

	defaultEmptyRoomTTL  = 10 * time.Minute
	defaultSweepInterval = time.Minute
)

// 共享空间对外错误；API 层据此映射 HTTP 状态码并原样输出 detail 文案。
var (
	ErrRoomNotFound        = errors.New("房间不存在或已过期")
	ErrCodeNotFound        = errors.New("空间码不存在或已过期")
	ErrParticipantNotFound = errors.New("参与者不存在或不属于该房间")
	ErrBaselineTooShort    = errors.New("两个校准点距离过近，请选择相距至少 15cm 的两个点")
	ErrInvalidPose         = errors.New("位姿数值非法")
	ErrInvalidInteraction  = errors.New("不支持的互动类型")
	ErrTargetNotFound      = errors.New("互动目标不存在或不在同一房间")
	ErrUserAlreadyDeployed = errors.New("你已派出一个替身，请先收回当前替身再加入")
	ErrSpaceUnavailable    = errors.New("共享空间服务暂不可用")
)

// InteractionKindLabels 互动类型白名单（key 为协议值，value 为中文展示名）。
var InteractionKindLabels = map[string]string{
	"wave":  "挥手",
	"heart": "比心",
	"greet": "打招呼",
	"nod":   "点头",
}

// ValidInteractionKind 报告 kind 是否在互动白名单内。
func ValidInteractionKind(kind string) bool {
	_, ok := InteractionKindLabels[strings.TrimSpace(kind)]
	return ok
}

// Point 桌面水平面上的坐标（单位：米）。
type Point struct {
	X float64 `json:"x"`
	Z float64 `json:"z"`
}

// Transform 本地坐标系到房间坐标系的二维相似变换：
//
//	p_room = Scale * R(YawDeg) * p_local + (OriginX, OriginZ)
//
// 其中 R(theta) 作用于 (x,z)：x = x*cos(theta) + z*sin(theta)，z = -x*sin(theta) + z*cos(theta)。
type Transform struct {
	OriginX float64 `json:"origin_x"`
	OriginZ float64 `json:"origin_z"`
	YawDeg  float64 `json:"yaw_deg"`
	Scale   float64 `json:"scale"`
	Valid   bool    `json:"valid"`
	Quality float64 `json:"quality"`
}

// ParticipantSnapshot 房间快照中的单个成员，x/z/yaw 为房间坐标系下的位姿。
type ParticipantSnapshot struct {
	ID               string  `json:"id"`
	DisplayName      string  `json:"display_name"`
	PersonaID        string  `json:"persona_id"`
	IsHost           bool    `json:"is_host"`
	X                float64 `json:"x"`
	Z                float64 `json:"z"`
	Yaw              float64 `json:"yaw"`
	Stance           string  `json:"stance"`
	Online           bool    `json:"online"`
	UpdatedAt        int64   `json:"updated_at"`
	CalibrationReady bool    `json:"calibration_ready"`
	DistanceMeters   float64 `json:"distance_meters"`
	BearingDegrees   float64 `json:"bearing_degrees"`
}

// SelfSnapshot 当前查询者视角的自身信息。
type SelfSnapshot struct {
	ID               string     `json:"id"`
	IsHost           bool       `json:"is_host"`
	CalibrationReady bool       `json:"calibration_ready"`
	Transform        *Transform `json:"transform"`
}

// RoomSnapshot 房间快照（REST 与 WebSocket 共用）。
type RoomSnapshot struct {
	RoomID       string                `json:"room_id"`
	Code         string                `json:"code"`
	HostID       string                `json:"host_id"`
	Calibrated   bool                  `json:"calibrated"`
	Participants []ParticipantSnapshot `json:"participants"`
	Self         *SelfSnapshot         `json:"self"`
	Battle       *BattleState          `json:"battle,omitempty"`
}

// Session 创建/加入房间的响应体。
type Session struct {
	RoomID   string        `json:"room_id"`
	Code     string        `json:"code"`
	HostID   string        `json:"host_id"`
	SelfID   string        `json:"self_id"`
	Snapshot *RoomSnapshot `json:"snapshot"`
}

// CalibrateResult 校准接口的响应体。
type CalibrateResult struct {
	OK             bool          `json:"ok"`
	WaitingForPeer bool          `json:"waiting_for_peer"`
	Snapshot       *RoomSnapshot `json:"snapshot"`
}

// ReadyMessage 连接建立后的第一条下行帧。
type ReadyMessage struct {
	Type     string        `json:"type"`
	SelfID   string        `json:"self_id"`
	Snapshot *RoomSnapshot `json:"snapshot"`
}

// SnapshotMessage 成员变化时的下行帧。
type SnapshotMessage struct {
	Type     string        `json:"type"`
	Snapshot *RoomSnapshot `json:"snapshot"`
}

// PoseMessage 位姿广播帧，x/z/yaw 为房间坐标系位姿。
type PoseMessage struct {
	Type          string  `json:"type"`
	ParticipantID string  `json:"participant_id"`
	X             float64 `json:"x"`
	Z             float64 `json:"z"`
	Yaw           float64 `json:"yaw"`
	Stance        string  `json:"stance"`
	UpdatedAt     int64   `json:"updated_at"`
}

// InteractionMessage 互动下行帧。
type InteractionMessage struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	RoomID    string `json:"room_id"`
	FromID    string `json:"from_id"`
	FromName  string `json:"from_name"`
	TargetID  string `json:"target_id"`
	Kind      string `json:"kind"`
	CreatedAt int64  `json:"created_at"`
}

// ErrorMessage 错误下行帧。
type ErrorMessage struct {
	Type   string `json:"type"`
	Detail string `json:"detail"`
}

// WrapDegrees 把角度归一化到 [-180, 180)。
func WrapDegrees(deg float64) float64 {
	if math.IsNaN(deg) || math.IsInf(deg, 0) {
		return 0
	}
	wrapped := math.Mod(deg+180, 360)
	if wrapped < 0 {
		wrapped += 360
	}
	return wrapped - 180
}

// rotate 按契约的 R(theta) 口径旋转 (x,z)。
func rotate(theta, x, z float64) (float64, float64) {
	cosT := math.Cos(theta)
	sinT := math.Sin(theta)
	return x*cosT + z*sinT, -x*sinT + z*cosT
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func roundTo(v float64, digits int) float64 {
	pow := math.Pow(10, float64(digits))
	return math.Round(v*pow) / pow
}

// DistanceMeters 计算两个水平坐标之间的欧氏距离（米）。
func DistanceMeters(ax, az, bx, bz float64) float64 {
	return math.Hypot(bx-ax, bz-az)
}

// BearingDegrees 计算目标相对 self 朝向的水平夹角（度，正为右侧，负为左侧）。
func BearingDegrees(selfX, selfZ, selfYawDeg, targetX, targetZ float64) float64 {
	targetYaw := math.Atan2(targetX-selfX, targetZ-selfZ) * 180 / math.Pi
	return WrapDegrees(targetYaw - selfYawDeg)
}

// SolveTransform 由本地坐标系下的两个校准点 a、b 与房间坐标系基线长度 baseline 求解相似变换。
//
// a 对应房间 (0,0)，b 对应房间 (0,baseline)；s = baseline/|b-a|，
// theta = atan2(-(b-a).x, (b-a).z)，t = -s*R(theta)*a。
func SolveTransform(a, b Point, baselineMeters float64) Transform {
	dx := b.X - a.X
	dz := b.Z - a.Z
	dLocal := math.Hypot(dx, dz)
	if math.IsNaN(dLocal) || math.IsNaN(baselineMeters) || dLocal < 1e-9 || baselineMeters <= 0 {
		return Transform{Scale: 1}
	}
	scale := baselineMeters / dLocal
	theta := math.Atan2(-dx, dz)
	rx, rz := rotate(theta, a.X, a.Z)
	transform := Transform{
		OriginX: -scale * rx,
		OriginZ: -scale * rz,
		YawDeg:  WrapDegrees(theta * 180 / math.Pi),
		Scale:   scale,
	}
	baselineFactor := clamp01(math.Min(baselineMeters, dLocal) / QualityBaselineMeters)
	scaleFactor := clamp01(1 - math.Abs(scale-1)/MaxScaleDeviation)
	transform.Valid = baselineMeters >= MinBaselineMeters &&
		dLocal >= MinBaselineMeters &&
		scale >= MinScale && scale <= MaxScale
	if transform.Valid {
		transform.Quality = roundTo(baselineFactor*scaleFactor, 4)
	}
	return transform
}

// Apply 把本地坐标位姿映射为房间坐标位姿（yaw 同步平移 theta）。
func (t Transform) Apply(x, z, yawDeg float64) (float64, float64, float64) {
	theta := t.YawDeg * math.Pi / 180
	rx, rz := rotate(theta, x, z)
	return t.Scale*rx + t.OriginX, t.Scale*rz + t.OriginZ, WrapDegrees(yawDeg + t.YawDeg)
}

// Inverse 返回房间坐标到本地坐标的逆变换：p_local = (1/s)*R(-theta)*(p_room - t)。
func (t Transform) Inverse() Transform {
	if t.Scale == 0 || math.IsNaN(t.Scale) || math.IsInf(t.Scale, 0) {
		return Transform{Scale: 1}
	}
	invScale := 1 / t.Scale
	rx, rz := rotate(-t.YawDeg*math.Pi/180, t.OriginX, t.OriginZ)
	return Transform{
		OriginX: -invScale * rx,
		OriginZ: -invScale * rz,
		YawDeg:  WrapDegrees(-t.YawDeg),
		Scale:   invScale,
		Valid:   t.Valid,
		Quality: t.Quality,
	}
}

// InverseApply 把房间坐标位姿映射回本地坐标位姿（渲染远端替身时使用）。
func (t Transform) InverseApply(x, z, yawDeg float64) (float64, float64, float64) {
	return t.Inverse().Apply(x, z, yawDeg)
}

// NormalizeStance 归一化姿态字段，非法值回落为站立。
func NormalizeStance(stance string) string {
	if strings.EqualFold(strings.TrimSpace(stance), StanceSitting) {
		return StanceSitting
	}
	return StanceStanding
}

func clampCoordinate(v float64) float64 {
	if v > MaxCoordinateMeters {
		return MaxCoordinateMeters
	}
	if v < -MaxCoordinateMeters {
		return -MaxCoordinateMeters
	}
	return v
}

// Config 控制 Hub 的后台清理行为。
type Config struct {
	// EmptyRoomTTL 空房间保留时长，到期后由后台 ticker 清理。
	EmptyRoomTTL time.Duration
	// SweepInterval 后台清理扫描间隔。
	SweepInterval time.Duration
	// Clock 时钟注入点，测试用；为 nil 时使用 time.Now。
	Clock func() time.Time
}

// DefaultConfig 返回生产默认配置（空房间保留 10 分钟）。
func DefaultConfig() Config {
	return Config{EmptyRoomTTL: defaultEmptyRoomTTL, SweepInterval: defaultSweepInterval}
}

// DefaultHub 是服务端全局共享空间实例；bootstrap 可在 Redis 模式下替换实现。
var DefaultHub Service = NewHub(DefaultConfig())

// Hub 管理所有房间及其成员状态，内部以单把读写锁保护。
type Hub struct {
	mu    sync.RWMutex
	cfg   Config
	now   func() time.Time
	rooms map[string]*room
	codes map[string]string
	stop  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup
}

type room struct {
	id           string
	code         string
	hostID       string
	participants map[string]*participant
	nextSeq      uint64
	emptySince   time.Time
	battle       *BattleState
}

type participant struct {
	id          string
	displayName string
	personaID   string
	userID      string
	isHost      bool
	seq         uint64

	x, z, yaw float64
	stance    string
	hasPose   bool
	updatedAt int64

	calA           Point
	calB           Point
	hasCalibration bool
	transform      *Transform

	send              chan []byte
	connID            string
	lastPoseBroadcast time.Time
	pendingPose       bool
	poseTimer         *time.Timer

	// 对战 v1：血量、存活、格挡与冷却时间戳（毫秒）
	battleHP     int
	battleAlive  bool
	guardUntil   int64
	nextAttackAt int64
	nextGuardAt  int64
}

func (p *participant) calibrationReady() bool {
	return p != nil && p.hasCalibration && p.transform != nil && p.transform.Valid
}

// roomPose 返回成员在房间坐标系下已上报的位姿；未校准或未上报时 ok=false。
func (p *participant) roomPose() (x, z, yaw float64, ok bool) {
	if p == nil || !p.hasPose || p.transform == nil || !p.transform.Valid {
		return 0, 0, 0, false
	}
	x, z, yaw = p.transform.Apply(p.x, p.z, p.yaw)
	return x, z, yaw, true
}

// NewHub 创建一个独立的共享空间 Hub；调用方不再使用时必须调用 Close。
func NewHub(cfg Config) *Hub {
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
	h := &Hub{
		cfg:   cfg,
		now:   nowFn,
		rooms: make(map[string]*room),
		codes: make(map[string]string),
		stop:  make(chan struct{}),
	}
	h.wg.Add(1)
	go h.sweepLoop()
	return h
}

// Close 停止后台清理并关闭全部连接与房间。
func (h *Hub) Close() {
	h.once.Do(func() {
		close(h.stop)
		h.wg.Wait()
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, r := range h.rooms {
			h.closeRoomLocked(r)
		}
		h.rooms = make(map[string]*room)
		h.codes = make(map[string]string)
	})
}

func (h *Hub) sweepLoop() {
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

// Sweep 立即执行一次空房间清理（同样的逻辑也由后台 ticker 定时触发）。
func (h *Hub) Sweep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for id, r := range h.rooms {
		if len(r.participants) > 0 {
			r.emptySince = time.Time{}
			continue
		}
		if r.emptySince.IsZero() {
			r.emptySince = now
			continue
		}
		if now.Sub(r.emptySince) >= h.cfg.EmptyRoomTTL {
			h.closeRoomLocked(r)
			delete(h.rooms, id)
			delete(h.codes, r.code)
		}
	}
}

// CreateRoom 创建房间并返回房主会话（无用户身份的兼容入口）。
func (h *Hub) CreateRoom(displayName, personaID string) *Session {
	session, _ := h.CreateRoomWithUser(displayName, personaID, "")
	return session
}

// CreateRoomWithUser 创建房间并绑定稳定用户 ID；同一用户已有在场替身时拒绝。
func (h *Hub) CreateRoomWithUser(displayName, personaID, userID string) (*Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	userID = strings.TrimSpace(userID)
	if h.userDeployedLocked(userID) {
		return nil, ErrUserAlreadyDeployed
	}

	r := &room{
		id:           h.newRoomIDLocked(),
		code:         h.newRoomCodeLocked(),
		participants: make(map[string]*participant),
	}
	host := h.newParticipantLocked(r, displayName, personaID, userID, true)
	r.hostID = host.id
	h.addParticipantLocked(r, host)
	h.rooms[r.id] = r
	h.codes[r.code] = r.id

	return &Session{
		RoomID:   r.id,
		Code:     r.code,
		HostID:   host.id,
		SelfID:   host.id,
		Snapshot: h.snapshotLocked(r, host.id),
	}, nil
}

// JoinRoom 通过 6 位空间码加入房间（无用户身份的兼容入口）。
func (h *Hub) JoinRoom(code, displayName, personaID string) (*Session, error) {
	return h.JoinRoomWithUser(code, displayName, personaID, "")
}

// JoinRoomWithUser 通过空间码加入房间；同一稳定用户已有在场替身时拒绝。
func (h *Hub) JoinRoomWithUser(code, displayName, personaID, userID string) (*Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	userID = strings.TrimSpace(userID)
	if h.userDeployedLocked(userID) {
		return nil, ErrUserAlreadyDeployed
	}

	roomID, ok := h.codes[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return nil, ErrCodeNotFound
	}
	r := h.rooms[roomID]
	if r == nil {
		delete(h.codes, strings.ToUpper(strings.TrimSpace(code)))
		return nil, ErrCodeNotFound
	}

	p := h.newParticipantLocked(r, displayName, personaID, userID, false)
	h.addParticipantLocked(r, p)
	// 练习对战进行中有新成员加入：新模式不自动切换，但新成员应满血入场，
	// 避免快照里出现 0 血（房主结束练习后再开一局即可切回竞技）。
	if r.battle != nil && r.battle.Active && r.battle.Practice {
		p.battleHP = BattleMaxHP
		p.battleAlive = true
	}
	// 房间坐标系可能已经存在：新成员此前不可能提交过校准点，因此无需重算变换。
	h.broadcastSnapshotLocked(r)

	return &Session{
		RoomID:   r.id,
		Code:     r.code,
		HostID:   r.hostID,
		SelfID:   p.id,
		Snapshot: h.snapshotLocked(r, p.id),
	}, nil
}

// LeaveRoom 让指定参与者离开房间（WebSocket 断开会走同一套清理逻辑）。
func (h *Hub) LeaveRoom(roomID, participantID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return ErrRoomNotFound
	}
	p := r.participants[participantID]
	if p == nil {
		return ErrParticipantNotFound
	}
	h.removeParticipantLocked(r, p)
	h.broadcastSnapshotLocked(r)
	return nil
}

// Calibrate 保存参与者最新一次校准点并重算房间内全部变换。
func (h *Hub) Calibrate(roomID, participantID string, a, b Point) (*CalibrateResult, error) {
	baseline := DistanceMeters(a.X, a.Z, b.X, b.Z)
	if math.IsNaN(baseline) || math.IsInf(baseline, 0) || baseline < MinBaselineMeters {
		return nil, ErrBaselineTooShort
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	p := r.participants[participantID]
	if p == nil {
		return nil, ErrParticipantNotFound
	}

	// 重复校准以最后一次提交为准。
	p.calA = a
	p.calB = b
	p.hasCalibration = true
	h.recomputeTransformsLocked(r)

	snapshot := h.snapshotLocked(r, participantID)
	h.broadcastSnapshotLocked(r)

	return &CalibrateResult{
		OK:             true,
		WaitingForPeer: snapshot.Self == nil || snapshot.Self.Transform == nil,
		Snapshot:       snapshot,
	}, nil
}

// Snapshot 返回以 selfID 为视角的房间快照；selfID 不在房间时 self 为 nil。
func (h *Hub) Snapshot(roomID, selfID string) (*RoomSnapshot, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	return h.snapshotLocked(r, selfID), nil
}

// CheckParticipant 校验房间与成员是否存在（WebSocket 升级前的前置检查）。
func (h *Hub) CheckParticipant(roomID, participantID string) error {
	h.mu.RLock()
	defer h.mu.RUnlock()

	r := h.rooms[roomID]
	if r == nil {
		return ErrRoomNotFound
	}
	if _, ok := r.participants[participantID]; !ok {
		return ErrParticipantNotFound
	}
	return nil
}

// Subscription 代表一个已连接的 WebSocket 参与者。
type Subscription struct {
	hub           *Hub
	roomID        string
	participantID string
	messages      chan []byte
	closed        bool
	hooks         subscriptionHooks
}

type subscriptionHooks interface {
	push(payload []byte) bool
	close()
}

// Messages 返回该连接的下行消息队列；队列由 Hub 在成员离线时关闭。
func (s *Subscription) Messages() <-chan []byte {
	return s.messages
}

// Push 向该连接投递一条定向 JSON 帧（错误提示等）；连接已失效时返回 false。
func (s *Subscription) Push(v any) bool {
	payload, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if s.hooks != nil {
		return s.hooks.push(payload)
	}
	s.hub.mu.RLock()
	defer s.hub.mu.RUnlock()
	if s.closed {
		return false
	}
	r := s.hub.rooms[s.roomID]
	if r == nil {
		return false
	}
	p := r.participants[s.participantID]
	if p == nil || p.send != s.messages {
		return false
	}
	deliver(p, payload)
	return true
}

// Close 标记该连接离线：把参与者移出房间并通知剩余成员；房间清空后交由 TTL 清理。
func (s *Subscription) Close() {
	if s.hooks != nil {
		s.hooks.close()
		return
	}
	s.hub.closeSubscription(s)
}

// Subscribe 把参与者标记为在线，ready 帧已预置在消息队列首位。
func (h *Hub) Subscribe(roomID, participantID string) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	p := r.participants[participantID]
	if p == nil {
		return nil, ErrParticipantNotFound
	}
	if p.send != nil {
		// 同一参与者重复连接：先关闭旧连接队列，避免旧连接继续收到广播。
		close(p.send)
		p.send = nil
	}

	ch := make(chan []byte, SendBufferSize)
	p.send = ch
	sub := &Subscription{hub: h, roomID: roomID, participantID: participantID, messages: ch}
	if payload, err := json.Marshal(ReadyMessage{
		Type:     "ready",
		SelfID:   p.id,
		Snapshot: h.snapshotLocked(r, p.id),
	}); err == nil {
		ch <- payload
	}
	// 成员上线同样是一次成员变化，通知房间内所有连接（含刚连上的自己）。
	h.broadcastSnapshotLocked(r)
	return sub, nil
}

// UpdatePose 更新成员位姿并按 10Hz 节流广播；非法数值返回错误且不落库。
func (h *Hub) UpdatePose(roomID, participantID string, x, z, yaw float64, stance string) error {
	if math.IsNaN(x) || math.IsNaN(z) || math.IsNaN(yaw) ||
		math.IsInf(x, 0) || math.IsInf(z, 0) || math.IsInf(yaw, 0) {
		return ErrInvalidPose
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return ErrRoomNotFound
	}
	p := r.participants[participantID]
	if p == nil {
		return ErrParticipantNotFound
	}

	now := h.now()
	p.x = clampCoordinate(x)
	p.z = clampCoordinate(z)
	p.yaw = WrapDegrees(yaw)
	p.stance = NormalizeStance(stance)
	p.hasPose = true
	p.updatedAt = now.UnixMilli()

	if now.Sub(p.lastPoseBroadcast) >= PoseMinInterval {
		if p.poseTimer != nil {
			p.poseTimer.Stop()
			p.poseTimer = nil
		}
		p.pendingPose = false
		p.lastPoseBroadcast = now
		h.broadcastPoseLocked(r, p)
		return nil
	}
	if p.pendingPose {
		// 已有一个尾随广播在排队，最新位姿会在那一刻发出。
		return nil
	}
	p.pendingPose = true
	delay := PoseMinInterval - now.Sub(p.lastPoseBroadcast)
	p.poseTimer = time.AfterFunc(delay, func() {
		h.flushPendingPose(roomID, participantID)
	})
	return nil
}

// Interact 转发互动消息给目标成员与发送者本人。
func (h *Hub) Interact(roomID, fromID, targetID, kind string) (*InteractionMessage, error) {
	kind = strings.TrimSpace(kind)
	if !ValidInteractionKind(kind) {
		return nil, ErrInvalidInteraction
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return nil, ErrRoomNotFound
	}
	from := r.participants[fromID]
	if from == nil {
		return nil, ErrParticipantNotFound
	}
	target := r.participants[targetID]
	if target == nil {
		return nil, ErrTargetNotFound
	}

	message := &InteractionMessage{
		Type:      "interaction",
		ID:        "i_" + randomHex(8),
		RoomID:    r.id,
		FromID:    from.id,
		FromName:  from.displayName,
		TargetID:  target.id,
		Kind:      kind,
		CreatedAt: h.now().UnixMilli(),
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	deliver(from, payload)
	if target.id != from.id {
		deliver(target, payload)
	}
	return message, nil
}

func (h *Hub) flushPendingPose(roomID, participantID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.rooms[roomID]
	if r == nil {
		return
	}
	p := r.participants[participantID]
	if p == nil || !p.pendingPose {
		return
	}
	p.pendingPose = false
	p.poseTimer = nil
	p.lastPoseBroadcast = h.now()
	h.broadcastPoseLocked(r, p)
}

func (h *Hub) closeSubscription(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if s.closed {
		return
	}
	s.closed = true
	r := h.rooms[s.roomID]
	if r == nil {
		return
	}
	p := r.participants[s.participantID]
	if p == nil || p.send != s.messages {
		return
	}
	h.removeParticipantLocked(r, p)
	h.broadcastSnapshotLocked(r)
}

func (h *Hub) newRoomIDLocked() string {
	for i := 0; i < 100; i++ {
		id := "r_" + randomHex(6)
		if _, exists := h.rooms[id]; !exists {
			return id
		}
	}
	return "r_" + randomHex(12)
}

func (h *Hub) newRoomCodeLocked() string {
	for i := 0; i < 200; i++ {
		code := randomCode(6)
		if _, exists := h.codes[code]; !exists {
			return code
		}
	}
	return strings.ToUpper(randomHex(8))
}

// userDeployedLocked 判断稳定用户是否已在任意房间拥有在场替身。
func (h *Hub) userDeployedLocked(userID string) bool {
	if strings.TrimSpace(userID) == "" {
		return false
	}
	for _, r := range h.rooms {
		for _, p := range r.participants {
			if p.userID == userID {
				return true
			}
		}
	}
	return false
}

func (h *Hub) newParticipantLocked(r *room, displayName, personaID, userID string, isHost bool) *participant {
	id := "p_" + randomHex(8)
	for i := 0; i < 100; i++ {
		if _, exists := r.participants[id]; !exists {
			break
		}
		id = "p_" + randomHex(8)
	}
	return &participant{
		id:          id,
		displayName: strings.TrimSpace(displayName),
		personaID:   strings.TrimSpace(personaID),
		userID:      strings.TrimSpace(userID),
		isHost:      isHost,
		stance:      StanceStanding,
		updatedAt:   h.now().UnixMilli(),
	}
}

func (h *Hub) addParticipantLocked(r *room, p *participant) {
	r.nextSeq++
	p.seq = r.nextSeq
	r.participants[p.id] = p
	r.emptySince = time.Time{}
}

func (h *Hub) removeParticipantLocked(r *room, p *participant) {
	detachParticipant(p)
	delete(r.participants, p.id)
	h.battleOnParticipantRemovedLocked(r)
	if len(r.participants) == 0 {
		r.emptySince = h.now()
	}
}

// detachParticipant 停止位姿尾随广播并关闭下行队列（关闭后 Hub 不会再投递）。
func detachParticipant(p *participant) {
	if p.poseTimer != nil {
		p.poseTimer.Stop()
		p.poseTimer = nil
	}
	p.pendingPose = false
	if p.send != nil {
		close(p.send)
		p.send = nil
	}
}

func (h *Hub) closeRoomLocked(r *room) {
	for _, p := range r.participants {
		detachParticipant(p)
	}
	r.participants = make(map[string]*participant)
}

// recomputeTransformsLocked 以房主校准点定义的房间坐标系为基准，重算所有成员变换。
func (h *Hub) recomputeTransformsLocked(r *room) {
	host := r.participants[r.hostID]
	hasHostBaseline := false
	var hostBaseline float64
	if host != nil && host.hasCalibration {
		hostBaseline = DistanceMeters(host.calA.X, host.calA.Z, host.calB.X, host.calB.Z)
		hasHostBaseline = hostBaseline >= MinBaselineMeters
	}

	for _, p := range r.participants {
		if !p.hasCalibration {
			p.transform = nil
			continue
		}
		if p.isHost {
			if hasHostBaseline {
				transform := SolveTransform(p.calA, p.calB, hostBaseline)
				p.transform = &transform
			} else {
				p.transform = nil
			}
			continue
		}
		if !hasHostBaseline {
			// 房主尚未完成有效校准，房间坐标系还不存在。
			p.transform = nil
			continue
		}
		transform := SolveTransform(p.calA, p.calB, hostBaseline)
		p.transform = &transform
	}
}

func (h *Hub) roomCalibratedLocked(r *room) bool {
	host := r.participants[r.hostID]
	if !host.calibrationReady() {
		return false
	}
	for _, p := range r.participants {
		if !p.isHost && p.calibrationReady() {
			return true
		}
	}
	return false
}

func (h *Hub) snapshotLocked(r *room, selfID string) *RoomSnapshot {
	self := r.participants[selfID]
	selfX, selfZ, selfYaw, hasSelfPose := self.roomPose()

	snapshot := &RoomSnapshot{
		RoomID:       r.id,
		Code:         r.code,
		HostID:       r.hostID,
		Calibrated:   h.roomCalibratedLocked(r),
		Participants: make([]ParticipantSnapshot, 0, len(r.participants)),
	}

	for _, p := range orderedParticipants(r) {
		view := ParticipantSnapshot{
			ID:               p.id,
			DisplayName:      p.displayName,
			PersonaID:        p.personaID,
			IsHost:           p.isHost,
			Stance:           p.stance,
			Online:           p.send != nil,
			UpdatedAt:        p.updatedAt,
			CalibrationReady: p.calibrationReady(),
		}
		if x, z, yaw, ok := p.roomPose(); ok {
			view.X = roundTo(x, 4)
			view.Z = roundTo(z, 4)
			view.Yaw = roundTo(yaw, 2)
			if hasSelfPose && self != nil && p.id != selfID {
				view.DistanceMeters = roundTo(DistanceMeters(selfX, selfZ, x, z), 3)
				view.BearingDegrees = roundTo(BearingDegrees(selfX, selfZ, selfYaw, x, z), 1)
			}
		}
		snapshot.Participants = append(snapshot.Participants, view)
	}

	if self != nil {
		selfView := &SelfSnapshot{
			ID:               self.id,
			IsHost:           self.isHost,
			CalibrationReady: self.calibrationReady(),
		}
		if self.transform != nil && self.transform.Valid {
			transform := *self.transform
			selfView.Transform = &transform
		}
		snapshot.Self = selfView
	}
	if r.battle != nil {
		snapshot.Battle = r.battle.clone()
	}
	return snapshot
}

func orderedParticipants(r *room) []*participant {
	list := make([]*participant, 0, len(r.participants))
	for _, p := range r.participants {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].seq < list[j].seq })
	return list
}

// broadcastSnapshotLocked 向房间内所有在线连接推送以其自身为视角的快照。
func (h *Hub) broadcastSnapshotLocked(r *room) {
	for _, p := range orderedParticipants(r) {
		if p.send == nil {
			continue
		}
		payload, err := json.Marshal(SnapshotMessage{
			Type:     "snapshot",
			Snapshot: h.snapshotLocked(r, p.id),
		})
		if err != nil {
			continue
		}
		deliver(p, payload)
	}
}

// broadcastPoseLocked 广播成员位姿；已校准时使用房间坐标，否则回退为本地原始位姿。
func (h *Hub) broadcastPoseLocked(r *room, p *participant) {
	x, z, yaw := p.x, p.z, p.yaw
	if roomX, roomZ, roomYaw, ok := p.roomPose(); ok {
		x, z, yaw = roundTo(roomX, 4), roundTo(roomZ, 4), roundTo(roomYaw, 2)
	}
	payload, err := json.Marshal(PoseMessage{
		Type:          "pose",
		ParticipantID: p.id,
		X:             x,
		Z:             z,
		Yaw:           yaw,
		Stance:        p.stance,
		UpdatedAt:     p.updatedAt,
	})
	if err != nil {
		return
	}
	for _, peer := range orderedParticipants(r) {
		deliver(peer, payload)
	}
}

// deliver 在 Hub 锁内做非阻塞投递；缓冲区满时丢弃最旧一条，优先保留最新状态。
func deliver(p *participant, payload []byte) {
	ch := p.send
	if ch == nil {
		return
	}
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

const roomCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randomCode(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		hexed := randomHex(n * 2)
		for i := 0; i < n; i++ {
			buf[i] = roomCodeAlphabet[int(hexed[i])%len(roomCodeAlphabet)]
		}
		return string(buf)
	}
	out := make([]byte, n)
	for i, v := range buf {
		out[i] = roomCodeAlphabet[int(v)%len(roomCodeAlphabet)]
	}
	return string(out)
}

func randomHex(n int) string {
	buf := make([]byte, (n+1)/2)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败极罕见，退化为时间戳十六进制，保证服务不中断。
		return fmt.Sprintf("%016x", uint64(time.Now().UnixNano()))[:n]
	}
	return hex.EncodeToString(buf)[:n]
}
