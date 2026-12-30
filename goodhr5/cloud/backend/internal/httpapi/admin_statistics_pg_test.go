// 本文件仅在显式回环测试库内验证全套迁移、统计金额、漏斗、数据清理及重传去重，不连接生产数据库。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// statisticsPostgresFixture 在独立测试schema执行真实迁移，退出仅删除本次创建的schema。
func statisticsPostgresFixture(t *testing.T) *sql.DB {
	return statisticsPostgresFixtureBefore(t, "")
}

// statisticsPostgresFixtureBefore 可停在指定迁移前，为有历史明细的真实升级创建隔离测试schema。
func statisticsPostgresFixtureBefore(t *testing.T, stopBefore string) *sql.DB {
	t.Helper()
	dsn := os.Getenv("GOODHR_STATISTICS_TEST_DSN")
	if dsn == "" {
		t.Skip("未指定全站统计回环测试库")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || !strings.HasSuffix(u.Path, "_test") {
		t.Fatal("全站统计测试只允许回环_test库")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	if _, err = admin.Exec(`CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("system_statistics_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	q := u.Query()
	q.Set("options", "-csearch_path="+schema+",public")
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// 使用正式服务的迁移账本，按实际执行的文件界定各版统计可读范围。
	if err = ensureMigrationTable(db); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(filepath.Join("..", "..", "db", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if stopBefore != "" && file.Name() == stopBefore {
			break
		}
		if strings.HasSuffix(file.Name(), ".sql") && !strings.HasSuffix(file.Name(), ".down.sql") {
			aiRechargeApplyMigration(t, db, file.Name())
			if err = markMigrationApplied(db, file.Name()); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db
}

// statisticsTestExec 执行仅限独立schema的合成数据写入，任何错误立即终止本用例。
func statisticsTestExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// TestSystemStatisticsPostgres 验证北京日界线、金额精度、同批漏斗、成功支付退款及未知历史的准确处理。
func TestSystemStatisticsPostgres(t *testing.T) {
	db := statisticsPostgresFixture(t)
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, aiUsageDay(time.Now()).Location())
	start, end := aiUsageDay(now), aiUsageDay(now).AddDate(0, 0, 1)
	statisticsTestExec(t, db, `UPDATE system_stat_coverage SET complete_from=$1`, start.AddDate(0, 0, -30))
	var tenant, user, other, position string
	if err := db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('合成统计团队','stats@example.test') RETURNING id::text`).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	state := defaultUserFlowState()
	var err error
	for _, step := range userFlowStepOrder {
		state, err = applyUserFlowUpdate(state, UserFlowUpdate{Step: step, Status: "completed", OccurredAt: start.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(state)
	if err := db.QueryRow(`INSERT INTO users(email,tenant_id,created_at,flow_state,ai_balance_units,ai_bonus_balance_units,ai_wallet_ledger_version) VALUES('stats@example.test',$1,$2,$3::jsonb,20000,3000,1) RETURNING id::text`, tenant, start, string(raw)).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO users(email,tenant_id,created_at) VALUES('other-stats@example.test',$1,$2) RETURNING id::text`, tenant, start.Add(time.Hour)).Scan(&other); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `INSERT INTO users(email,created_at,flow_state) VALUES('old-stats@example.test',$1,$2::jsonb)`, start.Add(-time.Second), string(raw))
	if err := db.QueryRow(`INSERT INTO positions(user_id,name,platform_id,created_at) VALUES($1,'合成统计岗位','boss',$2) RETURNING id::text`, user, start).Scan(&position); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `UPDATE users SET last_login_at=$2 WHERE id=$1`, user, start.Add(time.Hour))
	statisticsTestExec(t, db, `UPDATE users SET last_login_at=$2 WHERE id=$1`, user, start.Add(2*time.Hour))
	for _, at := range []time.Time{start.Add(-time.Second), start, start.Add(2 * time.Hour), end} {
		statisticsTestExec(t, db, `INSERT INTO ai_balance_records(user_id,user_email,change_cents,balance_after_cents,change_units,balance_after_units,bonus_change_units,wallet_ledger_version,category,model_id,prompt_tokens,completion_tokens,created_at) VALUES($1,'stats@example.test',-1,0,-1234,0,-234,1,'ai_usage','test-model',100,20,$2)`, user, at)
	}
	statisticsTestExec(t, db, `UPDATE positions SET daily_greeted_count=3,daily_greeted_date=$2 WHERE id=$1`, position, start.Format(time.DateOnly))
	statisticsTestExec(t, db, `UPDATE positions SET daily_greeted_count=3 WHERE id=$1`, position)
	statisticsTestExec(t, db, `INSERT INTO payment_orders(order_no,user_id,user_email,plan_id,plan_name,amount_cents,status,order_type,paid_at) VALUES('stats-paid',$1,'stats@example.test','ai','AI',123,'paid','ai_balance',$2),('stats-pending',$1,'stats@example.test','ai','AI',999,'pending','ai_balance',$2)`, user, start)
	statisticsTestExec(t, db, `INSERT INTO payment_refunds(refund_no,order_no,user_id,user_email,refund_type,amount_cents,status,completed_at) VALUES('stats-refund','stats-paid',$1,'stats@example.test','ai_balance',23,'success',$2)`, user, start)
	statisticsTestExec(t, db, `INSERT INTO system_daily_stats(stat_date,processed_resume_count) VALUES($1,45)`, start.Format(time.DateOnly))
	store := &postgresSystemStatistics{db: db}
	r, err := store.Summary(context.Background(), start, end, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Amounts["consumption"] != "0.2468" || r.Amounts["bonus_consumption"] != "0.0468" || r.Amounts["principal_consumption"] != "0.2000" || r.Amounts["receipts"] != "1.23" || r.Amounts["refunds"] != "0.23" || r.Amounts["net_receipts"] != "1.00" {
		t.Fatalf("money mismatch: %+v", r.Amounts)
	}
	if r.Metrics["registered"] != 2 || r.Metrics["charged_calls"] != 2 || r.Metrics["prompt_tokens"] != 200 || r.Metrics["active_users"] != 1 || r.Metrics["greeted"] != 3 || r.Metrics["processed_resumes"] != 45 {
		t.Fatalf("metric mismatch: %+v", r.Metrics)
	}
	if len(r.Curve) != 7 || r.Curve[6].Amount != "0.2468" || r.Curve[0].Amount != "0.0000" {
		t.Fatalf("curve mismatch: %+v", r.Curve)
	}
	if len(r.Funnel) != 8 || r.Funnel[0].Count != 2 || r.Funnel[7].Count != 1 {
		t.Fatalf("cohort funnel mismatch: %+v", r.Funnel)
	}
	if r.CurrentAmounts["principal"] != "1.7000" {
		t.Fatalf("current principal mismatch: %+v", r.CurrentAmounts)
	}
	statisticsTestExec(t, db, `INSERT INTO ai_balance_records(user_id,user_email,change_cents,balance_after_cents,change_units,balance_after_units,wallet_ledger_version,category,created_at) VALUES($1,'stats@example.test',50,50,5000,5000,0,'signup_bonus',$2)`, user, start)
	r, err = store.Summary(context.Background(), start, end, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Amounts["gift"]; ok {
		t.Fatal("legacy bonus split became a falsely complete total")
	}
	// 权威账本多出一笔已清理历史时，金额仍完整，缺少的Token和本金拆分不能当零。
	statisticsTestExec(t, db, `INSERT INTO ai_usage_daily(usage_day,usage_units,record_count) VALUES($1,1,1) ON CONFLICT(usage_day) DO UPDATE SET usage_units=ai_usage_daily.usage_units+1,record_count=ai_usage_daily.record_count+1`, start.Format(time.DateOnly))
	r, err = store.Summary(context.Background(), start, end, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Amounts["consumption"] != "0.2469" || r.Metrics["charged_calls"] != 3 {
		t.Fatal("archived amount lost")
	}
	if _, ok := r.Metrics["prompt_tokens"]; ok {
		t.Fatal("missing historical token data became a complete total")
	}
	if _, ok := r.Amounts["principal_consumption"]; ok {
		t.Fatal("missing historical principal data became a complete total")
	}
	if len(r.Warnings) == 0 {
		t.Fatal("missing history warning absent")
	}
	// 空注册批次必须显示真实零，不可被LEFT JOIN虚拟行计成一人。
	r, err = store.Summary(context.Background(), start.AddDate(0, 0, -20), start.AddDate(0, 0, -19), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range r.Funnel {
		if step.Count != 0 {
			t.Fatalf("empty funnel=%+v", r.Funnel)
		}
	}
}

// TestSystemStatisticsPostgresFacts 验证即时视图不复制记录、原业务去重仍有效且清理源记录后不保留隐藏明细。
func TestSystemStatisticsPostgresFacts(t *testing.T) {
	// 此用例专门验证退役前的兼容视图，退役后的运行统计另由 Redis 集成测试覆盖。
	db := statisticsPostgresFixtureBefore(t, "0136_retire_runtime_logs.sql")
	var tenant, user, position string
	if err := db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('合成团队','facts@example.test') RETURNING id::text`).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO users(email,tenant_id) VALUES('facts@example.test',$1) RETURNING id::text`, tenant).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO positions(user_id,name,platform_id) VALUES($1,'合成岗位','boss') RETURNING id::text`, user).Scan(&position); err != nil {
		t.Fatal(err)
	}
	const event = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for i := 0; i < 2; i++ {
		statisticsTestExec(t, db, `INSERT INTO browser_events(event_id,user_id,payload,created_at) VALUES($1,$2,'{"action":"browser.exit","is_error":true}',now()) ON CONFLICT DO NOTHING`, event, user)
	}
	var count int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='runtime'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("runtime replay counted twice: %d %v", count, err)
	}
	statisticsTestExec(t, db, `DELETE FROM browser_events WHERE event_id=$1`, event)
	if err := db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='runtime'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted source left hidden statistics: %d %v", count, err)
	}
	statisticsTestExec(t, db, `INSERT INTO position_screening_records(tenant_id,position_id,owner_user_id,attempt_id,revision,occurred_at,snapshot) VALUES($1,$2,$3,'11111111-1111-4111-8111-111111111111',1,now(),'{"platform_id":"boss","first":{"status":"running"},"second":{"status":"not_executed"}}')`, tenant, position, user)
	statisticsTestExec(t, db, `UPDATE position_screening_records SET revision=2,snapshot='{"platform_id":"boss","first":{"status":"completed","accepted":true,"duration_ms":100},"second":{"status":"not_executed"}}'`)
	var passed int64
	if err := db.QueryRow(`SELECT COUNT(*),SUM((metrics->>'first_pass')::int) FROM system_stat_facts WHERE kind='screening'`).Scan(&count, &passed); err != nil || count != 1 || passed != 1 {
		t.Fatalf("screening revision or pruning damaged aggregate: %d %d %v", count, passed, err)
	}
	statisticsTestExec(t, db, `DELETE FROM position_screening_records`)
	if err := db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='screening'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("screening statistics were persisted after source cleanup")
	}
	statisticsTestExec(t, db, `UPDATE positions SET daily_greeted_date='2026-11-09',daily_greeted_count=2 WHERE id=$1`, position)
	statisticsTestExec(t, db, `UPDATE positions SET daily_greeted_date='2026-11-10',daily_greeted_count=1 WHERE id=$1`, position)
	statisticsTestExec(t, db, `UPDATE positions SET daily_greeted_count=2 WHERE id=$1`, position)
	if err := db.QueryRow(`SELECT SUM((metrics->>'count')::int) FROM system_stat_facts WHERE kind='greeting'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("cross-day greeting total=%d err=%v", count, err)
	}
	// 原事务回滚时不能留下统计数字。
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO browser_events(event_id,user_id,payload,created_at) VALUES('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',$1,'{"action":"browser.exit","is_error":true}',now())`, user); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='runtime'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled back event leaked: %d %v", count, err)
	}
	// 迁移重复执行不得重置采集起点，或把已记录的事实再次累计。
	var before, after time.Time
	if err = db.QueryRow(`SELECT MAX(complete_from) FROM system_stat_coverage`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	aiRechargeApplyMigration(t, db, "0126_retire_system_stat_facts.sql")
	if err = db.QueryRow(`SELECT MAX(complete_from) FROM system_stat_coverage`).Scan(&after); err != nil || !before.Equal(after) {
		t.Fatal("migration reset collection coverage")
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='runtime'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("migration duplicated facts")
	}
}

