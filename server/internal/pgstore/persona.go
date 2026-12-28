package pgstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

var (
	_ persona.MemoryStore = (*Store)(nil)
	_ persona.StateStore  = (*Store)(nil)
)

func memoryDedupeLockKey(userID, personaID, category, content string) string {
	// 长度前缀避免字段拼接产生歧义；这里只用于串行化，不承担唯一性判断。
	return fmt.Sprintf("%d:%s%d:%s%d:%s%d:%s",
		len(userID), userID,
		len(personaID), personaID,
		len(category), category,
		len(content), content,
	)
}

// ListMemories 返回指定用户（以及可选 persona）的全部记忆；排序和截断继续由 MemoryManager 负责。
func (s *Store) ListMemories(userID, personaID string) ([]model.MemoryItem, error) {
	ctx, cancel := s.queryContext()
	defer cancel()

	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, persona_id, category, content, importance, ts
		FROM memories
		WHERE user_id=$1 AND ($2='' OR persona_id=$2)`,
		userID, personaID)
	if err != nil {
		return nil, fmt.Errorf("query memories: %w", err)
	}
	defer rows.Close()

	items := make([]model.MemoryItem, 0)
	for rows.Next() {
		var item model.MemoryItem
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.PersonaID, &item.Category,
			&item.Content, &item.Importance, &item.Timestamp,
		); err != nil {
			return nil, fmt.Errorf("scan memory: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memories: %w", err)
	}
	return items, nil
}

// UpsertMemory 与文件 MemoryManager.AddMemory 同语义：
// 相同 user/persona/category/content 只保留一条，提升 importance 并刷新时间戳。
func (s *Store) UpsertMemory(userID, personaID, content, category string, importance int) (model.MemoryItem, error) {
	ctx, cancel := s.queryContext()
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.MemoryItem{}, fmt.Errorf("begin memory upsert: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := memoryDedupeLockKey(userID, personaID, category, content)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(742611902, hashtext($1))`, lockKey); err != nil {
		return model.MemoryItem{}, fmt.Errorf("lock memory upsert: %w", err)
	}

	var existing model.MemoryItem
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, persona_id, category, content, importance, ts
		FROM memories
		WHERE user_id=$1 AND persona_id=$2 AND category=$3 AND content=$4
		ORDER BY id
		LIMIT 1
		FOR UPDATE`,
		userID, personaID, category, content,
	).Scan(
		&existing.ID, &existing.UserID, &existing.PersonaID, &existing.Category,
		&existing.Content, &existing.Importance, &existing.Timestamp,
	)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return model.MemoryItem{}, fmt.Errorf("find memory: %w", err)
	}

	now := s.now()
	if err == nil {
		if importance > existing.Importance {
			existing.Importance = importance
		}
		existing.Timestamp = float64(now.Unix())
		if _, err := tx.Exec(ctx,
			`UPDATE memories SET importance=$1, ts=$2 WHERE id=$3`,
			existing.Importance, existing.Timestamp, existing.ID,
		); err != nil {
			return model.MemoryItem{}, fmt.Errorf("update memory: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return model.MemoryItem{}, fmt.Errorf("commit memory update: %w", err)
		}
		return existing, nil
	}

	item := model.MemoryItem{
		ID:         fmt.Sprintf("mem_%d_%s", now.UnixNano(), randomHex(4)),
		UserID:     userID,
		PersonaID:  personaID,
		Category:   category,
		Content:    content,
		Importance: importance,
		Timestamp:  float64(now.Unix()),
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO memories (id, user_id, persona_id, category, content, importance, ts)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		item.ID, item.UserID, item.PersonaID, item.Category, item.Content, item.Importance, item.Timestamp,
	); err != nil {
		return model.MemoryItem{}, fmt.Errorf("insert memory: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.MemoryItem{}, fmt.Errorf("commit memory insert: %w", err)
	}
	return item, nil
}

func (s *Store) DeleteMemory(userID, memoryID string) (bool, error) {
	ctx, cancel := s.queryContext()
	defer cancel()

	tag, err := s.pool.Exec(ctx,
		`DELETE FROM memories WHERE user_id=$1 AND id=$2`,
		userID, memoryID,
	)
	if err != nil {
		return false, fmt.Errorf("delete memory: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Store) DeleteUserMemories(userID string) (int, error) {
	if strings.TrimSpace(userID) == "" {
		return 0, nil
	}
	ctx, cancel := s.queryContext()
	defer cancel()

	tag, err := s.pool.Exec(ctx, `DELETE FROM memories WHERE user_id=$1`, userID)
	if err != nil {
		return 0, fmt.Errorf("delete user memories: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func decodeHistory(raw []byte) ([]map[string]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return make([]map[string]string, 0), nil
	}
	var history []map[string]string
	if err := json.Unmarshal(raw, &history); err != nil {
		return nil, fmt.Errorf("decode user state history: %w", err)
	}
	if history == nil {
		history = make([]map[string]string, 0)
	}
	return history, nil
}

func (s *Store) ActivePersona(userID string) (string, error) {
	ctx, cancel := s.queryContext()
	defer cancel()

	var personaID string
	err := s.pool.QueryRow(ctx,
		`SELECT persona_id FROM user_active_persona WHERE user_id=$1`,
		userID,
	).Scan(&personaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "hoshino", nil
	}
	if err != nil {
		return "", fmt.Errorf("query active persona: %w", err)
	}
	if personaID == "" {
		return "hoshino", nil
	}
	return personaID, nil
}

func (s *Store) SetActivePersona(userID, personaID string) error {
	if strings.TrimSpace(personaID) == "" {
		return errors.New("persona_id is empty")
	}
	ctx, cancel := s.queryContext()
	defer cancel()

	_, err := s.pool.Exec(ctx, `
		INSERT INTO user_active_persona (user_id, persona_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET persona_id=EXCLUDED.persona_id`,
		userID, personaID,
	)
	if err != nil {
		return fmt.Errorf("set active persona: %w", err)
	}
	return nil
}

func (s *Store) LoadUserState(userID, personaID string) (*persona.UserState, error) {
	if strings.TrimSpace(personaID) == "" {
		active, err := s.ActivePersona(userID)
		if err != nil {
			return nil, err
		}
		personaID = active
	}

	ctx, cancel := s.queryContext()
	defer cancel()

	var (
		state      persona.UserState
		historyRaw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT affinity, mood, dialogue_count, history
		FROM user_states
		WHERE user_id=$1 AND persona_id=$2`,
		userID, personaID,
	).Scan(&state.Affinity, &state.Mood, &state.DialogueCount, &historyRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return persona.NewUserState(userID, personaID), nil
	}
	if err != nil {
		return nil, fmt.Errorf("query user state: %w", err)
	}
	history, err := decodeHistory(historyRaw)
	if err != nil {
		return nil, err
	}
	state = persona.UserState{
		UserID:        userID,
		PersonaID:     personaID,
		Affinity:      state.Affinity,
		Mood:          state.Mood,
		DialogueCount: state.DialogueCount,
		History:       history,
	}
	return &state, nil
}

