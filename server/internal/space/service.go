package space

// Service 是共享空间 API 所需的后端契约；memory Hub 与 Redis Hub 都实现该接口。
type Service interface {
	Close()
	Sweep()

	CreateRoom(displayName, personaID string) *Session
	CreateRoomWithUser(displayName, personaID, userID string) (*Session, error)
	JoinRoom(code, displayName, personaID string) (*Session, error)
	JoinRoomWithUser(code, displayName, personaID, userID string) (*Session, error)
	LeaveRoom(roomID, participantID string) error
	Calibrate(roomID, participantID string, a, b Point) (*CalibrateResult, error)
	Snapshot(roomID, selfID string) (*RoomSnapshot, error)
	CheckParticipant(roomID, participantID string) error
	Subscribe(roomID, participantID string) (*Subscription, error)
	UpdatePose(roomID, participantID string, x, z, yaw float64, stance string) error
	Interact(roomID, fromID, targetID, kind string) (*InteractionMessage, error)

	StartBattle(roomID, byID string) (*BattleMessage, error)
	BattleAction(roomID, fromID, targetID, action string) (*BattleMessage, error)
	EndBattle(roomID, byID string) (*BattleMessage, error)
}
