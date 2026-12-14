// Package cloud 验证云端接口的请求、状态确认和错误解析。
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// TestBindAgentSendsStableDevice 验证本地程序会携带 Token 和稳定设备信息请求云端绑定。
func TestBindAgentSendsStableDevice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agents/bind" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer browser-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		var request AgentBindRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.MachineID != "goodhr-device-v1-test" || request.LocalPort != 43129 {
			t.Fatalf("binding request = %+v", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"agent":{"machine_id":"goodhr-device-v1-test","agent_version":"6","local_port":43129,"bind_status":"active"}}`))
	}))
	defer server.Close()

	binding, err := New(server.URL).BindAgent(context.Background(), "browser-token", AgentBindRequest{
		MachineID: "goodhr-device-v1-test", AgentVersion: "6", LocalPort: 43129,
	})
	if err != nil {
		t.Fatal(err)
	}
	if binding.MachineID != "goodhr-device-v1-test" || binding.BindStatus != "active" {
		t.Fatalf("binding = %+v", binding)
	}
}

// TestPreferencesReadsStrongTypes 验证个人运行配置会完整进入强类型结构。
func TestPreferencesReadsStrongTypes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"config":{"detail_open_probability":66,"scroll_delay_min":2,"scroll_delay_max":5,"request_unused":1,"rest_times_min":1,"rest_times_max":2}}`))
	}))
	defer server.Close()

	preferences, err := New(server.URL).Preferences(context.Background(), "token")
	if err != nil {
		t.Fatalf("读取个人配置失败：%v", err)
	}
	if preferences.DetailOpenProbability != 66 || preferences.ScrollDelayMin != 2 || preferences.ScrollDelayMax != 5 {
		t.Fatalf("个人配置解析不正确：%+v", preferences)
	}
	if preferences.RestTimesMin != 1 || preferences.RestTimesMax != 2 {
		t.Fatalf("休息次数解析不正确：%+v", preferences)
	}
	if preferences.CandidateReadConcurrency != 100 {
		t.Fatalf("旧版云端没有返回并发配置时应使用 100，实际为 %d", preferences.CandidateReadConcurrency)
	}
}

// TestValidateSessionReturnsAuthExpiredCode 验证 401 可以被运行中登录检查稳定识别。
func TestValidateSessionReturnsAuthExpiredCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"session is invalid or expired"}`))
	}))
	defer server.Close()

	_, err := New(server.URL).ValidateSession(context.Background(), "expired-token")
	if err == nil || !IsAuthExpired(err) {
		t.Fatalf("401 没有识别为登录失效：%v", err)
	}
}

// TestSyncCompletedSummaryRetriesNotice 验证完成邮件未确认时最多重试三次。
func TestSyncCompletedSummaryRetriesNotice(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		noticeSent := requests == 3
		_, _ = w.Write([]byte(`{"success":true,"notice_sent":` + strconv.FormatBool(noticeSent) + `}`))
	}))
	defer server.Close()

	err := New(server.URL).SyncCompletedSummary(context.Background(), "token", TaskSummary{PositionID: "position-1"})
	if err != nil {
		t.Fatalf("同步完成状态失败：%v", err)
	}
	if requests != 3 {
		t.Fatalf("完成邮件应在第三次确认，实际请求 %d 次", requests)
	}
}

// TestSyncCompletedSummaryUpdatesCountsBeforeStatus 验证完成邮件触发前岗位累计统计已经同步。
func TestSyncCompletedSummaryUpdatesCountsBeforeStatus(t *testing.T) {
	paths := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/status") {
			_, _ = w.Write([]byte(`{"success":true,"notice_sent":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()

	err := New(server.URL).SyncCompletedSummary(context.Background(), "token", TaskSummary{
		PositionID: "position-1", TaskType: "greeting", Processed: 3, Succeeded: 2,
	})
	if err != nil {
		t.Fatalf("同步完成摘要失败：%v", err)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], "/counts") || !strings.HasSuffix(paths[1], "/status") {
		t.Fatalf("完成同步顺序不正确：%v", paths)
	}
}

