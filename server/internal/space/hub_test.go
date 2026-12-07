package space

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func newTestHub(t *testing.T) *Hub {
	t.Helper()
	h := NewHub(Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour})
	t.Cleanup(h.Close)
	return h
}

func mustSubscribe(t *testing.T, h *Hub, roomID, participantID string) *Subscription {
	t.Helper()
	sub, err := h.Subscribe(roomID, participantID)
	if err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	t.Cleanup(sub.Close)
	return sub
}

func readJSONFrame(t *testing.T, sub *Subscription) map[string]any {
	t.Helper()
	select {
	case payload, ok := <-sub.Messages():
		if !ok {
			t.Fatalf("订阅队列已关闭，但仍期望收到消息")
		}
		var frame map[string]any
		if err := json.Unmarshal(payload, &frame); err != nil {
			t.Fatalf("解析下行消息失败: %v", err)
		}
		return frame
	case <-time.After(2 * time.Second):
		t.Fatalf("等待下行消息超时")
		return nil
	}
}

func waitFrameType(t *testing.T, sub *Subscription, want string) map[string]any {
	t.Helper()
	for i := 0; i < 50; i++ {
		frame := readJSONFrame(t, sub)
		if frame["type"] == want {
			return frame
		}
	}
	t.Fatalf("未收到类型为 %s 的下行消息", want)
	return nil
}

func expectClosed(t *testing.T, sub *Subscription) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-sub.Messages():
			if !ok {
				return
			}
		case <-deadline:
			t.Fatalf("订阅队列未在预期时间内关闭")
		}
	}
}

func almostEqual(t *testing.T, label string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v，期望 %v（容差 %v）", label, got, want, tolerance)
	}
}

func findParticipant(t *testing.T, snapshot *RoomSnapshot, id string) ParticipantSnapshot {
	t.Helper()
	for _, p := range snapshot.Participants {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("快照中未找到参与者 %s", id)
	return ParticipantSnapshot{}
}

func floatField(t *testing.T, frame map[string]any, key string) float64 {
	t.Helper()
	v, ok := frame[key].(float64)
	if !ok {
		t.Fatalf("字段 %s 不存在或不是数字: %#v", key, frame[key])
	}
	return v
}

// TestCreateJoinAndErrors 覆盖房间创建、加入与契约错误码。
func TestCreateJoinAndErrors(t *testing.T) {
	h := newTestHub(t)

	session := h.CreateRoom("小林", "hoshino")
	if !strings.HasPrefix(session.RoomID, "r_") {
		t.Fatalf("room_id 前缀错误: %s", session.RoomID)
	}
	if len(session.Code) != 6 {
		t.Fatalf("空间码长度应为 6，实际 %q", session.Code)
	}
	if session.HostID == "" || session.HostID != session.SelfID {
		t.Fatalf("房主会话 id 错误: host=%q self=%q", session.HostID, session.SelfID)
	}
	if session.Snapshot == nil || len(session.Snapshot.Participants) != 1 {
		t.Fatalf("创建房间后快照成员数应为 1")
	}
	if session.Snapshot.Calibrated {
		t.Fatalf("刚创建的房间不应判定为已校准")
	}
	if session.Snapshot.Self == nil || !session.Snapshot.Self.IsHost || session.Snapshot.Self.Transform != nil {
		t.Fatalf("房主 self 字段错误: %#v", session.Snapshot.Self)
	}
	if host := session.Snapshot.Participants[0]; host.DisplayName != "小林" || host.PersonaID != "hoshino" || !host.IsHost {
		t.Fatalf("房主成员信息错误: %#v", host)
	}

	// 空间码大小写不敏感
	join, err := h.JoinRoom(strings.ToLower(session.Code), "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	if join.RoomID != session.RoomID || join.HostID != session.HostID {
		t.Fatalf("加入响应房间信息错误: %#v", join)
	}
	if join.SelfID == session.HostID {
		t.Fatalf("访客 id 不应与房主相同")
	}
	if len(join.Snapshot.Participants) != 2 {
		t.Fatalf("加入后成员数应为 2，实际 %d", len(join.Snapshot.Participants))
	}
	if join.Snapshot.Self == nil || join.Snapshot.Self.IsHost {
		t.Fatalf("访客 self 字段错误: %#v", join.Snapshot.Self)
	}

	if _, err := h.JoinRoom("ZZZZZZ", "无名", "luna"); !errors.Is(err, ErrCodeNotFound) {
		t.Fatalf("未知空间码应返回 ErrCodeNotFound，实际 %v", err)
	}
	if _, err := h.Snapshot("r_missing", ""); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("未知房间应返回 ErrRoomNotFound，实际 %v", err)
	}
	if err := h.LeaveRoom("r_missing", "p_missing"); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("未知房间离开应返回 ErrRoomNotFound，实际 %v", err)
	}
	if err := h.LeaveRoom(session.RoomID, "p_missing"); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("未知参与者离开应返回 ErrParticipantNotFound，实际 %v", err)
	}

	// self_id 不在房间时 self 为 null，距离与方位全为 0
	snapshot, err := h.Snapshot(session.RoomID, "p_missing")
	if err != nil {
		t.Fatalf("查询快照失败: %v", err)
	}
	if snapshot.Self != nil {
		t.Fatalf("self_id 不属于房间时 self 应为 null")
	}
	for _, p := range snapshot.Participants {
		if p.DistanceMeters != 0 || p.BearingDegrees != 0 {
			t.Fatalf("self 缺失时距离/方位应为 0: %#v", p)
		}
	}
}

