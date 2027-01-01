// Package httpapi 本文件验证注册赠礼、老账号隔离、到期回收与并发开户，不接入真实支付或用户数据。
package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"
)

// checkSignupTrial 核对新人权益、当前可用余额与按量账本，防止重复发钱。
func checkSignupTrial(t *testing.T, wallet AIWalletStore, email string) AITimeAccount {
	t.Helper()
	now := time.Now()
	a, err := timeStoreOf(wallet).Current(email, now)
	if err != nil || a.PlanID != "signup_trial" || !a.active(now) || a.BalanceUnits != 99_990_000 ||
		a.ExpiresAt.After(now.Add(48*time.Hour)) || a.ExpiresAt.Before(now.Add(48*time.Hour-time.Minute)) {
		t.Fatalf("注册权益不对: %+v %v", a, err)
	}
	if got, err := wallet.BalanceUnits(email); err != nil || got != 99_990_000 {
		t.Fatalf("当前套餐额度不对: %d %v", got, err)
	}
	if got, err := balanceForFunding(wallet, email, aiUsageFunding{}); err != nil || got != 0 {
		t.Fatalf("注册不应增加按量余额: %d %v", got, err)
	}
	return a
}

// TestSignupTrialLogin 验证兼容注册、已有用户首次设置 AI、重复登录和套餐内招呼权限。
func TestSignupTrialLogin(t *testing.T) {
	s := mustNewServer(t)
	routes := s.Routes()
	const email = "trial-new@example.com"
	loginForTest(t, routes, email)
	w := s.aiWallet.wallet
	a := checkSignupTrial(t, w, email)
	q, err := s.positionExecution.greetingEntitlement(email, time.Now(), nil)
	if err != nil || !q.Unlimited {
		t.Fatal("体验期应解除招呼次数限制", err)
	}
	if _, err := w.AdjustBalance(AIWalletRecord{UserEmail: email, Category: "ai_usage", ChangeUnits: -700}); err != nil {
		t.Fatal(err)
	}
	loginForTest(t, routes, email)
	again, err := timeStoreOf(w).Current(email, time.Now())
	if err != nil || again.ID != a.ID || !again.ExpiresAt.Equal(a.ExpiresAt) || again.BalanceUnits != a.BalanceUnits-700 {
		t.Fatalf("重新登录不应补额或续期: %+v %v", again, err)
	}

	const old = "trial-old@example.com"
	s.auth.passwords.(*MemoryPasswordStore).AddLegacyAccount(old)
	if _, err := w.AdjustBalance(AIWalletRecord{UserEmail: old, Category: "signup_bonus", ChangeUnits: 12000}); err != nil {
		t.Fatal(err)
	}
	loginForTest(t, routes, old)
	if _, err := s.aiWallet.ConfigureUserBuiltinAI(old); err != nil {
		t.Fatal(err)
	}
	if got, err := w.BalanceUnits(old); err != nil || got != 12000 {
		t.Fatalf("老用户重新登录或切换内置模型改变了余额: %d %v", got, err)
	}
}

// TestSignupTrialPostgres 在隔离库验证邮箱并发开户、微信开户、赠礼凭据、付费续期、到期回收和失败回滚。
func TestSignupTrialPostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	for _, name := range []string{"0077_user_password_login.sql", "0084_wechat_follow_gift.sql", "0100_ai_usage_daily_retention.sql", "0125_wechat_login_identities.sql", "0129_ai_time_packages.sql", "0135_ai_time_refunds.sql"} {
		aiRechargeApplyMigration(t, db, name)
	}
	store := NewPostgresAITimeStore(db)
	wallet := NewPostgresAIWalletStore(db)
	wallet.timePackages = store
	passwords := NewPostgresPasswordStore(db)
	passwords.signupTrial = store
	wechat := NewPostgresWechatFollowStore(db)
	wechat.signupTrial = store
	const email = "trial-pg@example.test"
	results := make(chan error, 8)
	for i := 0; i < cap(results); i++ {
		go func() { results <- passwords.CreateAccount(email, "hash") }()
	}
	created := 0
	for i := 0; i < cap(results); i++ {
		if err := <-results; err == nil {
			created++
		} else if !errors.Is(err, ErrAccountAlreadyExists) {
			t.Fatal(err)
		}
	}
	if created != 1 {
		t.Fatalf("并发注册成功 %d 次", created)
	}
	a := checkSignupTrial(t, wallet, email)
	orders := NewPostgresPaymentStore(db)
	if list, err := orders.ListAll(); err != nil || len(list) != 0 {
		t.Fatal("赠送不能计为支付订单", err)
	}
	if list, err := orders.ListByUser(email); err != nil || len(list) != 0 {
		t.Fatal("赠送不能出现在购买记录", err)
	}
	if opts, err := store.TimeRefundOptions(email, orders); err != nil || len(opts) != 0 {
		t.Fatal("赠送不能退款", err)
	}
	f := aiTimeFixture{wallet, store, orders, email}
	b := f.buyTrial(t, "paid-after-signup")
	if b.ID != a.ID || !b.ExpiresAt.Equal(a.ExpiresAt.Add(48*time.Hour)) || b.BalanceUnits != a.BalanceUnits {
		t.Fatalf("付费续费异常: %+v", b)
	}
	if opts, err := store.TimeRefundOptions(email, orders); err != nil || len(opts) != 1 || opts[0].AvailableCents != 345 {
		t.Fatalf("仅付费订单的剩余整天可退: %+v %v", opts, err)
	}

	wx, err := wechat.ResolveWechatLogin(context.Background(), wechatTestAppID, "trial-openid")
	if err != nil {
		t.Fatal(err)
	}
	wxTrial := checkSignupTrial(t, wallet, wx)
	if _, err = wallet.AdjustBalance(AIWalletRecord{UserEmail: wx, ChangeUnits: 17000, Category: "gift"}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE ai_time_accounts SET expires_at=NOW() WHERE id=$1`, wxTrial.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.Expire(time.Now()); err != nil {
		t.Fatal(err)
	}
	if again, err := wechat.ResolveWechatLogin(context.Background(), wechatTestAppID, "trial-openid"); err != nil || again != wx {
		t.Fatal("微信重复登录异常", err)
	}
	if got, err := wallet.BalanceUnits(wx); err != nil || got != 17000 {
		t.Fatalf("到期或重登改变了个人余额: %d %v", got, err)
	}
	var grants, expired int
	if err := db.QueryRow(`SELECT count(*) FILTER(WHERE category='time_package_grant'), count(*) FILTER(WHERE category='time_package_expiry') FROM ai_balance_records WHERE user_email=$1`, wx).Scan(&grants, &expired); err != nil || grants != 1 || expired != 1 {
		t.Fatalf("体验发放或到期次数异常: %d %d %v", grants, expired, err)
	}
	if _, err = db.Exec(`ALTER TABLE ai_balance_records ADD CONSTRAINT reject_test_grant CHECK(category<>'time_package_grant') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	const failed = "trial-failed@example.test"
	if err := passwords.CreateAccount(failed, "hash"); err == nil {
		t.Fatal("写流水失败时应回滚")
	}
	if exists, _, err := passwords.AccountStatus(failed); err != nil || exists {
		t.Fatalf("注册未回滚: %v %v", exists, err)
	}
}
