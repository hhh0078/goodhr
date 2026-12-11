// Package hliepin 本文件收集猎聘选岗失败时的滚动和标题定位证据，由岗位日志链路上传。
package hliepin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

type greetingJobDiagnostic struct {
	Stage   string              `json:"stage"`
	Target  string              `json:"target_title"`
	Layout  []greetingJobMotion `json:"layout,omitempty"`
	Scrolls []greetingJobMotion `json:"recent_scrolls,omitempty"`
	Moves   int                 `json:"scroll_count"`
	Match   greetingJobEvidence `json:"matched_option"`
	Click   *greetingJobClick   `json:"click,omitempty"`
}

type greetingJobMotion struct {
	Phase              string               `json:"phase"`
	Round              int                  `json:"round"`
	Viewport           contract.ElementBox  `json:"list_viewport"`
	RecheckedViewport  *contract.ElementBox `json:"rechecked_list_viewport,omitempty"`
	ViewportProbeError *greetingJobWorker   `json:"viewport_probe_error,omitempty"`
	AnchorSelector     string               `json:"anchor_selector,omitempty"`
	Before             contract.ElementBox  `json:"content_before"`
	After              *contract.ElementBox `json:"content_after,omitempty"`
	Delta              *float64             `json:"observed_y_delta,omitempty"`
	Distance           int                  `json:"requested_distance"`
	WheelCount         int                  `json:"wheel_count"`
	AtEdge             *bool                `json:"worker_edge_visible,omitempty"`
	Moved              *bool                `json:"worker_target_moved,omitempty"`
	OptionCount        int                  `json:"returned_options,omitempty"`
	DurationMS         int64                `json:"duration_ms"`
	Error              *greetingJobWorker   `json:"worker_error,omitempty"`
}

type greetingJobWorker struct {
	Code         string                     `json:"code"`
	Action       string                     `json:"action,omitempty"`
	Step         string                     `json:"step,omitempty"`
	TraceID      string                     `json:"trace_id,omitempty"`
	PollAttempts int                        `json:"poll_attempts,omitempty"`
	Attempts     []contract.SelectorAttempt `json:"selector_attempts,omitempty"`
}

type greetingJobEvidence struct {
	Index int     `json:"index"`
	Top   float64 `json:"content_top"`
	Title string  `json:"display_title,omitempty"`
}

type greetingJobClick struct {
	ReturnedSelectedLabel string                `json:"selected_title,omitempty"`
	ClickReported         bool                  `json:"click_reported"`
	ReadReported          bool                  `json:"selected_title_found"`
	DurationMS            int64                 `json:"duration_ms"`
	Error                 *greetingJobWorker    `json:"click_error,omitempty"`
	ReadError             *greetingJobWorker    `json:"selected_read_error,omitempty"`
	ProbeError            *greetingJobWorker    `json:"list_probe_error,omitempty"`
	Options               []greetingJobEvidence `json:"option_titles_after_failure,omitempty"`
	RenderedCount         int                   `json:"rendered_count"`
	ComparableCount       int                   `json:"normalized_matches_after_failure"`
	ExactNameCount        int                   `json:"same_display_title_after_failure"`
}

type greetingJobFailure struct {
	cause error
	trace *greetingJobDiagnostic
}

// Error 保留原有用户提示，详细坐标与选择器记录单独进入结构化日志。
func (e *greetingJobFailure) Error() string { return e.cause.Error() }

// Unwrap 保留流程原有的错误分类和取消处理。
func (e *greetingJobFailure) Unwrap() error { return e.cause }

// GreetingJobDiagnostic 返回可存入岗位日志的选岗数据，不含候选人资料。
func (e *greetingJobFailure) GreetingJobDiagnostic() json.RawMessage {
	result, _ := json.Marshal(e.trace)
	return result
}

// greetingJobWorkerError 提取稳定错误码、请求追踪号和选择器结果，排除原始网页和会话数据。
func greetingJobWorkerError(err error) *greetingJobWorker {
	if err == nil {
		return nil
	}
	var worker *contract.WorkerError
	if !errors.As(err, &worker) {
		return &greetingJobWorker{Code: "ACTION_ERROR"}
	}
	var details struct {
		Polls    int                        `json:"poll_attempts"`
		Attempts []contract.SelectorAttempt `json:"attempts"`
	}
	_ = json.Unmarshal(worker.Body.Details, &details)
	return &greetingJobWorker{
		Code: worker.Body.Code, Action: worker.Body.Action, Step: worker.Body.Step, TraceID: worker.Body.TraceID,
		PollAttempts: details.Polls, Attempts: details.Attempts[:min(10, len(details.Attempts))],
	}
}

// addMotion 保留当前故障前最近的滚动以及总轮数，避免长列表挤掉云端单条日志。
func (d *greetingJobDiagnostic) addMotion(motion greetingJobMotion) {
	d.Moves++
	if len(d.Scrolls) == 12 {
		copy(d.Scrolls, d.Scrolls[1:])
		d.Scrolls = d.Scrolls[:11]
	}
	d.Scrolls = append(d.Scrolls, motion)
}

// recheckGreetingJobViewport 仅在滚动异常时读取实际视口，区分列表容器移动和内容滚动。
func recheckGreetingJobViewport(ctx context.Context, browser model.Browser, list contract.SelectorSpec, motion *greetingJobMotion) {
	if ctx.Err() != nil {
		return
	}
	probe, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	list.TimeoutMS = 650
	fresh, err := browser.Find(probe, contract.ElementFindRequest{Selector: list})
	if err != nil {
		motion.ViewportProbeError = greetingJobWorkerError(err)
		return
	}
	motion.RecheckedViewport = &fresh.View.Box
	motion.AnchorSelector = fresh.MatchedSelector.Value
}

// titlePreview 限制职位标题体积，保留方便比较的原始开头和 Unicode 字符。
func titlePreview(title string) string {
	name := []rune(strings.TrimSpace(title))
	return string(name[:min(len(name), 90)])
}

// probeGreetingJobClick 失败后只读当前渲染的标题，区分目标行已消失和标题选择器未命中。
func probeGreetingJobClick(ctx context.Context, browser model.Browser, cfg model.Config, title, target string, evidence *greetingJobClick) {
	if ctx.Err() != nil {
		return
	}
	row, err := common.RequiredSelector(cfg, "candidate.greet_job_item")
	if err != nil {
		return
	}
	name, err := common.RequiredSelector(cfg, "candidate.greet_job_name")
	if err != nil {
		return
	}
	row.TimeoutMS = 500
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	items, err := browser.FindAll(probe, contract.ElementFindAllRequest{
		Selector: row, MaxItems: 40, ExpectedMissing: true, Fields: map[string]contract.SelectorSpec{"position_name": name},
	})
	evidence.ProbeError = greetingJobWorkerError(err)
	evidence.RenderedCount = len(items)
	for _, item := range items {
		label := strings.TrimSpace(item.Fields["position_name"])
		matches := greetingJobMatches(label, target)
		if matches {
			evidence.ComparableCount++
		}
		if label == title {
			evidence.ExactNameCount++
		}
		if len(evidence.Options) < 8 || (matches && len(evidence.Options) < 12) {
			evidence.Options = append(evidence.Options, greetingJobEvidence{Index: item.Index, Title: titlePreview(label)})
		}
	}
}