// TestTwoPointCalibrationTransform 用已知旋转+平移构造双方校准点，校验 1cm 精度。
func TestTwoPointCalibrationTransform(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	// 房主本地坐标系即房间坐标系：A=(0,0)，B=(0,1)，d=1m。
	hostResult, err := h.Calibrate(roomID, hostID, Point{X: 0, Z: 0}, Point{X: 0, Z: 1})
	if err != nil {
		t.Fatalf("房主校准失败: %v", err)
	}
	if hostResult.WaitingForPeer {
		t.Fatalf("房主提交校准后自身变换可解，waiting_for_peer 应为 false")
	}
	if hostResult.Snapshot.Calibrated {
		t.Fatalf("仅房主校准不应判定房间已校准")
	}
	hostTransform := hostResult.Snapshot.Self.Transform
	if hostTransform == nil {
		t.Fatalf("房主 self.transform 不应为 null")
	}
	almostEqual(t, "房主 yaw_deg", hostTransform.YawDeg, 0, 1e-6)
	almostEqual(t, "房主 scale", hostTransform.Scale, 1, 1e-9)
	almostEqual(t, "房主 origin_x", hostTransform.OriginX, 0, 1e-9)
	almostEqual(t, "房主 origin_z", hostTransform.OriginZ, 0, 1e-9)
	if !hostTransform.Valid {
		t.Fatalf("房主校准应有效")
	}
	almostEqual(t, "房主 quality", hostTransform.Quality, 1, 1e-9)

	// 访客本地坐标系相对房间绕 Y 旋转 90 度、平移 (2,-1)；同一对物理点换算到访客本地为
	// A=(-1,-2)、B=(-2,-2)，基线长度 1m。
	guestResult, err := h.Calibrate(roomID, guestID, Point{X: -1, Z: -2}, Point{X: -2, Z: -2})
	if err != nil {
		t.Fatalf("访客校准失败: %v", err)
	}
	if guestResult.WaitingForPeer {
		t.Fatalf("双方校准完成后 waiting_for_peer 应为 false")
	}
	if !guestResult.Snapshot.Calibrated {
		t.Fatalf("双方有效校准后房间应判定为已校准")
	}
	guestTransform := guestResult.Snapshot.Self.Transform
	if guestTransform == nil {
		t.Fatalf("访客 self.transform 不应为 null")
	}
	almostEqual(t, "访客 origin_x", guestTransform.OriginX, 2, 0.01)
	almostEqual(t, "访客 origin_z", guestTransform.OriginZ, -1, 0.01)
	almostEqual(t, "访客 yaw_deg", guestTransform.YawDeg, 90, 0.01)
	almostEqual(t, "访客 scale", guestTransform.Scale, 1, 0.01)
	if !guestTransform.Valid {
		t.Fatalf("访客校准应有效")
	}

	// 位姿映射：房主在房间原点，访客本地 (-1,-1)/yaw0 映射到房间 (1,0)/yaw90。
	if err := h.UpdatePose(roomID, hostID, 0, 0, 0, StanceStanding); err != nil {
		t.Fatalf("更新房主位姿失败: %v", err)
	}
	if err := h.UpdatePose(roomID, guestID, -1, -1, 0, StanceSitting); err != nil {
		t.Fatalf("更新访客位姿失败: %v", err)
	}

	hostView, err := h.Snapshot(roomID, hostID)
	if err != nil {
		t.Fatalf("查询房主快照失败: %v", err)
	}
	guestInHostView := findParticipant(t, hostView, guestID)
	almostEqual(t, "访客房间 x", guestInHostView.X, 1, 0.01)
	almostEqual(t, "访客房间 z", guestInHostView.Z, 0, 0.01)
	almostEqual(t, "访客房间 yaw", guestInHostView.Yaw, 90, 0.01)
	almostEqual(t, "访客离房主距离", guestInHostView.DistanceMeters, 1, 0.01)
	almostEqual(t, "访客相对房主方位", guestInHostView.BearingDegrees, 90, 0.1)
	if guestInHostView.Stance != StanceSitting {
		t.Fatalf("姿态应保留 SITTING，实际 %s", guestInHostView.Stance)
	}

	guestView, err := h.Snapshot(roomID, guestID)
	if err != nil {
		t.Fatalf("查询访客快照失败: %v", err)
	}
	hostInGuestView := findParticipant(t, guestView, hostID)
	almostEqual(t, "房主离访客距离", hostInGuestView.DistanceMeters, 1, 0.01)
	almostEqual(t, "房主相对访客方位", hostInGuestView.BearingDegrees, -180, 0.1)
	// 参与者列表包含自己
	selfInGuestView := findParticipant(t, guestView, guestID)
	if selfInGuestView.DistanceMeters != 0 || selfInGuestView.BearingDegrees != 0 {
		t.Fatalf("自身条目的距离/方位应为 0: %#v", selfInGuestView)
	}
}

