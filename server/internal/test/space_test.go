package test

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

type spaceSessionWire struct {
	RoomID   string             `json:"room_id"`
	Code     string             `json:"code"`
	HostID   string             `json:"host_id"`
	SelfID   string             `json:"self_id"`
	Snapshot space.RoomSnapshot `json:"snapshot"`
}

type spaceCalibrateWire struct {
	OK             bool               `json:"ok"`
	WaitingForPeer bool               `json:"waiting_for_peer"`
	Snapshot       space.RoomSnapshot `json:"snapshot"`
}

// newSpaceTestServer 用独立 Hub 搭建 HTTP/WS 测试服务器，测试结束后恢复全局实例。
func newSpaceTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	router := setupTestRouter()
	hub := space.NewHub(space.Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour})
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

func spacePostJSON(t *testing.T, baseURL, path string, payload any, out any) int {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化请求体失败: %v", err)
	}
	resp, err := http.Post(baseURL+path, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("解析 %s 响应失败: %v（原始内容 %s）", path, err, string(raw))
		}
	}
	return resp.StatusCode
}

func spaceGetJSON(t *testing.T, target string, out any) int {
	t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		t.Fatalf("GET %s 失败: %v", target, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("解析 GET %s 响应失败: %v（原始内容 %s）", target, err, string(raw))
		}
	}
	return resp.StatusCode
}

func spaceDialWS(t *testing.T, server *httptest.Server, roomID, participantID string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") +
		"/api/v1/space/ws?room_id=" + url.QueryEscape(roomID) +
		"&participant_id=" + url.QueryEscape(participantID)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WebSocket 连接失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func spaceReadWSUntil(t *testing.T, conn *websocket.Conn, predicate func(map[string]any) bool, label string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_ = conn.SetReadDeadline(deadline)
		var frame map[string]any
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("读取 WebSocket 消息失败（等待 %s）: %v", label, err)
		}
		if predicate(frame) {
			return frame
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %s 超时", label)
		}
	}
}

func spaceReadWSType(t *testing.T, conn *websocket.Conn, want string) map[string]any {
	t.Helper()
	return spaceReadWSUntil(t, conn, func(frame map[string]any) bool {
		return frame["type"] == want
	}, "类型为 "+want+" 的消息")
}

func spaceFindParticipant(t *testing.T, snapshot space.RoomSnapshot, id string) space.ParticipantSnapshot {
	t.Helper()
	for _, p := range snapshot.Participants {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("快照中未找到参与者 %s", id)
	return space.ParticipantSnapshot{}
}

func spaceAlmostEqual(t *testing.T, label string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v，期望 %v（容差 %v）", label, got, want, tolerance)
	}
}

func spaceAssertKeys(t *testing.T, label string, value any, keys ...string) {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s 不是 JSON 对象: %#v", label, value)
	}
	for _, key := range keys {
		if _, exists := object[key]; !exists {
			t.Fatalf("%s 缺少契约字段 %s: %#v", label, key, object)
		}
	}
}

