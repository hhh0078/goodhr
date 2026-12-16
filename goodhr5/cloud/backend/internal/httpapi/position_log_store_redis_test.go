// 本文件用独立 Redis 和回环 PostgreSQL 验证运行日志隔离、限额、续期、后台分页和统计。
package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRuntimeLogsPerUser 验证账号内跨岗裁剪、单岗替换、清理与续期，其他账号不受影响。
func TestRuntimeLogsPerUser(t *testing.T) {
	c := vectorRedisForTest(t)
	s := &RedisPositionLogStore{client: c}
	ctx := t.Context()
	const email = "log@example.test"
	k := positionLogCacheKey(email)
	now := time.Now().UTC()
	makeLogs := func(n int, start time.Time) []PositionLog {
		l := make([]PositionLog, n)
		for i := range l {
			l[i] = PositionLog{Message: fmt.Sprintf("记录%d", i), CreatedAt: start.Add(time.Duration(i) * time.Second)}
		}
		return l
	}
	if err := s.ReplacePositionLogs("a", email, makeLogs(600, now)); err != nil {
		t.Fatal(err)
	}
	if err := c.Expire(ctx, k, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplacePositionLogs("b", email, makeLogs(650, now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if c.ZCard(ctx, k).Val() != 1000 || c.TTL(ctx, k).Val() < 71*time.Hour || c.DBSize(ctx).Val() != 1 {
		t.Fatal("多个岗位未共享一个有上限的三天集合")
	}
	logs, more, err := s.ListPositionLogs("", email, "a", false, PositionLogQuery{Limit: 1000})
	if err != nil || more || len(logs) != 350 || logs[349].Message != "记录250" {
		t.Fatalf("旧记录裁剪错误: %d %v", len(logs), err)
	}
	if err = s.ReplacePositionLogs("a", "other@example.test", makeLogs(3, now)); err != nil {
		t.Fatal(err)
	}
	data := strings.Repeat("详细诊断\n", 800)
	for i := 0; i < 2; i++ {
		if err = s.ReplacePositionLogs("a", email, []PositionLog{{Message: data, CreatedAt: now}}); err != nil {
			t.Fatal(err)
		}
	}
	logs, _, err = s.ListPositionLogs("", email, "a", true, PositionLogQuery{})
	if err != nil || len(logs) != 1 || logs[0].Message != data || c.ZCard(ctx, k).Val() != 651 {
		t.Fatal("替换、隔离或压缩还原错误")
	}
	if err = s.ClearPositionLogs("", email, "a", true); err != nil || c.ZCard(ctx, k).Val() != 650 {
		t.Fatal("清理影响了其他岗位")
	}
	logs, _, err = s.ListPositionLogs("", "other@example.test", "a", false, PositionLogQuery{})
	if err != nil || len(logs) != 3 {
		t.Fatal("跨账号清理")
	}
	if err = c.Expire(ctx, k, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if _, err := s.AddPositionLog(PositionLog{PositionID: fmt.Sprint(i), UserEmail: email, Message: "开始处理"}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if c.ZCard(ctx, k).Val() != 1000 || c.TTL(ctx, k).Val() < 71*time.Hour {
		t.Fatal("并发追加没有保持上限或刷新有效期")
	}
	c.PExpire(ctx, k, time.Millisecond)
	time.Sleep(15 * time.Millisecond)
	logs, _, err = s.ListPositionLogs("", email, "b", false, PositionLogQuery{})
	if err != nil || len(logs) != 0 {
		t.Fatal("已过期日志不应从其他存储恢复")
	}
}

// TestRuntimeLogsAdmin 验证后台上传不依赖数据库，重传、授权、候选岗位、筛选、翻页和错误统计保持一致。
func TestRuntimeLogsAdmin(t *testing.T) {
	db := statisticsPostgresFixture(t)
	c := vectorRedisForTest(t)
	logs := &RedisPositionLogStore{client: c}
	const user = "runtime@example.test"
	auth := &AuthService{store: NewMemoryAuthStore(), superAdmins: map[string]struct{}{user: {}}}
	if err := auth.store.SaveSession("runtime", Session{Email: user, ExpiresAt: time.Now().Add(time.Hour)}, time.Hour); err != nil {
		t.Fatal(err)
	}
	var position string
	if err := db.QueryRow(`WITH u AS (INSERT INTO users(email)VALUES($1) RETURNING id) INSERT INTO positions(user_id,name,platform_id) SELECT id,'研发工程师','boss' FROM u RETURNING id::text`, user).Scan(&position); err != nil {
		t.Fatal(err)
	}
	service := NewBrowserEventService(auth, nil, logs)
	now := time.Now().UTC()
	body := fmt.Sprintf(`{"events":[{"event_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","position_id":%q,"created_at":%q,"payload":{"category":"错误","is_error":true,"action":"runtime.log"}},{"event_id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","created_at":%q,"payload":{"category":"运行","is_error":false,"action":"agent.start"}}]}`, position, now.Format(time.RFC3339Nano), now.Add(-time.Second).Format(time.RFC3339Nano))
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/api/browser-events", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer runtime")
		w := httptest.NewRecorder()
		service.Upload(w, req)
		if w.Code != 200 {
			t.Fatalf("脱离数据库上传失败 %d %s", w.Code, w.Body.String())
		}
	}
	service.db = db
	items, total, err := service.adminPage(t.Context(), runtimeLogFilter{category: "错误", position: "工程师"}, 1, 10)
	if err != nil || total != 1 || len(items) != 1 || items[0]["position_id"] != position {
		t.Fatalf("后台查询失败 %d %v", total, err)
	}
	items, total, err = service.adminPage(t.Context(), runtimeLogFilter{}, 2, 1)
	if err != nil || total != 2 || len(items) != 1 || items[0]["category"] != "运行" {
		t.Fatal("事件重传重复或分页出错")
	}
	rows, _, err := logs.ListPositionLogs("", user, position, true, PositionLogQuery{})
	if err != nil || len(rows) != 0 {
		t.Fatal("后台事件不能泄漏到岗位诊断链接")
	}
	stats := postgresSystemStatistics{db: db, runtime: logs}
	r := SystemStatistics{Metrics: map[string]int64{}}
	if err = stats.addRuntimeStatistics(t.Context(), &r, now.Add(-time.Hour), now.Add(time.Hour)); err != nil || r.Metrics["runtime_errors"] != 1 || r.Metrics["active_users"] != 1 || r.Metrics["affected_users"] != 1 {
		t.Fatalf("统计错误 %v %v", r.Metrics, err)
	}
}

// TestRuntimeLogTableRetirement 用退役前的真实结构写入旧日志，确认仅移除两表，历史分享、余额与统计入口均保留。
func TestRuntimeLogTableRetirement(t *testing.T) {
	const migration = "0136_retire_runtime_logs.sql"
	db := statisticsPostgresFixtureBefore(t, migration)
	var user, position string
	if err := db.QueryRow(`INSERT INTO users(email,ai_balance_units,last_login_at) VALUES ('archive@example.test',123,now()) RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO positions(user_id,name,platform_id) VALUES ($1,'历史岗位','boss') RETURNING id`, user).Scan(&position); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `INSERT INTO position_logs(user_id,position_id,level,message) VALUES ($1,$2,'info','旧日志')`, user, position)
	statisticsTestExec(t, db, `INSERT INTO browser_events(event_id,user_id,payload,created_at) VALUES('aaa',$1,'{"action":"agent.start"}',now())`, user)
	store := postgresPositionShareStore{db: db}
	if err := store.SavePositionLogShare("share-before-retire", position, "archive@example.test", []PositionLog{{Message: "固定分享"}}, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	aiRechargeApplyMigration(t, db, migration)
	var ok bool
	if err := db.QueryRow(`SELECT to_regclass('position_logs') IS NULL AND to_regclass('browser_events') IS NULL
 AND (SELECT count(*) FROM system_stat_facts WHERE kind='login' AND actor_id=$1)=1
 AND (SELECT ai_balance_units FROM users WHERE id=$1)=123`, user).Scan(&ok); err != nil || !ok {
		t.Fatalf("迁移范围不符 %v", err)
	}
	logs, _, err := store.LoadPositionLogShare("share-before-retire")
	if err != nil || len(logs) != 1 || logs[0].Message != "固定分享" {
		t.Fatal("退役影响原分享")
	}
}
