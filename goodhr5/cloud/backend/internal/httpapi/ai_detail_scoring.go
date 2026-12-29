// 本文件识别本地程序发起的候选人初筛与详情评分，控制主站输出格式与详情等待时间。
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

var errDetailPrimaryDeadline = errors.New("候选人详情评分主模型等待达到90秒")

// candidateScoringKind 优先使用内置请求类型。兼容 6.3.5 的固定两条消息协议，不能仅凭简历正文中的某个词判定。
func candidateScoringKind(header http.Header, payload []byte) string {
	if header.Get("X-GoodHR-Online-Profile") != "" {
		return ""
	}
	if v := header.Get("X-GoodHR-Scoring"); v != "" {
		if v == "detail" || v == "preview" {
			return v
		}
		return ""
	}
	if !strings.HasPrefix(header.Get(aiClientRequestIDHeader), "airq_") || !strings.HasPrefix(header.Get(aiAnalysisGroupIDHeader), "aigr_") {
		return ""
	}
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(payload, &req) != nil || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		return ""
	}
	var system, text string
	if json.Unmarshal(req.Messages[0].Content, &system) != nil || !strings.Contains(system, "岗位要求中的硬性条件权重最高") || !strings.Contains(system, "保留该项大部分分值") {
		return ""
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
			return ""
		}
		text = first.Text
	} else if json.Unmarshal(raw, &text) != nil {
		return ""
	}
	if !strings.HasPrefix(text, "岗位要求：\n") || strings.Count(text, "\n\n候选人信息：\n候选人：") != 1 {
		return ""
	}
	_, info, _ := strings.Cut(text, "\n\n候选人信息：\n候选人：")
	_, body, ok := strings.Cut(info, "\n")
	switch {
	case ok && strings.HasPrefix(body, "摘要：") && strings.Contains(body, "\n详情："):
		return "detail"
	case ok && strings.HasPrefix(body, "候选人基础信息："):
		return "preview"
	}
	return ""
}

// scoringJSONBody 仅给验证过的主站模型补充单对象输出要求，不覆盖调用方格式或工具协议。
func scoringJSONBody(body []byte, model string) ([]byte, bool) {
	if model != "deepseek-v4.1-flash-1017" {
		return body, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil || fields["response_format"] != nil || fields["tools"] != nil || fields["functions"] != nil {
		return body, false
	}
	fields["response_format"] = json.RawMessage(`{"type":"json_object"}`)
	updated, err := json.Marshal(fields)
	if err != nil {
		return body, false
	}
	return updated, true
}