// TestSystemStatisticsPostgresAICleanup 验证明细清理后金额和笔数仍完整，缺失Token及模型不冒充完整历史。
func TestSystemStatisticsPostgresAICleanup(t *testing.T) {
	db := statisticsPostgresFixtureBefore(t, "0138_ai_usage_rollup.sql")
	at := aiUsageDay(time.Now()).AddDate(0, 0, -9)
	var user string
	if err := db.QueryRow(`INSERT INTO users(email,ai_wallet_ledger_version) VALUES('cleanup-stats@example.test',1) RETURNING id::text`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `INSERT INTO ai_balance_records(user_id,user_email,change_cents,balance_after_cents,change_units,balance_after_units,bonus_change_units,wallet_ledger_version,category,model_id,prompt_tokens,completion_tokens,created_at) VALUES($1,'cleanup-stats@example.test',-1,0,-1234,0,-234,1,'ai_usage','cleanup-model',100,20,$2)`, user, at)
	store := &postgresSystemStatistics{db: db}
	before, err := store.Summary(context.Background(), at, at.AddDate(0, 0, 1), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := NewPostgresAIWalletStore(db).PruneAIUsage(context.Background(), at.AddDate(0, 0, 1))
	if err != nil || cleanup.DeletedRecords != 1 {
		t.Fatalf("cleanup=%+v err=%v", cleanup, err)
	}
	after, err := store.Summary(context.Background(), at, at.AddDate(0, 0, 1), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if before.Amounts["consumption"] != after.Amounts["consumption"] || before.Metrics["charged_calls"] != after.Metrics["charged_calls"] || len(after.Models) != 0 || after.Curve[6].Amount != "0.1234" || len(after.Warnings) == 0 {
		t.Fatalf("cleanup changed statistics: before=%+v after=%+v", before, after)
	}
	if _, ok := after.Metrics["prompt_tokens"]; ok {
		t.Fatal("pruned token history was presented as complete")
	}
	if _, ok := after.Amounts["bonus_consumption"]; ok {
		t.Fatal("pruned bonus split was presented as complete")
	}
}

// TestSystemStatisticsPostgresRetireFacts 验证有旧明细时的真实升级、无存储及触发器停写，并保护全部当前财务指标。
func TestSystemStatisticsPostgresRetireFacts(t *testing.T) {
	db := statisticsPostgresFixtureBefore(t, "0126_retire_system_stat_facts.sql")
	var user string
	if err := db.QueryRow(`INSERT INTO users(email,ai_wallet_ledger_version) VALUES('retire-stats@example.test',1) RETURNING id::text`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `UPDATE users SET last_login_at=now() WHERE id=$1`, user)
	statisticsTestExec(t, db, `INSERT INTO browser_events(event_id,user_id,payload,created_at) SELECT md5(i::text),$1,'{"action":"runtime.log","is_error":false}',now() FROM generate_series(1,10000) i`, user)
	statisticsTestExec(t, db, `INSERT INTO browser_events(event_id,user_id,payload,created_at) VALUES('ffffffffffffffffffffffffffffffff',$1,'{"action":"browser.exit","is_error":true}',now())`, user)
	statisticsTestExec(t, db, `INSERT INTO ai_balance_records(user_id,user_email,change_cents,balance_after_cents,change_units,balance_after_units,bonus_change_units,wallet_ledger_version,category,model_id,prompt_tokens,completion_tokens,created_at) VALUES($1,'retire-stats@example.test',-1,0,-1234,0,-234,1,'ai_usage','retire-model',100,20,now())`, user)
	now := time.Now()
	start := aiUsageDay(now)
	store := &postgresSystemStatistics{db: db}
	before, err := store.Summary(context.Background(), start, start.AddDate(0, 0, 1), now)
	if err != nil {
		t.Fatal(err)
	}
	aiRechargeApplyMigration(t, db, "0126_retire_system_stat_facts.sql")
	after, err := store.Summary(context.Background(), start, start.AddDate(0, 0, 1), now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Amounts, after.Amounts) || !reflect.DeepEqual(before.Current, after.Current) || !reflect.DeepEqual(before.Curve, after.Curve) {
		t.Fatalf("retirement changed business or money: before=%+v after=%+v", before, after)
	}
	for _, key := range []string{"active_users", "runtime_errors", "affected_users", "charged_calls", "prompt_tokens", "completion_tokens"} {
		if before.Metrics[key] != after.Metrics[key] {
			t.Fatalf("current metric %s changed: %d -> %d", key, before.Metrics[key], after.Metrics[key])
		}
	}
	var kind string
	var storage, triggers, sources int64
	if err = db.QueryRow(`SELECT relkind::text,pg_total_relation_size(oid) FROM pg_class WHERE oid=to_regclass('system_stat_facts')`).Scan(&kind, &storage); err != nil || kind != "v" || storage != 0 {
		t.Fatalf("statistics still stores rows: kind=%s bytes=%d error=%v", kind, storage, err)
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM pg_trigger WHERE tgrelid IN ('users'::regclass,'ai_balance_records'::regclass,'position_screening_records'::regclass,'browser_events'::regclass,'positions'::regclass) AND tgname LIKE 'system_stat_%'`).Scan(&triggers); err != nil || triggers != 0 {
		t.Fatal("statistics capture trigger still active")
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM browser_events`).Scan(&sources); err != nil || sources != 10001 {
		t.Fatal("retirement deleted original business events")
	}
	statisticsTestExec(t, db, `INSERT INTO browser_events(event_id,user_id,payload,created_at) VALUES('eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee',$1,'{"action":"runtime.log","is_error":false}',now())`, user)
	aiRechargeApplyMigration(t, db, "0126_retire_system_stat_facts.sql")
	if err = db.QueryRow(`SELECT COUNT(*) FROM system_stat_facts WHERE kind='runtime'`).Scan(&sources); err != nil || sources != 1 {
		t.Fatal("normal runtime events were copied into statistics")
	}
}

// TestSystemStatisticsRegistrationWeek 验证按注册当日独立去重、跨日、失败、已取消招呼以及下载缺失和真实零值。
func TestSystemStatisticsRegistrationWeek(t *testing.T) {
	db := statisticsPostgresFixture(t)
	ctx := context.Background()
	store := postgresSystemStatistics{db: db}
	start := aiUsageDay(time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC))
	now := start.Add(12 * time.Hour)
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename='0140_registration_download_clicks.sql'`, start.Add(-time.Hour))
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename='0141_registration_runtime_events.sql'`, start.AddDate(0, 0, 1))
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename='0143_site_download_clicks.sql'`, start.Add(-time.Hour))
	statisticsTestExec(t, db, `INSERT INTO system_daily_stats(stat_date,processed_resume_count) VALUES('2026-12-28',17)`)
	for email, created := range map[string]time.Time{
		"active@example.test": start, "blocked@example.test": start, "receipt@example.test": start,
		"old@example.test": start.Add(-time.Second), "future@example.test": now.Add(time.Hour),
	} {
		statisticsTestExec(t, db, `INSERT INTO users(email,created_at) VALUES($1,$2)`, email, created)
		if err := store.RecordDownload(ctx, email, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordDownload(ctx, "", now); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownload(ctx, "active@example.test", now); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `
		INSERT INTO user_flow_events(user_id,event_key,source,status,metadata,created_at)
		SELECT u.id,f.key,f.source,f.status,f.metadata::jsonb,$1::timestamptz
		FROM users u CROSS JOIN (VALUES
		 ('active','agent_detected','frontend_agent_probe','completed','{}'),
		 ('active','agent_detected','frontend_agent_probe','completed','{}'),
		 ('active','position_created','cloud_backend','completed','{}'),
		 ('active','position_created','cloud_backend','completed','{"is_new":true}'),
		 ('active','position_started','position_start','completed','{}'),
		 ('active','position_started','local_agent','completed','{"greeting":true}'),
		 ('active','first_greet_success','local_agent','completed','{}'),
		 ('active','first_greet_success','local_agent','completed','{}'),
		 ('blocked','agent_detected','frontend_agent_probe','blocked','{}'),
		 ('blocked','position_created','cloud_backend','completed','{"is_new":false}'),
		 ('blocked','position_started','position_start','blocked','{}'),
		 ('blocked','position_started','local_agent','completed','{"greeting":false}'),
		 ('blocked','first_greet_success','local_agent','blocked','{}'),
		 ('old','position_started','position_start','completed','{}'),
		 ('old','agent_detected','frontend_agent_probe','completed','{}'),
		 ('receipt','position_started','local_agent','completed','{"greeting":true}')
		) f(account,key,source,status,metadata) WHERE u.email=f.account||'@example.test'`, start)
	statisticsTestExec(t, db, `
		INSERT INTO greeting_quota_entries(user_id,attempt_id,position_id,business_day,state)
		SELECT id, n::text,'test','2026-12-28',CASE WHEN email='blocked@example.test' THEN 'cancel' ELSE 'sent' END
		FROM users CROSS JOIN generate_series(1,2) n`)
	statisticsTestExec(t, db, `INSERT INTO greeting_quota_entries(user_id,attempt_id,position_id,business_day,state)
		SELECT id,'pending','test','2026-12-28','reserved' FROM users WHERE email='blocked@example.test'`)
	r, err := store.Summary(ctx, start, start.AddDate(0, 0, 1), now)
	if err != nil {
		t.Fatal(err)
	}
	days := r.RegistrationWeek
	if len(days) != 7 || days[0].Date != "2026-12-22" || days[4].DownloadClicks != nil || days[4].SiteDownloadClicks != nil || days[5].SiteDownloadClicks == nil || *days[5].SiteDownloadClicks != 0 ||
		days[5].Registered != 1 || days[5].Connected != 0 || days[5].Started != 0 || days[5].Greeted != 0 || days[5].DownloadClicks == nil || *days[5].DownloadClicks != 0 {
		t.Fatalf("wrong week or missing coverage: %+v", days)
	}
	site, clicks := int64(7), int64(4)
	want := RegistrationDay{Date: "2026-12-28", SiteDownloadClicks: &site, DownloadClicks: &clicks, Registered: 3, Connected: 1, Created: 1, Started: 2, Greeted: 2}
	if !reflect.DeepEqual(days[6], want) || r.Metrics["processed_resumes"] != 17 {
		t.Fatalf("wrong daily counts: %+v", days[6])
	}
	previous, err := store.Summary(ctx, start.AddDate(0, 0, -30), start, now)
	if err != nil || len(previous.RegistrationWeek) != 7 || previous.RegistrationWeek[6].Date != "2026-12-27" {
		t.Fatalf("wrong week after date change: %v", err)
	}
}

// TestSystemStatisticsDownloadUpgrade 验证新增下载列后旧数据保持不变，旧日期的零次不冒充已采集。
func TestSystemStatisticsDownloadUpgrade(t *testing.T) {
	const migration = "0140_registration_download_clicks.sql"
	db := statisticsPostgresFixtureBefore(t, migration)
	statisticsTestExec(t, db, `INSERT INTO system_daily_stats(stat_date,processed_resume_count) VALUES('2026-01-01',123)`)
	const snapshot = `SELECT (SELECT jsonb_agg(c ORDER BY kind) FROM system_stat_coverage c),
	 (SELECT jsonb_agg(to_jsonb(s)-'registration_download_clicks' ORDER BY stat_date) FROM system_daily_stats s)`
	var oldCoverage, oldDaily, newCoverage, newDaily string
	if err := db.QueryRow(snapshot).Scan(&oldCoverage, &oldDaily); err != nil {
		t.Fatal(err)
	}
	aiRechargeApplyMigration(t, db, migration)
	if err := markMigrationApplied(db, migration); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(snapshot).Scan(&newCoverage, &newDaily); err != nil {
		t.Fatal(err)
	}
	if oldCoverage != newCoverage || oldDaily != newDaily {
		t.Fatal("下载统计改变了已有的统计记录")
	}
}

// TestSystemStatisticsRuntime 验证注册日归属、并发去重、失败后成功保留、切换账号旧状态以及采集时间边界。
func TestSystemStatisticsRuntime(t *testing.T) {
	db := statisticsPostgresFixture(t)
	ctx := context.Background()
	store := postgresSystemStatistics{db: db}
	day := aiUsageDay(time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC))
	now := day.Add(3 * time.Hour)
	since := day.Add(time.Hour)
	prev := day.Add(-time.Second)
	early := day.Add(30 * time.Minute)
	future := now.Add(time.Hour)
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename='0141_registration_runtime_events.sql'`, since)
	for email, registered := range map[string]time.Time{
		"first@example.test": day, "second@example.test": day, "old@example.test": prev, "switch@example.test": now,
	} {
		statisticsTestExec(t, db, `INSERT INTO users(email,created_at) VALUES($1,$2)`, email, registered)
	}
	results := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() {
			results <- store.RecordRuntime(ctx, "first@example.test", now, runtimeMilestones{Download: &since, Failure: &now})
		}()
	}
	for i := 0; i < 6; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		email            string
		download, failed *time.Time
	}{
		{"old@example.test", &now, &now}, {"switch@example.test", &since, &since},
		{"second@example.test", &early, &future}, {"second@example.test", &now, nil},
		{"first@example.test", &now, nil},
	} {
		if err := store.RecordRuntime(ctx, tc.email, now, runtimeMilestones{tc.download, tc.failed}); err != nil {
			t.Fatal(err)
		}
	}
	statisticsTestExec(t, db, `INSERT INTO user_flow_events(user_id,event_key,source,status)
		SELECT id,'runtime_ready','runtime_installer','completed' FROM users WHERE email='first@example.test'`)
	var events int
	if err := db.QueryRow(`SELECT count(*) FROM user_flow_events WHERE source='registration_runtime'`).Scan(&events); err != nil || events != 3 {
		t.Fatalf("reports=%d err=%v", events, err)
	}
	r, err := store.Summary(ctx, day, day.AddDate(0, 0, 1), now)
	if err != nil {
		t.Fatal(err)
	}
	d := r.RegistrationWeek[6]
	if r.RuntimeSince == nil || !r.RuntimeSince.Equal(since) || d.RuntimeDownloads == nil || *d.RuntimeDownloads != 2 || d.RuntimeFailures == nil || *d.RuntimeFailures != 1 || r.RegistrationWeek[5].RuntimeFailures != nil || r.RegistrationWeek[5].RuntimeDownloads != nil {
		t.Fatalf("runtime statistics %+v", r.RegistrationWeek)
	}
	next, err := store.Summary(ctx, day, day.AddDate(0, 0, 2), now.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	zero := next.RegistrationWeek[6]
	if zero.RuntimeFailures == nil || *zero.RuntimeFailures != 0 || zero.RuntimeDownloads == nil || *zero.RuntimeDownloads != 0 {
		t.Fatal("missing real zeros")
	}
}

