package billing

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

// Announcement 运营公告：后台发布，带可选生效/失效时间。
type Announcement struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	StartsAt  *time.Time `json:"starts_at,omitempty"`
	EndsAt    *time.Time `json:"ends_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by,omitempty"`
}

// ErrInvalidAnnouncement 公告参数不合法。
var ErrInvalidAnnouncement = errors.New("公告标题/内容不合法，或时间范围无效")

func (s *Store) announcementsPath() string { return s.dir + "/announcements.json" }

func (s *Store) loadAnnouncementsLocked() {
	data, err := os.ReadFile(s.announcementsPath())
	if err != nil || len(data) == 0 {
		return
	}
	var payload struct {
		Announcements []Announcement `json:"announcements"`
	}
	if json.Unmarshal(data, &payload) == nil {
		s.announcements = payload.Announcements
	}
}

func (s *Store) saveAnnouncementsLocked() {
	_ = writeJSONAtomic(s.announcementsPath(), map[string]interface{}{"announcements": s.announcements})
}

// CreateAnnouncement 创建公告（仅管理员）；startsAt/endsAt 可为 nil。
func (s *Store) CreateAnnouncement(actor, title, body string, startsAt, endsAt *time.Time) (*Announcement, error) {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if n := len([]rune(title)); n < 1 || n > 80 {
		return nil, ErrInvalidAnnouncement
	}
	if n := len([]rune(body)); n < 1 || n > 2000 {
		return nil, ErrInvalidAnnouncement
	}
	if startsAt != nil && endsAt != nil && !endsAt.After(*startsAt) {
		return nil, ErrInvalidAnnouncement
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := Announcement{
		ID:        "ann_" + randomHex(6),
		Title:     title,
		Body:      body,
		StartsAt:  startsAt,
		EndsAt:    endsAt,
		CreatedAt: s.now(),
		CreatedBy: actor,
	}
	s.announcements = append([]Announcement{a}, s.announcements...)
	s.saveAnnouncementsLocked()
	copied := a
	return &copied, nil
}

// ListAnnouncements 返回全部公告（新建在前）。
func (s *Store) ListAnnouncements() []Announcement {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Announcement, len(s.announcements))
	copy(out, s.announcements)
	return out
}

// ActiveAnnouncements 返回当前生效的公告（未开始/已结束会被过滤，最多 5 条）。
func (s *Store) ActiveAnnouncements(now time.Time) []Announcement {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Announcement{}
	for _, a := range s.announcements {
		if a.StartsAt != nil && now.Before(*a.StartsAt) {
			continue
		}
		if a.EndsAt != nil && !now.Before(*a.EndsAt) {
			continue
		}
		out = append(out, a)
		if len(out) >= 5 {
			break
		}
	}
	return out
}

// DeleteAnnouncement 删除指定公告，返回是否存在。
func (s *Store) DeleteAnnouncement(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.announcements {
		if a.ID == id {
			s.announcements = append(s.announcements[:i], s.announcements[i+1:]...)
			s.saveAnnouncementsLocked()
			return true
		}
	}
	return false
}
