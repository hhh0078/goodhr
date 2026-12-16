// 本文件验证 AI 密钥核验的重试边界、取消行为及错误提示，不访问外部服务。
package httpapi

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// keyFailureWallet 按顺序模拟只读查询故障，其他钱包操作保持真实的内存实现。
type keyFailureWallet struct {
	AIWalletStore
	failures []error
	calls    int
}

// UserEmailByAIKey 返回指定次数的查询错误，错误用尽后执行真实的内存校验。
func (w *keyFailureWallet) UserEmailByAIKey(ctx context.Context, key string) (string, error) {
	w.calls++
	if w.calls <= len(w.failures) {
		return "", w.failures[w.calls-1]
	}
	return w.AIWalletStore.UserEmailByAIKey(ctx, key)
}

// TestAIKeyLookupErrors 验证只有缺失或无效密钥返回 401，数据库故障不暴露内部信息、不触发付费请求。
func TestAIKeyLookupErrors(t *testing.T) {
	const valid = "embedding-user-key"
	timeout := context.DeadlineExceeded
	dbErr := errors.New("sensitive database details")
	for _, tc := range []struct {
		name, key       string
		failures        []error
		status, queries int
	}{
		{"missing", "", nil, 401, 0},
		{"invalid", "invalid-key", nil, 401, 1},
		{"invalid_after_timeout", "invalid-key", []error{timeout}, 401, 2},
		{"database_error", valid, []error{dbErr}, 503, 1},
		{"exhausted", valid, []error{timeout, timeout, timeout}, 503, 3},
		{"cancelled", valid, nil, 503, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, memory := embeddingFixture(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("核验失败或请求格式错误时禁止调用模型")
				return nil, nil
			}))
			wallet := &keyFailureWallet{AIWalletStore: memory, failures: tc.failures}
			service.wallet = wallet
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"first-model"}`))
			if tc.key != "" {
				req.Header.Set("Authorization", "Bearer "+tc.key)
			}
			if tc.name == "cancelled" {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			resp := httptest.NewRecorder()
			service.CompatibleChat(resp, req)
			if resp.Code != tc.status || wallet.calls != tc.queries {
				t.Fatalf("状态=%d 查询=%d", resp.Code, wallet.calls)
			}
			text := resp.Body.String()
			if strings.Contains(text, dbErr.Error()) || strings.Contains(text, valid) || (tc.status == 503 && !strings.Contains(text, errAIKeyLookupUnavailable.Error())) {
				t.Fatal("核验失败提示不准确或暴露内部信息")
			}
			balance, err := memory.BalanceUnits("embedding@example.com")
			if err != nil || balance != 100000 {
				t.Fatal("核验阶段不应扣费")
			}
		})
	}
}

// TestAIKeyLookupThirdAttempt 核验前两次连接异常后允许第三次成功，不额外查找账号。
func TestAIKeyLookupThirdAttempt(t *testing.T) {
	memory := NewMemoryAIWalletStore()
	memory.BindAIKey("test-key", "user@example.com")
	w := &keyFailureWallet{AIWalletStore: memory, failures: []error{driver.ErrBadConn, context.DeadlineExceeded}}
	email, err := lookupAIKey(t.Context(), w, "test-key")
	if err != nil || email != "user@example.com" || w.calls != 3 {
		t.Fatalf("查询=%d err=%v", w.calls, err)
	}
}

// TestAIKeyLookupSharedFailures 防止向量和助手把账号查询失败当作配置错误或再次触发整轮模型重试。
func TestAIKeyLookupSharedFailures(t *testing.T) {
	service, memory := embeddingFixture(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("核验失败时禁止访问上游")
		return nil, nil
	}))
	dbErr := errors.New("database unavailable")
	service.wallet = &keyFailureWallet{AIWalletStore: memory, failures: []error{dbErr, dbErr, dbErr}}
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"input":"test"}`))
	req.Header.Set("Authorization", "Bearer embedding-user-key")
	resp := httptest.NewRecorder()
	service.Embeddings(resp, req)
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("向量接口状态=%d", resp.Code)
	}
	_, err := service.EmbedForUser(t.Context(), "embedding@example.com", []string{"test"})
	if embeddingErrorStatus(err) != http.StatusServiceUnavailable {
		t.Fatalf("后台向量错误=%v", err)
	}
	assistant := &AssistantService{wallet: service}
	_, err = assistant.builtinForScope(t.Context(), CandidateLibraryScope{UserEmail: "embedding@example.com"})
	var fatal assistantFatalError
	if !errors.As(err, &fatal) || !errors.Is(err, errAssistantKeyLookup) {
		t.Fatalf("助手错误=%v", err)
	}
}