// TestCalibrationValidation 覆盖基线过短、尺度越界与等待对端三种情况。
func TestCalibrationValidation(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	if _, err := h.Calibrate(roomID, hostID, Point{X: 0.1, Z: 0.1}, Point{X: 0.1, Z: 0.1}); !errors.Is(err, ErrBaselineTooShort) {
		t.Fatalf("两点重合应返回 ErrBaselineTooShort，实际 %v", err)
	}
	if _, err := h.Calibrate(roomID, hostID, Point{X: 0, Z: 0}, Point{X: 0.1, Z: 0}); !errors.Is(err, ErrBaselineTooShort) {
		t.Fatalf("基线 10cm 应返回 ErrBaselineTooShort，实际 %v", err)
	}
	if _, err := h.Calibrate(roomID, "p_missing", Point{X: 0, Z: 0}, Point{X: 0, Z: 1}); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("未知参与者校准应返回 ErrParticipantNotFound，实际 %v", err)
	}

	// 房主未校准时访客求解不出变换，应处于等待对端状态。
	guestOnly, err := h.Calibrate(roomID, guestID, Point{X: 0, Z: 0}, Point{X: 0, Z: 1})
	if err != nil {
		t.Fatalf("访客提前校准不应报错: %v", err)
	}
	if !guestOnly.WaitingForPeer || guestOnly.Snapshot.Self.Transform != nil {
		t.Fatalf("房主未校准时访客应等待对端且 transform 为 null")
	}
	if guestOnly.Snapshot.Calibrated {
		t.Fatalf("房主未校准时不应判定房间已校准")
	}

	// 房主基线 15cm：quality = 0.5，仍在有效区间。
	hostResult, err := h.Calibrate(roomID, hostID, Point{X: 0, Z: 0}, Point{X: 0, Z: 0.15})
	if err != nil {
		t.Fatalf("房主 15cm 基线校准失败: %v", err)
	}
	hostTransform := hostResult.Snapshot.Self.Transform
	if hostTransform == nil || !hostTransform.Valid {
		t.Fatalf("房主 15cm 基线应有效: %#v", hostTransform)
	}
	almostEqual(t, "15cm 基线 quality", hostTransform.Quality, 0.5, 1e-9)

	// 访客基线 20cm、房主基线 15cm 时 s=0.75 正好在边界，再放大偏差即无效。
	badResult, err := h.Calibrate(roomID, guestID, Point{X: 0, Z: 0}, Point{X: 0.2, Z: 0})
	if err != nil {
		t.Fatalf("访客 20cm 基线校准不应报错: %v", err)
	}
	if badResult.Snapshot.Self.Transform != nil {
		t.Fatalf("尺度越界时 self.transform 应为 null")
	}
	if badResult.Snapshot.Calibrated {
		t.Fatalf("尺度越界时房间不应判定为已校准")
	}
	if !badResult.WaitingForPeer {
		t.Fatalf("尺度越界时应继续等待对端重新校准")
	}
}

