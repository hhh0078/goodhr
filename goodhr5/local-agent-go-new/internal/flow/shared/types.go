// Package shared 定义启动前检查、任务生命周期和各主流程共享的强类型数据。
package shared

import (
	"log"
	"time"

	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// StartRequest 表示本地任务统一启动参数。
type StartRequest struct {
	TaskID            string           `json:"task_id"`
	PositionID        string           `json:"position_id"`
	TaskType          string           `json:"task_type"`
	Token             string           `json:"token"`
	ProfileID         string           `json:"profile_id,omitempty"`
	PlatformAccountID string           `json:"platform_account_id,omitempty"`
	AutoReplyTarget   *AutoReplyTarget `json:"auto_reply_target,omitempty"`
	Headless          bool             `json:"headless"`
	EnableGreet       *bool            `json:"enable_greet,omitempty"` // 未指定或为 true 时照常发送，false 只检查候选人。
}

// PreparedTask 表示启动前检查生成且后续流程直接复用的快照。
type PreparedTask struct {
	Request      StartRequest
	MachineID    string
	Session      cloud.UserSession
	Subscription cloud.Subscription
	Position     cloud.PositionSnapshot
	Preferences  cloud.UserPreferences
	Platform     model.Config
	ProfilePath  string
}

// Stats 表示主流程不含敏感内容的运行统计。
type Stats struct {
	GreetingLimitMessage string                    `json:"-"` // 云端确认今日额度已用完后，在当前候选人收尾后停止。
	Processed            int                       `json:"processed"`
	Succeeded            int                       `json:"succeeded"`
	Failed               int                       `json:"failed"`
	Skipped              int                       `json:"skipped"`
	ScreeningResultSync  *ScreeningResultSyncState `json:"-"` // 仅保存本任务教程事实同步状态，不参与招聘统计。
}

// AnalysisEvent 表示悬浮窗中一条不会被下一步立即覆盖的 AI 处理记录。
type AnalysisEvent struct {
	Phase     string `json:"phase"`
	Stage     string `json:"stage"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

// AnalysisStatus 表示悬浮窗展示的 AI 或关键词判断状态。
type AnalysisStatus struct {
	FailureDiagnostics []failurediag.Detail `json:"failure_diagnostics,omitempty"` // 仅有确认的安全错误分类时填写。
	DurationMS         *int64               `json:"duration_ms,omitempty"`         // 当前步骤实测耗时，无计时依据时留空。
	PositionID         string               `json:"position_id,omitempty"`
	Kind               string               `json:"kind"`
	Phase              string               `json:"phase"`
	Stage              string               `json:"stage,omitempty"`
	Terminal           bool                 `json:"terminal"`
	CandidateName      string               `json:"candidate_name"`
	Score              *float64             `json:"score,omitempty"`
	Threshold          *float64             `json:"threshold,omitempty"`
	Accepted           *bool                `json:"accepted,omitempty"`
	Reason             string               `json:"reason"`
	Keywords           []string             `json:"keywords,omitempty"`
	MatchedKeywords    []string             `json:"matched_keywords,omitempty"`
	ExcludeKeywords    []string             `json:"exclude_keywords,omitempty"`
	MatchedExcludes    []string             `json:"matched_excludes,omitempty"`
	Timeline           []AnalysisEvent      `json:"timeline,omitempty"`
	ProcessedCount     int                  `json:"processed_count"`
	SucceededCount     int                  `json:"succeeded_count"`
	SkippedCount       int                  `json:"skipped_count"`
	UpdatedAt          string               `json:"updated_at"`
}

// Logger 定义流程步骤的统一结构化日志能力。
type Logger interface {
	Step(taskID string, flow string, step string, status string, startedAt time.Time, err error)
}

// ProgressLogger 定义可向悬浮窗和用户日志写入实时中文进度的日志能力。
type ProgressLogger interface {
	Progress(taskID string, message string)
}

// CandidateActivityLogger 定义带候选人姓名的用户可见动作日志及上下文清理能力。
type CandidateActivityLogger interface {
	CandidateActivity(taskID string, candidateName string, action string, status string, err error)
	ClearCandidate(taskID string)
}

// AnalysisLogger 定义悬浮窗结构化分析状态的内存读写能力。
type AnalysisLogger interface {
	ReportAnalysis(taskID string, status AnalysisStatus)
	AnalysisStatus(taskID string) *AnalysisStatus
	ResetAnalysis(taskID string)
}

// ReportProgress 在当前日志器支持实时进度时更新任务状态，不影响普通日志器。
func ReportProgress(logger Logger, taskID string, message string) {
	if progress, ok := logger.(ProgressLogger); ok {
		progress.Progress(taskID, message)
	}
}

// ReportCandidateActivity 记录当前候选人正在做的事，供岗位日志和故障定位使用。
func ReportCandidateActivity(logger Logger, taskID string, candidateName string, action string, status string, err error) {
	if activity, ok := logger.(CandidateActivityLogger); ok {
		activity.CandidateActivity(taskID, candidateName, action, status, err)
	}
}

// ClearCandidateActivity 清除当前候选人，避免后续页面错误误归属上一位候选人。
func ClearCandidateActivity(logger Logger, taskID string) {
	if activity, ok := logger.(CandidateActivityLogger); ok {
		activity.ClearCandidate(taskID)
	}
}

// ReportAnalysis 在当前日志器支持时更新结构化分析状态。
func ReportAnalysis(logger Logger, taskID string, status AnalysisStatus) {
	if analysis, ok := logger.(AnalysisLogger); ok {
		analysis.ReportAnalysis(taskID, status)
	}
}

// ReadAnalysis 返回当前任务最近一次结构化分析状态。
func ReadAnalysis(logger Logger, taskID string) *AnalysisStatus {
	if analysis, ok := logger.(AnalysisLogger); ok {
		return analysis.AnalysisStatus(taskID)
	}
	return nil
}

// ResetAnalysis 清空旧任务分析状态并准备接收当前任务结果。
func ResetAnalysis(logger Logger, taskID string) {
	if analysis, ok := logger.(AnalysisLogger); ok {
		analysis.ResetAnalysis(taskID)
	}
}

// StandardLogger 使用 Go 标准日志输出步骤状态。
type StandardLogger struct{}

// Step 输出任务、流程、步骤、状态和耗时。
func (StandardLogger) Step(taskID string, flow string, step string, status string, startedAt time.Time, err error) {
	errorText := ""
	if err != nil {
		errorText = err.Error()
	}
	log.Printf("task_id=%s flow=%s step=%s status=%s duration_ms=%d error=%q", taskID, flow, step, status, time.Since(startedAt).Milliseconds(), errorText)
}

// AutoReplyAccountKey 把用户本次明确选择的平台账号标记转换为本地隔离键，不代表平台身份已自动核验。
func AutoReplyAccountKey(platformID, label string) string {
	return cloud.AutoReplyAccountKey(platformID, label)
}
