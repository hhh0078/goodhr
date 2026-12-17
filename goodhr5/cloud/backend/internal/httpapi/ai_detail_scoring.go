// 本文件识别本地程序发起的候选人详情评分，供有备用模型时限制主模型的单次等待时间。
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

var errDetailPrimaryDeadline = errors.New("候选人详情评分主模型等待达到90秒")

// isDetailScoringRequest 优先使用内置请求类型。兼容 6.3.5 的固定两条消息协议，不能仅凭简历正文中的某个词判定。
func isDetailScoringRequest(header http.Header, payload []byte) bool {
	if v := header.Get("X-GoodHR-Scoring"); v != "" {
		return v == "detail"
	}
	if header.Get("X-GoodHR-Online-Profile") != "" || !strings.HasPrefix(header.Get(aiClientRequestIDHeader), "airq_") || !strings.HasPrefix(header.Get(aiAnalysisGroupIDHeader), "aigr_") {
		return false
	}
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(payload, &req) != nil || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		return false
	}
	var system, text string
	if json.Unmarshal(req.Messages[0].Content, &system) != nil || !strings.Contains(system, "岗位要求中的硬性条件权重最高") || !strings.Contains(system, "保留该项大部分分值") {
		return false
	}
	raw := req.Messages[1].Content
	if len(raw) > 0 && raw[0] == '[' {
		// 图片评分只读第一段文字，不解码后续图片。
		dec := json.NewDecoder(bytes.NewReader(raw))
		var first struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if _, err := dec.Token(); err != nil || dec.Decode(&first) != nil || first.Type != "text" || !dec.More() {
			return false
		}
		text = first.Text
	} else if json.Unmarshal(raw, &text) != nil {
		return false
	}
	if !strings.HasPrefix(text, "岗位要求：\n") || strings.Count(text, "\n\n候选人信息：\n候选人：") != 1 {
		return false
	}
	_, info, _ := strings.Cut(text, "\n\n候选人信息：\n候选人：")
	_, body, ok := strings.Cut(info, "\n")
	return ok && strings.HasPrefix(body, "摘要：") && strings.Contains(body, "\n详情：")
}
