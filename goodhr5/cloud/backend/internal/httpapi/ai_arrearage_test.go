// Package httpapi 本文件用模拟上游验证主用与备用渠道的欠费重试、回执和四次请求上限。
package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestUpstreamAIArrearage 以供应商结构化错误为准，普通参数错误、提示文字和用户余额不足不触发重发。
func TestUpstreamAIArrearage(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, `{"error":{"code":"Arrearage","type":"Arrearage"}}`, true},
		{403, `{"error":{"type":"arrearage"}}`, true},
		{400, `{"code":"Arrearage"}`, true},
		{400, `{"error":"Access denied","code":" Arrearage "}`, true},
		{400, `{"code":400,"error":{"type":"Arrearage"}}`, true},
		{400, `{"error":{"message":"Arrearage","code":"invalid_request"}}`, false},
		{402, `{"error":{"code":"balance_insufficient"}}`, false},
		{400, `{"choices":[{"message":{"content":"Arrearage"}}]}`, false},
		{400, `{"error":{"code":"Arrearage"}`, false},
		{200, `{"code":"Arrearage"}`, false},
	} {
		if upstreamAIArrearage(tc.status, []byte(tc.body)) != tc.want {
			t.Errorf("错误码识别不符合预期：%d %s", tc.status, tc.body)
		}
	}
}

// TestServerAIArrearageRetry 验证主站模型逐一尝试、备用欠费后停止并保留末次失败记录。
func TestServerAIArrearageRetry(t *testing.T) {
	for _, recoverAt := range []int{3, 0} {
		var calls int
		var ended []serverAIAttemptEvent
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == recoverAt {
				return aiAttemptResponseForTest(200, `{"score":80}`), nil
			}
			resp := aiAttemptResponseForTest(400, "")
			resp.Body = io.NopCloser(strings.NewReader(`{"error":{"message":"Access denied","code":"Arrearage","type":"Arrearage"}}`))
			return resp, nil
		})}
		opts := serverAIRequestOptions{
			Route:    (&AIWalletService{}).newChatRoute(routeTestConfig(), "first-model", "", ""),
			Fallback: &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup-secret", Model: "backup-model"},
			Observe: func(event serverAIAttemptEvent) {
				if event.Event == "end" {
					ended = append(ended, event)
				}
			},
		}
		resp, err := doServerAIRequest(client, aiAttemptRequestForTest(t, context.Background()), opts)
		if resp != nil {
			resp.Body.Close()
		}
		if recoverAt != 0 {
			if err != nil || resp == nil || resp.StatusCode != 200 || calls != recoverAt || resp.Header.Get("X-GoodHR-Upstream-Attempts") != "3" {
				t.Fatalf("重试未恢复：calls=%d err=%v", calls, err)
			}
		} else {
			var failure *serverAIRequestError
			if !errors.As(err, &failure) || failure.Attempts != 3 || failure.Status != 400 || calls != 3 {
				t.Fatalf("持续欠费时应只调用一次备用：calls=%d err=%v", calls, err)
			}
		}
		if len(ended) != calls || ended[0].Provider != "primary" || ended[1].Provider != "primary" || ended[2].Provider != "fallback" {
			t.Fatal("主备调用记录不完整")
		}
		for i, event := range ended {
			if event.ServerAttempt != i+1 || event.WillRetry != (i+1 < calls) || (i+1 != recoverAt && event.ErrorCode != "Arrearage") {
				t.Fatalf("第 %d 次的错误码或是否重试不正确", i+1)
			}
		}
	}
}
