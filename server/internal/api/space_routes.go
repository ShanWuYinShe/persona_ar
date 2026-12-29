package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

const (
	// spaceWriteWait 单条消息写超时。
	spaceWriteWait = 10 * time.Second
	// spacePongWait 等待客户端 pong 的上限，超时视为连接已死。
	spacePongWait = 60 * time.Second
	// spacePingPeriod 服务端心跳间隔（gorilla 默认 ping/pong 机制）。
	spacePingPeriod = 30 * time.Second
	// spaceReadLimit 单条上行消息大小上限。
	spaceReadLimit = 64 << 10
)

type spaceCreateRequest struct {
	DisplayName string `json:"display_name"`
	PersonaID   string `json:"persona_id"`
	UserID      string `json:"user_id"`
}

type spaceJoinRequest struct {
	Code        string `json:"code"`
	DisplayName string `json:"display_name"`
	PersonaID   string `json:"persona_id"`
	UserID      string `json:"user_id"`
}

type spaceLeaveRequest struct {
	ParticipantID string `json:"participant_id"`
}

type spaceCalibrateRequest struct {
	ParticipantID string      `json:"participant_id"`
	A             space.Point `json:"a"`
	B             space.Point `json:"b"`
}

// RegisterSpaceRoutes 注册共享空间的 REST 与 WebSocket 路由（前缀 /api/v1/space）。
func RegisterSpaceRoutes(rg *gin.RouterGroup) {
	group := rg.Group("/space")
	group.POST("/rooms", handleSpaceCreateRoom)
	group.POST("/rooms/join", handleSpaceJoinRoom)
	group.POST("/rooms/:room_id/leave", handleSpaceLeaveRoom)
	group.GET("/rooms/:room_id", handleSpaceGetRoom)
	group.POST("/rooms/:room_id/calibrate", handleSpaceCalibrate)
	group.GET("/ws", handleSpaceWebSocket)
}

// respondSpaceError 把 space 包错误映射为既有 {"detail": "..."} 错误响应格式。
func respondSpaceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, space.ErrRoomNotFound),
		errors.Is(err, space.ErrCodeNotFound),
		errors.Is(err, space.ErrParticipantNotFound),
		errors.Is(err, space.ErrTargetNotFound):
		c.JSON(http.StatusNotFound, gin.H{"detail": err.Error()})
	case errors.Is(err, space.ErrBaselineTooShort),
		errors.Is(err, space.ErrInvalidPose),
		errors.Is(err, space.ErrInvalidInteraction):
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
	case errors.Is(err, space.ErrUserAlreadyDeployed):
		c.JSON(http.StatusConflict, gin.H{"detail": err.Error()})
	case errors.Is(err, space.ErrSpaceUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"detail": err.Error()})
	}
}

func handleSpaceCreateRoom(c *gin.Context) {
	var req spaceCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "请求体格式错误: " + err.Error()})
		return
	}
	session, err := space.DefaultHub.CreateRoomWithUser(req.DisplayName, req.PersonaID, req.UserID)
	if err != nil {
		respondSpaceError(c, err)
		return
	}
	c.JSON(http.StatusOK, session)
}

func handleSpaceJoinRoom(c *gin.Context) {
	var req spaceJoinRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "请求体格式错误: " + err.Error()})
		return
	}
	session, err := space.DefaultHub.JoinRoomWithUser(req.Code, req.DisplayName, req.PersonaID, req.UserID)
	if err != nil {
		respondSpaceError(c, err)
		return
	}
	c.JSON(http.StatusOK, session)
}

