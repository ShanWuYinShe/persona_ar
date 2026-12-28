package persona

import "github.com/ShanWuYinShe/persona_ar/server/internal/model"

// MemoryStore 是长期记忆的持久层契约。
// 文件实现沿用 MemoryManager 的进程内 map；Postgres 实现在事务内完成原子去重写入。
type MemoryStore interface {
	ListMemories(userID, personaID string) ([]model.MemoryItem, error)
	UpsertMemory(userID, personaID, content, category string, importance int) (model.MemoryItem, error)
	DeleteMemory(userID, memoryID string) (bool, error)
	DeleteUserMemories(userID string) (int, error)
}

// StateTurnUpdate 是一次对话/触摸交互对角色状态的全部修改。
// SetMood=false 表示保留原心情（触摸交互）；其余交互显式设置心情。
type StateTurnUpdate struct {
	AffinityDelta    int
	Mood             string
	SetMood          bool
	UserMessage      string
	AssistantMessage string
}

// StateStore 是用户对话状态与活跃 persona 的持久层契约。
// ApplyTurn 必须在单个原子操作内完成计数、羁绊、心情与最近历史的更新。
type StateStore interface {
	ActivePersona(userID string) (string, error)
	SetActivePersona(userID, personaID string) error
	LoadUserState(userID, personaID string) (*UserState, error)
	ApplyTurn(userID, personaID string, update StateTurnUpdate) (*UserState, error)
	ResetUserState(userID string) error
	ExportUserStates(userID string) ([]*UserState, error)
	DeleteUserStates(userID string) (int, error)
}

// ApplyTurnToState 是文件与 Postgres 状态后端共用的纯状态更新规则，
// 确保两边的默认字段、截断上限和消息过滤语义不漂移。
func ApplyTurnToState(state *UserState, update StateTurnUpdate) {
	if state.History == nil {
		state.History = make([]map[string]string, 0)
	}
	state.DialogueCount++
	state.Affinity += update.AffinityDelta
	if update.SetMood {
		state.Mood = update.Mood
	}
	appendHistoryTurnLocked(state, update.UserMessage, update.AssistantMessage)
}
