// 本文件负责开聊后的追加招呼语、资料索要和关闭聊天窗口，已开聊记录不会因追加失败而回滚。
package greeting

import (
	"context"
	"errors"
	"fmt"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// followupTimeout 限制确认会话、首次消息与索要资料的总耗时。单个浏览器请求仍遵循原有超时。
const followupTimeout = time.Minute

// finishGreeting 只处理已确认开聊的候选人。未确认消息时禁止追加动作或重新开聊。
func (f *Flow) finishGreeting(ctx context.Context, prepared shared.PreparedTask, runtime model.Runtime, candidate model.Candidate, greetMessage string, requestInfo bool, infoRequest model.CandidateInfoRequest) error {
	var skipped bool
	if requestInfo || greetMessage != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		conversationReady := true
		startedAt := time.Now()
		if err := runtime.EnsureCandidateConversation(ctx, f.Browser, prepared.Platform, candidate); err != nil {
			if shared.ShouldStopTaskImmediately(err) {
				return err
			}
			conversationReady = false
			f.log(prepared.Request.TaskID, "ensure_candidate_conversation", "warning", startedAt, err)
			f.reportPageDiagnostics(ctx, prepared.Request.TaskID, "确认候选人聊天框失败")
		} else {
			f.log(prepared.Request.TaskID, "ensure_candidate_conversation", "success", startedAt, nil)
		}
		// 先发招呼语，再索要资料；邀投递失败或弹出确认层不能吞掉已配置的首次消息。
		if conversationReady && greetMessage != "" {
			shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), "正在发送打招呼消息", "running", nil)
			startedAt = time.Now()
			if err := runtime.SendCandidateMessage(ctx, f.Browser, prepared.Platform, candidate, greetMessage); err != nil {
				skipped = errors.Is(err, model.ErrGreetingDraftSkipped)
				f.log(prepared.Request.TaskID, "send_candidate_message", "failed", startedAt, err)
				if shared.ShouldStopTaskImmediately(err) {
					return err
				}
				conversationReady = false
				shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), "已开聊，招呼语未确认，请查看聊天记录，避免重复发送", "failed", err)
				f.reportPageDiagnostics(ctx, prepared.Request.TaskID, "发送候选人消息失败")
			} else {
				f.log(prepared.Request.TaskID, "send_candidate_message", "success", startedAt, nil)
				shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), "打招呼消息已发送", "success", nil)
			}
		}
		if conversationReady && requestInfo {
			startedAt = time.Now()
			if err := runtime.RequestCandidateInfo(ctx, f.Browser, prepared.Platform, candidate, infoRequest); err != nil {
				if shared.ShouldStopTaskImmediately(err) {
					return err
				}
				f.log(prepared.Request.TaskID, "request_candidate_info", "warning", startedAt, err)
				f.reportPageDiagnostics(ctx, prepared.Request.TaskID, "索要候选人资料失败")
			} else {
				f.log(prepared.Request.TaskID, "request_candidate_info", "success", startedAt, nil)
			}
		}
	}
	// 每次成功发送都清理弹层，即使没有索要资料或追加消息；多层关闭共用完整预算。
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	startedAt := time.Now()
	if err := runtime.CloseCandidateConversation(cleanupCtx, f.Browser, prepared.Platform, candidate); err != nil {
		if skipped {
			cleanupCancel()
			return fmt.Errorf("招呼语输入超时后聊天窗口未确认关闭，已停止：%w", errors.Join(model.ErrCandidateDetailCleanupFailed, err))
		}
		if shared.ShouldStopTaskImmediately(err) {
			cleanupCancel()
			return err
		}
		f.log(prepared.Request.TaskID, "close_candidate_conversation", "warning", startedAt, err)
		f.reportPageDiagnostics(cleanupCtx, prepared.Request.TaskID, "关闭候选人聊天框失败")
	} else {
		f.log(prepared.Request.TaskID, "close_candidate_conversation", "success", startedAt, nil)
	}
	cleanupCancel()
	return nil
}