func handleSpaceLeaveRoom(c *gin.Context) {
	var req spaceLeaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "请求体格式错误: " + err.Error()})
		return
	}
	roomID := strings.TrimSpace(c.Param("room_id"))
	if err := space.DefaultHub.LeaveRoom(roomID, req.ParticipantID); err != nil {
		respondSpaceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func handleSpaceGetRoom(c *gin.Context) {
	roomID := strings.TrimSpace(c.Param("room_id"))
	snapshot, err := space.DefaultHub.Snapshot(roomID, strings.TrimSpace(c.Query("self_id")))
	if err != nil {
		respondSpaceError(c, err)
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

func handleSpaceCalibrate(c *gin.Context) {
	var req spaceCalibrateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "请求体格式错误: " + err.Error()})
		return
	}
	roomID := strings.TrimSpace(c.Param("room_id"))
	result, err := space.DefaultHub.Calibrate(roomID, req.ParticipantID, req.A, req.B)
	if err != nil {
		respondSpaceError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// spaceIncoming 上行消息（只解析公共字段，其余按类型二次解析，避免单条脏数据断开连接）。
type spaceIncoming struct {
	Type string `json:"type"`
}

type spaceIncomingPose struct {
	X      float64 `json:"x"`
	Z      float64 `json:"z"`
	Yaw    float64 `json:"yaw"`
	Stance string  `json:"stance"`
}

type spaceIncomingInteraction struct {
	TargetID string `json:"target_id"`
	Kind     string `json:"kind"`
}

type spaceIncomingBattleAction struct {
	Action   string `json:"action"`
	TargetID string `json:"target_id"`
}

func handleSpaceWebSocket(c *gin.Context) {
	roomID := strings.TrimSpace(c.Query("room_id"))
	participantID := strings.TrimSpace(c.Query("participant_id"))
	if roomID == "" || participantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "缺少 room_id 或 participant_id"})
		return
	}

	hub := space.DefaultHub
	if err := hub.CheckParticipant(roomID, participantID); err != nil {
		respondSpaceError(c, err)
		return
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("[Space WS] 升级失败: %v", err)
		return
	}

	sub, err := hub.Subscribe(roomID, participantID)
	if err != nil {
		_ = conn.WriteJSON(space.ErrorMessage{Type: "error", Detail: err.Error()})
		_ = conn.Close()
		return
	}
	defer conn.Close()
	defer sub.Close()

	// 读循环负责收尾：写循环关闭 conn 后 ReadJSON 会立即出错返回。
	done := make(chan struct{})
	defer close(done)

	var writeMu sync.Mutex

	// 数据帧写循环（唯一向 conn 写数据帧的 goroutine，写锁兜底并发场景）。
	go func() {
		for payload := range sub.Messages() {
			writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(spaceWriteWait))
			writeErr := conn.WriteMessage(websocket.TextMessage, payload)
			writeMu.Unlock()
			if writeErr != nil {
				_ = conn.Close()
				return
			}
		}
		// 下行队列被关闭（成员离开/房间过期）：结束连接。
		_ = conn.Close()
	}()

	// 服务端心跳（WriteControl 可与数据写入并发）。
	go func() {
		ticker := time.NewTicker(spacePingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if pingErr := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(spaceWriteWait)); pingErr != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	conn.SetReadLimit(spaceReadLimit)
	_ = conn.SetReadDeadline(time.Now().Add(spacePongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(spacePongWait))
	})

	for {
		var raw json.RawMessage
		if readErr := conn.ReadJSON(&raw); readErr != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(spacePongWait))

		var envelope spaceIncoming
		if err := json.Unmarshal(raw, &envelope); err != nil {
			sub.Push(space.ErrorMessage{Type: "error", Detail: "消息格式非法"})
			continue
		}

		switch envelope.Type {
		case "pose":
			var pose spaceIncomingPose
			if err := json.Unmarshal(raw, &pose); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: space.ErrInvalidPose.Error()})
				continue
			}
			if err := hub.UpdatePose(roomID, participantID, pose.X, pose.Z, pose.Yaw, pose.Stance); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: err.Error()})
			}
		case "interact":
			var interaction spaceIncomingInteraction
			if err := json.Unmarshal(raw, &interaction); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: "互动消息格式非法"})
				continue
			}
			if _, err := hub.Interact(roomID, participantID, interaction.TargetID, interaction.Kind); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: err.Error()})
			}
		case "battle_start":
			if _, err := hub.StartBattle(roomID, participantID); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: err.Error()})
			}
		case "battle_action":
			var action spaceIncomingBattleAction
			if err := json.Unmarshal(raw, &action); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: "对战消息格式非法"})
				continue
			}
			if _, err := hub.BattleAction(roomID, participantID, action.TargetID, action.Action); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: err.Error()})
			}
		case "battle_end":
			if _, err := hub.EndBattle(roomID, participantID); err != nil {
				sub.Push(space.ErrorMessage{Type: "error", Detail: err.Error()})
			}
		default:
			sub.Push(space.ErrorMessage{Type: "error", Detail: "未知消息类型: " + envelope.Type})
		}
	}
}
