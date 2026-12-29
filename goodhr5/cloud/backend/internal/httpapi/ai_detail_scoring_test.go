// 本文件用模拟时钟和内存上游验证评分 JSON 格式与详情评分提前切换，不会请求外部模型或产生费用。
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestDetailScoringProtocol 验证新程序的请求标记与旧程序的文字、图片评分格式不会误判初筛、自动回复。
func TestDetailScoringProtocol(t *testing.T) {
	h := http.Header{}
	h.Set(aiClientRequestIDHeader, "airq_test")
	h.Set(aiAnalysisGroupIDHeader, "aigr_test")
	const prompt = "岗位要求：\n测试\n\n候选人信息：\n候选人：测试\n"
	detail := prompt + "摘要：示例\n详情：测试"
	for _, tc := range []struct {
		body any
		kind string
	}{
		{detail, "detail"}, {[]map[string]string{{"type": "text", "text": detail}, {"type": "image_url"}}, "detail"},
		{prompt + "候选人基础信息：正文\n摘要：示例\n详情：示例", "preview"}, {"根据消息生成回复", ""},
	} {
		raw, _ := json.Marshal(map[string]any{"messages": []map[string]any{{"role": "system", "content": "岗位要求中的硬性条件权重最高，保留该项大部分分值"}, {"role": "user", "content": tc.body}}})
		if candidateScoringKind(h, raw) != tc.kind || candidateScoringKind(nil, raw) != "" {
			t.Error("旧版请求类型识别错误")
		}
	}
	for _, tag := range []string{"detail", "preview", "reply", ""} {
		h.Set("X-GoodHR-Scoring", tag)
		want := tag
		if tag == "reply" {
			want = ""
		}
		if candidateScoringKind(h, nil) != want {
			t.Errorf("标记 %s 错误", tag)
		}
	}
}

// TestDetailScoringBudget 按真实时间比例推进虚拟时钟，只有同时满足详情、有备用、主请求三项才在90秒切换。
func TestDetailScoringBudget(t *testing.T) {
	for _, tc := range []struct {
		name              string
		detail, backup    bool
		primary, fallback time.Duration
		calls             int
	}{
		{"detail", true, true, 180 * time.Second, 105 * time.Second, 2}, {"other", false, true, 100 * time.Second, 0, 1},
		{"no_backup", true, false, 120 * time.Second, 0, 1}, {"fast", true, true, time.Second, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var calls int
				var events []serverAIAttemptEvent
				client := &http.Client{Timeout: aiRequestTimeout, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					wait := tc.primary
					if calls > 1 {
						if r.URL.Host != "fallback.example.com" {
							t.Fatal("未切换备用")
						}
						wait = tc.fallback
					}
					select {
					case <-r.Context().Done():
						// 真实 HTTP 层可能返回 WithTimeoutCause 的自定义原因。
						return nil, context.Cause(r.Context())
					case <-time.After(wait):
						return aiAttemptResponseForTest(200, `{"score":80}`), nil
					}
				})}
				wallet := &AIWalletService{}
				o := serverAIRequestOptions{Scoring: "preview", Route: primaryTestRoute(wallet), Observe: func(e serverAIAttemptEvent) {
					if e.Event == "end" {
						events = append(events, e)
					}
				}}
				if tc.detail {
					o.Scoring = "detail"
				}
				if tc.backup {
					o.Fallback = &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "test", Model: "test"}
				}
				resp, err := doServerAIRequest(client, aiAttemptRequestForTest(t, context.Background()), o)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				want := tc.primary
				if tc.calls == 2 {
					want = 90*time.Second + tc.fallback
				}
				if calls != tc.calls || len(events) != tc.calls || time.Since(start) != want || client.Timeout != 180*time.Second {
					t.Fatalf("耗时=%v 请求=%d", time.Since(start), calls)
				}
				if calls == 2 && (events[0].ElapsedMS != 90000 || events[0].Reason != "timeout" || !events[0].WillRetry) {
					t.Fatalf("首轮时限记录异常 %+v", events[0])
				}
				if _, ok := wallet.primaryCooldown.reserve("primary-model", time.Now()); !ok {
					t.Fatal("详情限时不应影响其他业务")
				}
			})
		})
	}
}