// TestRecalibrationKeepsLatest 覆盖重复校准取最新值以及房主重校准后访客变换重算。
func TestRecalibrationKeepsLatest(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	if _, err := h.Calibrate(roomID, hostID, Point{X: 0, Z: 0}, Point{X: 0, Z: 1}); err != nil {
		t.Fatalf("房主校准失败: %v", err)
	}
	// 第一次：旋转 90 度、平移 (2,-1)。
	first, err := h.Calibrate(roomID, guestID, Point{X: -1, Z: -2}, Point{X: -2, Z: -2})
	if err != nil {
		t.Fatalf("访客首次校准失败: %v", err)
	}
	almostEqual(t, "首次变换 yaw", first.Snapshot.Self.Transform.YawDeg, 90, 0.01)

	// 第二次提交应覆盖为同一坐标系（identity）：origin=(0,0)、yaw=0、scale=1。
	second, err := h.Calibrate(roomID, guestID, Point{X: 0, Z: 0}, Point{X: 0, Z: 1})
	if err != nil {
		t.Fatalf("访客二次校准失败: %v", err)
	}
	latest := second.Snapshot.Self.Transform
	almostEqual(t, "重复校准 origin_x", latest.OriginX, 0, 1e-6)
	almostEqual(t, "重复校准 origin_z", latest.OriginZ, 0, 1e-6)
	almostEqual(t, "重复校准 yaw", latest.YawDeg, 0, 1e-6)
	almostEqual(t, "重复校准 scale", latest.Scale, 1, 1e-6)

	// 房主重校准（基线 1.2m）后，访客已存校准点应自动按新房间坐标系重算：s=1.2。
	hostAgain, err := h.Calibrate(roomID, hostID, Point{X: 1, Z: 1}, Point{X: 1, Z: 2.2})
	if err != nil {
		t.Fatalf("房主重校准失败: %v", err)
	}
	hostView := findParticipant(t, hostAgain.Snapshot, hostID)
	almostEqual(t, "房主重校准后 origin_x", hostAgain.Snapshot.Self.Transform.OriginX, -1, 0.01)
	_ = hostView

	guestView, err := h.Snapshot(roomID, guestID)
	if err != nil {
		t.Fatalf("查询访客快照失败: %v", err)
	}
	if guestView.Self.Transform == nil || !guestView.Self.Transform.Valid {
		t.Fatalf("房主重校准后访客变换应重算为有效: %#v", guestView.Self.Transform)
	}
	almostEqual(t, "房主重校准后访客 scale", guestView.Self.Transform.Scale, 1.2, 1e-6)
	almostEqual(t, "房主重校准后访客 origin_z", guestView.Self.Transform.OriginZ, 0, 1e-9)
}

// TestInteractionForwarding 覆盖互动白名单、双方送达与错误码。
func TestInteractionForwarding(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	hostSub := mustSubscribe(t, h, roomID, hostID)
	guestSub := mustSubscribe(t, h, roomID, guestID)
	if frame := waitFrameType(t, hostSub, "ready"); frame["self_id"] != hostID {
		t.Fatalf("房主 ready 帧 self_id 错误: %#v", frame)
	}
	if frame := waitFrameType(t, guestSub, "ready"); frame["self_id"] != guestID {
		t.Fatalf("访客 ready 帧 self_id 错误: %#v", frame)
	}

	message, err := h.Interact(roomID, guestID, hostID, "wave")
	if err != nil {
		t.Fatalf("互动发送失败: %v", err)
	}
	if !strings.HasPrefix(message.ID, "i_") || message.FromName != "阿澈" || message.RoomID != roomID {
		t.Fatalf("互动消息字段错误: %#v", message)
	}
	for name, sub := range map[string]*Subscription{"目标": hostSub, "发送者": guestSub} {
		frame := waitFrameType(t, sub, "interaction")
		if frame["from_id"] != guestID || frame["target_id"] != hostID || frame["kind"] != "wave" {
			t.Fatalf("%s收到的互动帧内容错误: %#v", name, frame)
		}
		if frame["from_name"] != "阿澈" || frame["room_id"] != roomID {
			t.Fatalf("%s收到的互动帧缺少字段: %#v", name, frame)
		}
		if floatField(t, frame, "created_at") <= 0 {
			t.Fatalf("created_at 应为毫秒时间戳: %#v", frame)
		}
	}

	if _, err := h.Interact(roomID, guestID, hostID, "dance"); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("非白名单互动应返回 ErrInvalidInteraction，实际 %v", err)
	}
	if _, err := h.Interact(roomID, guestID, "p_missing", "wave"); !errors.Is(err, ErrTargetNotFound) {
		t.Fatalf("目标不存在应返回 ErrTargetNotFound，实际 %v", err)
	}
	if _, err := h.Interact(roomID, "p_missing", hostID, "wave"); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("发送者不存在应返回 ErrParticipantNotFound，实际 %v", err)
	}
}

