// Package auto_reply 本文件恢复失败的简历步骤；复用会话待办与原 AI 循环，已回答的消息绝不再次发送。
package auto_reply

import (
	"context"
	"fmt"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// reconcileOnlineCards 修正历史卡片的本轮视图。只有同源在线档案已入库且没有附件证据时，才撤下误登记的下载待办。
func (f *Flow) reconcileOnlineCards(ctx context.Context, prepared shared.PreparedTask, conversation *cloud.AutoReplyConversation, snapshot *model.AutoReplyConversationSnapshot, state cloud.AutoReplyCandidateState, messages []cloud.AutoReplyMessage) error {
	retry := conversation.ResumeRetry
	matched := false
	var storedID string
	for i, m := range messages {
		if m.Direction != "candidate" || (m.MessageType != "resume" && m.MessageType != "card") || !platform.OnlineOnlyResumeCard(prepared.Platform.ID, m.CardContent) {
			continue
		}
		messages[i].MessageType = "card"
		source := firstNonEmpty(m.PlatformMessageID, m.Fingerprint)
		if source == "" {
			continue
		}
		if source == snapshot.ResumeSourceMessageID {
			snapshot.ResumeCardAvailable, snapshot.ResumeSourceMessageID = false, ""
		}
		if retry != nil && source == retry.SourceMessageID {
			matched = true
			storedID = m.ID
		}
	}
	if !matched || state.Candidate == nil || state.Candidate.OnlineProfile == nil || state.Candidate.OnlineProfile.CandidateID == "" ||
		state.Candidate.OnlineProfile.SourceKey == "" || state.Candidate.ResumeSourceMessageID == retry.SourceMessageID {
		return nil
	}
	for _, attachment := range state.Attachments {
		// 待办使用平台消息键，上传成功的附件使用服务器消息编号。两种来源都必须保留。
		if attachment.SourceMessageID == retry.SourceMessageID || storedID != "" && attachment.SourceMessageID == storedID {
			return nil
		}
	}
	if err := f.Cloud.FinishAutoReplyResumeRetry(ctx, credentials(prepared), conversation.ID, retry.SourceMessageID, true, ""); err != nil {
		return fmt.Errorf("核对在线简历待办失败：%w", err)
	}
	conversation.ResumeRetry = nil
	return nil
}

// autoReplyResumeRetryDue 判断服务器简历待办是否到期；三次自动尝试耗尽后保留错误供人工检查。
func autoReplyResumeRetryDue(retry *cloud.AutoReplyResumeRetry, now time.Time) bool {
	return retry != nil && retry.Attempts < 3 && !retry.NextAttemptAt.After(now)
}

// beginResumeRetry 在浏览器采集和 AI 付费调用之前记录次数及退避时间，进程中断也不会每轮立即重试。
func (f *Flow) beginResumeRetry(ctx context.Context, prepared shared.PreparedTask, conversation *cloud.AutoReplyConversation, sourceID string) (bool, error) {
	saved, claimed, err := f.Cloud.ClaimAutoReplyResumeRetry(ctx, credentials(prepared), conversation.ID, sourceID)
	if err != nil {
		return false, fmt.Errorf("保存简历待办失败，尚未继续采集：%w", err)
	}
	*conversation = saved
	return claimed, nil
}

// recordResumeRetryFailure 保存真实原因并显示下一步，不把可延期的简历错误计作问答失败。
func (f *Flow) recordResumeRetryFailure(ctx context.Context, prepared shared.PreparedTask, conversation *cloud.AutoReplyConversation, snapshot model.AutoReplyConversationSnapshot, cause error) error {
	return f.deferResumeTask(ctx, prepared, conversation, snapshot, cause, false)
}

// deferResumeTask 依照已完成的步骤区分资料采集与后续复核，避免将补审失败误报成附件或设备故障。
func (f *Flow) deferResumeTask(ctx context.Context, prepared shared.PreparedTask, conversation *cloud.AutoReplyConversation, snapshot model.AutoReplyConversationSnapshot, cause error, review bool) error {
	if conversation.ResumeRetry == nil {
		return fmt.Errorf("简历失败记录缺少持久待办：%w", cause)
	}
	retry := *conversation.ResumeRetry
	retry.LastError = cause.Error()
	conversation.ResumeRetry = &retry
	err := f.Cloud.FinishAutoReplyResumeRetry(ctx, credentials(prepared), conversation.ID, retry.SourceMessageID, false, cause.Error())
	if err != nil {
		return fmt.Errorf("保存简历失败原因失败：%w", err)
	}
	stage := "resume_deferred"
	if review {
		stage = "resume_review_deferred"
	}
	if retry.Attempts >= 3 {
		stage = "resume_exhausted"
		if review {
			stage = "resume_review_exhausted"
		}
	}
	reason := cloud.ProgressLabel(stage)
	f.log(prepared.Request.TaskID, stage, "warning", time.Now(), cause)
	shared.ReportAnalysis(f.Logger, prepared.Request.TaskID, shared.AnalysisStatus{
		PositionID: conversation.PositionID, Kind: "auto_reply", Phase: "result", Stage: stage,
		CandidateName: snapshot.CandidateName, Reason: reason, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	return nil
}

// reviewRecoveredResume 在新简历证据完成后维护目标；不补答历史，必要时登记并送达一次未问目标。
func (f *Flow) reviewRecoveredResume(ctx context.Context, prepared shared.PreparedTask, runtime model.AutoReplyRuntime, input ReplyContext) error {
	if input.CandidateState.Candidate == nil || !input.CandidateState.Candidate.ResumeStructured {
		return f.recordResumeRetryFailure(ctx, prepared, &input.Conversation, input.PageSnapshot, fmt.Errorf("简历还没有成功结构化，暂不复核推荐条件"))
	}
	if err := f.verifyCurrentReplyConfiguration(ctx, prepared, input.Position); err != nil {
		return err
	}
	before, err := runtime.ReadLatestAutoReplyMessage(ctx, f.Browser, prepared.Platform, input.PageSnapshot)
	if err != nil {
		return err
	}
	beforeKey := firstNonEmpty(before.PlatformMessageID, before.Key, messageFingerprint(before, 0))
	if before.Direction == "candidate" && beforeKey != input.BasedOnMessageKey {
		return nil
	}
	decision, err := f.Responder.Reply(ctx, input)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	validFollowup := input.AllowGoalFollowup && len(decision.Messages) == 1 && decision.Messages[0].Type == "confirmation" && decision.Messages[0].ConfirmationItemID != ""
	if err == nil && (len(decision.Messages) != 0 && !validFollowup || decision.ManualReason != "" || len(decision.Suggestions) != 0) {
		err = fmt.Errorf("本轮仅补审条件，模型没有返回有效的内部复核结果")
	}
	if err != nil {
		return f.deferResumeTask(ctx, prepared, &input.Conversation, input.PageSnapshot, err, true)
	}
	after, err := runtime.ReadLatestAutoReplyMessage(ctx, f.Browser, prepared.Platform, input.PageSnapshot)
	if err != nil {
		return err
	}
	if after.Direction != before.Direction || firstNonEmpty(after.PlatformMessageID, after.Key, messageFingerprint(after, 0)) != beforeKey {
		return nil
	}
	if err = f.verifyCurrentReplyConfiguration(ctx, prepared, input.Position); err != nil {
		return err
	}
	var followup []cloud.AutoReplyGoalFollowup
	if validFollowup {
		followup = append(followup, cloud.AutoReplyGoalFollowup{EventKind: "resume", ContextRevision: cloud.AutoReplyGoalContextRevision(input.Position), PhraseID: decision.Messages[0].PhraseID, ConfirmationItemID: decision.Messages[0].ConfirmationItemID, Content: common.NormalizeAutoReplyOutgoingText(prepared.Platform, decision.Messages[0].Content), ExpectedContentKey: decision.Messages[0].GoalContentKey})
	}
	if input.Conversation.ResumeRetry == nil {
		return fmt.Errorf("新简历复核缺少已领取的证据事件")
	}
	if err = f.Cloud.CommitAutoReplyResumeProposal(ctx, input.Credentials, input.Conversation.ID, input.BasedOnMessageKey, input.Conversation.ResumeRetry.SourceMessageID, cloud.AutoReplyResumeRevision(*input.CandidateState.Candidate), input.Position.Config.Version, decision.ConfirmationUpdates, followup...); err != nil {
		return err
	}
	f.reportResumeStage(prepared, input.Position, input.PageSnapshot.CandidateName, "resume_review", "result", "简历补审结果已保存", !validFollowup)
	// 新目标追问和补审结果同时落账，发送前再核对原页；重启也能恢复这一次事件。
	return f.deliverGoalFollowup(ctx, prepared, runtime, input.Position, input.Conversation, input.PageSnapshot)
}
