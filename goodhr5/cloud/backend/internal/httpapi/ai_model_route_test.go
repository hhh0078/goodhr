// Package httpapi 本文件用内存配置、钱包和模拟上游验证模型隔离、失效切换及个人设置回写。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const routeTestEmail = "embedding@example.com"

// routeTestConfig 提供两个不同单价的主站模型和一个独立备用站。
func routeTestConfig() builtinAIConfig {
	cfg := builtinAIPolicyConfigForTest()
	cfg.Fallback = &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup-key", Model: "backup"}
	return cfg
}

// routeTestReply 构造具有真实 HTTP 状态和独立错误对象的响应。
func routeTestReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

// routeTestModel 检查改变模型后主备地址、请求体与凭据仍一致。
func routeTestModel(t *testing.T, req *http.Request) string {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	if err != nil || int64(len(raw)) != req.ContentLength {
		t.Fatal("重写请求后正文或长度错误")
	}
	model := aiModelFromBody(raw, "")
	host, key := "upstream.example.com", "upstream-secret"
	if model == "backup" {
		host, key = "fallback.example.com", "backup-key"
	}
	if req.URL.Host != host || req.Header.Get("Authorization") != "Bearer "+key || model == "" {
		t.Fatal("模型、地址或认证不匹配")
	}
	return model
}

// routeTestChat 通过兼容接口发送一次合成请求，核对实际尝试次数。
func routeTestChat(t *testing.T, service *AIWalletService, model string, attempts int) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"model": model, "messages": []AIMsg{{Role: "system", Content: "只返回JSON"}}})
	req := httptest.NewRequest(http.MethodPost, "/api/ai-compatible/v1/chat/completions", strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer embedding-user-key")
	rec := httptest.NewRecorder()
	service.CompatibleChat(rec, req)
	if rec.Code != 200 || rec.Header().Get("X-GoodHR-AI-Attempts") != strconv.Itoa(attempts) {
		t.Fatalf("模型 %s 返回 %d，尝试 %s 次，期望 %d 次", model, rec.Code, rec.Header().Get("X-GoodHR-AI-Attempts"), attempts)
	}
}

// TestModelCooldownIsolation 验证同一模型冷却、探测期间另一模型仍可正常请求主站，限流不改个人设置。
func TestModelCooldownIsolation(t *testing.T) {
	var calls []string
	s, _ := embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		id := routeTestModel(t, req)
		calls = append(calls, id)
		if id == "first-model" {
			return routeTestReply(429, `{"error":{"message":"too many requests"}}`), nil
		}
		return aiAttemptResponseForTest(200, `{"score":80}`), nil
	}))
	saveBuiltinAIConfigForTest(t, s.systemConfigs, routeTestConfig())
	routeTestChat(t, s, "first-model", 2)
	routeTestChat(t, s, "second-model", 1)
	routeTestChat(t, s, "first-model", 1)
	probe, ok := s.primaryCooldown.reserve("first-model", time.Now().Add(time.Minute))
	if !ok {
		t.Fatal("到期后未放行首模型探测")
	}
	routeTestChat(t, s, "second-model", 1)
	routeTestChat(t, s, "first-model", 1)
	s.primaryCooldown.finish(probe, time.Now(), true, false)
	if !slices.Equal(calls, []string{"first-model", "second-model", "second-model", "second-model", "second-model", "second-model"}) {
		t.Fatalf("不同模型相互影响 %v", calls)
	}
	if saved, _ := s.aiConfigs.UserConfig(routeTestEmail); saved.Model != "first-model" {
		t.Fatal("临时错误覆盖了用户选择")
	}
}