// TestLeaveAndDisconnectCleanup 覆盖 REST 离开、WS 断开、重复连接与订阅关闭清理。
func TestLeaveAndDisconnectCleanup(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	hostSub := mustSubscribe(t, h, roomID, hostID)
	guestSub := mustSubscribe(t, h, roomID, guestID)
	waitFrameType(t, hostSub, "ready")
	waitFrameType(t, guestSub, "ready")

	// REST 离开：访客订阅队列被关闭，房主收到成员减少后的快照。
	if err := h.LeaveRoom(roomID, guestID); err != nil {
		t.Fatalf("离开房间失败: %v", err)
	}
	expectClosed(t, guestSub)
	snapshot, err := h.Snapshot(roomID, hostID)
	if err != nil {
		t.Fatalf("查询快照失败: %v", err)
	}
	if len(snapshot.Participants) != 1 {
		t.Fatalf("访客离开后成员数应为 1，实际 %d", len(snapshot.Participants))
	}
	if !snapshot.Participants[0].Online {
		t.Fatalf("房主连接中应标记 online")
	}

	// 重新加入并断开 WebSocket：订阅关闭即从房间移除。
	reJoin, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("重新加入房间失败: %v", err)
	}
	guestSub2 := mustSubscribe(t, h, roomID, reJoin.SelfID)
	waitFrameType(t, guestSub2, "ready")

	// 同一参与者重复连接：旧订阅队列应被关闭。
	guestSub3, err := h.Subscribe(roomID, reJoin.SelfID)
	if err != nil {
		t.Fatalf("重复连接失败: %v", err)
	}
	defer guestSub3.Close()
	expectClosed(t, guestSub2)
	waitFrameType(t, guestSub3, "ready")

	guestSub3.Close()
	snapshot, err = h.Snapshot(roomID, hostID)
	if err != nil {
		t.Fatalf("查询快照失败: %v", err)
	}
	if len(snapshot.Participants) != 1 {
		t.Fatalf("断开后成员数应为 1，实际 %d", len(snapshot.Participants))
	}
	if guestSub3.Push(ErrorMessage{Type: "error", Detail: "不应送达"}) {
		t.Fatalf("已关闭的订阅不应还能投递消息")
	}

	// 重复 Close 是幂等的。
	guestSub3.Close()
	guestSub.Close()
}

// TestEmptyRoomTTL 验证空房间按 TTL 清理，且空间码同时失效。
func TestEmptyRoomTTL(t *testing.T) {
	h := NewHub(Config{EmptyRoomTTL: 0, SweepInterval: time.Hour})
	t.Cleanup(h.Close)

	session := h.CreateRoom("小林", "hoshino")
	if err := h.LeaveRoom(session.RoomID, session.HostID); err != nil {
		t.Fatalf("房主离开失败: %v", err)
	}
	// TTL 未到时应仍可查询到空房间。
	if _, err := h.Snapshot(session.RoomID, ""); err != nil {
		t.Fatalf("清理前空房间应仍存在: %v", err)
	}
	h.Sweep()
	if _, err := h.Snapshot(session.RoomID, ""); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("TTL 到期后房间应被清理，实际 %v", err)
	}
	if _, err := h.JoinRoom(session.Code, "阿澈", "luna"); !errors.Is(err, ErrCodeNotFound) {
		t.Fatalf("房间清理后空间码应失效，实际 %v", err)
	}

	// TTL 未到期时 Sweep 不应删除房间。
	h2 := NewHub(Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour})
	t.Cleanup(h2.Close)
	session2 := h2.CreateRoom("小林", "hoshino")
	if err := h2.LeaveRoom(session2.RoomID, session2.HostID); err != nil {
		t.Fatalf("房主离开失败: %v", err)
	}
	h2.Sweep()
	if _, err := h2.Snapshot(session2.RoomID, ""); err != nil {
		t.Fatalf("TTL 未到期时房间不应被清理: %v", err)
	}
}