// TestScoringFormatAndCooldown 核对首轮、详情与备用正文，单次非 JSON 不让下一账号跳过主站。
func TestScoringFormatAndCooldown(t *testing.T) {
	const model = "deepseek-v4.1-flash-1017"
	logger := testAIRetryLog(t, 4)
	calls := 0
	service, wallet := embeddingFixture(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		var body struct {
			Model  string `json:"model"`
			Format *struct {
				Type string `json:"type"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if calls == 2 {
			if req.URL.Host != "fallback.example.com" || body.Model != "backup" || body.Format != nil {
				t.Fatal("备用请求带入了主站专用格式或模型")
			}
		} else if req.URL.Host != "upstream.example.com" || body.Model != model || body.Format == nil || body.Format.Type != "json_object" {
			t.Fatalf("第 %d 次未按评分约定请求主模型", calls)
		}
		if calls == 1 {
			return aiAttemptResponseForTest(200, "## 分析结果"), nil
		}
		return aiAttemptResponseForTest(200, `{"score":80,"reason":"匹配"}`), nil
	}))
	cfg := builtinAIPolicyConfigForTest()
	cfg.Models = cfg.Models[:1]
	cfg.Models[0].ID = model
	cfg.Fallback = &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup", Model: "backup"}
	saveBuiltinAIConfigForTest(t, service.systemConfigs, cfg)
	wallet.BindAIKey("second-user-key", "second@example.com")
	if _, err := wallet.AdjustBalance(AIWalletRecord{UserEmail: "second@example.com", ChangeUnits: 100000, Category: "signup_bonus"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ key, kind, attempts string }{{"embedding-user-key", "preview", "2"}, {"second-user-key", "detail", "1"}} {
		req := httptest.NewRequest(http.MethodPost, "/api/ai-compatible/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"system","content":"只返回JSON"}]}`))
		req.Header.Set("Authorization", "Bearer "+item.key)
		req.Header.Set("X-GoodHR-Scoring", item.kind)
		resp := httptest.NewRecorder()
		service.CompatibleChat(resp, req)
		if resp.Code != 200 || resp.Header().Get("X-GoodHR-AI-Attempts") != item.attempts || !strings.Contains(resp.Body.String(), "score") {
			t.Fatalf("评分异常 %d %s", resp.Code, resp.Body.String())
		}
	}
	if calls != 3 || len(logger.queue) != 1 || <-logger.queue != (aiRetryKey{"model_json_invalid", 200, "primary", "fallback"}) {
		t.Fatal("正文错误的重试路由或日志不正确")
	}
}

// TestScoringFormatBoundaries 确认其他输出合同不变，上游拒绝新字段时原请求仍可成功。
func TestScoringFormatBoundaries(t *testing.T) {
	const model = "deepseek-v4.1-flash-1017"
	for _, tc := range []struct{ name, kind, id, prompt, extra, want string }{
		{"ordinary", "", model, "JSON", "", ""},
		{"lines", "preview", model, "每行 JSON", "", ""},
		{"plain", "preview", model, "只输出文字", "", ""},
		{"other", "detail", "other", "JSON", "", ""},
		{"tools", "detail", model, "JSON", `,"tools":[]`, ""},
		{"specified", "detail", model, "JSON", `,"response_format":{"type":"json_schema"}`, "json_schema"},
		{"reject", "detail", model, "JSON", "", "json_object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				var body struct {
					Format struct {
						Type string `json:"type"`
					} `json:"response_format"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				want := tc.want
				if calls > 1 {
					want = ""
				}
				if body.Format.Type != want {
					t.Fatalf("格式错误 %q", body.Format.Type)
				}
				if tc.name == "reject" && calls == 1 {
					return aiAttemptResponseForTest(422, "unsupported response_format"), nil
				}
				return aiAttemptResponseForTest(200, `{"score":80}`), nil
			})}
			wallet := &AIWalletService{}
			route := wallet.newChatRoute(builtinAIConfig{Models: []builtinAIModel{{ID: tc.id}}}, tc.id, "", "")
			req, err := http.NewRequest(http.MethodPost, "https://primary.example.com/v1/chat/completions", strings.NewReader(`{"model":"`+tc.id+`","messages":[{"role":"system","content":"`+tc.prompt+`"}]`+tc.extra+`}`))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := doServerAIRequest(client, req, serverAIRequestOptions{Scoring: tc.kind, Route: route})
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			wantCalls := 1
			if tc.name == "reject" {
				wantCalls = 2
			}
			if resp.StatusCode != 200 || calls != wantCalls {
				t.Fatalf("状态=%d 次数=%d", resp.StatusCode, calls)
			}
		})
	}
}
