// 本文件统一自动回复设置助手、岗位条件生成和模拟回答的 AI 错误，避免暴露上游原文。
package httpapi

import (
	"errors"
	"net/http"
)

// writeReplyAIError 根据上游状态区分站内余额、套餐、外部账户和模型故障，避免将上游 401 当作网站登录失效。
func (s *AutoReplyService) writeReplyAIError(w http.ResponseWriter, err error, req aiConfigRequest, email, code, message string) {
	status, code, message := s.replyAIErrorDetails(err, req, email, code, message)
	writeAutoReplyError(w, status, code, message)
}

// replyAIErrorDetails 为即时请求与可重试的待补充记录提供相同的错误分类，不返回模型原文。
func (s *AutoReplyService) replyAIErrorDetails(err error, req aiConfigRequest, email, code, message string) (int, string, string) {
	status := http.StatusBadGateway
	var failure *serverAIRequestError
	var upstream int
	var reason string
	if errors.As(err, &failure) {
		upstream, reason = failure.Status, failure.Reason
	}
	switch {
	case upstream == http.StatusPaymentRequired:
		status, code, message = http.StatusPaymentRequired, "AI_BALANCE_INSUFFICIENT", "当前 AI 服务的可用额度不足，请检查服务商账户，或先在左侧手动填写。"
		if s != nil && isCurrentSiteAIURL(req.BaseURL) {
			message = timeAwareBalanceMessage(s.aiWallet, email, "AI 余额不足，充值后就能继续。你也可以先在左侧手动填写。")
		}
	case upstream == http.StatusRequestTimeout || upstream == http.StatusGatewayTimeout || aiProxyReason(err, reason) == "timeout":
		status, code, message = http.StatusGatewayTimeout, "AI_TIMEOUT", "AI 回答超时了，请稍后再试。"
	case upstream == http.StatusUnauthorized || upstream == http.StatusForbidden || upstream == http.StatusNotFound || reason == "model_unavailable":
		status, code, message = http.StatusConflict, "AI_CONFIG_INVALID", "当前 AI 接口或模型不可用，请在个人配置里检查接口地址、密钥和模型权限。"
	case upstream == http.StatusTooManyRequests:
		status, code, message = http.StatusTooManyRequests, "AI_RATE_LIMITED", "AI 请求过于频繁，请稍后再试。"
	case reason == "model_json_invalid" || reason == "response_json_invalid" || reason == "empty_content":
		code, message = "AI_RESULT_INVALID", "AI 没有返回可用的内容，请再试一次。"
	}
	return status, code, message
}