// TestPoseThrottleAndNormalization 覆盖 10Hz 节流、姿态回落与坐标裁剪。
func TestPoseThrottleAndNormalization(t *testing.T) {
	h := newTestHub(t)
	session := h.CreateRoom("小林", "hoshino")
	join, err := h.JoinRoom(session.Code, "阿澈", "luna")
	if err != nil {
		t.Fatalf("加入房间失败: %v", err)
	}
	roomID, hostID, guestID := session.RoomID, session.HostID, join.SelfID

	hostSub := mustSubscribe(t, h, roomID, hostID)
	guestSub := mustSubscribe(t, h, roomID, guestID)
	waitFrameType(t, guestSub, "ready")
	waitFrameType(t, hostSub, "ready")

	for i := 0; i < 5; i++ {
		if err := h.UpdatePose(roomID, hostID, float64(i), 0, 0, StanceStanding); err != nil {
			t.Fatalf("更新位姿失败: %v", err)
		}
	}
	first := waitFrameType(t, guestSub, "pose")
	almostEqual(t, "首个位姿 x", floatField(t, first, "x"), 0, 1e-9)
	if first["participant_id"] != hostID || first["stance"] != StanceStanding {
		t.Fatalf("位姿帧字段错误: %#v", first)
	}
	// 尾随广播应带来最新位姿（x=4），保证停止移动时对端不会停在旧位置。
	last := waitFrameType(t, guestSub, "pose")
	almostEqual(t, "尾随位姿 x", floatField(t, last, "x"), 4, 1e-9)
	select {
	case payload := <-guestSub.Messages():
		var frame map[string]any
		_ = json.Unmarshal(payload, &frame)
		if frame["type"] == "pose" {
			t.Fatalf("10Hz 节流应丢弃多余位姿，实际又收到: %#v", frame)
		}
	case <-time.After(250 * time.Millisecond):
	}

	// 非法数值被拒绝；越界坐标被裁剪；非法姿态回落为 STANDING；yaw 归一化。
	if err := h.UpdatePose(roomID, guestID, math.NaN(), 0, 0, StanceStanding); !errors.Is(err, ErrInvalidPose) {
		t.Fatalf("NaN 位姿应返回 ErrInvalidPose，实际 %v", err)
	}
	if err := h.UpdatePose(roomID, guestID, 999, -999, 270, "DANCE"); err != nil {
		t.Fatalf("越界位姿应被裁剪而非报错: %v", err)
	}
	// 未校准成员在快照中不给出房间坐标，但广播帧会回退为已裁剪的本地位姿。
	poseFrame := waitFrameType(t, guestSub, "pose")
	almostEqual(t, "坐标裁剪 x", floatField(t, poseFrame, "x"), MaxCoordinateMeters, 1e-9)
	almostEqual(t, "坐标裁剪 z", floatField(t, poseFrame, "z"), -MaxCoordinateMeters, 1e-9)
	almostEqual(t, "yaw 归一化", floatField(t, poseFrame, "yaw"), -90, 1e-9)
	if poseFrame["stance"] != StanceStanding {
		t.Fatalf("非法姿态应回落为 STANDING，实际 %v", poseFrame["stance"])
	}
	view, err := h.Snapshot(roomID, hostID)
	if err != nil {
		t.Fatalf("查询快照失败: %v", err)
	}
	guest := findParticipant(t, view, guestID)
	if guest.Stance != StanceStanding {
		t.Fatalf("快照中非法姿态应回落为 STANDING，实际 %s", guest.Stance)
	}
}

