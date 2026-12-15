// Package cloud 本文件连接服务器自动回复编排服务，本机仅领取浏览器动作和提交观察结果。
package cloud

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// AutoReplyProgressNotice 是岗位日志的脱敏摘要，只传固定事件编号，不包含简历、工具入参或消息内容。
type AutoReplyProgressNotice struct {
	Sequence   int64     `json:"sequence"`
	PositionID string    `json:"position_id"`
	Step       string    `json:"step"`
	At         time.Time `json:"at"`
	DurationMS int64     `json:"duration_ms,omitempty"`
}

// ProgressLabel 仅接受两端约定的固定标签，升级期间忽略不认识的步骤。
func ProgressLabel(step string) string {
	switch step {
	case "sync":
		return "已同步聊天记录，正在核对简历"
	case "online_profile":
		return "在线简历已保存到系统"
	case "ai_started":
		return "AI 开始分析，正在核对聊天和岗位要求"
	case "ai_response":
		return "这次 AI 请求等得有点久，已收到结果"
	case "online_unavailable":
		return "未读到在线简历，继续处理聊天"
	case "resume_ai_started":
		return "AI 正在整理附件简历"
	case "resume_ai":
		return "AI 已提取简历字段，正在保存"
	case "resume_deferred":
		return "简历处理暂未完成，稍后再试，岗位问答继续"
	case "resume_review_deferred":
		return "简历已整理，沟通目标暂未复核通过，稍后再试"
	case "resume_exhausted":
		return "简历已尝试三次，请检查附件，岗位问答继续"
	case "resume_review_exhausted":
		return "简历已整理，沟通目标仍未复核通过，请人工核对"
	case "resume_saved":
		return "已保存附件和整理结果"
	case "resume_published":
		return "简历库已确认收到简历"
	case "online_only":
		return "在线简历已入库，这张卡片没有附件"
	case "resume_requested":
		return "已索要附件简历，已核对发送回执"
	case "tool:查看岗位和候选人", "tool:查看聊天记录", "tool:查看简历", "tool:查看确认项", "tool:更新确认项", "tool:核对简历状态", "tool:删除沟通目标", "tool:准备回复", "tool:提交资料建议", "tool:转人工", "tool:完成简历补审":
		return "AI 工具已执行 · " + strings.TrimPrefix(step, "tool:")
	case "tool_retry":
		return "AI 正在修正工具参数"
	case "tool_failed":
		return "这次工具调用没通过，请查看候选人处理记录"
	case "goal_followup":
		return "已发送一条追问并确认回执"
	case "silent":
		return "本轮按设置不发文字"
	case "manual":
		return "本轮需要人工核对，请查看候选人处理记录"
	case "waiting_hr_silent":
		return "已登记待补充问题，本轮没有给候选人发消息"
	case "message_changed":
		return "聊天有变化，已放弃原来的回复"
	case "reply":
		return "AI 已拟好回复，等待发送核对"
	case "resume_review":
		return "简历补审完成"
	case "sent":
		return "本轮回复处理完成"
	}
	return ""
}

// AutoReplyFailureNotice 只把服务器已经审计的安全故障分类交给发起设备，排障日志不携带候选人资料。
type AutoReplyFailureNotice struct {
	Status     string               `json:"status"`
	Sequence   int64                `json:"sequence"`
	PositionID string               `json:"position_id"`
	Step       string               `json:"step"`
	At         time.Time            `json:"at"`
	Details    []failurediag.Detail `json:"failure_diagnostics"`
}

// AutoReplyRuntimeRequest 在已认证设备下调用服务器运行接口，不走本机业务仓储。
func (c *Client) AutoReplyRuntimeRequest(ctx context.Context, credentials AgentCredentials, action string, input, output any) error {
	switch action {
	case "start", "stop", "status", "next", "complete", "retry-reports":
	default:
		return fmt.Errorf("未知云端自动回复操作")
	}
	if err := validateAutoReplyCredentials(credentials); err != nil {
		return err
	}
	return c.doWithMachineID(ctx, http.MethodPost, "/api/auto-reply/runtime/"+action, credentials.Token, credentials.MachineID, input, output)
}
