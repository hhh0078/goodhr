// 本文件让云端试答通过实际运行时的岗位快照协议构造提示词，不导出工具或招聘动作。
package cloudruntime

import (
	"encoding/json"

	"goodhr5/local-agent-go-new/internal/flow/auto_reply"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
)

// ReplyFactRules 复用真实自动回复的事实核对规则。
const ReplyFactRules = auto_reply.ReplyFactRules

// ReplyPositionPrompt 按云端执行进程相同的字段协议读取试答快照，只输出允许交给模型的资料。
func ReplyPositionPrompt(data []byte) (string, error) {
	var snapshot cloud.AutoReplyPositionSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return "", err
	}
	return auto_reply.PositionPromptJSON(snapshot)
}
