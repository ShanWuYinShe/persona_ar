package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/redisstate"
)

func newRedisTestHubs(t *testing.T, cfg Config) (*RedisHub, *RedisHub, *time.Time) {
	t.Helper()
	rawURL := strings.TrimSpace(os.Getenv("PERSONA_TEST_REDIS_URL"))
	if rawURL == "" {
		t.Skip("PERSONA_TEST_REDIS_URL 未设置，跳过 Redis Space 集成测试")
	}
	prefix := fmt.Sprintf("space_test_%d:", time.Now().UnixNano())
	store1, err := redisstate.Open(context.Background(), rawURL, prefix)
	if err != nil {
		t.Fatalf("连接 Redis store1 失败: %v", err)
	}
	store2, err := redisstate.Open(context.Background(), rawURL, prefix)
	if err != nil {
		_ = store1.Close()
		t.Fatalf("连接 Redis store2 失败: %v", err)
	}
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	cfg.Clock = func() time.Time { return now }
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = time.Hour
	}
	setupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h1, err := NewRedisHub(setupCtx, store1, cfg)
	if err != nil {
		_ = store1.Close()
		_ = store2.Close()
		t.Fatalf("创建 RedisHub 1 失败: %v", err)
	}
	h2, err := NewRedisHub(setupCtx, store2, cfg)
	if err != nil {
		h1.Close()
		_ = store1.Close()
		_ = store2.Close()
		t.Fatalf("创建 RedisHub 2 失败: %v", err)
	}
	t.Cleanup(func() {
		h2.Close()
		h1.Close()
		_ = store2.Close()
		_ = store1.Close()
	})
	return h1, h2, &now
}

func waitJSONMessage(t *testing.T, sub *Subscription, match func(map[string]any) bool) map[string]any {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			t.Fatal("等待 Space Redis 事件超时")
		case payload, ok := <-sub.Messages():
			if !ok {
				t.Fatal("等待事件时订阅已被关闭")
			}
			var message map[string]any
			if err := json.Unmarshal(payload, &message); err != nil {
				t.Fatalf("解析 Space 下行帧失败: %v", err)
			}
			if match(message) {
				return message
			}
		}
	}
}

func waitSubscriptionClosed(t *testing.T, sub *Subscription) {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			t.Fatal("等待被替换的 Space 订阅关闭超时")
		case _, ok := <-sub.Messages():
			if !ok {
				return
			}
		}
	}
}