// TestSyncRunningStatusDoesNotResetCounts 验证任务启动只同步 running，不会把岗位累计统计写成零。
func TestSyncRunningStatusDoesNotResetCounts(t *testing.T) {
	paths := make([]string, 0, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()

	err := New(server.URL).SyncSummary(context.Background(), "token", TaskSummary{
		PositionID: "position-1", TaskType: "greeting", Status: "running",
	})
	if err != nil {
		t.Fatalf("同步运行状态失败：%v", err)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "/status") {
		t.Fatalf("运行状态不应改写累计统计：%v", paths)
	}
}

// TestRequestPositionStartWaitsForCloudPermission 验证本地程序使用专门接口同步等待云端启动许可。
func TestRequestPositionStartWaitsForCloudPermission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/positions/position-1/start" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		var payload struct {
			TaskType  string `json:"task_type"`
			MachineID string `json:"machine_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.TaskType != "greeting" || payload.MachineID != "goodhr-device-v1-test" {
			t.Fatalf("start payload = %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"status":"running"}`))
	}))
	defer server.Close()

	if err := New(server.URL).RequestPositionStart(context.Background(), "token", "position-1", "greeting", "goodhr-device-v1-test"); err != nil {
		t.Fatalf("申请启动失败：%v", err)
	}
}

// TestRequestPositionStartReadsStructuredError 验证云端拒绝启动时保留稳定错误码和中文信息。
func TestRequestPositionStartReadsStructuredError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"POSITION_TASK_CONFLICT","message":"已有岗位正在运行"}}`))
	}))
	defer server.Close()

	err := New(server.URL).RequestPositionStart(context.Background(), "token", "position-1", "greeting", "goodhr-device-v1-test")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T, want APIError", err)
	}
	if apiErr.Code != "POSITION_TASK_CONFLICT" || apiErr.Message != "已有岗位正在运行" {
		t.Fatalf("unexpected api error: %+v", apiErr)
	}
}

// TestRequestPositionStopAcceptsConfirmedResponses 验证停止请求兼容新旧响应，且只调用专用停止接口。
func TestRequestPositionStopAcceptsConfirmedResponses(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "legacy", body: `{"ok":true,"status":"stopped"}`},
		{name: "nested legacy", body: `{"data":{"ok":true,"status":"stopped"}}`},
		{name: "position", body: `{"ok":true,"status":"stopped","position":{"id":"position-1","status":"stopped"}}`},
		{name: "nested position", body: `{"ok":true,"data":{"status":"stopped","position":{"id":"position-1","status":"stopped"}}}`},
		{name: "position only", body: `{"position":{"id":"position-1","status":"stopped"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Method != http.MethodPost || r.URL.Path != "/api/positions/position-1/stop" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer browser-token" {
					t.Errorf("authorization = %q", r.Header.Get("Authorization"))
				}
				var payload struct{}
				decoder := json.NewDecoder(r.Body)
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&payload); err != nil {
					t.Errorf("stop request must not contain task counts: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			if err := New(server.URL).RequestPositionStop(context.Background(), "browser-token", " position-1 "); err != nil {
				t.Fatalf("confirmed stop failed: %v", err)
			}
			if requests != 1 {
				t.Fatalf("stop should make one request without syncing counts, got %d", requests)
			}
		})
	}
}

// TestRequestPositionStopRejectsUnconfirmedResponses 验证空响应、错岗位和矛盾状态不会被误判为停止成功。
func TestRequestPositionStopRejectsUnconfirmedResponses(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "empty", body: ""},
		{name: "empty object", body: `{}`},
		{name: "missing status", body: `{"ok":true}`},
		{name: "missing ok", body: `{"status":"stopped"}`},
		{name: "false ok", body: `{"ok":false,"status":"stopped"}`},
		{name: "running", body: `{"ok":true,"status":"running"}`},
		{name: "wrong position", body: `{"ok":true,"status":"stopped","position":{"id":"position-2","status":"stopped"}}`},
		{name: "missing position id", body: `{"ok":true,"status":"stopped","position":{"status":"stopped"}}`},
		{name: "missing position status", body: `{"ok":true,"status":"stopped","position":{"id":"position-1"}}`},
		{name: "conflicting status", body: `{"ok":true,"status":"running","position":{"id":"position-1","status":"stopped"}}`},
		{name: "false position confirmation", body: `{"ok":false,"position":{"id":"position-1","status":"stopped"}}`},
		{name: "nested wrong position", body: `{"data":{"ok":true,"status":"stopped","position":{"id":"position-2","status":"stopped"}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			err := New(server.URL).RequestPositionStop(context.Background(), "token", "position-1")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway || apiErr.Code != "CLOUD_STOP_NOT_CONFIRMED" {
				t.Fatalf("unconfirmed response should return stable 502, got %v", err)
			}
		})
	}
}

// TestRequestPositionStopPreservesCloudErrors 验证登录、归属及写入失败保留原有状态和错误码。
func TestRequestPositionStopPreservesCloudErrors(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":{"code":"STOP_DENIED","message":"这个岗位暂时没停下来"}}`))
			}))
			defer server.Close()
			err := New(server.URL).RequestPositionStop(context.Background(), "token", "position-1")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != status || apiErr.Code != "STOP_DENIED" {
				t.Fatalf("cloud error should be preserved, got %v", err)
			}
		})
	}
}

