package pgstore

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func checkinBonusFen() int64 {
	if config.Settings != nil && config.Settings.CheckinBonusFen > 0 {
		return int64(config.Settings.CheckinBonusFen)
	}
	return 10
}

func shanghaiDay(t time.Time) string {
	return t.In(shanghaiLoc).Format("2006-01-02")
}

// CheckinStreak 计算展示用连续签到天数与今日状态：最近签到在今日或昨日才保留 streak，否则清零展示。
func (s *Store) CheckinStreak(accountID string) (checkedToday bool, streak int, todayAmountFen int64) {
	ctx, cancel := s.queryContext()
	defer cancel()
	acc, err := getAccountByID(ctx, s.pool, accountID, false)
	if err != nil || acc.LastCheckinDay == "" {
		return false, 0, 0
	}
	now := s.now()
	today := shanghaiDay(now)
	yesterday := shanghaiDay(now.AddDate(0, 0, -1))
	if acc.LastCheckinDay == today {
		return true, acc.CheckinStreak, checkinBonusFen()
	}
	if acc.LastCheckinDay == yesterday {
		return false, acc.CheckinStreak, 0
	}
	return false, 0, 0
}

// Checkin 每日签到（Asia/Shanghai 日界）：今日未签到则入账奖励并更新 streak（断签重置为 1）。
func (s *Store) Checkin(accountID string) (*billing.CheckinResult, error) {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, billing.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if acc.Banned {
		return nil, billing.ErrAccountBanned
	}
	now := s.now()
	today := shanghaiDay(now)
	if acc.LastCheckinDay == today {
		return &billing.CheckinResult{Streak: acc.CheckinStreak, BalanceFen: acc.BalanceFen, AlreadyCheckedIn: true}, billing.ErrAlreadyCheckedIn
	}
	yesterday := shanghaiDay(now.AddDate(0, 0, -1))
	streak := 1
	if acc.LastCheckinDay == yesterday && acc.CheckinStreak > 0 {
		streak = acc.CheckinStreak + 1
	}
	amount := checkinBonusFen()
	acc.LastCheckinDay = today
	acc.CheckinStreak = streak
	if _, err := tx.Exec(ctx, `UPDATE accounts SET last_checkin_day=$2, checkin_streak=$3 WHERE id=$1`, acc.ID, today, streak); err != nil {
		return nil, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, amount, billing.LedgerEntry{Type: billing.LedgerCheckinBonus}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &billing.CheckinResult{AmountFen: amount, Streak: streak, BalanceFen: acc.BalanceFen}, nil
}
