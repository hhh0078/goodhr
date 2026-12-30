// Package lifecycle 文件作用：验证用户可见任务日志统一使用中文且不会泄露 Worker 内部步骤。
package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/storage"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// TestTaskLogMessageUsesChinese 验证流程错误日志使用中文步骤名称。
func TestTaskLogMessageUsesChinese(t *testing.T) {
	message := taskLogMessage("select_position", "failed", errors.New("没有找到岗位"))
	if message != "选择岗位：没处理成功，没有找到岗位" {
		t.Fatalf("中文流程日志不正确：%s", message)
	}
}

// TestCandidateTimeoutIsPersistedAsError 验证候选人总超时以错误级别保存姓名、明确原因和完整处理耗时。
func TestCandidateTimeoutIsPersistedAsError(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SaveTask(ctx, storage.TaskRun{TaskID: "candidate-timeout", PositionID: "timeout-position", Status: "running", TaskType: "greeting"}); err != nil {
		t.Fatal(err)
	}
	logger := NewTaskLogger(store, nil)
	logger.CandidateActivity("candidate-timeout", "合成候选人", "正在判断是否适合打招呼", "running", nil)
	logger.Step("candidate-timeout", "greeting", "candidate_timeout", "failed", time.Now().Add(-5*time.Minute), errors.New("候选人处理超时（已达到5分钟上限）"))
	logs, err := store.ListPositionLogs(ctx, "timeout-position", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatal("候选人超时日志没有落库")
	}
	last := logs[len(logs)-1]
	if !last.IsError || last.Level != "error" || last.Step != "candidate_timeout" || last.DurationMS < 300_000 ||
		!strings.Contains(last.Message, "合成候选人") || !strings.Contains(last.ErrorMessage, "候选人处理超时") {
		t.Fatalf("候选人超时未保存为明确错误：%+v", last)
	}
}

// TestUploadPositionLogsKeepsCandidateName 验证分享日志仍能定位到发生动作的候选人。
func TestUploadPositionLogsKeepsCandidateName(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.SaveTaskLog(ctx, storage.TaskLog{
		PositionID: "position-readable", Flow: "candidate", Step: "正在点击打招呼按钮",
		Category: "运行", Status: "running", Message: "当前王女士，正在点击打招呼按钮",
	}); err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Logs []cloud.PositionDiagnosticLog `json:"logs"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPut || request.URL.Path != "/api/positions/position-readable/logs" {
			t.Errorf("上传接口不正确：%s %s", request.Method, request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&captured); err != nil {
			t.Errorf("解析上传日志失败：%v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	runner := &Runner{store: store, cloud: cloud.New(server.URL)}
	if err := runner.UploadPositionLogs(ctx, "test-token", "position-readable"); err != nil {
		t.Fatal(err)
	}
	if len(captured.Logs) != 1 || !strings.Contains(captured.Logs[0].Message, "王女士") {
		t.Fatalf("上传时丢失候选人称呼：%+v", captured.Logs)
	}
}

// TestHoverChecksReachSharedLog 验证未开启额外诊断时，两轮不同原因、零命中和未按下仍能随岗位日志上传。
func TestHoverChecksReachSharedLog(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "hover.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.SaveTask(ctx, storage.TaskRun{TaskID: "hover-task", PositionID: "hover-job", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	logger := NewTaskLogger(store, nil)
	logger.WorkerLine([]byte(`{"trace_id":"hover-task","request_id":"hover-request","level":"error","action":"element.click","step":"click","status":"failed","error_code":"CLICK_FAILED","error_message":"第1次目标位置发生变化，第2次悬停区域偏离计划落点，鼠标没有按下","click_started":false,"output":{"hover_checks":[{"attempt":1,"reason":"moved","hover_count":null},{"attempt":2,"reason":"away_from_point","hover_count":0,"planned_point":{"x":20,"y":40},"hovered_box":{"x":64,"y":50,"width":10,"height":30}}]}}`))
	var captured struct {
		Logs []cloud.PositionDiagnosticLog `json:"logs"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	runner := &Runner{store: store, cloud: cloud.New(server.URL)}
	if err = runner.UploadPositionLogs(ctx, "synthetic-token", "hover-job"); err != nil {
		t.Fatal(err)
	}
	if len(captured.Logs) != 1 || !strings.Contains(captured.Logs[0].Message, "悬停区域偏离") {
		t.Fatal("悬停失败信息丢失")
	}
	var out struct {
		Started *bool `json:"click_started"`
		Checks  []struct {
			Reason string `json:"reason"`
			Count  *int   `json:"hover_count"`
			Box    struct {
				X int `json:"x"`
			} `json:"hovered_box"`
		} `json:"hover_checks"`
	}
	if err = json.Unmarshal(captured.Logs[0].Output, &out); err != nil {
		t.Fatal(err)
	}
	if out.Started == nil || *out.Started || len(out.Checks) != 2 || out.Checks[0].Count != nil || out.Checks[0].Reason != "moved" || out.Checks[1].Count == nil || *out.Checks[1].Count != 0 || out.Checks[1].Box.X != 64 {
		t.Fatalf("上传证据不完整：%s", captured.Logs[0].Output)
	}
}

