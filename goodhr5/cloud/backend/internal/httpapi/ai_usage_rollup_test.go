// 文件作用：验证消费日汇总、余额流水隔离和历史清理，不触及生产数据。
package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testUsageTotals 汇总测试钱包的模型用量，同时检查所有新消费均未进入余额明细。
func testUsageTotals(t *testing.T, w *MemoryAIWalletStore, model string) aiUsageDaily {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	var result aiUsageDaily
	for _, r := range w.records {
		if r.Category == "ai_usage" {
			t.Fatal("消费明细不应入账")
		}
	}
	for k, r := range w.usageDaily {
		if model != "" && !strings.HasSuffix(k, "/"+model) {
			continue
		}
		result.Count += r.Count
		result.Units += r.Units
		result.Bonus += r.Bonus
		result.Prompt += r.Prompt
		result.Completion += r.Completion
	}
	return result
}

// TestUsageRollupPostgres 验证真实升级、两种钱包、新旧汇总同日合并、资金保留与重复执行。
func TestUsageRollupPostgres(t *testing.T) {
	const migration = "0138_ai_usage_rollup.sql"
	const email = "daily-usage@example.test"
	db := statisticsPostgresFixtureBefore(t, migration)
	wallet := NewPostgresAIWalletStore(db)
	now := time.Now()
	day := aiUsageDay(now)
	var uid string
	if err := db.QueryRow("INSERT INTO users(email,ai_wallet_ledger_version) VALUES ($1,1) RETURNING id", email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	for _, r := range []AIWalletRecord{
		{UserEmail: email, Category: "recharge", RelatedOrderNo: "real-credit", ChangeUnits: 5000},
		{UserEmail: email, Category: "signup_bonus", ChangeUnits: 100},
		{UserEmail: email, Category: "admin_adjust", ChangeUnits: -100},
		{UserEmail: email, Category: "ai_usage", ChangeUnits: -123, ModelID: "m", PromptTokens: 2, CompletionTokens: 1},
	} {
		if _, err := wallet.AdjustBalance(r); err != nil {
			t.Fatal(err)
		}
	}
	statisticsTestExec(t, db, `INSERT INTO ai_balance_records(user_id,user_email,category,change_units,balance_after_units,created_at)
    SELECT $1,$2,kind,-1,0,now() FROM unnest(array['refund','refund_release','time_package_expiry','time_package_adjust','time_package_grant']) kind`, uid, email)
	statisticsTestExec(t, db, `INSERT INTO payment_orders(order_no,user_id,user_email,plan_id,plan_name,amount_cents,status,order_type,paid_at) VALUES('daily-test',$1,$2,'p','p',100,'paid','ai_balance',now())`, uid, email)
	statisticsTestExec(t, db, `INSERT INTO ai_time_accounts(id,user_email,plan_id,plan_name,expires_at,balance_units) VALUES('daily-test',$1,'p','p',now()+interval '1 day',5000)`, email)
	aiRechargeApplyMigration(t, db, migration)
	usage := AIWalletRecord{UserEmail: email, Category: "ai_usage", ChangeUnits: -200, ModelID: "m", PromptTokens: 3, CompletionTokens: 1}
	if n, err := wallet.AdjustBalance(usage); err != nil || n != 4677 {
		t.Fatalf("按量余额 %d %v", n, err)
	}
	if n, err := NewPostgresAITimeStore(db).Adjust(usage, "daily-test", now); err != nil || n != 4800 {
		t.Fatalf("订阅余额 %d %v", n, err)
	}
	testSQL, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "scripts", "compact_ai_usage.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		var rows, other int
		if err := db.QueryRow(`SELECT COUNT(*) FILTER(WHERE category='ai_usage'),COUNT(*) FILTER(WHERE category<>'ai_usage') FROM ai_balance_records`).Scan(&rows, &other); err != nil || other != 8 || rows != max(0, 1-i) {
			t.Fatalf("明细=%d 其他=%d %v", rows, other, err)
		}
		if n, err := wallet.usageWithDailyEnd(day, time.Now(), day.AddDate(0, 0, 1)); err != nil || n != 523 {
			t.Fatalf("月消费 %d %v", n, err)
		}
		s, err := (&postgresSystemStatistics{db: db}).Summary(context.Background(), day, day.AddDate(0, 0, 1), now)
		if err != nil || s.Metrics["charged_calls"] != 3 || s.Metrics["prompt_tokens"] != 8 || s.Metrics["consumers"] != 1 || s.Amounts["consumption"] != "0.0523" || len(s.Models) != 1 || s.Models[0].Count != 3 {
			t.Fatalf("汇总与用量不一致 %v %+v", err, s)
		}
		var removed, amount int64
		if err := db.QueryRow(string(testSQL)).Scan(&removed, &amount); err != nil || removed != int64(max(0, 1-i)) || amount != removed*123 {
			t.Fatalf("删除数 %d 计入 %d %v", removed, amount, err)
		}
	}
	statisticsTestExec(t, db, `ALTER TABLE ai_usage_model_daily ADD CONSTRAINT simulate_error CHECK (record_count < 4)`)
	if _, err := wallet.AdjustBalance(usage); err == nil {
		t.Fatal("统计失败未取消扣费")
	}
	if n, err := wallet.BalanceUnits(email); err != nil || n != 4677 {
		t.Fatal("汇总失败影响了余额", n, err)
	}
	if n, err := wallet.UsageUnitsBetween(day, day.AddDate(0, 0, 1)); err != nil || n != 523 {
		t.Fatal("汇总失败重复记账", n, err)
	}
}
