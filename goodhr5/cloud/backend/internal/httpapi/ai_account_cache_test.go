// 本文件用独立 PostgreSQL 和 Redis 校验缓存同步、跨账号隔离及缓存故障回退，不连接生产环境。
package httpapi

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestAIAccountCachePostgres 验证旧快照无法遮蔽密钥、余额、模型或账期变更。
func TestAIAccountCachePostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	aiRechargeApplyMigration(t, db, "0129_ai_time_packages.sql")
	client := vectorRedisForTest(t)
	w := NewPostgresAIWalletStore(db)
	w.timePackages = NewPostgresAITimeStore(db)
	w.accountCache = newAIAccountCache(Config{RedisAddr: client.Options().Addr})
	defer w.accountCache.client.Close()
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TABLE user_ai_configs(user_id UUID PRIMARY KEY REFERENCES users(id), api_key_encrypted TEXT NOT NULL, enabled BOOLEAN NOT NULL);
 COMMENT ON TABLE user_ai_configs IS '缓存版本测试配置';
 COMMENT ON COLUMN user_ai_configs.user_id IS '测试用户编号';
 COMMENT ON COLUMN user_ai_configs.api_key_encrypted IS '随机测试密钥';
 COMMENT ON COLUMN user_ai_configs.enabled IS '是否启用';
 INSERT INTO users(email,ai_balance_units) VALUES('test@example.com',100),('other@example.com',200);`)
	k, _ := generateBuiltinAIKey()
	k2, _ := generateBuiltinAIKey()
	run(`INSERT INTO user_ai_configs SELECT id,CASE WHEN email='test@example.com' THEN $1 ELSE $2 END,true FROM users`, k, k2)
	run(`INSERT INTO system_configs(config_key,config_value) VALUES ('system.app_config','{"builtin_ai":{"upstream_api_key":"fake-upstream"}}') ON CONFLICT (config_key) DO UPDATE SET config_value=excluded.config_value,enabled=true`)
	ctx := t.Context()
	check := func(key, email, account string, amount int64) {
		t.Helper()
		user, funds, units, cfg, err := w.cachedChatAccount(ctx, key)
		if email == "" {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("旧密钥仍可用: %v", err)
			}
			return
		}
		if err != nil || user != email || funds.AccountID != account || units != amount || cfg == nil || cfg.UpstreamAPIKey != "fake-upstream" {
			t.Fatalf("核验结果不符: %s %s %d %v", user, funds.AccountID, units, err)
		}
	}
	const user = "test@example.com"
	check(k, user, "", 100)
	name := accountCacheKey(k)
	first, err := client.Get(ctx, name).Result()
	if err != nil || strings.Contains(first, k) || strings.Contains(first, user) || strings.Contains(first, "fake-upstream") || client.TTL(ctx, name).Val() <= 0 {
		t.Fatalf("缓存不安全或未写入: %v", err)
	}
	check(k, user, "", 100)
	if client.Get(ctx, name).Val() != first {
		t.Fatal("版本未变时不应回写")
	}
	client.Set(ctx, accountCacheKey(k2), first, time.Minute)
	check(k2, "other@example.com", "", 200)
	run("UPDATE users SET ai_balance_units=0 WHERE email=$1", user)
	check(k, user, "", 0)
	run("UPDATE users SET ai_balance_units=455 WHERE email=$1", user)
	client.Set(ctx, name, first, time.Minute)
	check(k, user, "", 455)
	run(`INSERT INTO payment_orders(order_no,user_id,user_email,plan_id,plan_name) SELECT 'pkg',id,email,'two','两天' FROM users WHERE email=$1`, user)
	run(`INSERT INTO ai_time_accounts(id,user_email,plan_id,plan_name,expires_at,balance_units) VALUES('pkg',$1,'two','两天',now()+interval '1 day',800)`, user)
	check(k, user, "pkg", 800)
	run("UPDATE ai_time_accounts SET balance_units=0")
	check(k, user, "pkg", 0)
	run("UPDATE ai_time_accounts SET expires_at=now()-interval '1 hour',balance_units=120")
	check(k, user, "", 455)
	if remaining, err := balanceForFunding(w, user, aiUsageFunding{AccountID: "pkg"}); err != nil || remaining != 0 {
		t.Fatal("已过期的在途账期不能使用")
	}
	run("UPDATE user_ai_configs SET enabled=false WHERE api_key_encrypted=$1", k)
	check(k, "", "", 0)
	replacement, _ := generateBuiltinAIKey()
	run("UPDATE user_ai_configs SET enabled=true,api_key_encrypted=$1 WHERE api_key_encrypted=$2", replacement, k)
	client.Set(ctx, name, first, time.Minute)
	check(k, "", "", 0)
	check(replacement, user, "", 455)
	run(`UPDATE system_configs SET config_value='{"builtin_ai":{"upstream_api_key":"changed"}}' WHERE config_key='system.app_config'`)
	_, _, _, cfg, err := w.cachedChatAccount(ctx, replacement)
	if err != nil || cfg.UpstreamAPIKey != "changed" {
		t.Fatal("模型配置未同步")
	}
	_ = w.accountCache.client.Close()
	run("UPDATE users SET ai_balance_units=21 WHERE email=$1", user)
	got, _, units, _, err := w.cachedChatAccount(ctx, replacement)
	if err != nil || got != user || units != 21 {
		t.Fatal("缓存不可用时未回源")
	}
}