// TestTaskLoggerCandidateTimeline 验证岗位日志保留候选人动作和详细错误，且不被原子操作成功记录淹没。
func TestTaskLoggerCandidateTimeline(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SaveTask(ctx, storage.TaskRun{
		TaskID: "task-readable", PositionID: "position-readable", Status: "running", TaskType: "greeting",
	}); err != nil {
		t.Fatal(err)
	}
	logger := NewTaskLogger(store, nil)
	logger.Step("task-readable", "lifecycle", "agent_start", "start", time.Now(), nil)
	logger.Step("task-readable", "platform", "find_candidates", "success", time.Now(), nil)
	logger.Progress("task-readable", "OCR 已识别截图 1000 字")
	logger.CandidateActivity("task-readable", "王女士", "正在点击打招呼按钮", "running", nil)
	logger.WorkerLine([]byte(`{"trace_id":"task-readable","action":"element.click","step":"click","status":"success","level":"info","target_description":"打招呼按钮"}`))
	logger.WorkerLine([]byte(`{"trace_id":"task-readable","action":"element.click","step":"click","status":"failed","level":"error","target_description":"打招呼按钮","error_code":"ELEMENT_NOT_FOUND","error_message":"按钮没有找到","input":{"candidates":["打招呼"]},"output":{"poll_attempts":4}}`))
	logs, err := store.ListPositionLogs(ctx, "position-readable", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 3 {
		t.Fatalf("应只保留启动、候选人动作和原子操作错误，实际 %d 条：%+v", len(logs), logs)
	}
	if !strings.Contains(logs[1].Message, "王女士") || !strings.Contains(logs[1].Message, "打招呼按钮") {
		t.Fatalf("候选人动作不清楚：%s", logs[1].Message)
	}
	if !logs[2].IsError || !strings.Contains(logs[2].Message, "王女士") {
		t.Fatalf("原子操作错误没有归属候选人：%+v", logs[2])
	}
	var input, output map[string]any
	if err := json.Unmarshal(logs[2].Input, &input); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(logs[2].Output, &output); err != nil {
		t.Fatal(err)
	}
	if _, ok := input["candidates"]; !ok || output["error_code"] != "ELEMENT_NOT_FOUND" || output["poll_attempts"] != float64(4) {
		t.Fatalf("详细排查字段丢失，入参=%v，出参=%v", input, output)
	}
	logger.ClearCandidate("task-readable")
	if got := logger.withCandidate("task-readable", "下一步失败"); got != "下一步失败" {
		t.Fatalf("候选人上下文未清空：%s", got)
	}
	logger.Step("task-readable", "lifecycle", "agent_shutdown", "stopped", time.Now(), errors.New("收到系统退出信号"))
	logs, err = store.ListPositionLogs(ctx, "position-readable", 1000)
	if err != nil || len(logs) != 4 || !strings.Contains(logs[3].Message, "收到系统退出信号") || logs[3].IsError || logs[3].ErrorMessage != "" {
		t.Fatalf("正常退出原因没有正确记录：logs=%+v err=%v", logs, err)
	}
}

// TestWorkerLogMessageUsesChinese 验证 Worker 错误日志不展示英文 action 和稳定错误码。
func TestWorkerLogMessageUsesChinese(t *testing.T) {
	message := workerLogMessage(workerLogLine{
		Action: "element.click", Status: "failed", Level: "error",
		TargetDescription: "候选人详情", ErrorCode: "ELEMENT_NOT_FOUND",
		ErrorMessage: "候选人详情暂时没找到", PollAttempts: 20,
	})
	if strings.Contains(message, "element.click") || strings.Contains(message, "ELEMENT_NOT_FOUND") {
		t.Fatalf("用户日志仍包含内部英文：%s", message)
	}
	if !strings.Contains(message, "每 300 毫秒找了 20 次") {
		t.Fatalf("错误日志缺少查找次数：%s", message)
	}
	for _, suffix := range []string{"可以直接重试", "页面可能还没加载好"} {
		if strings.Contains(message, suffix) {
			t.Fatalf("仍在追加固定话术：%s", message)
		}
	}
}

// TestWorkerFailureKeepsFullDiagnostics 验证精简正文后，原始错误、堆栈和暂停证据仍完整落库并上传。
func TestWorkerFailureKeepsFullDiagnostics(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SaveTask(ctx, storage.TaskRun{TaskID: "full-error-task", PositionID: "full-error-position", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	logger := NewTaskLogger(store, nil)
	logger.WorkerLine([]byte(`{"trace_id":"full-error-task","request_id":"full-error-request","action":"element.find_all","step":"queue","status":"failed","level":"error","duration_ms":43051,"timeout_ms":43000,"error_code":"WORKER_UNRESPONSIVE","error_message":"浏览器操作超时","original_error":"TimeoutError: field read\n  at readValue","input":{"max_items":30},"output":{"stack":"Error: field read\n  at readValue","reason":"deadline_exceeded","recovery_required":true,"browser_retained":true,"request_progress":{"worker_phase":"read_field","item_index":4,"field_key":"name"}}}`))
	logs, err := store.ListPositionLogs(ctx, "full-error-position", 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("错误未落库：%+v，%v", logs, err)
	}
	entry := logs[0]
	if entry.ErrorMessage != "浏览器操作超时" || strings.Contains(entry.Message, "可以直接重试") || entry.DurationMS != 43051 {
		t.Fatalf("正文或耗时不正确：%+v", entry)
	}
	for _, detail := range []string{"full-error-request", "WORKER_UNRESPONSIVE", "TimeoutError: field read", "readValue", "stack", "deadline_exceeded", "recovery_required", "browser_retained", "read_field"} {
		if !strings.Contains(string(entry.Output), detail) {
			t.Fatalf("详细错误丢失 %s：%s", detail, entry.Output)
		}
	}
	if !strings.Contains(string(entry.Input), `"max_items":30`) || !strings.Contains(string(entry.Input), `"timeout_ms":43000`) {
		t.Fatalf("排查入参丢失：%s", entry.Input)
	}
	var captured struct {
		Logs []cloud.PositionDiagnosticLog `json:"logs"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	runner := &Runner{store: store, cloud: cloud.New(server.URL)}
	if err := runner.UploadPositionLogs(ctx, "test-token", "full-error-position"); err != nil {
		t.Fatal(err)
	}
	if len(captured.Logs) != 1 || captured.Logs[0].ErrorMessage != entry.ErrorMessage {
		t.Fatalf("上传过程修改了错误原因：%+v", captured.Logs)
	}
	for _, pair := range [][2]json.RawMessage{{entry.Input, captured.Logs[0].Input}, {entry.Output, captured.Logs[0].Output}} {
		var before, after any
		if err := json.Unmarshal(pair[0], &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(pair[1], &after); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("上传过程修改了详细字段：原始=%s，上传=%s", pair[0], pair[1])
		}
	}
}

// TestTaskLoggerKeepsStructuredAnalysis 验证普通步骤日志不会覆盖悬浮窗结构化分析结果。
func TestTaskLoggerKeepsStructuredAnalysis(t *testing.T) {
	logger := NewTaskLogger(nil, nil)
	score := 86.5
	accepted := true
	logger.ReportAnalysis("task-analysis", shared.AnalysisStatus{
		Kind: "ai", Phase: "result", CandidateName: "张三",
		Score: &score, Accepted: &accepted, Reason: "经历比较匹配",
	})
	logger.Step("task-analysis", "browser_worker", "click", "start", time.Now(), nil)
	status := logger.AnalysisStatus("task-analysis")
	if status == nil || status.Score == nil || *status.Score != score || status.Reason != "经历比较匹配" {
		t.Fatalf("结构化分析结果被普通步骤覆盖：%+v", status)
	}
}

// TestTaskLoggerHoldsTerminalResult 验证低分候选人的最终原因不会被下一位候选人马上覆盖。
func TestTaskLoggerHoldsTerminalResult(t *testing.T) {
	logger := NewTaskLogger(nil, nil)
	score := 52.0
	accepted := false
	logger.ReportAnalysis("task-analysis", shared.AnalysisStatus{
		Kind: "ai", Phase: "result", Stage: "final", Terminal: true,
		CandidateName: "张三", Score: &score, Accepted: &accepted, Reason: "经验暂时不匹配",
	})
	logger.ReportAnalysis("task-analysis", shared.AnalysisStatus{
		Kind: "ai", Phase: "loading", Stage: "preview", CandidateName: "李四",
		Reason: "正在分析下一位候选人",
	})
	status := logger.AnalysisStatus("task-analysis")
	if status == nil || status.CandidateName != "张三" || status.Reason != "经验暂时不匹配" {
		t.Fatalf("最终判断被下一位候选人提前覆盖：%+v", status)
	}
	logger.analysisMu.Lock()
	logger.analysisVisibleAt = time.Now().Add(-analysisResultHoldDuration)
	logger.analysisMu.Unlock()
	status = logger.AnalysisStatus("task-analysis")
	if status == nil || status.CandidateName != "李四" {
		t.Fatalf("保留时间结束后没有展示最新状态：%+v", status)
	}
}

// TestAutoReplyLogUploadOmitsPrivateContents 验证本地自动回复正文和穿插输入诊断不会被岗位日志旁路上传。
func TestAutoReplyLogUploadOmitsPrivateContents(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "privacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, item := range []storage.TaskLog{
		{PositionID: "position", Flow: "analysis", Step: "analysis.auto_reply.reply", Message: "候选人聊天秘密", Input: json.RawMessage(`{"candidate":"候选人聊天秘密"}`), Output: json.RawMessage(`{"ai_response_diagnostic":{"content":"候选人聊天秘密"}}`)},
		{PositionID: "position", Flow: "browser_worker", Step: "input", Message: "候选人聊天秘密", Input: json.RawMessage(`{"text":"候选人聊天秘密"}`)},
	} {
		if _, err = store.SaveTaskLog(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	var uploaded []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		uploaded = request
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	runner := &Runner{store: store, cloud: cloud.New(server.URL)}
	if err = runner.UploadPositionLogs(ctx, "token", "position"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(uploaded), "候选人聊天秘密") || strings.Contains(string(uploaded), "ai_response_diagnostic") {
		t.Fatalf("岗位日志泄露本地正文：%s", uploaded)
	}
	local, err := store.ListPositionLogs(ctx, "position", 100)
	if err != nil || len(local) != 2 || !strings.Contains(local[0].Message, "候选人聊天秘密") {
		t.Fatalf("本地排错详情被错误删除：%+v %v", local, err)
	}
}

// TestAutoReplyLogsUseActualPosition 验证全局回复的同步日志与后台显式日志各自归属实际岗位。
func TestAutoReplyLogsUseActualPosition(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if err = store.SaveTask(ctx, storage.TaskRun{TaskID: "task", PositionID: "first-position", PlatformID: "boss", TaskType: "auto_reply", Status: "running", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	logger := NewTaskLogger(store, nil)
	logger.SetTaskPosition("task", "second-position")
	logger.ReportAnalysis("task", shared.AnalysisStatus{Kind: "auto_reply", Stage: "sent", Phase: "result", Terminal: true, CandidateName: "候选人乙", Reason: "已回复"})
	logger.ReportAnalysis("task", shared.AnalysisStatus{PositionID: "third-position", Kind: "auto_reply", Stage: "recommendation", Phase: "result", CandidateName: "候选人丙", Reason: "报告已保存"})
	for _, positionID := range []string{"second-position", "third-position"} {
		logs, err := store.ListPositionLogs(ctx, positionID, 100)
		if err != nil || len(logs) != 1 {
			t.Fatalf("实际岗位日志归属不正确：position=%s logs=%d err=%v", positionID, len(logs), err)
		}
	}
	logger.ReportAnalysis("task", shared.AnalysisStatus{PositionID: "third-position", Kind: "auto_reply", Stage: "ai", Phase: "error", Reason: "模型响应中断",
		FailureDiagnostics: []failurediag.Detail{{Source: "AI", Reason: "部分内容后连接中断"}}})
	failed, err := store.ListPositionLogs(ctx, "third-position", 100)
	if err != nil || len(failed) != 2 || failed[1].Step != "analysis.auto_reply.ai" || !strings.Contains(string(failed[1].Output), "部分内容后连接中断") {
		t.Fatalf("实际岗位缺少 AI 故障记录：%+v %v", failed, err)
	}
	logs, err := store.ListPositionLogs(ctx, "first-position", 100)
	if err != nil || len(logs) != 0 {
		t.Fatalf("不应落到全局任务首岗：logs=%d err=%v", len(logs), err)
	}
}

// TestPrivateReadErrorsRetainDiagnosticEvidence 验证正文脱敏不会清空读取错误的超时、调用栈和原生诊断。
func TestPrivateReadErrorsRetainDiagnosticEvidence(t *testing.T) {
	safe := uploadPrivateDiagnostic(json.RawMessage(`{"text":"private-body","error_code":"READ_TIMEOUT","timeout_ms":45000,"stack":"at Read.text","queue":{"pending":2},"input_wait":{"stage":"playwright_input"}}`))
	for _, required := range []string{"READ_TIMEOUT", "45000", "Read.text", "pending", "playwright_input"} {
		if !strings.Contains(string(safe), required) {
			t.Fatalf("诊断字段丢失 %s: %s", required, safe)
		}
	}
	if strings.Contains(string(safe), "private-body") {
		t.Fatalf("正文没有隐藏：%s", safe)
	}
}

// TestKeywordLogDetails 验证岗位运行日志同时保留命中词、缺少的词和触发的排除词。
func TestKeywordLogDetails(t *testing.T) {
	message := analysisLogMessage(shared.AnalysisStatus{Kind: "keyword", Keywords: []string{"刻蚀", "光刻"}, MatchedKeywords: []string{"光刻"}, ExcludeKeywords: []string{"销售"}, MatchedExcludes: []string{"销售"}})
	for _, part := range []string{"关键词匹配", "命中 光刻", "未命中 刻蚀", "排除 销售"} {
		if !strings.Contains(message, part) {
			t.Fatalf("日志缺少 %s：%s", part, message)
		}
	}
}
