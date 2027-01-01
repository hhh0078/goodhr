// 本文件在隔离账号上验证额度并发、回执幂等、会员到期、OCR 免费启动与按量余额互不影响。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// checkGreetingLedger 使用同一组断言验证内存与 PostgreSQL 实现。
func checkGreetingLedger(t *testing.T, store PositionStore, email, pid string) {
	t.Helper()
	ctx := context.Background()
	const day = "2026-12-17"
	var won atomic.Int32
	var ids sync.Map
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			id := fmt.Sprintf("%036d", i)
			_, ok, err := store.GreetingUsage(ctx, email, day, 3, quotaCommand{"reserve", id, pid})
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
				ids.Store(id, true)
			}
		}(i)
	}
	workers.Wait()
	if won.Load() != 3 {
		t.Fatalf("并发申请通过了%d次", won.Load())
	}
	var first string
	ids.Range(func(k, v any) bool { first = k.(string); return false })
	cancel := quotaCommand{"cancel", first, pid}
	for range 2 {
		used, _, err := store.GreetingUsage(ctx, email, day, 3, cancel)
		if err != nil || used != 2 {
			t.Fatalf("取消回执重复或未退回：%v %d", err, used)
		}
	}
	id := "eeaa156b-6442-43a9-9e13-c85ac87350c4"
	for _, action := range []string{"reserve", "sent", "sent"} {
		used, _, err := store.GreetingUsage(ctx, email, day, 3, quotaCommand{action, id, pid})
		if used != 3 || err != nil {
			t.Fatalf("重复结算或丢失：%v %d", err, used)
		}
	}
	if _, _, err := store.GreetingUsage(ctx, email, day, 3, quotaCommand{"cancel", id, pid}); err == nil {
		t.Fatal("已发送名额被释放")
	}
	if used, allowed, err := store.GreetingUsage(ctx, email, "2026-12-18", 3, quotaCommand{}); used != 0 || !allowed || err != nil {
		t.Fatal("跨天没有恢复")
	}
}