// ApplyTurn 在行锁内完成一次状态更新；多实例同时对话时不会丢失计数、羁绊或历史。
func (s *Store) ApplyTurn(userID, personaID string, update persona.StateTurnUpdate) (*persona.UserState, error) {
	if strings.TrimSpace(personaID) == "" {
		active, err := s.ActivePersona(userID)
		if err != nil {
			return nil, err
		}
		personaID = active
	}

	ctx, cancel := s.queryContext()
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin user state turn: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	initial := persona.NewUserState(userID, personaID)
	initialHistory, err := json.Marshal(initial.History)
	if err != nil {
		return nil, fmt.Errorf("encode initial user state history: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_states (user_id, persona_id, affinity, mood, dialogue_count, history)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, persona_id) DO NOTHING`,
		userID, personaID, initial.Affinity, initial.Mood, initial.DialogueCount, initialHistory,
	); err != nil {
		return nil, fmt.Errorf("ensure user state: %w", err)
	}

	var (
		state      persona.UserState
		historyRaw []byte
	)
	if err := tx.QueryRow(ctx, `
		SELECT affinity, mood, dialogue_count, history
		FROM user_states
		WHERE user_id=$1 AND persona_id=$2
		FOR UPDATE`,
		userID, personaID,
	).Scan(&state.Affinity, &state.Mood, &state.DialogueCount, &historyRaw); err != nil {
		return nil, fmt.Errorf("lock user state: %w", err)
	}
	history, err := decodeHistory(historyRaw)
	if err != nil {
		return nil, err
	}
	state.UserID = userID
	state.PersonaID = personaID
	state.History = history
	persona.ApplyTurnToState(&state, update)

	historyJSON, err := json.Marshal(state.History)
	if err != nil {
		return nil, fmt.Errorf("encode user state history: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE user_states
		SET affinity=$1, mood=$2, dialogue_count=$3, history=$4
		WHERE user_id=$5 AND persona_id=$6`,
		state.Affinity, state.Mood, state.DialogueCount, historyJSON, userID, personaID,
	); err != nil {
		return nil, fmt.Errorf("update user state: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit user state turn: %w", err)
	}
	return &state, nil
}

func (s *Store) ResetUserState(userID string) error {
	ctx, cancel := s.queryContext()
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin user state reset: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	personaID := "hoshino"
	err = tx.QueryRow(ctx, `
		SELECT persona_id
		FROM user_active_persona
		WHERE user_id=$1
		FOR UPDATE`,
		userID,
	).Scan(&personaID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("query active persona for reset: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM user_states WHERE user_id=$1 AND persona_id=$2`,
		userID, personaID,
	); err != nil {
		return fmt.Errorf("delete user state: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit user state reset: %w", err)
	}
	return nil
}

func (s *Store) ExportUserStates(userID string) ([]*persona.UserState, error) {
	ctx, cancel := s.queryContext()
	defer cancel()

	rows, err := s.pool.Query(ctx, `
		SELECT persona_id, affinity, mood, dialogue_count, history
		FROM user_states
		WHERE user_id=$1
		ORDER BY persona_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("query user states: %w", err)
	}
	defer rows.Close()

	states := make([]*persona.UserState, 0)
	for rows.Next() {
		var (
			state      persona.UserState
			historyRaw []byte
		)
		if err := rows.Scan(
			&state.PersonaID, &state.Affinity, &state.Mood,
			&state.DialogueCount, &historyRaw,
		); err != nil {
			return nil, fmt.Errorf("scan user state: %w", err)
		}
		history, err := decodeHistory(historyRaw)
		if err != nil {
			return nil, err
		}
		state.UserID = userID
		state.History = history
		states = append(states, &state)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user states: %w", err)
	}
	return states, nil
}

func (s *Store) DeleteUserStates(userID string) (int, error) {
	if strings.TrimSpace(userID) == "" {
		return 0, nil
	}
	ctx, cancel := s.queryContext()
	defer cancel()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin delete user states: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM user_active_persona WHERE user_id=$1`, userID); err != nil {
		return 0, fmt.Errorf("delete active persona: %w", err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM user_states WHERE user_id=$1`, userID)
	if err != nil {
		return 0, fmt.Errorf("delete user states: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit delete user states: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
