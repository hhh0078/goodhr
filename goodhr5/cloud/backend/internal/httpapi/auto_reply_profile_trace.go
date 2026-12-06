// 本文件只处理自动回复在线简历的单对象协议及当前账号可见的脱敏请求与返回。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// unwrapOnlineProfileJSON 仅接受单一代码框包裹的完整对象，保留上游用量和其余字段。
func unwrapOnlineProfileJSON(raw []byte) []byte {
	wire, err := readAIWire(raw)
	if err != nil || len(wire.Arguments) != 0 {
		return raw
	}
	text := strings.TrimSpace(wire.Content)
	first, rest, ok := strings.Cut(text, "\n")
	if !ok || !strings.HasSuffix(rest, "```") {
		return raw
	}
	switch strings.ToLower(strings.TrimSpace(first)) {
	case "```json", "```":
	default:
		return raw
	}
	object := strings.TrimSpace(strings.TrimSuffix(rest, "```"))
	if !strings.HasPrefix(object, "{") || !json.Valid([]byte(object)) {
		return raw
	}
	var envelope map[string]json.RawMessage
	var choices []map[string]json.RawMessage
	var message map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil || json.Unmarshal(envelope["choices"], &choices) != nil || len(choices) != 1 || json.Unmarshal(choices[0]["message"], &message) != nil || message == nil {
		return raw
	}
	message["content"], _ = json.Marshal(object)
	choices[0]["message"], _ = json.Marshal(message)
	envelope["choices"], _ = json.Marshal(choices)
	result, err := json.Marshal(envelope)
	if err != nil {
		return raw
	}
	return result
}

type onlineProfileTrace struct {
	Attempts []profileExchange `json:"attempts"`
}

type profileExchange struct {
	Attempt  int             `json:"attempt"`
	Status   int             `json:"http_status"`
	Request  json.RawMessage `json:"request"`
	Response string          `json:"response"`
	Reason   string          `json:"reason"`
	Detail   string          `json:"detail,omitempty"`
}

// onlineProfileRequest 只复制模型参数和固定输出合同，图片只记录类型和编码长度。
func onlineProfileRequest(payload []byte, model string, credentials ...string) json.RawMessage {
	var req struct {
		Model          string  `json:"model"`
		Stream         bool    `json:"stream"`
		Temperature    float64 `json:"temperature"`
		EnableThinking *bool   `json:"enable_thinking,omitempty"`
		Format         struct {
			Type string `json:"type"`
		} `json:"response_format"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(payload, &req) != nil {
		return json.RawMessage(`{}`)
	}
	req.Model = redactAIErrorText(model, nil, credentials...)
	for i := range req.Messages {
		msg := &req.Messages[i]
		if msg.Role == "system" {
			var prompt string
			_ = json.Unmarshal(msg.Content, &prompt)
			prompt = redactAIErrorText(prompt, nil, credentials...)
			if len(prompt) > 8000 {
				prompt, _ = clipAIErrorText(prompt, 8000)
				prompt += "…（已截断）"
			}
			msg.Content, _ = json.Marshal(prompt)
			continue
		}
		var parts []struct {
			Type  string `json:"type"`
			Text  string `json:"text,omitempty"`
			Image *struct {
				URL string `json:"url"`
			} `json:"image_url,omitempty"`
		}
		_ = json.Unmarshal(msg.Content, &parts)
		for j := range parts {
			part := &parts[j]
			if part.Image != nil {
				kind := "图片"
				if strings.HasPrefix(part.Image.URL, "data:image/png;") {
					kind = "PNG"
				}
				if strings.HasPrefix(part.Image.URL, "data:image/jpeg;") {
					kind = "JPEG"
				}
				part.Image.URL = fmt.Sprintf("[%s 已隐藏，编码长度 %d]", kind, len(part.Image.URL))
			}
			if part.Text != "" && part.Text != "请读取这些当前候选人在线简历截图的全部可见文字和明确基础信息。" {
				part.Text = "[动态内容已隐藏]"
			}
		}
		msg.Content, _ = json.Marshal(parts)
	}
	out, _ := json.Marshal(req)
	return out
}

var profileToken = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|[\p{L}\p{N}_@.+/-]+`)

// onlineProfileResponse 保留原始换行、反引号、字段及结构错误，遮盖个人字段和无法确认来源的自由文本。
func onlineProfileResponse(text string) string {
	if text == "" {
		return "未收到模型正文"
	}
	text, cut := clipAIErrorText(text, 24<<10)
	safe := profileToken.ReplaceAllStringFunc(text, func(token string) string {
		switch token {
		case `"candidate_name"`, `"gender"`, `"age"`, `"education_level"`, `"earliest_company_name"`, `"earliest_company_year"`, `"earliest_school_name"`, `"earliest_school_year"`, `"raw_text"`, `""`, "null", "false", "true", "json", "JSON":
			return token
		}
		if strings.HasPrefix(token, "\"") {
			return `"[已隐藏]"`
		}
		if _, err := strconv.Atoi(token); err == nil && len(token) <= 4 {
			return token
		}
		return "[已隐藏]"
	})
	if cut {
		safe += "…（已截断）"
	}
	return safe
}

// record 逐次绑定实际主备模型、错误和去除代码框之前的原始格式，禁止把正文写入通用请求日志。
func (t *onlineProfileTrace) record(event serverAIAttemptEvent, payload, raw []byte, credentials ...string) {
	wire, err := readAIWire(raw)
	text := wire.Content
	if (err != nil || !wire.HasChoices) && len(raw) > 0 {
		text = string(raw)
	}
	t.Attempts = append(t.Attempts, profileExchange{Attempt: event.ServerAttempt, Status: event.HTTPStatus, Request: onlineProfileRequest(payload, event.Model, credentials...), Response: onlineProfileResponse(text), Reason: event.Reason, Detail: event.ErrorDetail})
}

// save 只补充已认证账号、同一请求的开始日志，清空日志后不补建，普通岗位和公开分享不携带简历请求。
func (t *onlineProfileTrace) save(db *sql.DB, email, requestID string) {
	if requestID == "" || db == nil || len(t.Attempts) == 0 {
		return
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.ExecContext(ctx, `UPDATE auto_reply_logs l SET payload=jsonb_set(l.payload,'{profile_trace}',$3::jsonb)
        FROM users u WHERE l.tenant_id=u.tenant_id AND l.user_id=u.id AND u.email=$1
        AND l.payload->>'title'='ai_request_attempt' AND l.payload#>>'{ai_request_attempt,operation}'='AI 在线简历识别'
        AND l.payload#>>'{ai_request_attempt,layer}'='client' AND l.payload#>>'{ai_request_attempt,phase}'='start'
        AND l.payload#>>'{ai_request_attempt,client_request_id}'=$2 AND NOT l.payload ? 'profile_trace'`, email, requestID, string(raw))
	if err != nil {
		log.Printf("在线简历诊断写入失败 request_id=%s", requestID)
	}
}
