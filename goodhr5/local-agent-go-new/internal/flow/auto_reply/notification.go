// Package auto_reply 本文件负责无法唯一确认或不应自动回答时通知 HR，通知失败不暂停其他候选人。
package auto_reply

import (
	"context"
	"fmt"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// notifyUnresolved 发送幂等人工接管通知，补充类提醒携带已登记的待确认问题编号。
func (f *Flow) notifyUnresolved(ctx context.Context, prepared shared.PreparedTask, position cloud.AutoReplyPositionSnapshot, conversation cloud.AutoReplyConversation, snapshot model.AutoReplyConversationSnapshot, reason string, reasonKey string, basedOnMessageKey string, questionIDs ...string) error {
	// 未匹配岗位没有合法的岗位收件人，保留工作台人工接管记录，不向岗位邮件队列提交空编号。
	if reasonKey != "position_unresolved" || strings.TrimSpace(position.Position.ID) != "" {
		if err := f.queueHandoffNotification(ctx, prepared, position, conversation, snapshot, reason, reasonKey, basedOnMessageKey, questionIDs...); err != nil {
			return err
		}
	}
	stage := "manual"
	if reasonKey == "missing_recruitment_info" {
		stage = "waiting_hr"
		if silentHandoff(position.Config) {
			stage = "waiting_hr_silent"
		}
	}
	shared.ReportAnalysis(f.Logger, prepared.Request.TaskID, shared.AnalysisStatus{
		PositionID: position.Position.ID, Kind: "auto_reply", Phase: "result", Stage: stage, Terminal: true,
		CandidateName: snapshot.CandidateName, Accepted: boolPointer(false), Reason: reason,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	return nil
}

// queueHandoffNotification 为已有归属的岗位登记一次通知，未送达时保留重试信息。
func (f *Flow) queueHandoffNotification(ctx context.Context, prepared shared.PreparedTask, position cloud.AutoReplyPositionSnapshot, conversation cloud.AutoReplyConversation, snapshot model.AutoReplyConversationSnapshot, reason string, reasonKey string, basedOnMessageKey string, questionIDs ...string) error {
	latestMessage := ""
	for index := len(snapshot.Messages) - 1; index >= 0; index-- {
		if strings.EqualFold(strings.TrimSpace(snapshot.Messages[index].Direction), "candidate") {
			latestMessage = snapshot.Messages[index].TextContent
			break
		}
	}
	result, err := f.Cloud.NotifyAutoReplyManualHandoff(context.WithoutCancel(ctx), credentials(prepared), cloud.AutoReplyNotification{
		ConversationID: conversation.ID, PositionID: position.Position.ID,
		BasedOnMessageKey: basedOnMessageKey, ReasonKey: reasonKey,
		CandidateName: snapshot.CandidateName, Gender: snapshot.Gender,
		PlatformID: prepared.Platform.ID, Reason: reason, LatestMessage: latestMessage, QuestionIDs: questionIDs,
	})
	if err != nil {
		stage := "notify_manual_handoff"
		if result.Queued {
			stage = "handoff_notice_pending"
		}
		if result.Queued && reasonKey == "missing_recruitment_info" {
			stage = "awaiting_hr_notice"
		}
		f.log(prepared.Request.TaskID, stage, "warning", time.Now(), err)
		if !result.Queued {
			return fmt.Errorf("人工协助通知尚未入队，已保留待处理消息：%w", err)
		}
	}
	if !result.EmailSent && !result.Queued {
		return fmt.Errorf("人工协助通知尚未送达，已保留待处理消息供重试")
	}
	if result.Warning != "" {
		stage := "handoff_notice_pending"
		if reasonKey == "missing_recruitment_info" {
			stage = "awaiting_hr_notice"
		}
		f.log(prepared.Request.TaskID, stage, "warning", time.Now(), fmt.Errorf("%s", result.Warning))
	}
	return nil
}