// TestModelRepairAndBilling 验证失效 ID 的重选顺序、故障跳过、主站实际价格和回写时间。
func TestModelRepairAndBilling(t *testing.T) {
	for _, tc := range []struct {
		name, requested string
		cold, disabled  bool
		failure         int
		want            []string
	}{
		{"removed", "qwen3.8-flash", false, false, 0, []string{"first-model"}},
		{"removed_cold_first", "qwen3.8-flash", true, false, 0, []string{"second-model"}},
		{"removed_first_failed", "qwen3.8-flash", false, false, 503, []string{"first-model", "second-model"}},
		{"rejected", "second-model", false, false, 404, []string{"second-model", "first-model"}},
		{"first_id_invalid", "first-model", false, false, 400, []string{"first-model", "second-model"}},
		{"error_envelope", "first-model", false, false, 200, []string{"first-model", "second-model"}},
		{"no_backup", "second-model", false, true, 404, []string{"second-model", "first-model"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			var store AIConfigStore
			s, w := embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				id := routeTestModel(t, req)
				calls = append(calls, id)
				if before, err := store.UserConfig(routeTestEmail); err != nil || before.Model != tc.requested {
					t.Fatal("主站成功前提前修改用户设置")
				}
				if len(calls) == 1 && tc.failure != 0 {
					if tc.failure == 503 {
						return routeTestReply(503, `{"error":{"message":"busy"}}`), nil
					}
					return routeTestReply(tc.failure, `{"error":{"code":"model_not_found"}}`), nil
				}
				return routeTestReply(200, `{"choices":[{"message":{"content":"{}"}}],"usage":{"prompt_tokens":1000000,"completion_tokens":1000000}}`), nil
			}))
			cfg := routeTestConfig()
			cfg.Fallback.Enabled = !tc.disabled
			saveBuiltinAIConfigForTest(t, s.systemConfigs, cfg)
			store = s.aiConfigs
			before, _ := store.UserConfig(routeTestEmail)
			before.Model = tc.requested
			before.PromptTemplate = "保留用户参数"
			if _, err := store.SaveUserConfig(routeTestEmail, before); err != nil {
				t.Fatal(err)
			}
			s.aiConfigs = newModelRestrictedAIConfigStore(store, s.systemConfigs)
			if tc.cold {
				ticket, _ := s.primaryCooldown.reserve("first-model", time.Now())
				s.primaryCooldown.finish(ticket, time.Now(), false, false)
			}
			routeTestChat(t, s, tc.requested, len(tc.want))
			last := tc.want[len(tc.want)-1]
			after, err := store.UserConfig(routeTestEmail)
			if !slices.Equal(calls, tc.want) || err != nil || after.Model != last || after.PromptTemplate != before.PromptTemplate || after.APIKey != before.APIKey {
				t.Fatalf("请求顺序 %v，保存的模型为 %s", calls, after.Model)
			}
			target, _ := cfg.modelByID(last)
			if used := testUsageTotals(t, w, last); used.Count != 1 || used.Units != aiUsageCostUnits(target, 1000000, 1000000) {
				t.Fatal("费用未按替代模型的单价计算", used)
			}
		})
	}
}

// TestModelRepairGuards 保证并发修改、外部账号、有效新选择和只有备用成功时不自动写入。
func TestModelRepairGuards(t *testing.T) {
	for _, kind := range []string{"manual", "external", "already_changed", "only_backup", "config_changed"} {
		t.Run(kind, func(t *testing.T) {
			var s *AIWalletService
			cfg := routeTestConfig()
			var calls []string
			var wallet *MemoryAIWalletStore
			s, wallet = embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				id := routeTestModel(t, req)
				calls = append(calls, id)
				switch kind {
				case "manual":
					config, _ := s.aiConfigs.UserConfig(routeTestEmail)
					config.Model = "second-model"
					if _, err := s.aiConfigs.SaveUserConfig(routeTestEmail, config); err != nil {
						t.Fatal(err)
					}
				case "only_backup":
					if id != "backup" {
						return routeTestReply(404, `{"error":{"code":"model_not_found"}}`), nil
					}
				case "config_changed":
					cfg.Models = cfg.Models[1:]
					saveBuiltinAIConfigForTest(t, s.systemConfigs, cfg)
				}
				return aiAttemptResponseForTest(200, `{"score":90}`), nil
			}))
			saveBuiltinAIConfigForTest(t, s.systemConfigs, cfg)
			user, _ := s.aiConfigs.UserConfig(routeTestEmail)
			user.Model = "removed"
			if kind == "external" {
				user.BaseURL = "https://external.example.com/v1"
			}
			if kind == "already_changed" {
				user.Model = "second-model"
			}
			if _, err := s.aiConfigs.SaveUserConfig(routeTestEmail, user); err != nil {
				t.Fatal(err)
			}
			if kind == "only_backup" {
				routeTestChat(t, s, "removed", 3)
				if testUsageTotals(t, wallet, "first-model").Count != 1 {
					t.Fatal("备用消费改变了原来的计费模型")
				}
				if !slices.Equal(calls, []string{"first-model", "second-model", "backup"}) {
					t.Fatal(calls)
				}
			} else {
				routeTestChat(t, s, "removed", 1)
			}
			if kind == "manual" {
				user.Model = "second-model"
			}
			if saved, _ := s.aiConfigs.UserConfig(routeTestEmail); saved.Model != user.Model || saved.BaseURL != user.BaseURL {
				t.Fatalf("用户设置被覆盖 %s", saved.Model)
			}
		})
	}
}