// TestSpaceRestLifecycle 覆盖 REST 创建/加入/查询/校准/离开全流程。
func TestSpaceRestLifecycle(t *testing.T) {
	server := newSpaceTestServer(t)

	var created spaceSessionWire
	status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "小林",
		"persona_id":   "hoshino",
	}, &created)
	if status != http.StatusOK {
		t.Fatalf("创建房间状态码应为 200，实际 %d", status)
	}
	if !strings.HasPrefix(created.RoomID, "r_") || len(created.Code) != 6 {
		t.Fatalf("创建响应字段错误: %#v", created)
	}
	if created.Snapshot.RoomID != created.RoomID || created.Snapshot.Code != created.Code {
		t.Fatalf("快照与房间字段不一致: %#v", created.Snapshot)
	}
	if len(created.Snapshot.Participants) != 1 || created.Snapshot.Calibrated {
		t.Fatalf("新建房间快照错误: %#v", created.Snapshot)
	}

	var joined spaceSessionWire
	status = spacePostJSON(t, server.URL, "/api/v1/space/rooms/join", map[string]any{
		"code":         created.Code,
		"display_name": "阿澈",
		"persona_id":   "luna",
	}, &joined)
	if status != http.StatusOK {
		t.Fatalf("加入房间状态码应为 200，实际 %d", status)
	}
	if joined.SelfID == created.SelfID || joined.Snapshot.Self == nil || joined.Snapshot.Self.ID != joined.SelfID {
		t.Fatalf("加入响应 self 字段错误: %#v", joined)
	}
	if len(joined.Snapshot.Participants) != 2 {
		t.Fatalf("加入后成员数应为 2，实际 %d", len(joined.Snapshot.Participants))
	}

	var snapshot space.RoomSnapshot
	status = spaceGetJSON(t, server.URL+"/api/v1/space/rooms/"+created.RoomID+"?self_id="+url.QueryEscape(joined.SelfID), &snapshot)
	if status != http.StatusOK {
		t.Fatalf("查询房间状态码应为 200，实际 %d", status)
	}
	if snapshot.Self == nil || snapshot.Self.ID != joined.SelfID || snapshot.Self.IsHost {
		t.Fatalf("查询快照 self 字段错误: %#v", snapshot.Self)
	}

	// 房主校准：本地坐标系即房间坐标系，A=(0,0)、B=(0,1)。
	var hostCalibration spaceCalibrateWire
	status = spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/calibrate", map[string]any{
		"participant_id": created.SelfID,
		"a":              map[string]any{"x": 0.0, "z": 0.0},
		"b":              map[string]any{"x": 0.0, "z": 1.0},
	}, &hostCalibration)
	if status != http.StatusOK || !hostCalibration.OK {
		t.Fatalf("房主校准失败: status=%d body=%#v", status, hostCalibration)
	}
	if hostCalibration.WaitingForPeer {
		t.Fatalf("房主校准后 self.transform 可解，waiting_for_peer 应为 false")
	}
	if hostCalibration.Snapshot.Calibrated {
		t.Fatalf("仅房主校准不应判定房间已校准")
	}
	if hostCalibration.Snapshot.Self.Transform == nil || !hostCalibration.Snapshot.Self.Transform.Valid {
		t.Fatalf("房主 self.transform 应有效: %#v", hostCalibration.Snapshot.Self)
	}

	// 访客校准：已知绕 Y 旋转 90 度、平移 (2,-1)。
	var guestCalibration spaceCalibrateWire
	status = spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/calibrate", map[string]any{
		"participant_id": joined.SelfID,
		"a":              map[string]any{"x": -1.0, "z": -2.0},
		"b":              map[string]any{"x": -2.0, "z": -2.0},
	}, &guestCalibration)
	if status != http.StatusOK || guestCalibration.WaitingForPeer {
		t.Fatalf("访客校准失败: status=%d body=%#v", status, guestCalibration)
	}
	if !guestCalibration.Snapshot.Calibrated {
		t.Fatalf("双方校准后房间应判定为已校准")
	}
	guestTransform := guestCalibration.Snapshot.Self.Transform
	if guestTransform == nil || !guestTransform.Valid {
		t.Fatalf("访客 self.transform 应有效: %#v", guestCalibration.Snapshot.Self)
	}
	spaceAlmostEqual(t, "访客 origin_x", guestTransform.OriginX, 2, 0.01)
	spaceAlmostEqual(t, "访客 origin_z", guestTransform.OriginZ, -1, 0.01)
	spaceAlmostEqual(t, "访客 yaw_deg", guestTransform.YawDeg, 90, 0.01)
	spaceAlmostEqual(t, "访客 scale", guestTransform.Scale, 1, 0.01)

	// 离开房间后成员数减少。
	status = spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/leave", map[string]any{
		"participant_id": joined.SelfID,
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("离开房间状态码应为 200，实际 %d", status)
	}
	status = spaceGetJSON(t, server.URL+"/api/v1/space/rooms/"+created.RoomID+"?self_id="+url.QueryEscape(created.SelfID), &snapshot)
	if status != http.StatusOK || len(snapshot.Participants) != 1 {
		t.Fatalf("离开后成员信息错误: status=%d snapshot=%#v", status, snapshot)
	}
}

