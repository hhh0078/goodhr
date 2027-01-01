// Package httpapi 本文件验证套餐价格和默认额度调整只影响新订单，旧订单、已购权益及其他套餐配置均保留。
package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

// TestAITimePriceMigrationPostgres 在独立测试schema执行真实调价迁移，并核对重复执行和旧权益。
func TestAITimePriceMigrationPostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	aiRechargeApplyMigration(t, db, "0129_ai_time_packages.sql")
	wallet := NewPostgresAIWalletStore(db)
	store := NewPostgresAITimeStore(db)
	wallet.timePackages = store
	f := aiTimeFixture{wallet, store, NewPostgresPaymentStore(db), "price-change@example.test"}
	order := f.makeTimeOrder(t, "old-time-purchase")
	now := time.Now().Truncate(time.Microsecond)
	account, err := store.Grant(order, now)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := f.orders.Create(PaymentOrder{OrderNo: "old-pending-time", OrderType: "ai_time", UserEmail: f.email, PlanID: "monthly", PlanName: "包月套餐", DurationDays: 30, AmountCents: 4000, Status: "pending", PaymentProvider: wechatPayProviderName})
	if err != nil {
		t.Fatal(err)
	}
	var before string
	if err = db.QueryRow(`SELECT config_value::text FROM system_configs WHERE config_key='system.ai_time_plans'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	var expected []map[string]any
	if err = json.Unmarshal([]byte(before), &expected); err != nil {
		t.Fatal(err)
	}
	prices := map[string]float64{"monthly": 6900, "quarterly": 17900, "yearly": 54900}
	for _, plan := range expected {
		plan["price_cents"] = prices[plan["id"].(string)]
	}
	expectedJSON, _ := json.Marshal(expected)
	var updated string
	if err = db.QueryRow(`SELECT updated_at::text FROM system_configs WHERE config_key='system.ai_time_plans'`).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		aiRechargeApplyMigration(t, db, "0131_ai_time_package_prices.sql")
	}
	var matches bool
	if err = db.QueryRow(`SELECT config_value=$1::jsonb AND updated_at::text=$2 FROM system_configs WHERE config_key='system.ai_time_plans'`, string(expectedJSON), updated).Scan(&matches); err != nil || !matches {
		t.Fatal("套餐的额度、天数或原更新时间被改变", err)
	}
	current, err := store.Current(f.email, time.Now())
	if err != nil || current.ID != account.ID || current.BalanceUnits != account.BalanceUnits || !current.ExpiresAt.Equal(account.ExpiresAt) {
		t.Fatalf("已购权益被调价改变: %+v %+v %v", account, current, err)
	}
	saved, err := f.orders.ByOrderNo(pending.OrderNo)
	if err != nil || saved.AmountCents != 4000 || saved.DurationDays != 30 {
		t.Fatal("待支付订单不能跟随调价", err)
	}
	config := NewPostgresSystemConfigStore(db)
	plans, err := loadAITimePlans(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, plan := range plans {
		if plan.PriceCents != int64(prices[plan.ID]) || plan.BalanceCents != 99900 {
			t.Fatalf("新价格或记账额度错误: %+v", plan)
		}
	}
	// 空套餐数组和其他结构不能因调价变成NULL，其他业务配置也必须保持。
	if _, err = db.Exec(`UPDATE system_configs SET config_value='[]'::jsonb WHERE config_key='system.ai_time_plans'`); err != nil {
		t.Fatal(err)
	}
	aiRechargeApplyMigration(t, db, "0131_ai_time_package_prices.sql")
	if err = db.QueryRow(`SELECT config_value='[]'::jsonb FROM system_configs WHERE config_key='system.ai_time_plans'`).Scan(&matches); err != nil || !matches {
		t.Fatal("空套餐配置处理错误", err)
	}
}

// TestAITimeDefaultBalancePostgres 验证四档标准套餐升级、自定义额度、旧单支付和新单续费。
func TestAITimeDefaultBalancePostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	aiRechargeApplyMigration(t, db, "0129_ai_time_packages.sql")
	aiRechargeApplyMigration(t, db, "0131_ai_time_package_prices.sql")
	_, err := db.Exec(`UPDATE system_configs SET config_value=config_value || '[
		{"id":"2day","name":"体验套餐","duration_days":2,"price_cents":590,"balance_cents":99900,"enabled":true},
		{"id":"special","name":"定制","duration_days":6,"price_cents":1000,"balance_cents":99900,"enabled":true}
	]'::jsonb WHERE config_key='system.ai_time_plans'`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresAITimeStore(db)
	f := aiTimeFixture{NewPostgresAIWalletStore(db), store, NewPostgresPaymentStore(db), "balance-change@example.test"}
	now := time.Now().Truncate(time.Microsecond)
	previous, err := store.Grant(f.makeTimeOrder(t, "before"), now)
	if err != nil {
		t.Fatal(err)
	}
	old := f.makeTimeOrder(t, "old-terms")
	for i := 0; i < 2; i++ {
		aiRechargeApplyMigration(t, db, "0145_ai_time_default_balance.sql")
	}
	current, err := store.Current(f.email, now)
	if err != nil || current.BalanceUnits != 9_990_000 || !current.ExpiresAt.Equal(previous.ExpiresAt) {
		t.Fatalf("已开套餐不应改变: %+v %v", current, err)
	}
	current, err = store.Grant(old, now)
	if err != nil || current.BalanceUnits != 9_990_000 || !current.ExpiresAt.Equal(previous.ExpiresAt.Add(30*24*time.Hour)) {
		t.Fatalf("旧单到账应沿用原额度: %+v %v", current, err)
	}
	plans, err := loadAITimePlans(NewPostgresSystemConfigStore(db))
	if err != nil || len(plans) != 5 {
		t.Fatal(plans, err)
	}
	prices := map[string]int64{"monthly": 6900, "quarterly": 17900, "yearly": 54900, "2day": 590, "special": 1000}
	var monthly AITimePlan
	for _, plan := range plans {
		expected := int64(999900)
		if plan.ID == "special" {
			expected = 99900
		}
		if plan.PriceCents != prices[plan.ID] || plan.BalanceCents != expected {
			t.Fatal(plan)
		}
		if plan.ID == "monthly" {
			monthly = plan
		}
	}
	renewal, err := f.orders.Create(PaymentOrder{OrderNo: "new-terms", OrderType: "ai_time", UserEmail: f.email, PlanID: monthly.ID, PlanName: monthly.Name, DurationDays: monthly.DurationDays, AmountCents: int(monthly.PriceCents), Status: "paid", PaymentProvider: wechatPayProviderName})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SaveTerms(renewal, aiTimeTerms{BalanceUnits: monthly.BalanceCents * aiWalletUnitsPerCent}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		next, err := store.Grant(renewal, now)
		if err != nil || next.BalanceUnits != 99_990_000 || !next.ExpiresAt.Equal(current.ExpiresAt.Add(30*24*time.Hour)) {
			t.Fatalf("新单续费应只补足一次: %+v %v", next, err)
		}
	}
}

// TestAITimePlanAdminDefaults 验证后台仅为省略额度的套餐补值，明确的错误值仍拒绝保存。
func TestAITimePlanAdminDefaults(t *testing.T) {
	raw, err := prepareAITimePlans(`[{"id":"custom","name":"定制","duration_days":10,"price_cents":500,"extra":true},{"id":"yearly","name":"包年","duration_days":365,"price_cents":54900,"balance_cents":23456}]`)
	if err != nil {
		t.Fatal(err)
	}
	var result []map[string]any
	if json.Unmarshal([]byte(raw), &result) != nil || len(result) != 2 || result[0]["balance_cents"] != float64(999900) || result[0]["extra"] != true || result[1]["balance_cents"] != float64(23456) {
		t.Fatal(raw)
	}
	for _, bad := range []string{"null", "0", "-1"} {
		if _, err = prepareAITimePlans(`[{"id":"m","name":"月","duration_days":30,"price_cents":1000,"balance_cents":` + bad + `}]`); err == nil {
			t.Fatal("不能接受无效额度", bad)
		}
	}
}
