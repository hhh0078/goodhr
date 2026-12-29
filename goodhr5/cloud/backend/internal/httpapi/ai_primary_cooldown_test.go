// Package httpapi 本文件验证主 AI 跨账号共享冷却、单路恢复探测和迟到结果处理，使用模拟上游。
package httpapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCompatibleChatSharesPrimaryCooldown 验证一个账号触发切换后，另一账号的首请求直接走备用。
func TestCompatibleChatSharesPrimaryCooldown(t *testing.T) {
	logger := testAIRetryLog(t, 4)
	var hosts []string
	service, wallet := embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		if req.URL.Host == "upstream.example.com" {
			return aiAttemptResponseForTest(http.StatusBadRequest, "{}"), nil
		}
		return aiAttemptResponseForTest(http.StatusOK, `{"score":80}`), nil
	}))
	cfg := builtinAIPolicyConfigForTest()
	cfg.Models = cfg.Models[:1]
	cfg.Fallback = &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup", Model: "backup"}
	saveBuiltinAIConfigForTest(t, service.systemConfigs, cfg)
	wallet.BindAIKey("second-user-key", "second@example.com")
	if _, err := wallet.AdjustBalance(AIWalletRecord{UserEmail: "second@example.com", ChangeUnits: 100000, Category: "signup_bonus"}); err != nil {
		t.Fatal(err)
	}
	for _, account := range []struct{ key, attempts string }{{"embedding-user-key", "2"}, {"second-user-key", "1"}} {
		req := httptest.NewRequest(http.MethodPost, "/api/ai-compatible/v1/chat/completions", strings.NewReader(`{"model":"first-model","messages":[{"role":"system","content":"只返回JSON"}]}`))
		req.Header.Set("Authorization", "Bearer "+account.key)
		resp := httptest.NewRecorder()
		service.CompatibleChat(resp, req)
		if resp.Code != http.StatusOK || resp.Header().Get("X-GoodHR-AI-Attempts") != account.attempts || !strings.Contains(resp.Body.String(), "score") {
			t.Fatalf("status=%d attempts=%s body=%s", resp.Code, resp.Header().Get("X-GoodHR-AI-Attempts"), resp.Body.String())
		}
	}
	if len(logger.queue) != 1 || <-logger.queue != (aiRetryKey{"http_status", 400, "primary", "fallback"}) {
		t.Fatal("冷却期间首次直接走备用不应额外计为重试")
	}
	if !slices.Equal(hosts, []string{"upstream.example.com", "fallback.example.com", "fallback.example.com"}) {
		t.Fatalf("请求路由不正确：%v", hosts)
	}
}

// TestAIPrimaryCooldownProbe 验证到期时只有一个并发请求探测，失败重开一分钟，成功恢复主路。
func TestAIPrimaryCooldownProbe(t *testing.T) {
	var cooldown aiPrimaryCooldown
	now := time.Now()
	first, ok := cooldown.reserve("first-model", now)
	if !ok {
		t.Fatal("初始请求未走主 AI")
	}
	cooldown.finish(first, now, false, false)
	expires := now.Add(time.Minute)
	cooldown.finish(first, expires.Add(-time.Second), false, false)
	if _, ok := cooldown.reserve("first-model", expires.Add(-time.Nanosecond)); ok {
		t.Fatal("一分钟内仍允许请求主 AI")
	}

	var probes atomic.Int32
	var probingRevision aiPrimaryTicket
	var requests sync.WaitGroup
	for range 12 {
		requests.Go(func() {
			if revision, ok := cooldown.reserve("first-model", expires); ok {
				probes.Add(1)
				probingRevision = revision
			}
		})
	}
	requests.Wait()
	if count := probes.Load(); count != 1 {
		t.Fatalf("实际放行了 %d 个探测请求", count)
	}
	cooldown.finish(first, expires, true, false)
	if _, ok := cooldown.reserve("first-model", expires); ok {
		t.Fatal("旧请求的成功解除了当前探测")
	}
	failedAt := expires.Add(5 * time.Second)
	cooldown.finish(probingRevision, failedAt, false, false)
	nextProbe := failedAt.Add(time.Minute)
	if _, ok := cooldown.reserve("first-model", nextProbe.Add(-time.Nanosecond)); ok {
		t.Fatal("探测失败后未重新冷却一分钟")
	}
	revision, ok := cooldown.reserve("first-model", nextProbe)
	if !ok {
		t.Fatal("第二次冷却到期后未允许探测")
	}
	cooldown.finish(revision, nextProbe, true, false)
	for range 2 {
		if _, ok := cooldown.reserve("first-model", nextProbe); !ok {
			t.Fatal("成功探测后仍未恢复主 AI")
		}
	}
}

// primaryTestRoute 为通用请求测试提供单一主模型，验证临时故障仍遵循原来的备用策略。
func primaryTestRoute(wallet *AIWalletService) *builtinChatRoute {
	return wallet.newChatRoute(builtinAIConfig{Models: []builtinAIModel{{ID: "primary-model"}}}, "primary-model", "", "")
}