// TestSpaceWebSocketFlow 覆盖 ready/snapshot/pose 广播/互动双向送达/断开清理。
func TestSpaceWebSocketFlow(t *testing.T) {
	server := newSpaceTestServer(t)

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

	// 双方完成校准，位姿将以房间坐标广播。
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+roomID+"/calibrate", map[string]any{
		"participant_id": hostID,
		"a":              map[string]any{"x": 0.0, "z": 0.0},
		"b":              map[string]any{"x": 0.0, "z": 1.0},
	}, nil); status != http.StatusOK {
		t.Fatalf("房主校准失败: %d", status)
	}
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+roomID+"/calibrate", map[string]any{
		"participant_id": guestID,
		"a":              map[string]any{"x": -1.0, "z": -2.0},
		"b":              map[string]any{"x": -2.0, "z": -2.0},
	}, nil); status != http.StatusOK {
		t.Fatalf("访客校准失败: %d", status)
	}

	hostConn := spaceDialWS(t, server, roomID, hostID)
	hostReady := spaceReadWSType(t, hostConn, "ready")
	if hostReady["self_id"] != hostID {
		t.Fatalf("房主 ready 帧 self_id 错误: %#v", hostReady)
	}
	spaceAssertKeys(t, "ready 帧", hostReady, "type", "self_id", "snapshot")

	guestConn := spaceDialWS(t, server, roomID, guestID)
	guestReady := spaceReadWSType(t, guestConn, "ready")
	if guestReady["self_id"] != guestID {
		t.Fatalf("访客 ready 帧 self_id 错误: %#v", guestReady)
	}

	// 房主位姿：房主本地即房间坐标系，广播值应与上报值一致。
	if err := hostConn.WriteJSON(map[string]any{
		"type":   "pose",
		"x":      0.4,
		"z":      -0.2,
		"yaw":    45.0,
		"stance": "STANDING",
	}); err != nil {
		t.Fatalf("发送房主位姿失败: %v", err)
	}
	hostPose := spaceReadWSType(t, guestConn, "pose")
	if hostPose["participant_id"] != hostID {
		t.Fatalf("位姿帧 participant_id 错误: %#v", hostPose)
	}
	spaceAlmostEqual(t, "房主位姿 x", hostPose["x"].(float64), 0.4, 1e-6)
	spaceAlmostEqual(t, "房主位姿 z", hostPose["z"].(float64), -0.2, 1e-6)
	spaceAlmostEqual(t, "房主位姿 yaw", hostPose["yaw"].(float64), 45, 1e-6)
	if hostPose["stance"] != "STANDING" {
		t.Fatalf("位姿帧 stance 错误: %#v", hostPose)
	}
	// 广播包含发送者本人。
	selfPose := spaceReadWSType(t, hostConn, "pose")
	if selfPose["participant_id"] != hostID {
		t.Fatalf("发送者本人也应收到自己的位姿广播: %#v", selfPose)
	}

	// 访客位姿：本地 (0.5,0.5) 经 90 度旋转 + (2,-1) 平移 => 房间 (2.5,-1.5)、yaw 90。
	if err := guestConn.WriteJSON(map[string]any{
		"type":   "pose",
		"x":      0.5,
		"z":      0.5,
		"yaw":    0.0,
		"stance": "SITTING",
	}); err != nil {
		t.Fatalf("发送访客位姿失败: %v", err)
	}
	guestPose := spaceReadWSType(t, hostConn, "pose")
	if guestPose["participant_id"] != guestID {
		t.Fatalf("位姿帧 participant_id 错误: %#v", guestPose)
	}
	spaceAlmostEqual(t, "访客房间 x", guestPose["x"].(float64), 2.5, 0.01)
	spaceAlmostEqual(t, "访客房间 z", guestPose["z"].(float64), -1.5, 0.01)
	spaceAlmostEqual(t, "访客房间 yaw", guestPose["yaw"].(float64), 90, 0.01)
	if guestPose["stance"] != "SITTING" {
		t.Fatalf("位姿帧 stance 应为 SITTING: %#v", guestPose)
	}

	// 房间快照里的距离/方位以查询者位姿为基准。
	var snapshot space.RoomSnapshot
	if status := spaceGetJSON(t, server.URL+"/api/v1/space/rooms/"+roomID+"?self_id="+url.QueryEscape(hostID), &snapshot); status != http.StatusOK {
		t.Fatalf("查询房间快照失败: %d", status)
	}
	guestInHostView := spaceFindParticipant(t, snapshot, guestID)
	spaceAlmostEqual(t, "访客离房主距离", guestInHostView.DistanceMeters, 2.47, 0.01)
	spaceAlmostEqual(t, "访客相对房主方位", guestInHostView.BearingDegrees, 76.8, 0.2)

	// 互动：访客 -> 房主，目标与发送者都收到。
	if err := guestConn.WriteJSON(map[string]any{"type": "interact", "target_id": hostID, "kind": "wave"}); err != nil {
		t.Fatalf("发送互动失败: %v", err)
	}
	hostInteraction := spaceReadWSType(t, hostConn, "interaction")
	if hostInteraction["from_id"] != guestID || hostInteraction["target_id"] != hostID || hostInteraction["kind"] != "wave" {
		t.Fatalf("目标收到的互动帧错误: %#v", hostInteraction)
	}
	if hostInteraction["from_name"] != "阿澈" || hostInteraction["room_id"] != roomID {
		t.Fatalf("互动帧字段错误: %#v", hostInteraction)
	}
	if !strings.HasPrefix(hostInteraction["id"].(string), "i_") {
		t.Fatalf("互动 id 前缀错误: %#v", hostInteraction["id"])
	}
	spaceAssertKeys(t, "互动帧", hostInteraction, "type", "id", "room_id", "from_id", "from_name", "target_id", "kind", "created_at")
	if echoed := spaceReadWSType(t, guestConn, "interaction"); echoed["from_id"] != guestID {
		t.Fatalf("发送者也应收到互动帧: %#v", echoed)
	}

	// 反向：房主 -> 访客，同样双向送达。
	if err := hostConn.WriteJSON(map[string]any{"type": "interact", "target_id": guestID, "kind": "greet"}); err != nil {
		t.Fatalf("发送互动失败: %v", err)
	}
	reverse := spaceReadWSType(t, guestConn, "interaction")
	if reverse["from_id"] != hostID || reverse["target_id"] != guestID || reverse["kind"] != "greet" {
		t.Fatalf("访客收到的反向互动帧错误: %#v", reverse)
	}
	if echoed := spaceReadWSType(t, hostConn, "interaction"); echoed["target_id"] != guestID {
		t.Fatalf("房主本人也应收到自己的互动: %#v", echoed)
	}

	// 非法互动类型与非法位姿：回 error 帧且连接保持可用。
	if err := guestConn.WriteJSON(map[string]any{"type": "interact", "target_id": hostID, "kind": "dance"}); err != nil {
		t.Fatalf("发送非法互动失败: %v", err)
	}
	if frame := spaceReadWSType(t, guestConn, "error"); frame["detail"] != space.ErrInvalidInteraction.Error() {
		t.Fatalf("非法互动错误帧错误: %#v", frame)
	}
	if err := guestConn.WriteJSON(map[string]any{"type": "pose", "x": "bad", "z": 0, "yaw": 0}); err != nil {
		t.Fatalf("发送非法位姿失败: %v", err)
	}
	if frame := spaceReadWSType(t, guestConn, "error"); frame["detail"] != space.ErrInvalidPose.Error() {
		t.Fatalf("非法位姿错误帧错误: %#v", frame)
	}
	// 连接仍可用：再发一次合法互动应正常送达。
	if err := guestConn.WriteJSON(map[string]any{"type": "interact", "target_id": hostID, "kind": "heart"}); err != nil {
		t.Fatalf("发送互动失败: %v", err)
	}
	if frame := spaceReadWSType(t, hostConn, "interaction"); frame["kind"] != "heart" {
		t.Fatalf("错误后连接应仍可用: %#v", frame)
	}

	// 断开访客：服务端移除成员并广播 snapshot。
	if err := guestConn.Close(); err != nil {
		t.Fatalf("关闭访客连接失败: %v", err)
	}
	leftFrame := spaceReadWSUntil(t, hostConn, func(frame map[string]any) bool {
		if frame["type"] != "snapshot" {
			return false
		}
		snapshotValue, ok := frame["snapshot"].(map[string]any)
		if !ok {
			return false
		}
		participants, ok := snapshotValue["participants"].([]any)
		return ok && len(participants) == 1
	}, "成员减少后的 snapshot")
	snapshotValue := leftFrame["snapshot"].(map[string]any)
	if snapshotValue["room_id"] != roomID {
		t.Fatalf("snapshot 帧 room_id 错误: %#v", leftFrame)
	}
	spaceAssertKeys(t, "snapshot 帧", snapshotValue, "room_id", "code", "host_id", "calibrated", "participants", "self")
}

