// 本文件使用内存、独立 PostgreSQL 和模拟微信验证时间套餐退款、并发预扣及原退款号对账。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// buyTrial 在测试账本里支付并发放两天体验套餐，不访问微信。
func (f aiTimeFixture) buyTrial(t *testing.T, id string) AITimeAccount {
	t.Helper()
	order, err := f.orders.Create(PaymentOrder{OrderNo: id, OrderType: "ai_time", PlanID: "trial", PlanName: "体验套餐", UserEmail: f.email, DurationDays: 2, AmountCents: 690, Status: "pending", PaymentProvider: wechatPayProviderName})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.SaveTerms(order, aiTimeTerms{BalanceUnits: 9990000}); err != nil {
		t.Fatal(err)
	}
	order, _, err = f.orders.MarkPaid(id, "fake-"+id, "{}")
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.store.Grant(order, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestAITimeRefundDayBoundary 验证支付首日、恰满一天、已超过一天、过期及分币舍入边界。
func TestAITimeRefundDayBoundary(t *testing.T) {
	paid := time.Now()
	a := AITimeAccount{ID: "trial", UserEmail: "test", ExpiresAt: paid.Add(48 * time.Hour)}
	order := PaymentOrder{OrderType: "ai_time", PaymentProvider: "wechat", UserEmail: "test", Status: "paid", AmountCents: 691, DurationDays: 2, PaidAt: &paid}
	for elapsed, want := range map[time.Duration]int{-1: 0, 0: 345, time.Minute: 345, 24 * time.Hour: 345, 24*time.Hour + 1: 0, 48 * time.Hour: 0} {
		if got := timeRefundEligibility(order, a, paid.Add(elapsed)).AvailableCents; got != want {
			t.Errorf("%v 可退 %d 期望 %d", elapsed, got, want)
		}
	}
}

// runTimeRefundLedger 核实已用一天、并发预扣、拒绝恢复、续费隔离、重复成功和迟到关单。
func runTimeRefundLedger(t *testing.T, f aiTimeFixture) {
	t.Helper()
	if _, err := f.wallet.AdjustBalance(AIWalletRecord{UserEmail: f.email, ChangeUnits: 12000, Category: "admin_adjust"}); err != nil {
		t.Fatal(err)
	}
	a := f.buyTrial(t, "trial")
	opts, err := f.store.TimeRefundOptions(f.email, f.orders)
	if err != nil || len(opts) != 1 || opts[0].AvailableCents != 345 || opts[0].DeductedDays != 1 {
		t.Fatalf("初次报价 %+v %v", opts, err)
	}
	refund := PaymentRefund{OrderNo: "trial", UserEmail: f.email, AmountCents: 345, DeductedDays: 1, RefundType: refundTypeAITime}
	bad := refund
	bad.UserEmail = "other@test.invalid"
	if _, err = f.store.ReserveTimeRefund(bad, f.orders); err == nil {
		t.Fatal("不应接受其他账号")
	}
	var wg sync.WaitGroup
	results := make(chan PaymentRefund, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := refund
			req.RefundNo = fmt.Sprintf("trial-%d", i)
			if r, e := f.store.ReserveTimeRefund(req, f.orders); e == nil {
				results <- r
			}
		}()
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("并发预扣 %d 次", len(results))
	}
	saved := <-results
	now := time.Now()
	after, err := f.store.Current(f.email, now)
	if err != nil || !after.ExpiresAt.Equal(a.ExpiresAt.Add(-24*time.Hour)) || a.BalanceUnits != after.BalanceUnits {
		t.Fatal(after, err)
	}
	open, err := f.orders.ListOpenRefunds(f.email)
	if err != nil || len(open) != 1 || !open[0].RightsReserved {
		t.Fatal(open, err)
	}
	for _, status := range []string{"unknown", "processing", "closed", "closed"} {
		if _, err = f.store.ResolveTimeRefund(saved, status, "id", "{}", f.orders); err != nil {
			t.Fatal(err)
		}
	}
	after, err = f.store.Current(f.email, now)
	if err != nil || !after.ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatal("关单应只恢复一次", after, err)
	}
	renewed := f.buyTrial(t, "renew")
	refund.RefundNo = "retry"
	retry, err := f.store.ReserveTimeRefund(refund, f.orders)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"success", "success", "closed"} {
		stored, err := f.store.ResolveTimeRefund(retry, status, "id2", "{}", f.orders)
		if err != nil || stored.Status != "success" {
			t.Fatal(stored, err)
		}
	}
	opts, err = f.store.TimeRefundOptions(f.email, f.orders)
	if err != nil || len(opts) != 1 || opts[0].Order.OrderNo != "renew" {
		t.Fatal("只应保留续费订单", opts, err)
	}
	after, err = f.store.Current(f.email, now)
	if err != nil || !after.ExpiresAt.Equal(renewed.ExpiresAt.Add(-24*time.Hour)) {
		t.Fatal(after, err)
	}
	if units, err := balanceForFunding(f.wallet, f.email, aiUsageFunding{}); err != nil || units != 12000 {
		t.Fatal("普通钱包变化", units, err)
	}
	// 验证延迟关单跨到期时可恢复预扣的整天以及过期回收的套餐额度。
	delayed := refund
	delayed.OrderNo, delayed.RefundNo = "renew", "delayed"
	held, err := f.store.ReserveTimeRefund(delayed, f.orders)
	if err != nil {
		t.Fatal(err)
	}
	past := now.Add(-time.Minute)
	switch store := f.store.(type) {
	case *MemoryAITimeStore:
		store.mu.Lock()
		expired := store.accounts[renewed.ID]
		expired.ExpiresAt = past
		store.accounts[renewed.ID] = expired
		store.mu.Unlock()
	case *PostgresAITimeStore:
		if _, err = store.db.Exec(`UPDATE ai_time_accounts SET expires_at=$1 WHERE id=$2`, past, renewed.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err = f.store.Expire(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.ResolveTimeRefund(held, "closed", "closed-id", "{}", f.orders); err != nil {
		t.Fatal(err)
	}
	after, err = f.store.Current(f.email, time.Now())
	if err != nil || after.ExpiresAt.Before(now.Add(24*time.Hour)) || after.BalanceUnits != renewed.BalanceUnits {
		t.Fatal("关单未恢复天数和额度", after, err)
	}

}

// TestAITimeRefundMemory 验证开发环境的时间套餐退款。
func TestAITimeRefundMemory(t *testing.T) {
	w := NewMemoryAIWalletStore()
	w.timePackages = NewMemoryAITimeStore(w)
	runTimeRefundLedger(t, aiTimeFixture{w, w.timePackages, NewMemoryPaymentStore(), "trial@example.test"})
}

// TestAITimeRefundPostgres 使用隔离测试库执行真实迁移和并发退款事务。
func TestAITimeRefundPostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	for _, file := range []string{"0100_ai_usage_daily_retention.sql", "0129_ai_time_packages.sql", "0135_ai_time_refunds.sql"} {
		aiRechargeApplyMigration(t, db, file)
	}
	w := NewPostgresAIWalletStore(db)
	w.timePackages = NewPostgresAITimeStore(db)
	runTimeRefundLedger(t, aiTimeFixture{w, w.timePackages, NewPostgresPaymentStore(db), "trial@example.test"})
}

// TestAITimeRefundHTTP 核对真实路由、篡改拦截、超时查单、通知与重复申请，支付渠道仅使用模拟实现。
func TestAITimeRefundHTTP(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	s := server.payments
	email := "trial-http@example.com"
	token := loginForTest(t, routes, email)
	p := &refundReconcileReviewProvider{refundError: context.DeadlineExceeded}
	s.providers = map[string]PaymentProvider{p.Name(): p}
	f := aiTimeFixture{s.aiWallet, timeStoreOf(s.aiWallet), s.orders, email}
	a := f.buyTrial(t, "http-trial")
	// request 只请求测试路由，核对响应状态和返回内容。
	request := func(method, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/payment/refund", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		resp := httptest.NewRecorder()
		routes.ServeHTTP(resp, req)
		if resp.Code != code {
			t.Fatalf("状态 %d 期望 %d: %s", resp.Code, code, resp.Body.String())
		}
		return resp.Body.String()
	}
	var quote struct {
		Time struct {
			Amount int `json:"max_amount_cents"`
			Orders []struct {
				ID string `json:"order_no"`
			} `json:"orders"`
		} `json:"ai_time"`
	}
	if err := json.Unmarshal([]byte(request("GET", "", 200)), &quote); err != nil || quote.Time.Amount != 345 || len(quote.Time.Orders) != 1 || quote.Time.Orders[0].ID != "http-trial" {
		t.Fatal(quote, err)
	}
	body := `{"refund_type":"ai_time","amount_yuan":"3.45","order_no":"http-trial"}`
	request("POST", strings.Replace(body, "3.45", "6.90", 1), 409)
	request("POST", strings.Replace(body, "http-trial", "other", 1), 409)
	p.refundError = ErrRefundRejected
	request("POST", body, 502)
	restored, err := f.store.Current(email, time.Now())
	if err != nil || !restored.ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatal("微信明确拒绝应立即恢复天数", restored, err)
	}
	p.refundError = context.DeadlineExceeded
	p.refundInputs = nil
	request("POST", body, 202)
	request("POST", body, 409)
	if len(p.refundInputs) != 1 || p.refundInputs[0].TotalCents != 690 || p.refundInputs[0].AmountCents != 345 {
		t.Fatal(p.refundInputs)
	}
	ref, err := s.orders.ByRefundNo(p.refundInputs[0].RefundNo)
	if err != nil || ref.Status != "unknown" {
		t.Fatal(ref, err)
	}
	p.queryResult = refundReconcileReviewResult(ref, "SUCCESS")
	if err = s.reconcileAIRefund(context.Background(), ref); err == nil {
		t.Fatal("渠道原支付金额不符必须拦截")
	}
	p.queryResult.TotalCents = 690
	if err = s.reconcileAIRefund(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	p.notifyResult = p.queryResult
	notify := httptest.NewRecorder()
	s.WechatRefundNotify(notify, httptest.NewRequest("POST", "/", nil))
	if notify.Code != 200 {
		t.Fatal(notify.Body.String())
	}
	request("POST", body, 409)
	after, err := f.store.Current(email, time.Now())
	if err != nil || !after.ExpiresAt.Equal(a.ExpiresAt.Add(-24*time.Hour)) {
		t.Fatal(after, err)
	}
}
