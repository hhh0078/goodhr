// 本文件负责按账号串行预占招呼名额，并按一次性筛选编号幂等结算，不依赖任务结束汇总。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var errGreetingConflict = errors.New("招呼状态不允许此操作")

type greetingEntry struct{ day, position, state string }

// GreetingUsage 用账号锁保护内存中的查询与变更，已确认或已取消的编号不可再次申请。
func (s *MemoryPositionStore) GreetingUsage(_ context.Context, email, day string, limit int, c quotaCommand) (int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.greetings == nil {
		s.greetings = make(map[string]map[string]greetingEntry)
	}
	entries := s.greetings[email]
	if entries == nil {
		entries = map[string]greetingEntry{}
		s.greetings[email] = entries
	}
	entry, exists := entries[c.Attempt]
	if c.Action == "sent" || c.Action == "cancel" {
		if !exists || entry.position != c.Position || (entry.state != "reserved" && entry.state != c.Action) {
			return 0, false, errGreetingConflict
		}
		entry.state = c.Action
		entries[c.Attempt] = entry
	}
	used := 0
	if limit > 0 {
		for _, e := range entries {
			if e.day == day && e.state != "cancel" {
				used++
			}
		}
	}
	allowed := limit == 0 || used < limit
	if c.Action == "reserve" {
		p, ok := s.positions[c.Position]
		if exists || !ok || p.UserEmail != email || p.Status != "running" || !p.IsOpen {
			return 0, false, errGreetingConflict
		}
		if allowed {
			entries[c.Attempt] = greetingEntry{day, c.Position, "reserved"}
			used++
		}
	}
	return used, allowed, nil
}

// GreetingUsage 使用与岗位启动一致的账号锁，跨岗位和设备核算；不确定的发送保留当日名额。
func (s *PostgresPositionStore) GreetingUsage(parent context.Context, email, day string, limit int, c quotaCommand) (int, bool, error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", email); err != nil {
		return 0, false, err
	}
	var uid string
	if err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE email=$1", email).Scan(&uid); err != nil {
		return 0, false, err
	}
	if c.Action == "sent" || c.Action == "cancel" {
		var id string
		err = tx.QueryRowContext(ctx, `UPDATE greeting_quota_entries SET state=$4 WHERE user_id=$1 AND attempt_id=$2 AND position_id=$3 AND state IN ('reserved',$4) RETURNING attempt_id`, uid, c.Attempt, c.Position, c.Action).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, errGreetingConflict
		}
		if err != nil {
			return 0, false, err
		}
	}
	var used int
	if limit > 0 {
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(units),0) FROM greeting_quota_entries WHERE user_id=$1 AND business_day=$2 AND state<>'cancel'`, uid, day).Scan(&used); err != nil {
			return 0, false, err
		}
	}
	allowed := limit == 0 || used < limit
	if c.Action == "reserve" && allowed {
		var id string
		err = tx.QueryRowContext(ctx, `INSERT INTO greeting_quota_entries(user_id,attempt_id,position_id,business_day,state)
   SELECT user_id,$2,id::text,$4,'reserved' FROM positions WHERE user_id=$1 AND id::text=$3 AND status='running' AND is_open
   ON CONFLICT DO NOTHING RETURNING attempt_id`, uid, c.Attempt, c.Position, day).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, errGreetingConflict
		}
		if err != nil {
			return 0, false, err
		}
		used++
	}
	return used, allowed, tx.Commit()
}