// TestSpaceRestErrors 覆盖 REST/WS 错误码与 detail 文案。
func TestSpaceRestErrors(t *testing.T) {
	server := newSpaceTestServer(t)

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

	var errorBody map[string]any
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/join", map[string]any{
		"code": "ZZZZZZ", "display_name": "无名", "persona_id": "luna",
	}, &errorBody); status != http.StatusNotFound {
		t.Fatalf("未知空间码状态码应为 404，实际 %d", status)
	}
	if errorBody["detail"] != "空间码不存在或已过期" {
		t.Fatalf("未知空间码 detail 文案错误: %#v", errorBody)
	}

	errorBody = nil
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/calibrate", map[string]any{
		"participant_id": created.SelfID,
		"a":              map[string]any{"x": 0.1, "z": 0.1},
		"b":              map[string]any{"x": 0.1, "z": 0.1},
	}, &errorBody); status != http.StatusBadRequest {
		t.Fatalf("校准点过近状态码应为 400，实际 %d", status)
	}
	if errorBody["detail"] != "两个校准点距离过近，请选择相距至少 15cm 的两个点" {
		t.Fatalf("校准点过近 detail 文案错误: %#v", errorBody)
	}

	if status := spaceGetJSON(t, server.URL+"/api/v1/space/rooms/r_missing", nil); status != http.StatusNotFound {
		t.Fatalf("未知房间状态码应为 404，实际 %d", status)
	}
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/leave", map[string]any{
		"participant_id": "p_missing",
	}, nil); status != http.StatusNotFound {
		t.Fatalf("未知参与者离开状态码应为 404，实际 %d", status)
	}
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/r_missing/leave", map[string]any{
		"participant_id": created.SelfID,
	}, nil); status != http.StatusNotFound {
		t.Fatalf("未知房间离开状态码应为 404，实际 %d", status)
	}

	// WS 参数缺失 / 参与者不存在时，升级请求直接返回 JSON 错误。
	wsBase := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/space/ws"
	missingParams, resp, err := websocket.DefaultDialer.Dial(wsBase, nil)
	if err == nil {
		_ = missingParams.Close()
		t.Fatalf("缺少参数时 WS 不应连接成功")
	}
	if resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺少参数时应返回 400，实际 %#v", resp)
	}
	if resp != nil {
		_ = resp.Body.Close()
	}

	unknownParticipant, resp2, err := websocket.DefaultDialer.Dial(wsBase+"?room_id="+url.QueryEscape(created.RoomID)+"&participant_id=p_missing", nil)
	if err == nil {
		_ = unknownParticipant.Close()
		t.Fatalf("参与者不存在时 WS 不应连接成功")
	}
	if resp2 == nil || resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("参与者不存在时应返回 404，实际 %#v", resp2)
	}
	if resp2 != nil {
		_ = resp2.Body.Close()
	}
}

