// 本文件在本机独立测试库重现有效密钥因连接耗尽或 SQL 阻塞而超时的情况，不访问付费服务。
package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// delayedKeyWallet 仅用真实 PostgreSQL 查询密钥，余额和流水使用隔离内存钱包。
type delayedKeyWallet struct {
	AIWalletStore
	pg      *PostgresAIWalletStore
	lookups int
}

// UserEmailByAIKey 记录查询次数以验证重试确实发生在扣费之前。
func (w *delayedKeyWallet) UserEmailByAIKey(ctx context.Context, key string) (string, error) {
	w.lookups++
	return w.pg.UserEmailByAIKey(ctx, key)
}

// TestAIKeyLookupPostgresRecovery 验证连接池等待和 SQL 执行分别超时后能恢复，并且只消费一次。
func TestAIKeyLookupPostgresRecovery(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	if _, err := db.Exec(`
		CREATE TABLE user_ai_configs(user_id UUID REFERENCES users(id), api_key_encrypted TEXT NOT NULL, enabled BOOLEAN NOT NULL);
		COMMENT ON TABLE user_ai_configs IS '密钥查询超时测试配置';
		COMMENT ON COLUMN user_ai_configs.user_id IS '测试用户';
		COMMENT ON COLUMN user_ai_configs.api_key_encrypted IS '测试密钥';
		COMMENT ON COLUMN user_ai_configs.enabled IS '是否启用';
		WITH u AS (INSERT INTO users(email) VALUES ('embedding@example.com') RETURNING id)
		INSERT INTO user_ai_configs SELECT id,'embedding-user-key',true FROM u;
	`); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"pool", "query"} {
		t.Run(phase, func(t *testing.T) {
			db.SetMaxOpenConns(2)
			tx, err := db.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if phase == "pool" {
				db.SetMaxOpenConns(1)
			} else if _, err = tx.Exec("LOCK TABLE user_ai_configs IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			calls := 0
			service, memory := embeddingFixture(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":181,"completion_tokens":4361}}`))}, nil
			}))
			wallet := &delayedKeyWallet{AIWalletStore: memory, pg: NewPostgresAIWalletStore(db)}
			service.wallet = wallet
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"first-model"}`))
			req.Header.Set("Authorization", "Bearer embedding-user-key")
			resp := httptest.NewRecorder()
			release := time.AfterFunc(3500*time.Millisecond, func() { _ = tx.Rollback() })
			defer release.Stop()
			service.CompatibleChat(resp, req)
			_, debits, err := memory.ListRecords("embedding@example.com", 10, 0, AIWalletRecordFilter{Category: "ai_usage"})
			if resp.Code != http.StatusOK || wallet.lookups != 2 || calls != 1 || debits != 1 || err != nil {
				t.Fatalf("HTTP=%d 查询=%d 上游=%d 扣费=%d err=%v", resp.Code, wallet.lookups, calls, debits, err)
			}
		})
	}
}