// TestGeometryHelpers 校验契约公式：旋转换算、逆变换往返、距离与方位。
func TestGeometryHelpers(t *testing.T) {
	if got := WrapDegrees(180); got != -180 {
		t.Fatalf("wrap(180) 应为 -180，实际 %v", got)
	}
	if got := WrapDegrees(-180); got != -180 {
		t.Fatalf("wrap(-180) 应为 -180，实际 %v", got)
	}
	if got := WrapDegrees(270); got != -90 {
		t.Fatalf("wrap(270) 应为 -90，实际 %v", got)
	}
	if got := WrapDegrees(360); got != 0 {
		t.Fatalf("wrap(360) 应为 0，实际 %v", got)
	}

	almostEqual(t, "距离 3-4-5", DistanceMeters(0, 0, 3, 4), 5, 1e-12)
	almostEqual(t, "正前方位", BearingDegrees(0, 0, 0, 0, 1), 0, 1e-12)
	almostEqual(t, "正右方位", BearingDegrees(0, 0, 0, 1, 0), 90, 1e-12)
	almostEqual(t, "正左方位", BearingDegrees(0, 0, 0, -1, 0), -90, 1e-12)
	almostEqual(t, "正后方位", BearingDegrees(0, 0, 0, 0, -1), -180, 1e-12)

	// theta=90 度时 (1,0) -> (0,-1)。
	quarter := Transform{YawDeg: 90, Scale: 1}
	x, z, yaw := quarter.Apply(1, 0, 0)
	almostEqual(t, "R(90) x", x, 0, 1e-12)
	almostEqual(t, "R(90) z", z, -1, 1e-12)
	almostEqual(t, "yaw 平移", yaw, 90, 1e-12)

	// 两点求解：a=(0,0)、b=(1,0)、基线 1m => theta=-90 度，把 b 映射到 (0,1)。
	transform := SolveTransform(Point{X: 0, Z: 0}, Point{X: 1, Z: 0}, 1)
	if !transform.Valid {
		t.Fatalf("1m 基线应有效: %#v", transform)
	}
	almostEqual(t, "两点求解 yaw", transform.YawDeg, -90, 1e-9)
	almostEqual(t, "两点求解 scale", transform.Scale, 1, 1e-12)
	bx, bz, _ := transform.Apply(1, 0, 0)
	almostEqual(t, "B 映射到 x=0", bx, 0, 1e-9)
	almostEqual(t, "B 映射到 z=d", bz, 1, 1e-9)

	// 正逆变换往返误差应可忽略。
	for _, point := range []Point{{X: 1.3, Z: -0.7}, {X: -2.1, Z: 0.4}} {
		rx, rz, ryaw := transform.Apply(point.X, point.Z, 33)
		lx, lz, lyaw := transform.InverseApply(rx, rz, ryaw)
		almostEqual(t, "往返 x", lx, point.X, 1e-9)
		almostEqual(t, "往返 z", lz, point.Z, 1e-9)
		almostEqual(t, "往返 yaw", WrapDegrees(lyaw), 33, 1e-9)
	}

	// 基线过短时无效且质量为 0。
	invalid := SolveTransform(Point{X: 0, Z: 0}, Point{X: 0.1, Z: 0}, 0.1)
	if invalid.Valid || invalid.Quality != 0 {
		t.Fatalf("10cm 基线应判定无效且 quality=0: %#v", invalid)
	}
}

// TestSingleAvatarPerUser 验证同一稳定用户同时只能有一个在场替身。
func TestSingleAvatarPerUser(t *testing.T) {
	h := newTestHub(t)

	host, err := h.CreateRoomWithUser("小林", "hoshino", "install_a")
	if err != nil {
		t.Fatalf("创建房间失败: %v", err)
	}
	if _, err := h.JoinRoomWithUser(host.Code, "另一个入口", "luna", "install_a"); !errors.Is(err, ErrUserAlreadyDeployed) {
		t.Fatalf("同一用户再次加入应被拒绝，实际 %v", err)
	}

	// 不同用户仍可正常加入。
	if _, err := h.JoinRoomWithUser(host.Code, "阿澈", "luna", "install_b"); err != nil {
		t.Fatalf("不同用户加入失败: %v", err)
	}

	// 原用户离开后可重新加入。
	if err := h.LeaveRoom(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("离开房间失败: %v", err)
	}
	if _, err := h.JoinRoomWithUser(host.Code, "小林", "hoshino", "install_a"); err != nil {
		t.Fatalf("离开后重新加入失败: %v", err)
	}
}