// TestRequestPositionStartReadsAuthError 验证统一认证响应保留状态码和顶层错误码。
func TestRequestPositionStartReadsAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"ok":false,"code":"AUTH_UNAVAILABLE","error":"登录状态暂时没查到，请稍后重试，无需重新登录"}`))
	}))
	defer server.Close()
	err := New(server.URL).RequestPositionStart(context.Background(), "token", "position-1", "greeting", "goodhr-device-v1-test")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "AUTH_UNAVAILABLE" || apiErr.StatusCode != 503 {
		t.Fatalf("认证错误解析失败：%v", err)
	}
}

// TestSavePositionCandidateUsesStructuredEndpoint 验证结构化候选人会使用岗位简历库接口和强类型字段。
func TestSavePositionCandidateUsesStructuredEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/positions/position-1/candidates" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		var payload CandidateUpload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.CandidateName != "候选人甲" || payload.PlatformID != "hliepin" {
			t.Fatalf("candidate payload = %+v", payload)
		}
		if payload.AIGreetScore == nil || *payload.AIGreetScore != 88 {
			t.Fatalf("ai greet score = %+v", payload.AIGreetScore)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	score := 88.0
	err := New(server.URL).SavePositionCandidate(context.Background(), "token", "position-1", CandidateUpload{
		StructuredCandidate: StructuredCandidate{CandidateName: "候选人甲"},
		PlatformID:          "hliepin",
		Status:              "greeted",
		AIGreetScore:        &score,
	})
	if err != nil {
		t.Fatalf("同步结构化候选人失败：%v", err)
	}
}

// TestNormalizePositionKeepsGreetingBatchesUnlimitedByDefault 验证未配置扫描批数时不会偷偷限制为三批。
func TestNormalizePositionKeepsGreetingBatchesUnlimitedByDefault(t *testing.T) {
	position := normalizePosition(PositionSnapshot{})
	if position.MaxBatches != 0 {
		t.Fatalf("未配置扫描批数时应持续加载，实际批数上限为 %d", position.MaxBatches)
	}
}

// TestNormalizePositionHonorsConfiguredScanRounds 验证明确配置的扫描轮数仍会生效。
func TestNormalizePositionHonorsConfiguredScanRounds(t *testing.T) {
	position := normalizePosition(PositionSnapshot{
		CommonConfig: PositionCommonConfig{ScanRounds: 5},
	})
	if position.MaxBatches != 5 {
		t.Fatalf("配置扫描轮数没有生效：%d", position.MaxBatches)
	}
}

// TestCloudTimeoutEvidenceSeparatesBoundary 验证长时间无响应、正文中断和云端主动返回超时可单独追踪。
func TestCloudTimeoutEvidenceSeparatesBoundary(t *testing.T) {
	for _, tc := range []struct {
		phase  string
		status int
		body   string
	}{
		{"尚未收到响应头", 0, ""}, {"读取回复正文", http.StatusOK, "{\""}, {"已收到云端回复", http.StatusGatewayTimeout, "private response"},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
					w.(http.Flusher).Flush()
				}
				if tc.status != http.StatusGatewayTimeout {
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			err := New(server.URL).doBody(ctx, http.MethodGet, "/private-path", "private-token", "", "", nil, nil)
			details := failurediag.Details(err)
			if len(details) != 1 || details[0].Source != "云端接口" || details[0].Phase != tc.phase || details[0].ReceivedBytes != int64(len(tc.body)) {
				t.Fatalf("回复边界诊断不符 %+v, err=%v", details, err)
			}
			evidence, _ := json.Marshal(details)
			if strings.Contains(string(evidence), "private") {
				t.Fatalf("诊断带入了请求或回复数据 %s", evidence)
			}
			if tc.status == http.StatusGatewayTimeout {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || details[0].HTTPStatus != tc.status || details[0].Reason != "云端返回超时状态" {
					t.Fatalf("丢失服务端超时 %+v", details)
				}
			} else if !errors.Is(err, context.DeadlineExceeded) || details[0].Reason != "上层请求时限已到" || details[0].LimitMS <= 0 {
				t.Fatalf("丢失上层超时 %+v", details)
			}
		})
	}
}

// TestCloudStatusBeforeParentBudget 核对先收到的网关超时状态与随后中止正文的父预算可同时追溯。
func TestCloudStatusBeforeParentBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeoutCause(context.Background(), 300*time.Millisecond, errors.New("测试父时限"))
	defer cancel()
	err := New(server.URL).doBody(ctx, http.MethodGet, "/", "", "", "", nil, nil)
	details := failurediag.Details(err)
	if len(details) != 1 || details[0].Reason != "上层请求时限已到" || details[0].HTTPStatus != 504 || details[0].ReceivedBytes != 1 {
		t.Fatalf("未保留网关状态或真实的正文中断来源：%+v %v", details, err)
	}
}

// TestNormalizePositionFixedDetailMode 验证旧OCR与AI标记按平台归一，不能重新启用本机识别。
func TestNormalizePositionFixedDetailMode(t *testing.T) {
	for _, platform := range []string{"boss", "liepin", "hliepin", "zhaopin", "51job"} {
		for _, legacy := range []string{"ocr", "ai", "dom", ""} {
			position := normalizePosition(PositionSnapshot{PlatformID: platform, RequiresOCR: true, RequiresAI: true, CommonConfig: PositionCommonConfig{ModeDefault: "keyword", DetailMode: legacy}})
			wantAI := platform == "boss"
			wantMode := "dom"
			if wantAI {
				wantMode = "ai"
			}
			if position.RequiresOCR || !position.RequiresAI || position.CommonConfig.ModeDefault != "ai" || position.CommonConfig.DetailMode != wantMode {
				t.Fatalf("平台%s旧模式%s未归一：%+v", platform, legacy, position)
			}
		}
	}
}

// TestPositionKeepsLegacyMarkerBeforeNormalization 验证新服务端标记和旧服务端原始配置在转换后仍可供启动预检判断，普通读取保持可用。
func TestPositionKeepsLegacyMarkerBeforeNormalization(t *testing.T) {
	for _, tc := range []struct {
		name         string
		marker       bool
		mode, detail string
		blocked      bool
	}{
		{"normalized-marker", true, "ai", "ai", true}, {"keyword", false, " KEYWORD ", "dom", true},
		{"ocr", false, "ai", " OCR ", true}, {"new-ai", false, "ai", "ai", false}, {"defaults", false, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/positions/synthetic" || r.Method != http.MethodGet {
					t.Errorf("发生额外请求：%s %s", r.Method, r.URL.Path)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"position": PositionSnapshot{ID: "synthetic", PlatformID: "boss", RequiresRecreate: tc.marker, CommonConfig: PositionCommonConfig{ModeDefault: tc.mode, DetailMode: tc.detail}}})
			}))
			defer server.Close()
			position, err := New(server.URL).Position(context.Background(), "synthetic", "synthetic")
			if err != nil || position.RequiresRecreate != tc.blocked || position.CommonConfig.ModeDefault != "ai" {
				t.Fatalf("读取失败或丢失旧配置标记：%+v %v", position, err)
			}
		})
	}
}

// TestCurrentKeywordSnapshot 验证新规则随岗位传给本地，不能误当作平台搜索词、AI 评分或旧岗位。
func TestCurrentKeywordSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"position":{"id":"synthetic","platform_id":"boss","keywords":["Spring Boot"],"exclude_keywords":["销售"],"is_and_mode":true,"keyword_config":{"rules_version":"v1","selection":"auto"},"common_config":{"mode_default":"keyword","detail_mode":"ai"}}}`))
	}))
	defer server.Close()
	position, err := New(server.URL).Position(context.Background(), "synthetic", "synthetic")
	if err != nil || position.RequiresRecreate || position.RequiresAI || !position.UsesKeywordRules() || !position.IsAndMode || position.Keyword != "" || position.Keywords[0] != "Spring Boot" || position.ExcludeKeywords[0] != "销售" {
		t.Fatalf("新岗位参数丢失：%+v %v", position, err)
	}
}
