// Package cloudserver 本文件记录有来源的设备流程/AI阶段，候选人事件仅按真实会话编号关联。
package cloudserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/auto_reply"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ai"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/replybridge"
	"goodhr5/local-agent-go-new/internal/storage"
	"goodhr5/local-agent-go-new/internal/system/diagnostics"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

type runLogger struct {
	mu                     sync.Mutex
	run                    *activeRun
	conversation, position string
	analysis               shared.AnalysisStatus
}

// BindAutoReplyConversation 只有当前流程已保存并确认会话归属时才设置候选人事件范围。
func (l *runLogger) BindAutoReplyConversation(conversation, position string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conversation, l.position = conversation, position
	l.run.mu.Lock()
	l.run.conversation = conversation
	l.run.mu.Unlock()
}

// Step 将带时间和状态的真实动作提交云端；技术错误正文可能带凭据，只写阶段与结果。
func (l *runLogger) Step(task, flow, step, status string, began time.Time, err error) {
	l.run.mu.Lock()
	l.run.currentStep = step
	l.run.progressMessage = ""
	l.run.mu.Unlock()
	details := failurediag.Details(err)
	description := ""
	safeAI := ai.SafeRequestErrorSummary(err)
	if err != nil {
		description = safeStepFailure(l.run.platform, step, err)
		if len(details) > 0 {
			description = failurediag.Summary(details)
		}
		if safeAI != "" {
			description = safeAI
		}
	}
	var scoped *auto_reply.ScopedFailure
	var position, conversation string
	if errors.As(err, &scoped) {
		position, conversation = scoped.Position, scoped.Conversation
	}
	l.logEventWithError(step, status, description, began, nil, position, conversation, details, safeAI != "", err)
}

// ReportAnalysis 将现有工作流发出的简历整理、条件复核及送达阶段写入时间线。
func (l *runLogger) ReportAnalysis(task string, s shared.AnalysisStatus) {
	l.mu.Lock()
	l.run.mu.Lock()
	s.ProcessedCount = l.run.stats.Processed
	s.SucceededCount = l.run.stats.Succeeded
	s.SkippedCount = l.run.stats.Skipped
	sameEvent := s.UpdatedAt != "" && l.analysis.UpdatedAt == s.UpdatedAt && l.analysis.Stage == s.Stage
	l.run.analysis = s
	l.run.currentStep = s.Stage
	l.run.progressMessage = ""
	l.run.mu.Unlock()
	l.analysis = s
	l.mu.Unlock()
	if !sameEvent {
		l.logEvent(s.Stage, s.Phase, s.Reason, time.Time{}, s.DurationMS, s.PositionID, "", s.FailureDiagnostics, false)
	}
}

// AnalysisStatus 返回当前运行的阶段副本。
func (l *runLogger) AnalysisStatus(task string) *shared.AnalysisStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.analysis
	return &s
}

// ResetAnalysis 清除当前可见状态，历史事件已单独保存在云端。
func (l *runLogger) ResetAnalysis(task string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.analysis = shared.AnalysisStatus{}
	l.run.mu.Lock()
	l.run.analysis = shared.AnalysisStatus{}
	l.run.mu.Unlock()
}

// logEvent 用独立稳定编号记录一次真实事件，持久层失败则终止继续执行网页操作。
func (l *runLogger) logEvent(title, status, description string, began time.Time, measured *int64, eventPosition, eventConversation string, details []failurediag.Detail, safeAI bool) {
	l.logEventWithError(title, status, description, began, measured, eventPosition, eventConversation, details, safeAI, nil)
}

// logEventWithError 保留实际错误链用于排错，复用统一凭据脱敏并限制长度，不记录命令入参或聊天正文。
func (l *runLogger) logEventWithError(title, status, description string, began time.Time, measured *int64, eventPosition, eventConversation string, details []failurediag.Detail, safeAI bool, cause error) {
	l.mu.Lock()
	conversation, position := l.conversation, l.position
	l.mu.Unlock()
	if title == "server_run_stopped" {
		// 后台工作可以仍在执行，整个任务的最终失败只采用该错误自己携带的岗位范围。
		conversation, position = "", ""
	}
	if eventPosition != "" {
		if eventPosition != position {
			conversation = ""
		}
		position = eventPosition
		if eventConversation != "" {
			conversation = eventConversation
		}
	}
	now := time.Now().UTC()
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		l.run.fail("云端没能保存操作记录，请检查连接后重新启动。")
		return
	}
	event := map[string]any{"run_id": l.run.id, "position_id": position, "conversation_id": conversation, "title": title, "status": status, "description": description, "occurred_at": now}
	if cause != nil {
		// AI和业务诊断已有明确安全证据；浏览器只保留真实设备返回的错误，未知业务错误仍不带出私人正文。
		var remote *replybridge.RemoteError
		message := ai.SafeRequestErrorSummary(cause)
		if message == "" && len(details) > 0 {
			message = failurediag.Summary(details)
		}
		if message == "" && errors.As(cause, &remote) {
			message = remote.Error()
		}
		text := []rune(strings.TrimSpace(string(diagnostics.Redact([]byte(message)))))
		if len(text) > 4000 {
			text = append(text[:4000], []rune("…（详情过长，已截断）")...)
		}
		if len(text) > 0 {
			event["error_detail"] = string(text)
		}
	}
	if len(details) > 0 {
		event["failure_diagnostics"] = details
		if !safeAI {
			event["description"] = failurediag.Summary(details)
		}
	}
	if measured != nil {
		event["duration_ms"] = *measured
	} else if !began.IsZero() && status != "start" {
		event["duration_ms"] = now.Sub(began).Milliseconds()
	}
	eventID := hex.EncodeToString(id)
	var notice *cloud.AutoReplyFailureNotice
	if len(details) > 0 && position != "" {
		// 将编号、权威事件写入以及可见顺序串行化，后发的游标不能越过尚未提交的故障。
		l.run.failureMu.Lock()
		defer l.run.failureMu.Unlock()
		sequence := l.run.failureSequence + 1
		notice = &cloud.AutoReplyFailureNotice{Sequence: sequence, PositionID: position, Status: status, Step: title, At: now, Details: details}
		eventID = fmt.Sprintf("failure:%s:%020d", l.run.id, sequence)
		event["failure_sequence"] = sequence
		event["failure_machine"] = l.run.scope.machine
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := l.run.client.ServerAutoReplyTransaction(ctx, l.run.cred, func(tx *storage.AutoReplyTx) error {
		_, err := tx.ServerLedger("runtime_events", eventID, event)
		return err
	}); err != nil {
		l.run.fail("云端没能保存操作记录，请检查连接后重新启动。")
		return
	}
	if notice != nil {
		l.run.rememberFailure(*notice)
	} else if cause == nil && len(details) == 0 && position != "" {
		duration, _ := event["duration_ms"].(int64)
		l.run.rememberProgress(position, title, status, description, now, duration)
	}
}

