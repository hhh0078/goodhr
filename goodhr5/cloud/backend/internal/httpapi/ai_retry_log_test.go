// 本文件用模拟上游和独立测试库验证 AI 重试计数、主流程隔离及并发累加，不调用真实模型。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"testing"
)

// testAIRetryLog 为串行用例临时安装独立队列，退出后恢复进程日志。
func testAIRetryLog(t *testing.T, size int) *aiRetryLog {
	t.Helper()
	logger := &aiRetryLog{queue: make(chan aiRetryKey, size)}
	old := activeAIRetryLog.Swap(logger)
	t.Cleanup(func() { activeAIRetryLog.Store(old) })
	return logger
}

// TestAIRetryLogBeforeSend 验证记录在真正重试前入队，失败正文、上游错误原文和密钥不会进入统计。
func TestAIRetryLogBeforeSend(t *testing.T) {
	logger := testAIRetryLog(t, 4)
	fallback := &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup", Model: "backup"}
	for _, tc := range []struct {
		reason string
		status int
		body   string
	}{
		{"timeout", 0, ""},
		{"model_json_invalid", 200, serverAIEnvelope("不应入库的候选人内容", false)},
		{"response_json_invalid", 200, "{bad wire"},
		{"upstream_error", 200, `{"error":{"message":"private","code":"secret"}}`},
		{"http_status", 429, "{}"},
		{"upstream_arrearage", 403, `{"error":{"code":"Arrearage"}}`},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					if tc.status == 0 {
						return nil, context.DeadlineExceeded
					}
					return routeTestReply(tc.status, tc.body), nil
				}
				want := aiRetryKey{tc.reason, tc.status, "primary", "fallback"}
				if len(logger.queue) != 1 || <-logger.queue != want {
					t.Fatalf("备用发出前应有且仅有一条统计 %v", want)
				}
				return aiAttemptResponseForTest(200, "{}"), nil
			})}
			resp, err := doServerAIRequest(client, aiAttemptRequestForTest(t, t.Context()), serverAIRequestOptions{Fallback: fallback})
			if err != nil || calls != 2 || len(logger.queue) != 0 {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			resp.Body.Close()
		})
	}
}

// TestAIRetryLogStopsBeforeDispatch 验证退避期间取消、余额拦截及扣费失败均不会产生虚假重试。
func TestAIRetryLogStopsBeforeDispatch(t *testing.T) {
	logger := testAIRetryLog(t, 4)
	for _, stop := range []string{"cancel", "balance", "billing"} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return aiAttemptResponseForTest(503, "{}"), nil
		})}
		opts := serverAIRequestOptions{}
		switch stop {
		case "cancel":
			opts.Observe = func(e serverAIAttemptEvent) {
				if e.WillRetry {
					cancel()
				}
			}
		case "balance":
			opts.Fallback = &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup", Model: "backup"}
			opts.Before = func(attempt int) error {
				if attempt > 1 {
					return &serverAIRequestError{Reason: "balance_insufficient"}
				}
				return nil
			}
		case "billing":
			opts.Failed = func(int, *http.Response, []byte) error { return &serverAIRequestError{Reason: "billing_failed"} }
		}
		_, err := doServerAIRequest(client, aiAttemptRequestForTest(t, ctx), opts)
		cancel()
		if err == nil || calls != 1 || len(logger.queue) != 0 {
			t.Fatalf("%s: calls=%d err=%v queued=%d", stop, calls, err, len(logger.queue))
		}
	}
}

// TestAIRetryLogSlowWriter 验证写库卡住且队列已满时，正常的备用请求仍能先完成。
func TestAIRetryLogSlowWriter(t *testing.T) {
	logger := testAIRetryLog(t, 1)
	key := aiRetryKey{"timeout", 0, "primary", "fallback"}
	recordAIRetry(key)
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		logger.flush(t.Context(), func(ctx context.Context, _ string, _ ...any) (sql.Result, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}()
	<-started
	recordAIRetry(key)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "primary.example.com" {
			return nil, context.DeadlineExceeded
		}
		return aiAttemptResponseForTest(200, "{}"), nil
	})}
	opts := serverAIRequestOptions{Fallback: &BuiltinAIFallbackConfig{Enabled: true, BaseURL: "https://fallback.example.com", APIKey: "backup", Model: "backup"}}
	resp, err := doServerAIRequest(client, aiAttemptRequestForTest(t, t.Context()), opts)
	if err != nil || resp.StatusCode != 200 || logger.dropped.Load() != 1 {
		t.Fatalf("队列已满时备用请求未能独立完成：%v", err)
	}
	resp.Body.Close()
	select {
	case <-done:
		t.Fatal("请求等待了慢写入")
	default:
	}
	<-done
	if logger.dropped.Load() != 2 {
		t.Fatal("超时批次未被丢弃")
	}
}

// TestAIRetryLogWriterRecovery 验证写入异常不会终止后续统计，同组重试每批只执行一次写入。
func TestAIRetryLogWriterRecovery(t *testing.T) {
	logger := testAIRetryLog(t, 8)
	key := aiRetryKey{"timeout", 0, "primary", "fallback"}
	recordAIRetry(key)
	logger.flush(t.Context(), func(context.Context, string, ...any) (sql.Result, error) { panic("模拟驱动异常") })
	recordAIRetry(key)
	logger.flush(t.Context(), func(context.Context, string, ...any) (sql.Result, error) { return nil, errors.New("模拟缺表") })
	for range 5 {
		recordAIRetry(key)
	}
	calls := 0
	logger.flush(t.Context(), func(_ context.Context, _ string, args ...any) (sql.Result, error) {
		calls++
		if args[4] != 5 {
			t.Errorf("次数不正确 %v", args)
		}
		return nil, nil
	})
	if calls != 1 || logger.dropped.Load() != 2 {
		t.Fatalf("calls=%d dropped=%d", calls, logger.dropped.Load())
	}
}

// TestAIRetryLogPostgres 在隔离库验证多个写入者同时新增及累加时不丢次数，不同渠道和状态码分别保留。
func TestAIRetryLogPostgres(t *testing.T) {
	db := statisticsPostgresFixture(t)
	done := make(chan uint64, 8)
	for range cap(done) {
		go func() {
			logger := &aiRetryLog{queue: make(chan aiRetryKey, 5)}
			for range 3 {
				logger.queue <- aiRetryKey{"http_status", 503, "primary", "fallback"}
			}
			logger.queue <- aiRetryKey{"http_status", 429, "primary", "fallback"}
			logger.queue <- aiRetryKey{"http_status", 503, "fallback", "fallback"}
			logger.flush(t.Context(), db.ExecContext)
			done <- logger.dropped.Load()
		}()
	}
	for range cap(done) {
		if <-done != 0 {
			t.Error("正常写入出现丢弃")
		}
	}
	var rows, total, switches int
	if err := db.QueryRow(`SELECT count(*), sum(retry_count),
		sum(retry_count) FILTER (WHERE http_status=503 AND from_provider='primary')
		FROM ai_retry_stats`).Scan(&rows, &total, &switches); err != nil || rows != 3 || total != 40 || switches != 24 {
		t.Fatalf("rows=%d total=%d switches=%d err=%v", rows, total, switches, err)
	}
}