// TestGreetingSubscriptionAndBalance 验证两种订阅独立生效，按量余额不属于订阅且改限额无需重启。
func TestGreetingSubscriptionAndBalance(t *testing.T) {
	s := mustNewServer(t)
	routes := s.Routes()
	email := "quota-legacy@example.com"
	s.auth.passwords.(*MemoryPasswordStore).AddLegacyAccount(email)
	token := loginForTest(t, routes, email)
	service := s.positionExecution
	if _, err := service.subscriptions.AdjustSubscriptionDays(email, memberTypeMax, -100); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.systemConfigs.Get("system.app_config")
	cfg.ConfigValue = `{"free_daily_greet_limit":1}`
	if err := s.systemConfigs.Save(cfg); err != nil {
		t.Fatal(err)
	}
	pos, err := service.store.SavePosition(Position{UserEmail: email, Name: "新关键词", PlatformID: "boss", IsOpen: true, CommonConfig: map[string]any{"mode_default": "keyword", "detail_mode": "ai"}, KeywordConfig: map[string]any{"rules_version": "v1"}, Keywords: []string{"测试"}})
	if err != nil {
		t.Fatal(err)
	}
	wallet := service.aiWallet
	balance, err := wallet.BalanceUnits(email)
	if err != nil {
		t.Fatal(err)
	}
	if balance != 0 {
		if _, err = wallet.AdjustBalance(AIWalletRecord{UserEmail: email, ChangeUnits: -balance, Category: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	start := "/api/positions/" + pos.ID + "/start"
	legacy := postPositionExecutionForTest(t, routes, token, start, `{"task_type":"greeting"}`)
	if legacy.Code != 426 {
		t.Fatalf("旧程序绕过额度：%s", legacy.Body.String())
	}
	modern := postPositionExecutionForTest(t, routes, token, start, `{"task_type":"greeting","quota_version":1}`)
	if modern.Code != 200 {
		t.Fatalf("零余额关键词启动失败：%s", modern.Body.String())
	}
	const path = "/api/positions/greeting-quota"
	for _, action := range []string{"reserve", "sent", "sent"} {
		reply := postPositionExecutionForTest(t, routes, token, path, fmt.Sprintf(`{"action":"%s","position_id":"%s","attempt_id":"effe56c5-5958-45a3-9b36-455431a20720"}`, action, pos.ID))
		var q greetingQuota
		if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &q) != nil || !q.Allowed || !q.Unlimited || q.Message != "" {
			t.Fatalf("回执不正确 %s", reply.Body.String())
		}
	}
	if _, err := wallet.AdjustBalance(AIWalletRecord{UserEmail: email, ChangeUnits: 12000, Category: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = service.store.FinishPositionRun(pos.ID, "completed", 1); err != nil {
		t.Fatal(err)
	}
	if err = service.store.DeletePosition(email, pos.ID); err != nil {
		t.Fatal(err)
	}
	other := createPositionWithConfigForTest(t, routes, token, "换岗位", `{"mode_default":"ai"}`)
	denied := postPositionExecutionForTest(t, routes, token, "/api/positions/"+other+"/status", `{"status":"running","quota_version":1}`)
	if denied.Code != http.StatusForbidden || positionStartErrorCodeForTest(t, denied) != "GREETING_LIMIT_REACHED" {
		t.Fatal(denied.Body.String())
	}
	read := func(unlimited bool, remaining int) {
		t.Helper()
		q, err := service.dailyGreetingQuota(context.Background(), email, quotaCommand{})
		if err != nil || q.Unlimited != unlimited || q.Remaining != remaining {
			t.Fatalf("权益或剩余次数错误 %+v %v", q, err)
		}
	}
	read(false, 0)
	cfg.ConfigValue = `{"free_daily_greet_limit":50}`
	if err = s.systemConfigs.Save(cfg); err != nil {
		t.Fatal(err)
	}
	read(false, 49)
	sub := service.subscriptions.(*MemorySubscriptionStore)
	sub.items[email] = Subscription{MemberType: memberTypePlus, ExpiresAt: time.Now().AddDate(30, 0, 0)}
	read(true, 0)
	timed := timeStoreOf(wallet).(*MemoryAITimeStore)
	timed.accounts["paid"] = AITimeAccount{ID: "paid", UserEmail: email, ExpiresAt: time.Now().AddDate(0, 1, 0)}
	read(true, 0)
	sub.items[email] = Subscription{MemberType: memberTypePlus, ExpiresAt: time.Now().Add(-time.Hour)}
	read(true, 0)
	delete(timed.accounts, "paid")
	read(false, 49)
}

// TestDailyLimitRules 覆盖误填小数、负数、空值、配置缺失和北京时间跨天。
func TestDailyLimitRules(t *testing.T) {
	for _, v := range []string{"null", "false", "0", "-1", "1.1", `"50"`, "2147483648"} {
		if _, err := parseGreetingLimit(`{"free_daily_greet_limit":` + v + `}`); err == nil {
			t.Fatal(v)
		}
	}
	if n, err := parseGreetingLimit("{}"); err != nil || n != 50 {
		t.Fatal(n, err)
	}
	boundary := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	if positionBusinessDate(boundary) == positionBusinessDate(boundary.Add(-time.Second)) {
		t.Fatal("北京时间零点未重置")
	}
	mem := NewMemoryPositionStore()
	pos, _ := mem.SavePosition(Position{UserEmail: "local", IsOpen: true})
	if err := mem.ClaimPositionStart("local", pos.ID); err != nil {
		t.Fatal(err)
	}
	checkGreetingLedger(t, mem, "local", pos.ID)
}

// countedGreetingWallet 验证招呼启动仅核对一次余额，运行中的回执不再读取金额。
type countedGreetingWallet struct {
	AIWalletStore
	units int64
	reads int
}

// BalanceUnits 按真实最小金额单位返回本次测试余额。
func (w *countedGreetingWallet) BalanceUnits(email string) (int64, error) {
	w.reads++
	return w.units, nil
}

// TestFiftyGreetingsAcrossPositions 验证49个可以继续整轮，余额严格超过5元可以开新一轮。
func TestFiftyGreetingsAcrossPositions(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	email := "fifty@example.com"
	token := loginForTest(t, routes, email)
	svc := server.positionExecution
	cfg, err := server.systemConfigs.Get("system.app_config")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConfigValue = `{"free_daily_greet_limit":50}`
	if err = server.systemConfigs.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.subscriptions.AdjustSubscriptionDays(email, memberTypeMax, -100); err != nil {
		t.Fatal(err)
	}
	w := &countedGreetingWallet{AIWalletStore: svc.aiWallet, units: 12000}
	svc.aiWallet = w
	pos := createPositionWithConfigForTest(t, routes, token, "第一轮", `{"mode_default":"ai"}`)
	next := createPositionWithConfigForTest(t, routes, token, "第二轮", `{"mode_default":"ai"}`)
	// start 验证当前岗位是否能启动，并核对一次余额读取。
	start := func(id string, want int) {
		t.Helper()
		w.reads = 0
		r := postPositionExecutionForTest(t, routes, token, "/api/positions/"+id+"/start", `{"task_type":"greeting","quota_version":1}`)
		if r.Code != want || w.reads != 1 {
			t.Fatalf("状态 %d 读余额 %d %s", r.Code, w.reads, r.Body.String())
		}
		if want == 403 && (!strings.Contains(r.Body.String(), "超过 5 元") || positionStartErrorCodeForTest(t, r) != "GREETING_LIMIT_REACHED") {
			t.Fatal(r.Body.String())
		}
	}
	// run 按实际发送回执记数，跨越免费额度也允许同轮继续。
	run := func(id string, from, count int) {
		t.Helper()
		for i := from; i < from+count; i++ {
			for _, action := range []string{"reserve", "sent", "sent"} {
				q, err := svc.dailyGreetingQuota(context.Background(), email, quotaCommand{action, fmt.Sprintf("%036d", i), id})
				if err != nil || !q.Allowed || !q.Unlimited || q.Message != "" || w.reads != 1 {
					t.Fatal(i, action, err, q, w.reads)
				}
			}
		}
		if err := svc.store.FinishPositionRun(id, "completed", count); err != nil {
			t.Fatal(err)
		}
	}
	start(pos, 200)
	run(pos, 0, 49)
	w.units = 50000
	start(next, 200)
	w.units = 49999
	run(next, 49, 3)
	start(pos, 403)
	w.units = 50000
	start(pos, 403)
	w.units = 50001
	start(pos, 200)
	w.units = 12000
	run(pos, 52, 4)
	start(next, 403)
	w.units = 0
	start(next, 402)
}
