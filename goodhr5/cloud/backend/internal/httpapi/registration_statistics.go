// 本文件负责官网安装包点击计数及超级管理员的七天新账号注册当日统计。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

// DownloadClick 每次请求只记一次点击，账号和时间由服务端确定，不向请求方透露统计结果。
func (s *SystemStatisticsService) DownloadClick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "请使用 POST 上报下载点击")
		return
	}
	session, err := s.admin.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "请在官网登录后再试")
		return
	}
	if session.Kind == extensionSessionKind {
		writeError(w, http.StatusForbidden, "下载点击只从官网记录")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.store == nil || s.store.RecordDownload(ctx, session.Email, s.now()) != nil {
		writeError(w, http.StatusServiceUnavailable, "这次点击没记上，不影响下载")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RecordDownload 只为注册当日的登录账号原子累加一次，不触发新手引导或覆盖简历统计。
func (s *postgresSystemStatistics) RecordDownload(ctx context.Context, email string, now time.Time) error {
	day := aiUsageDay(now)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO system_daily_stats(stat_date, registration_download_clicks)
		SELECT $2::date, 1 FROM users
		WHERE email=$1 AND created_at >= $3 AND created_at <= $4
		ON CONFLICT(stat_date) DO UPDATE SET
		  registration_download_clicks=system_daily_stats.registration_download_clicks+1, updated_at=now()
	`, email, day.Format(time.DateOnly), day, now)
	return err
}

// statisticsRegistrationWeek 取筛选结束日及前六日，按北京注册日归组，每个账号每步至多一次。
// 旧版启动事件未区分任务类型，用岗位页确认主动打招呼启动成功的记录；新版也接受云端明确标记的主动任务。
// 旧版保存岗位时未区分新增和编辑，同一新账号当日多次保存只计一次，删除岗位也保留成功记录。
func statisticsRegistrationWeek(ctx context.Context, tx *sql.Tx, r *SystemStatistics, end, now time.Time) error {
	var since time.Time
	// 直接使用云端自动迁移的实际生效时间，升级时不向既有统计表写入标记行。
	err := tx.QueryRowContext(ctx, `SELECT applied_at FROM schema_migrations WHERE filename='0140_registration_download_clicks.sql'`).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		// 兼容升级前的数据库，不能因新字段不存在影响旧统计。
		return nil
	}
	if err != nil {
		return err
	}
	r.DownloadSince = &since
	start := end.AddDate(0, 0, -7)
	rows, err := tx.QueryContext(ctx, `
		WITH days AS (
			SELECT $1::date + i AS day FROM generate_series(0,6) i
		), cohort AS (
			SELECT id, created_at, (created_at AT TIME ZONE 'Asia/Shanghai')::date AS day
			FROM users WHERE created_at >= $2 AND created_at < $3 AND created_at <= $4
		), accounts AS (
			SELECT u.day, u.id, actions.connected, actions.created, actions.started,
			       actions.greeted OR EXISTS (
			         SELECT 1 FROM greeting_quota_entries q
			         WHERE q.user_id=u.id AND q.business_day=u.day AND q.state='sent'
			       ) AS greeted
			FROM cohort u
			CROSS JOIN LATERAL (
				SELECT bool_or(event_key='agent_detected' AND source='frontend_agent_probe') AS connected,
				       bool_or(event_key='position_created' AND source='cloud_backend'
				         AND COALESCE(metadata->>'is_new','true')='true') AS created,
				       bool_or(event_key='position_started' AND (source='position_start'
				         OR (source='local_agent' AND metadata->>'greeting'='true'))) AS started,
				       bool_or(event_key='first_greet_success' AND source IN ('local_agent','cloud_position_stats')) AS greeted
				FROM user_flow_events
				WHERE user_id=u.id AND status='completed' AND created_at >= u.created_at
				  AND created_at < ((u.day+1)::timestamp AT TIME ZONE 'Asia/Shanghai') AND created_at <= $4
				  AND event_key IN ('agent_detected','position_created','position_started','first_greet_success')
			) actions
		)
		SELECT d.day::text,
		       CASE WHEN d.day >= $5::date THEN COALESCE(s.registration_download_clicks,0) END,
		       count(a.id), count(*) FILTER (WHERE connected), count(*) FILTER (WHERE created),
		       count(*) FILTER (WHERE started), count(*) FILTER (WHERE greeted)
		FROM days d LEFT JOIN accounts a ON a.day=d.day
		LEFT JOIN system_daily_stats s ON s.stat_date=d.day
		GROUP BY d.day, s.registration_download_clicks ORDER BY d.day
	`, start.Format(time.DateOnly), start, end, now, aiUsageDay(since).Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d RegistrationDay
		if err = rows.Scan(&d.Date, &d.DownloadClicks, &d.Registered, &d.Connected, &d.Created, &d.Started, &d.Greeted); err != nil {
			return err
		}
		r.RegistrationWeek = append(r.RegistrationWeek, d)
	}
	return rows.Err()
}