// UpdateReplyStats 发布流程实际计数，不从事件标题推测成功或失败次数。
func (l *runLogger) UpdateReplyStats(stats shared.Stats) {
	l.run.mu.Lock()
	defer l.run.mu.Unlock()
	l.run.stats = stats
}

// Progress 更新云端运行的中文进度，不覆盖内部故障阶段，也不为每轮空闲轮询重复写审计记录。
func (l *runLogger) Progress(_ string, message string) {
	l.run.mu.Lock()
	defer l.run.mu.Unlock()
	l.run.progressMessage = message
}

// rememberFailure 在权威事件持久化后给发起设备留一份有限的排障小票，不将其作为业务数据。
func (r *activeRun) rememberFailure(n cloud.AutoReplyFailureNotice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failureSequence = n.Sequence
	if len(r.failureNotices) >= 1000 {
		copy(r.failureNotices, r.failureNotices[1:])
		r.failureNotices = r.failureNotices[:999]
	}
	r.failureNotices = append(r.failureNotices, n)
}

// rememberProgress 只在云端事件持久化成功后按真实岗位生成有限的设备摘要，绝不下发原始描述。
func (r *activeRun) rememberProgress(position, title, status, description string, at time.Time, duration int64) {
	step := title
	switch title + ":" + status {
	case "online_profile:unavailable":
		step = "online_unavailable"
	case "ai:loading":
		// 同一轮接待可能多次调用工具，只在第一轮分析时提示。
		if description != "AI 正在分析第1轮" {
			return
		}
		step = "ai_started"
	case "ai_response:success":
		// 仅由已落库的慢请求回调发送，不含原始响应。
	case "resume_ai:loading":
		step = "resume_ai_started"
	case "tool:error":
		step = "tool_failed"
	case "goal_followup:result", "silent:result", "manual:result", "waiting_hr_silent:result", "message_changed:result":
		// 追问只在确认回执后报告，静默、转人工和新消息打断均不作为发送成功。
	case "resume_ai:result", "resume_deferred:result", "resume_review_deferred:result", "resume_exhausted:result", "resume_review_exhausted:result":
		// 仅镜像流程报告的最终状态，带诊断的独立 warning 由故障通道处理。
	case "tool:loading":
		switch {
		case strings.HasPrefix(description, "AI 正在修正参数"):
			step = "tool_retry"
		case strings.HasPrefix(description, "AI 工具完成："):
			name, _, ok := strings.Cut(strings.TrimPrefix(description, "AI 工具完成："), "，结果 ")
			if !ok {
				return
			}
			step = "tool:" + name
		default:
			return
		}
	case "sync:loading", "online_profile:success", "online_only:result", "resume_requested:success", "resume_saved:result", "resume_published:result", "reply:result", "resume_review:result", "sent:result":
	default:
		return
	}
	if position == "" || cloud.ProgressLabel(step) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progressSequence++
	if len(r.progressNotices) >= 128 {
		r.progressNotices = r.progressNotices[1:]
	}
	r.progressNotices = append(r.progressNotices, cloud.AutoReplyProgressNotice{Sequence: r.progressSequence, PositionID: position, Step: step, At: at, DurationMS: duration})
}

// nextPayload 根据本设备已落盘游标返回最近千条安全故障，兼容旧请求，并在已停止的任务上完成最后补领。
func (r *activeRun) nextPayload(command any, running bool, after *int64, progress ...*int64) map[string]any {
	result := map[string]any{"ok": true, "running": running, "command": command}
	if after == nil {
		return result
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(progress) > 0 && progress[0] != nil {
		for i, n := range r.progressNotices {
			if n.Sequence > *progress[0] {
				result["progress"] = append([]cloud.AutoReplyProgressNotice(nil), r.progressNotices[i:]...)
				break
			}
		}
	}
	for i, n := range r.failureNotices {
		if n.Sequence > *after {
			result["failures"] = append([]cloud.AutoReplyFailureNotice(nil), r.failureNotices[i:]...)
			break
		}
	}
	return result
}