// TestSystemStatisticsSiteDownloadUpgrade 验证全站点击从新迁移开始独立统计，旧记录不回填，匿名并发不会漏计。
func TestSystemStatisticsSiteDownloadUpgrade(t *testing.T) {
	const migration = "0143_site_download_clicks.sql"
	db := statisticsPostgresFixtureBefore(t, migration)
	ctx := context.Background()
	store := postgresSystemStatistics{db: db}
	start := aiUsageDay(time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC))
	now := start.Add(21 * time.Hour)
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename='0140_registration_download_clicks.sql'`, start.Add(-48*time.Hour))
	statisticsTestExec(t, db, `INSERT INTO system_daily_stats(stat_date,processed_resume_count,registration_download_clicks)
 VALUES('2026-12-29',13,3),('2026-12-30',23,2)`)
	before, err := store.Summary(ctx, start, start.AddDate(0, 0, 1), now)
	if err != nil || len(before.RegistrationWeek) != 7 || before.RegistrationWeek[6].SiteDownloadClicks != nil {
		t.Fatal("旧表读取失败", err)
	}
	aiRechargeApplyMigration(t, db, migration)
	if err = markMigrationApplied(db, migration); err != nil {
		t.Fatal(err)
	}
	since := start.Add(20 * time.Hour)
	statisticsTestExec(t, db, `UPDATE schema_migrations SET applied_at=$1 WHERE filename=$2`, since, migration)
	const total = 10
	done := make(chan error, total)
	for i := 0; i < total; i++ {
		go func() { done <- store.RecordDownload(ctx, "", now) }()
	}
	for i := 0; i < total; i++ {
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err = store.RecordDownload(ctx, "", start.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	stats, err := store.Summary(ctx, start, start.AddDate(0, 0, 1), now)
	if err != nil || stats.SiteDownloadSince == nil || !stats.SiteDownloadSince.Equal(since) || len(stats.RegistrationWeek) != 7 {
		t.Fatal("新统计采集时间错误", err)
	}
	y, d := stats.RegistrationWeek[5], stats.RegistrationWeek[6]
	if y.SiteDownloadClicks != nil || y.DownloadClicks == nil || *y.DownloadClicks != 3 || d.SiteDownloadClicks == nil || *d.SiteDownloadClicks != total || d.DownloadClicks == nil || *d.DownloadClicks != 2 || stats.Metrics["processed_resumes"] != 23 {
		t.Fatalf("全站点击与注册当日点击混淆：%+v %+v", y, d)
	}
}
