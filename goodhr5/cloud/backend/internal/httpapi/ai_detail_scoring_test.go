// 本文件用模拟时钟和内存上游验证详情评分提前切换，不会请求外部模型或产生费用。
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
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
		ok   bool
	}{
		{detail, true}, {[]map[string]string{{"type": "text", "text": detail}, {"type": "image_url"}}, true},
		{prompt + "候选人基础信息：正文\n摘要：示例\n详情：示例", false}, {"根据消息生成回复", false},
	} {
		raw, _ := json.Marshal(map[string]any{"messages": []map[string]any{{"role": "system", "content": "岗位要求中的硬性条件权重最高，保留该项大部分分值"}, {"role": "user", "content": tc.body}}})
		if isDetailScoringRequest(h, raw) != tc.ok || isDetailScoringRequest(nil, raw) {
			t.Error("旧版请求类型识别错误")
		}
	}
	for _, tag := range []string{"detail", "preview", "reply", ""} {
		h.Set("X-GoodHR-Scoring", tag)
		if isDetailScoringRequest(h, nil) != (tag == "detail") {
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
				o := serverAIRequestOptions{CandidateDetail: tc.detail, Route: primaryTestRoute(wallet), Observe: func(e serverAIAttemptEvent) {
					if e.Event == "end" {
						events = append(events, e)
					}
				}}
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