// TestInvalidUpstreamModel 校验模型失效证据，普通 HTTP 404、权限不足、参数错误及正文回显均不改设置。
func TestInvalidUpstreamModel(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, `{"error":{"type":"InvalidModelId"}}`, true},
		{404, `{"error":{"message":"The model 'qwen3.81-flash' does not exist or you do not have access to it."}}`, true},
		{422, `{"message":"模型 qwen3.81-flash 不存在"}`, true},
		{503, `{"error":{"code":"model_not_found"}}`, true},
		{200, `{"error":{"code":"invalid_model"}}`, true},
		{200, `data: {"error":{"code":"model_not_found"}}`, true},
		{200, "data: [DONE]\n\n" + `data: {"error":{"code":"model_not_found"}}`, false},
		{200, `{"choices":[{"message":{"content":"model not found"}}]}`, false},
		{200, `{"message":"model not found"}`, false},
		{400, `{"error":{"message":"Invalid model parameters"}}`, false},
		{400, `{"error":{"message":"The model requires a file that does not exist"}}`, false},
		{404, `{"message":"Not Found"}`, false},
		{401, `{"error":{"code":"invalid_model"}}`, false},
		{403, `{"error":{"message":"model not found"}}`, false},
		{429, `{"error":{"code":"model_not_found"}}`, false},
		{503, `{"error":{"message":"model temporarily unavailable"}}`, false},
	} {
		if got := invalidUpstreamModel(tc.status, []byte(tc.body), "qwen3.81-flash"); got != tc.want {
			t.Errorf("%d %s 识别结果为 %v", tc.status, tc.body, got)
		}
	}
}

// TestModelRepairAssistant 验证助手流式对话和推荐 JSON 共用失效模型记录，且各自保留原协议。
func TestModelRepairAssistant(t *testing.T) {
	var calls []string
	s, w := embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		id := routeTestModel(t, req)
		calls = append(calls, id)
		if id == "first-model" {
			return routeTestReply(404, `{"error":{"code":"model_not_found"}}`), nil
		}
		if len(calls) == 2 {
			response := routeTestReply(200, serverAIEnvelope(`{"type":"done"}`, true))
			response.Header.Set("Content-Type", "text/event-stream")
			return response, nil
		}
		return aiAttemptResponseForTest(200, `{"value":"ok"}`), nil
	}))
	saveBuiltinAIConfigForTest(t, s.systemConfigs, routeTestConfig())
	scope := CandidateLibraryScope{UserEmail: routeTestEmail}
	assistant := &AssistantService{wallet: s}
	seen := false
	err := assistant.callModel(t.Context(), scope, []AIMsg{{Role: "system", Content: "每行一个 JSON"}}, func(event assistantModelEvent) error { seen = event.Type == "done"; return nil })
	if err != nil || !seen {
		t.Fatalf("助手没有收到完整事件 %v", err)
	}
	cfg, _ := s.aiConfigs.UserConfig(routeTestEmail)
	if cfg.Model != "second-model" {
		t.Fatal("助手未回写新模型")
	}
	cfg.Model = "first-model"
	if _, err := s.aiConfigs.SaveUserConfig(routeTestEmail, cfg); err != nil {
		t.Fatal(err)
	}
	budget := &recommendationBudget{}
	var result struct {
		Value string `json:"value"`
	}
	err = assistant.recommendationJSON(t.Context(), scope, budget, "只返回value", map[string]string{"example": "test"}, &result, nil)
	if err != nil || result.Value != "ok" || budget.Calls != 1 || !slices.Equal(calls, []string{"first-model", "second-model", "second-model"}) {
		t.Fatalf("推荐路径 %v，调用 %d 次，错误 %v", calls, budget.Calls, err)
	}
	if saved, _ := s.aiConfigs.UserConfig(routeTestEmail); saved.Model != "second-model" || testUsageTotals(t, w, "second-model").Count != 2 {
		t.Fatal("助手和推荐的模型设置或消费不符")
	}
}

// TestModelRepairDuringLogin 验证读取旧设置绕过冷却项，全部不可用时保留旧值，不误占探测机会。
func TestModelRepairDuringLogin(t *testing.T) {
	s, _, _, scope := assistantFixture(t)
	w := s.aiWallet
	raw := w.chatConfigStore()
	user, err := raw.UserConfig(scope.UserEmail)
	if err != nil {
		t.Fatal(err)
	}
	user.Model = "removed"
	if _, err := raw.SaveUserConfig(scope.UserEmail, user); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ticket, _ := w.primaryCooldown.reserve("first-model", now)
	w.primaryCooldown.finish(ticket, now, false, false)
	config, err := w.aiConfigs.UserConfig(scope.UserEmail)
	if err != nil || config.Model != "second-model" {
		t.Fatal("旧设置没有跳过冷却项", err)
	}
	if saved, _ := raw.UserConfig(scope.UserEmail); saved.Model != config.Model {
		t.Fatal("修复结果未保存")
	}
	second, _ := w.primaryCooldown.reserve("second-model", now)
	w.primaryCooldown.finish(second, now, false, false)
	if _, err := raw.SaveUserConfig(scope.UserEmail, user); err != nil {
		t.Fatal(err)
	}
	if got, err := w.aiConfigs.UserConfig(scope.UserEmail); err != nil || got.Model != "removed" {
		t.Fatal("没有可用主模型时仍改写设置")
	}
	if _, ok := w.primaryCooldown.reserve("first-model", now.Add(time.Minute)); !ok {
		t.Fatal("读取设置占用了主站探测机会")
	}
}

