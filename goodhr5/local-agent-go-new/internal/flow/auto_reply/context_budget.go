// Package auto_reply 本文件整理云端自动回复上下文，保留完整业务正文并移除重复资料。
package auto_reply

import (
	"fmt"

	"goodhr5/local-agent-go-new/internal/integration/cloud"
)

// prepareReplyContext 复制模型输入，保留收到的完整岗位、简历及历史消息，剔除重复正文和非对话字段。
func prepareReplyContext(input ReplyContext) (ReplyContext, error) {
	result := input
	result.PhoneContact = inspectPhoneContact(input)
	result.InfoContact = inspectInfoContacts(input)
	result.ConfirmationItems = dialogueConfirmations(input.Position, input.Conversation.ID, input.ConfirmationItems)
	result.Messages = append([]cloud.AutoReplyMessage(nil), input.Messages...)
	result.PendingMessages = append([]cloud.AutoReplyMessage(nil), input.PendingMessages...)
	if len(result.PendingMessages) == 0 && !input.ConditionsOnly {
		latest, found := findBasedOnMessage(result.Messages, result.BasedOnMessageKey)
		if !found {
			return result, fmt.Errorf("本轮候选人消息暂时没有读完整，请重新读取后再回复")
		}
		result.PendingMessages = []cloud.AutoReplyMessage{latest}
	}
	// 证据验证和模型共用同一份可见消息，不允许引用未给模型看的历史。
	present := make(map[string]bool, len(result.Messages))
	for _, message := range result.Messages {
		present[firstNonEmpty(message.PlatformMessageID, message.Fingerprint, message.ID)] = true
	}
	for _, message := range result.PendingMessages {
		key := firstNonEmpty(message.PlatformMessageID, message.Fingerprint, message.ID)
		if !present[key] {
			result.Messages = append(result.Messages, message)
			present[key] = true
		}
	}
	if input.ConditionsOnly {
		_, found := findBasedOnMessage(input.Messages, input.BasedOnMessageKey)
		if !found {
			return result, fmt.Errorf("简历补审缺少来源消息，暂时不能继续")
		}
	}
	result.CandidateState.Attachments = nil
	result.CandidateState.RecentMessageKeys = nil
	result.CandidateState.Conversation = nil
	result.CandidateState.Identity = nil
	if input.CandidateState.Candidate != nil {
		candidate := *input.CandidateState.Candidate
		if candidate.OnlineProfile != nil {
			cache := *candidate.OnlineProfile
			cache.Profile.Screenshots = nil
			// 相同在线正文只给模型一次；不改变服务器缓存或真实附件原文。
			if !candidate.ResumeStructured && candidate.RawText == candidate.OnlineProfile.Profile.RawText {
				candidate.RawText = ""
			}
			if candidate.BasicInfo == candidate.OnlineProfile.Profile.RawText {
				candidate.BasicInfo = ""
			}
			candidate.OnlineProfile = &cache
		}
		candidate.Communications = nil
		candidate.AvatarURL = ""
		result.CandidateState.Candidate = &candidate
	}
	return result, nil
}
