// Package httpapi 本文件按请求轮换主站聊天模型，仅在原模型失效时修复个人设置。
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// builtinChatRoute 只在一次业务请求内使用，当前主站模型同时决定请求正文与计费价格。
type builtinChatRoute struct {
	wallet         *AIWalletService
	email, key     string
	models         []builtinAIModel
	requested      string
	model          builtinAIModel
	original       builtinAIModel
	repair         bool
	triedRequested bool
	next           int
	previous       *AIConfig
}

// newChatRoute 绑定已鉴权用户和本次配置快照。旧客户端传来的失效 ID 不直接发给上游。
func (s *AIWalletService) newChatRoute(cfg builtinAIConfig, requested, email, key string) *builtinChatRoute {
	requested = strings.TrimSpace(requested)
	model, found := cfg.modelByID(requested)
	if !found && len(cfg.Models) != 0 {
		model = cfg.Models[0]
	}
	return &builtinChatRoute{
		wallet: s, email: email, key: key, models: cfg.Models, requested: requested,
		model: model, original: model, repair: !found || requested == "",
	}
}

// reserve 优先尝试用户选择，启用备用时再按配置顺序逐一尝试其余主站模型。列表在读取配置时已去重。
func (r *builtinChatRoute) reserve(now time.Time, hasFallback bool) (aiPrimaryTicket, bool) {
	if !r.repair && (!r.triedRequested || !hasFallback) {
		r.triedRequested = true
		ticket, ok := r.wallet.primaryCooldown.reserve(r.model.ID, now)
		if ok || (!hasFallback && !ticket.invalid) {
			// 未启用备用时保留原主站退避规则。
			return ticket, true
		}
		r.repair = ticket.invalid
	}
	if r.repair && r.next == 0 {
		r.captureSetting()
	}
	for r.next < len(r.models) {
		candidate := r.models[r.next]
		r.next++
		if candidate.ID == r.requested || candidate.ID == "" {
			continue
		}
		if ticket, ok := r.wallet.primaryCooldown.reserve(candidate.ID, now); ok {
			r.model = candidate
			return ticket, true
		}
	}
	return aiPrimaryTicket{}, false
}

// chatConfigStore 获取原始快照，避免读取时把已移除的模型提前改成尚未验证的首项。
func (s *AIWalletService) chatConfigStore() AIConfigStore {
	if restricted, ok := s.aiConfigs.(*modelRestrictedAIConfigStore); ok {
		return restricted.store
	}
	return s.aiConfigs
}

// captureSetting 仅在需要修复时读取一次。请求与用户当前选择或密钥不符时不改设置。
func (r *builtinChatRoute) captureSetting() {
	store := r.wallet.chatConfigStore()
	if store == nil || r.email == "" || r.key == "" {
		return
	}
	config, err := store.UserConfig(r.email)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			log.Print("[内置AI] 读取待修复的模型设置失败")
		}
		return
	}
	if config.Enabled && isCurrentSiteAIURL(config.BaseURL) && config.APIKey == r.key && strings.TrimSpace(config.Model) == r.requested {
		r.previous = &config
	}
}

// saveSetting 在替代主模型成功后核对最新列表并原子回写，用户并发修改或上游失败都不覆盖原配置。
func (r *builtinChatRoute) saveSetting() {
	if r.previous == nil {
		return
	}
	cfg, err := r.wallet.loadBuiltinAIConfig()
	if err != nil {
		log.Print("[内置AI] 未能核对最新模型列表，本次未更新用户设置")
		return
	}
	if !slices.EqualFunc(cfg.Models, r.models, func(a, b builtinAIModel) bool { return a.ID == b.ID }) {
		return
	}
	if _, err := r.wallet.chatConfigStore().RepairUserModel(r.email, *r.previous, r.model.ID); err != nil {
		log.Print("[内置AI] 主站替代模型可用，但未能保存用户设置")
	}
}

var modelErrorQuotes = strings.NewReplacer("'", "", "\"", "", "`", "", "“", "", "”", "", "[", "", "]", "")

// invalidUpstreamModel 只识别主站明确的模型 ID 错误，忽略普通限流、权限、参数错误及回答里的文字。
func invalidUpstreamModel(status int, raw []byte, model string) bool {
	switch status {
	case http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusServiceUnavailable:
	default:
		return false
	}
	raw = bytes.TrimSpace(raw)
	if bytes.HasPrefix(raw, []byte("{")) {
		return modelErrorObject(status, raw, model)
	}
	// 助手的 SSE 错误也只看标准错误对象，忽略已完成事件之后的内容。
	for line := range bytes.Lines(raw) {
		data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		data = bytes.TrimSpace(data)
		if bytes.Equal(data, []byte("[DONE]")) {
			break
		}
		if modelErrorObject(http.StatusOK, data, model) {
			return true
		}
	}
	return false
}

// modelErrorObject 只从错误码和明确的错误描述识别无效 ID，排除候选人资料及普通回答。
func modelErrorObject(status int, raw []byte, model string) bool {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body["choices"] != nil {
		return false
	}
	if nested, ok := body["error"].(map[string]any); ok {
		body = nested
	} else if status == http.StatusOK {
		return false
	}
	for _, field := range []string{"code", "type"} {
		switch strings.ToLower(aiErrorScalar(body[field])) {
		case "model_not_found", "modelnotfound", "model_not_exist", "model_not_exists", "model_does_not_exist",
			"invalid_model", "invalid_model_id", "invalidmodel", "invalidmodelid", "unknown_model":
			return true
		}
	}
	msg := strings.ToLower(aiErrorScalar(body["message"]))
	if msg == "" {
		msg = strings.ToLower(aiErrorScalar(body["error"]))
	}
	// 有些兼容站只返回文字。只允许明确的模型提示，避免把缺少文件、工具等错误当成模型失效。
	if model != "" {
		msg = strings.ReplaceAll(msg, strings.ToLower(model), "")
	}
	msg = strings.Join(strings.Fields(modelErrorQuotes.Replace(msg)), " ")
	return strings.HasPrefix(msg, "model not found") || strings.HasPrefix(msg, "unknown model") ||
		strings.HasPrefix(msg, "invalid model id") || strings.Contains(msg, "model does not exist") ||
		strings.Contains(msg, "model id does not exist") || strings.Contains(msg, "模型不存在") ||
		strings.Contains(msg, "模型 不存在") || strings.Contains(msg, "模型id无效") || strings.Contains(msg, "模型 id 无效")
}