func TestRedisSpaceCrossInstanceFlow(t *testing.T) {
	h1, h2, _ := newRedisTestHubs(t, Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour})
	host, err := h1.CreateRoomWithUser("房主", "hoshino", "user-host")
	if err != nil {
		t.Fatalf("创建房间失败: %v", err)
	}
	if _, err := h2.CreateRoomWithUser("重复", "luna", "user-host"); !errors.Is(err, ErrUserAlreadyDeployed) {
		t.Fatalf("跨实例应拒绝同一用户第二个替身: %v", err)
	}
	guest, err := h2.JoinRoomWithUser(host.Code, "访客", "luna", "user-guest")
	if err != nil {
		t.Fatalf("另一实例加入房间失败: %v", err)
	}
	initial, err := h1.Snapshot(host.RoomID, host.SelfID)
	if err != nil || len(initial.Participants) != 2 {
		t.Fatalf("跨实例加入后快照应含 2 人: %+v err=%v", initial, err)
	}

	hostSub, err := h1.Subscribe(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatalf("房主订阅失败: %v", err)
	}
	defer hostSub.Close()
	guestSub, err := h2.Subscribe(host.RoomID, guest.SelfID)
	if err != nil {
		t.Fatalf("访客订阅失败: %v", err)
	}
	defer guestSub.Close()

	if _, err := h1.Calibrate(host.RoomID, host.SelfID,
		Point{X: 0, Z: 0}, Point{X: 0, Z: 1}); err != nil {
		t.Fatalf("房主校准失败: %v", err)
	}
	guestCal, err := h2.Calibrate(host.RoomID, guest.SelfID,
		Point{X: -1, Z: -2}, Point{X: -2, Z: -2})
	if err != nil || guestCal.Snapshot == nil || !guestCal.Snapshot.Calibrated {
		t.Fatalf("访客校准后应共享为 calibrated: result=%+v err=%v", guestCal, err)
	}
	if err := h2.UpdatePose(host.RoomID, guest.SelfID, -1, -1, 30, StanceSitting); err != nil {
		t.Fatalf("访客上报位姿失败: %v", err)
	}
	waitJSONMessage(t, hostSub, func(message map[string]any) bool {
		return message["type"] == "pose" && message["participant_id"] == guest.SelfID
	})

	if _, err := h1.Interact(host.RoomID, host.SelfID, guest.SelfID, "wave"); err != nil {
		t.Fatalf("跨实例互动失败: %v", err)
	}
	waitJSONMessage(t, guestSub, func(message map[string]any) bool {
		return message["type"] == "interaction" && message["kind"] == "wave"
	})

	if _, err := h1.StartBattle(host.RoomID, host.SelfID); err != nil {
		t.Fatalf("跨实例开战失败: %v", err)
	}
	waitJSONMessage(t, guestSub, func(message map[string]any) bool {
		return message["type"] == "battle" && message["kind"] == "started"
	})
	if _, err := h1.BattleAction(host.RoomID, host.SelfID, guest.SelfID, "attack"); err != nil {
		t.Fatalf("跨实例攻击失败: %v", err)
	}
	waitJSONMessage(t, guestSub, func(message map[string]any) bool {
		return message["type"] == "battle" && message["kind"] == "hit"
	})

	if err := h2.LeaveRoom(host.RoomID, guest.SelfID); err != nil {
		t.Fatalf("访客离开失败: %v", err)
	}
	waitJSONMessage(t, hostSub, func(message map[string]any) bool {
		if message["type"] != "snapshot" {
			return false
		}
		snapshot, _ := message["snapshot"].(map[string]any)
		participants, _ := snapshot["participants"].([]any)
		return len(participants) == 1
	})
	if _, err := h1.CreateRoomWithUser("新房间", "hoshino", "user-guest"); err != nil {
		t.Fatalf("成员离开后另一实例应释放单替身占用: %v", err)
	}
}

func TestRedisSpaceDuplicateSubscriptionKicksOldConnection(t *testing.T) {
	h1, h2, _ := newRedisTestHubs(t, Config{EmptyRoomTTL: time.Minute, SweepInterval: time.Hour})
	host, err := h1.CreateRoomWithUser("房主", "hoshino", "")
	if err != nil {
		t.Fatal(err)
	}
	oldSub, err := h1.Subscribe(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatal(err)
	}
	newSub, err := h2.Subscribe(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatal(err)
	}
	defer newSub.Close()
	waitSubscriptionClosed(t, oldSub)
	oldSub.Close()

	if snapshot, err := h2.Snapshot(host.RoomID, host.SelfID); err != nil || len(snapshot.Participants) != 1 {
		t.Fatalf("旧连接关闭不应删除新连接成员: snapshot=%+v err=%v", snapshot, err)
	}
	newSub.Close()
	snapshot, err := h2.Snapshot(host.RoomID, "")
	if err != nil || len(snapshot.Participants) != 0 {
		t.Fatalf("新连接关闭后成员应被移除: snapshot=%+v err=%v", snapshot, err)
	}
}

func TestRedisSpaceSweepRemovesStalePresenceAndEmptyRoom(t *testing.T) {
	h1, h2, now := newRedisTestHubs(t, Config{EmptyRoomTTL: time.Second, SweepInterval: time.Hour})
	host, err := h1.CreateRoomWithUser("房主", "hoshino", "")
	if err != nil {
		t.Fatal(err)
	}
	sub, err := h1.Subscribe(host.RoomID, host.SelfID)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := h1.client.Del(context.Background(),
		h1.presenceKey(host.RoomID, host.SelfID)).Err(); err != nil {
		t.Fatalf("删除 presence 模拟实例崩溃失败: %v", err)
	}
	h2.Sweep()
	waitSubscriptionClosed(t, sub)
	snapshot, err := h2.Snapshot(host.RoomID, "")
	if err != nil || len(snapshot.Participants) != 0 {
		t.Fatalf("Sweep 应移除 presence 过期成员: snapshot=%+v err=%v", snapshot, err)
	}

	*now = now.Add(2 * time.Second)
	h2.Sweep()
	if _, err := h1.Snapshot(host.RoomID, ""); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("空房间超过 TTL 后应删除: %v", err)
	}
}