// TestPrimaryListBeforeSingleFallback 用四个主模型模拟中途成功、全部失败、冷却及替代项失效，验证用户选择和日志不串位。
func TestPrimaryListBeforeSingleFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		success string
		cold    bool
		want    []string
	}{
		{"second_ready", "first-model", false, []string{"third", "first-model"}},
		{"last_ready", "fourth", false, []string{"third", "first-model", "second-model", "fourth"}},
		{"backup_once", "backup", false, []string{"third", "first-model", "second-model", "fourth", "backup"}},
		{"backup_failed", "", false, []string{"third", "first-model", "second-model", "fourth", "backup"}},
		{"skip_cold", "backup", true, []string{"first-model", "fourth", "backup"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := testAIRetryLog(t, 8)
			var calls []string
			service, _ := embeddingFixture(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				id := routeTestModel(t, r)
				calls = append(calls, id)
				if id == tc.success {
					return aiAttemptResponseForTest(200, `{"score":80}`), nil
				}
				switch id {
				case "first-model":
					return routeTestReply(404, `{"error":{"code":"model_not_found"}}`), nil
				case "second-model":
					return routeTestReply(429, `{"error":{"message":"busy"}}`), nil
				case "fourth":
					return routeTestReply(503, `{"error":{"message":"busy"}}`), nil
				default:
					return aiAttemptResponseForTest(200, "## 无效正文"), nil
				}
			}))
			cfg := routeTestConfig()
			for _, id := range []string{"third", "fourth", "third"} {
				item := cfg.Models[0]
				item.ID = id
				cfg.Models = append(cfg.Models, item)
			}
			saveBuiltinAIConfigForTest(t, service.systemConfigs, cfg)
			before, _ := service.aiConfigs.UserConfig(routeTestEmail)
			before.Model = "third"
			if _, err := service.aiConfigs.SaveUserConfig(routeTestEmail, before); err != nil {
				t.Fatal(err)
			}
			if tc.cold {
				for _, id := range []string{"third", "second-model"} {
					ticket, _ := service.primaryCooldown.reserve(id, time.Now())
					service.primaryCooldown.finish(ticket, time.Now(), false, false)
				}
			}
			req := httptest.NewRequest(http.MethodPost, "/api/ai-compatible/v1/chat/completions", strings.NewReader(`{"model":"third","messages":[{"role":"system","content":"只返回JSON"}]}`))
			req.Header.Set("Authorization", "Bearer embedding-user-key")
			req.Header.Set(aiDiagnosticHeader, "1")
			rec := httptest.NewRecorder()
			service.CompatibleChat(rec, req)
			if !slices.Equal(calls, tc.want) || rec.Header().Get("X-GoodHR-AI-Attempts") != strconv.Itoa(len(tc.want)) {
				t.Fatalf("尝试顺序或次数错误 %v", calls)
			}
			if tc.success == "" {
				var failure struct {
					Count    int                    `json:"attempt_count"`
					Attempts []serverAIAttemptEvent `json:"attempts"`
				}
				if rec.Code != http.StatusFailedDependency || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Count != 5 || len(failure.Attempts) != 5 || failure.Attempts[4].WillRetry || failure.Attempts[4].Provider != "fallback" {
					t.Fatalf("最终失败回执有误 %s", rec.Body.String())
				}
			} else if rec.Code != 200 {
				t.Fatalf("成功结果未交付 %d", rec.Code)
			}
			var details []serverAIAttemptEvent
			if json.Unmarshal([]byte(rec.Header().Get(aiAttemptDetailsHeader)), &details) != nil || len(details) != min(4, len(calls)) || details[0].MaxAttempts > 4 {
				t.Fatal("旧客户端无法读取诊断")
			}
			if after, _ := service.aiConfigs.UserConfig(routeTestEmail); after.Model != "third" {
				t.Fatalf("临时轮换覆盖用户选择 %s", after.Model)
			}
			if len(logger.queue) != len(calls)-1 {
				t.Fatalf("重试次数错误 %d", len(logger.queue))
			}
			for _, id := range calls[1:] {
				wantTo := "primary"
				if id == "backup" {
					wantTo = "fallback"
				}
				if key := <-logger.queue; key.from != "primary" || key.to != wantTo {
					t.Fatalf("重试来源错误 %+v", key)
				}
			}
		})
	}
}
