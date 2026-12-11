// Package lifecycle 文件作用：从真实平台入口模拟列表请求中断，验证同一条岗位错误从落库到上传仍可排查。
package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform"
	"goodhr5/local-agent-go-new/internal/platform/job51"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/storage"
	"goodhr5/local-agent-go-new/internal/version"
)

// TestCandidateListFailureReachesPositionLog 模拟加载探测成功后读取卡片被取消，校验平台与请求两侧的证据都进入分享上传。
func TestCandidateListFailureReachesPositionLog(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const taskID, positionID = "diagnostic-task", "diagnostic-position"
	if err = store.SaveTask(ctx, storage.TaskRun{TaskID: taskID, PositionID: positionID, TaskType: "greeting", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := platform.LoadConfig("51job")
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(client.WithTraceID(ctx, taskID), 3*time.Second)
	defer cancel()
	var captured struct {
		Logs []cloud.PositionDiagnosticLog `json:"logs"`
	}
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/positions/"+positionID+"/logs":
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"ok":true}`)
		case r.URL.Path == "/health":
			fmt.Fprint(w, `{"ok":true,"data":{"status":"ok"}}`)
		case r.URL.Path == "/api/v1/element/find-all":
			var request struct {
				ProbeOnly bool `json:"probe_only"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			if request.ProbeOnly {
				fmt.Fprint(w, `{"ok":true,"data":[]}`)
				return
			}
			cancel()
			<-r.Context().Done()
		default:
			t.Errorf("意外触发请求：%s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer worker.Close()
	logger := NewTaskLogger(store, nil)
	logged := newLoggedRuntime(job51.NewRuntime(), taskID, logger)
	_, err = logged.FindCandidates(runCtx, client.New(worker.URL), cfg, model.CandidateListOptions{})
	if err == nil {
		t.Fatal("列表读取中断未返回错误")
	}
	logger.Step(taskID, "lifecycle", "finished", "failed", time.Now(), fmt.Errorf("岗位结束：%w", err))
	runner := &Runner{store: store, cloud: cloud.New(worker.URL)}
	if err := runner.UploadPositionLogs(ctx, "test-token", positionID); err != nil {
		t.Fatal(err)
	}
	if len(captured.Logs) != 2 {
		t.Fatalf("预期平台错误和任务结束各有一条记录，实际 %d 条", len(captured.Logs))
	}
	var firstRequestID string
	for _, entry := range captured.Logs {
		var output struct {
			Browser struct {
				List struct {
					Stage       string   `json:"stage"`
					LastSuccess string   `json:"last_success_stage"`
					Timeline    []string `json:"timeline"`
				} `json:"list"`
				Request struct {
					ID       string `json:"request_id"`
					Reason   string `json:"reason"`
					Received *bool  `json:"response_received"`
				} `json:"request"`
				Version string `json:"agent_version"`
				OS      string `json:"os"`
			} `json:"browser_diagnostic"`
		}
		if err := json.Unmarshal(entry.Output, &output); err != nil {
			t.Fatal(err)
		}
		e := output.Browser
		if !entry.IsError || e.List.Stage == "" || e.List.LastSuccess == "" || len(e.List.Timeline) == 0 ||
			e.Request.ID == "" || e.Request.Reason == "" || e.Request.Received == nil || *e.Request.Received ||
			e.Version != version.Value || e.OS != runtime.GOOS {
			t.Fatalf("上传的 %s 缺少关键证据：%s", entry.Step, entry.Output)
		}
		if firstRequestID != "" && firstRequestID != e.Request.ID {
			t.Fatalf("上层任务错误未保留同一请求：%s", e.Request.ID)
		}
		firstRequestID = e.Request.ID
	}
}

// syntheticGreetingJobDiagnostic 模拟平台返回的安全诊断，以验证上传不会丢掉故障细节。
type syntheticGreetingJobDiagnostic struct{}

// Error 返回合成的用户可见故障描述。
func (syntheticGreetingJobDiagnostic) Error() string { return "合成猎聘选岗失败" }

// GreetingJobDiagnostic 返回脱敏后的两类合成证据。
func (syntheticGreetingJobDiagnostic) GreetingJobDiagnostic() json.RawMessage {
	return json.RawMessage(`{"stage":"click_and_verify","recent_scrolls":[{"observed_y_delta":133}],"click":{"same_display_title_after_failure":1}}`)
}

// TestGreetingJobDiagnosticsReachCloud 验证岗位失败的详细诊断随正式日志上传 API 传到云端。
func TestGreetingJobDiagnosticsReachCloud(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const taskID, positionID = "greet-diagnostic-task", "greet-diagnostic-position"
	logger := NewTaskLogger(store, nil)
	logger.SetTaskPosition(taskID, positionID)
	logger.Step(taskID, "platform", "greet_candidate", "failed", time.Now(), fmt.Errorf("开聊失败：%w", syntheticGreetingJobDiagnostic{}))
	var uploaded struct{ Logs []cloud.PositionDiagnosticLog }
	cloudAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/positions/"+positionID+"/logs" {
			t.Errorf("错误的上传入口：%s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&uploaded); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer cloudAPI.Close()
	runner := &Runner{store: store, cloud: cloud.New(cloudAPI.URL)}
	if err := runner.UploadPositionLogs(ctx, "fixture-token", positionID); err != nil {
		t.Fatal(err)
	}
	if len(uploaded.Logs) != 1 || !uploaded.Logs[0].IsError {
		t.Fatalf("故障未上传：%+v", uploaded)
	}
	var output struct {
		Trace struct {
			Scrolls []struct {
				Delta int `json:"observed_y_delta"`
			} `json:"recent_scrolls"`
			Click struct {
				Exact int `json:"same_display_title_after_failure"`
			} `json:"click"`
		} `json:"greeting_job_diagnostic"`
	}
	if err := json.Unmarshal(uploaded.Logs[0].Output, &output); err != nil ||
		len(output.Trace.Scrolls) != 1 || output.Trace.Scrolls[0].Delta != 133 || output.Trace.Click.Exact != 1 {
		t.Fatalf("滚动和点击定位诊断丢失：%v %s", err, uploaded.Logs[0].Output)
	}
}