// TestSpaceJSONFieldNames 逐字校验契约字段名（snake_case）。
func TestSpaceJSONFieldNames(t *testing.T) {
	server := newSpaceTestServer(t)

	var created spaceSessionWire
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms", map[string]any{
		"display_name": "小林",
		"persona_id":   "hoshino",
	}, &created); status != http.StatusOK {
		t.Fatalf("创建房间失败: %d", status)
	}
	if status := spacePostJSON(t, server.URL, "/api/v1/space/rooms/"+created.RoomID+"/calibrate", map[string]any{
		"participant_id": created.SelfID,
		"a":              map[string]any{"x": 0.0, "z": 0.0},
		"b":              map[string]any{"x": 0.0, "z": 1.0},
	}, nil); status != http.StatusOK {
		t.Fatalf("房主校准失败: %d", status)
	}

	hostConn := spaceDialWS(t, server, created.RoomID, created.SelfID)
	ready := spaceReadWSType(t, hostConn, "ready")
	spaceAssertKeys(t, "ready 帧", ready, "type", "self_id", "snapshot")
	readySnapshot := ready["snapshot"].(map[string]any)
	spaceAssertKeys(t, "快照", readySnapshot, "room_id", "code", "host_id", "calibrated", "participants", "self")
	participants := readySnapshot["participants"].([]any)
	if len(participants) != 1 {
		t.Fatalf("快照成员数错误: %#v", participants)
	}
	spaceAssertKeys(t, "快照成员", participants[0],
		"id", "display_name", "persona_id", "is_host", "x", "z", "yaw", "stance", "online",
		"updated_at", "calibration_ready", "distance_meters", "bearing_degrees")
	spaceAssertKeys(t, "快照 self", readySnapshot["self"], "id", "is_host", "calibration_ready", "transform")
	spaceAssertKeys(t, "变换", readySnapshot["self"].(map[string]any)["transform"],
		"origin_x", "origin_z", "yaw_deg", "scale", "valid", "quality")

	if err := hostConn.WriteJSON(map[string]any{"type": "pose", "x": 0.0, "z": 0.0, "yaw": 0.0, "stance": "STANDING"}); err != nil {
		t.Fatalf("发送位姿失败: %v", err)
	}
	poseFrame := spaceReadWSType(t, hostConn, "pose")
	spaceAssertKeys(t, "位姿帧", poseFrame, "type", "participant_id", "x", "z", "yaw", "stance", "updated_at")

	if err := hostConn.WriteJSON(map[string]any{"type": "interact", "target_id": created.SelfID, "kind": "nod"}); err != nil {
		t.Fatalf("发送互动失败: %v", err)
	}
	interactionFrame := spaceReadWSType(t, hostConn, "interaction")
	spaceAssertKeys(t, "互动帧", interactionFrame, "type", "id", "room_id", "from_id", "from_name", "target_id", "kind", "created_at")
}
