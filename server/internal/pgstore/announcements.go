package pgstore

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// CreateAnnouncement 与 billing.Store.CreateAnnouncement 校验与行为保持一致。
func (s *Store) CreateAnnouncement(actor, title, body string, startsAt, endsAt *time.Time) (*billing.Announcement, error) {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if n := len([]rune(title)); n < 1 || n > 80 {
		return nil, billing.ErrInvalidAnnouncement
	}
	if n := len([]rune(body)); n < 1 || n > 2000 {
		return nil, billing.ErrInvalidAnnouncement
	}
	if startsAt != nil && endsAt != nil && !endsAt.After(*startsAt) {
		return nil, billing.ErrInvalidAnnouncement
	}
	a := &billing.Announcement{
		ID:        "ann_" + randomHex(6),
		Title:     title,
		Body:      body,
		StartsAt:  startsAt,
		EndsAt:    endsAt,
		CreatedAt: s.now(),
		CreatedBy: actor,
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	_, err := s.pool.Exec(ctx, `INSERT INTO announcements (id, title, body, starts_at, ends_at, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, a.ID, a.Title, a.Body, a.StartsAt, a.EndsAt, a.CreatedAt, a.CreatedBy)
	if err != nil {
		return nil, err
	}
	return a, nil
}

func scanAnnouncement(row pgx.Row) (billing.Announcement, error) {
	var a billing.Announcement
	err := row.Scan(&a.ID, &a.Title, &a.Body, &a.StartsAt, &a.EndsAt, &a.CreatedAt, &a.CreatedBy)
	return a, err
}

// ListAnnouncements 返回全部公告（新建在前）。
func (s *Store) ListAnnouncements() []billing.Announcement {
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT id, title, body, starts_at, ends_at, created_at, created_by
		FROM announcements ORDER BY created_at DESC, id DESC`)
	if err != nil {
		log.Printf("[pgstore] ListAnnouncements: %v", err)
		return []billing.Announcement{}
	}
	defer rows.Close()
	out := []billing.Announcement{}
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			log.Printf("[pgstore] ListAnnouncements scan: %v", err)
			return out
		}
		out = append(out, a)
	}
	return out
}

// ActiveAnnouncements 返回 now 时刻生效的公告，最多 5 条、新建在前。
func (s *Store) ActiveAnnouncements(now time.Time) []billing.Announcement {
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT id, title, body, starts_at, ends_at, created_at, created_by
		FROM announcements
		WHERE (starts_at IS NULL OR starts_at <= $1) AND (ends_at IS NULL OR ends_at > $1)
		ORDER BY created_at DESC, id DESC LIMIT 5`, now)
	if err != nil {
		log.Printf("[pgstore] ActiveAnnouncements: %v", err)
		return []billing.Announcement{}
	}
	defer rows.Close()
	out := []billing.Announcement{}
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			log.Printf("[pgstore] ActiveAnnouncements scan: %v", err)
			return out
		}
		out = append(out, a)
	}
	return out
}

// DeleteAnnouncement 删除公告，返回是否存在。
func (s *Store) DeleteAnnouncement(id string) bool {
	ctx, cancel := s.queryContext()
	defer cancel()
	tag, err := s.pool.Exec(ctx, `DELETE FROM announcements WHERE id=$1`, id)
	if err != nil {
		log.Printf("[pgstore] DeleteAnnouncement: %v", err)
		return false
	}
	return tag.RowsAffected() > 0
}

// AppendAdminAudit 追加一条管理操作审计（失败只记日志，与文件实现静默返回一致）。
func (s *Store) AppendAdminAudit(actor, action, target, detail string) {
	ctx, cancel := s.queryContext()
	defer cancel()
	_, err := s.pool.Exec(ctx, `INSERT INTO admin_audit (ts, actor, action, target, detail)
		VALUES ($1, $2, $3, $4, $5)`, s.now(), actor, action, target, detail)
	if err != nil {
		log.Printf("[pgstore] AppendAdminAudit: %v", err)
	}
}

// AdminAuditLog 返回最近 limit 条审计（id 倒序，即时间倒序）。
func (s *Store) AdminAuditLog(limit int) []billing.AdminAuditEntry {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT ts, actor, action, target, detail
		FROM admin_audit ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		log.Printf("[pgstore] AdminAuditLog: %v", err)
		return []billing.AdminAuditEntry{}
	}
	defer rows.Close()
	out := []billing.AdminAuditEntry{}
	for rows.Next() {
		var e billing.AdminAuditEntry
		if err := rows.Scan(&e.TS, &e.Actor, &e.Action, &e.Target, &e.Detail); err != nil {
			log.Printf("[pgstore] AdminAuditLog scan: %v", err)
			return out
		}
		out = append(out, e)
	}
	return out
}
