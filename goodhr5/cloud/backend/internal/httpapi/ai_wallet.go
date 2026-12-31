// 本文件负责内置 AI 钱包、用户专属 AI Key、AI 兼容中转和余额扣费。
package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrBuiltinAIConfigUnavailable 表示模型配置暂时无法可靠读取，此时禁止猜测模型并保存。
var ErrBuiltinAIConfigUnavailable = errors.New("AI 模型列表暂时没读出来，请稍后再试。")

const (
	defaultBuiltinAIBaseURL      = "https://goodhr.58it.cn/api/ai-compatible/v1/chat/completions"
	legacyBuiltinAIBaseURL       = "https://goodhr.transit.ai.58it.cn/api/ai-compatible/v1/chat/completions"
	defaultBuiltinAIModel        = "qwen3.7-plus"
	defaultSignupBonusCents      = 70
	defaultAIRechargeAmountCents = 1000
	aiWalletUnitsPerYuan         = 10000
	aiWalletUnitsPerCent         = 100
	maxAICompatibleBodyBytes     = 8 << 20
)

// AIWalletRecord 表示一条内置 AI 余额流水。
type AIWalletRecord struct {
	FundingAccountID       string `json:"-"`
	FundingBalance         bool   `json:"-"`
	ID                     string
	UserEmail              string
	ChangeUnits            int64
	BalanceAfterUnits      int64
	BonusChangeUnits       int64
	BonusBalanceAfterUnits int64
	WalletLedgerVersion    int
	Category               string
	Reason                 string
	RelatedOrderNo         string
	ModelID                string
	PromptTokens           int
	CompletionTokens       int
	CreatedAt              time.Time
}

// AIWalletRecordFilter 定义流水类型、模型关键词和左闭右开的时间筛选。
type AIWalletRecordFilter struct {
	Category  string
	Model     string
	StartAt   time.Time
	EndBefore time.Time
}

// AIWalletStore 定义内置 AI 钱包持久化能力。
type AIWalletStore interface {
	// BalanceUnits 读取指定用户的 AI 余额，单位为 0.0001 元。
	BalanceUnits(email string) (int64, error)
	// BalanceSnapshot 同时读取总余额和赠送余额，避免并发扣费时显示两个不同资金快照。
	BalanceSnapshot(email string) (totalUnits int64, bonusUnits int64, err error)
	// BonusBalanceUnits 读取不可退款赠送余额，单位为 0.0001 元。
	BonusBalanceUnits(email string) (int64, error)
	// AdjustBalance 调整指定用户的 AI 余额并写入流水。
	AdjustBalance(record AIWalletRecord) (int64, error)
	// RefundableUnits 读取指定充值订单尚未使用的本金，异常历史账本暂停自动退款。
	RefundableUnits(email string, orderNo string) (int64, error)
	// ReserveRefund 原子占用退款本金并收回该订单尚未使用赠送，同时保存退款记录。
	ReserveRefund(refund PaymentRefund, orders PaymentStore) (PaymentRefund, error)
	// ResolveRefund 原子更新退款状态，明确失败时仅返还一次已占用的本金与赠送。
	ResolveRefund(refundNo string, status string, providerRefundID string, responseData string, orders PaymentStore) (PaymentRefund, error)
	// ListRecords 读取指定用户的 AI 余额流水。
	ListRecords(email string, limit int, offset int, filter AIWalletRecordFilter) ([]AIWalletRecord, int, error)
	// UsageUnitsBetween 汇总时间区间内全部用户的 AI 调用扣费，单位为 0.0001 元，左闭右开。
	UsageUnitsBetween(start time.Time, end time.Time) (int64, error)
	// UserEmailByAIKey 通过用户专属 AI Key 找到账号邮箱。
	UserEmailByAIKey(ctx context.Context, apiKey string) (string, error)
}

// builtinAIConfig 表示 system.app_config 中的内置 AI 配置。
type builtinAIConfig struct {
	Fallback         *BuiltinAIFallbackConfig `json:"fallback,omitempty"`
	PublicBaseURL    string                   `json:"public_base_url"`
	UpstreamBaseURL  string                   `json:"upstream_base_url"`
	UpstreamAPIKey   string                   `json:"upstream_api_key"`
	DefaultModel     string                   `json:"default_model"`
	SignupBonusCents int                      `json:"signup_bonus_cents"`
	Models           []builtinAIModel         `json:"models"`
}

// builtinAIModel 表示一个可用的内置 AI 模型和计费价格。
type builtinAIModel struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Description           string `json:"description"`
	InputPricePer1MCents  int    `json:"input_price_per_1m_cents"`
	OutputPricePer1MCents int    `json:"output_price_per_1m_cents"`
}

// AIWalletService 处理内置 AI 钱包、充值和 OpenAI 兼容中转请求。
type AIWalletService struct {
	auth            *AuthService
	wallet          AIWalletStore
	aiConfigs       AIConfigStore
	systemConfigs   SystemConfigStore
	httpClient      *http.Client
	primaryCooldown aiPrimaryCooldown
}

// NewAIWalletService 创建内置 AI 钱包服务。
func NewAIWalletService(auth *AuthService, wallet AIWalletStore, aiConfigs AIConfigStore, systemConfigs SystemConfigStore) *AIWalletService {
	return &AIWalletService{
		auth:          auth,
		wallet:        wallet,
		aiConfigs:     aiConfigs,
		systemConfigs: systemConfigs,
		httpClient:    &http.Client{Timeout: aiRequestTimeout},
	}
}

// Summary 返回当前登录用户的 AI 余额和内置 AI 配置摘要。
func (s *AIWalletService) Summary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session invalid or expired")
		return
	}
	balance, bonusBalance, err := s.wallet.BalanceSnapshot(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed load ai balance")
		return
	}
	cfg, err := s.loadBuiltinAIConfig()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, ErrBuiltinAIConfigUnavailable.Error())
		return
	}
	promotions, err := loadAIRechargePromotions(s.systemConfigs)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "充值活动暂时没查清楚，请稍后再试。")
		return
	}
	timePackage, err := publicTimeAccount(s.wallet, session.Email)
	if err != nil {
		writeError(w, 503, "套餐状态暂时没查清楚")
		return
	}
	if timePackage["active"] == true {
		balance = timePackage["balance_units"].(int64)
		bonusBalance = max(int64(0), balance)
	} else {
		balance, bonusBalance, err = regularWalletSnapshot(s.wallet, session.Email)
		if err != nil {
			writeError(w, 503, "按量余额暂时没查清楚")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"time_package":           timePackage,
		"ok":                     true,
		"recharge_promotions":    promotions,
		"bonus_balance_units":    bonusBalance,
		"bonus_balance":          aiUnitsToYuanString(bonusBalance),
		"balance_units":          balance,
		"balance_cents":          aiUnitsToCents(balance),
		"balance":                aiUnitsToYuanString(balance),
		"default_recharge_cents": defaultAIRechargeAmountCents,
		"default_model":          cfg.DefaultModel,
		"public_base_url":        cfg.PublicBaseURL,
		"models":                 cfg.Models,
	})
}

// Records 返回当前用户或超管指定用户的内置 AI 余额流水。
func (s *AIWalletService) Records(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session invalid or expired")
		return
	}
	email := session.Email
	query := r.URL.Query()
	requestedEmail := strings.TrimSpace(query.Get("email"))
	if requestedEmail != "" {
		if !s.auth.IsSuperAdmin(session.Email) {
			writeError(w, http.StatusForbidden, "super admin access required")
			return
		}
		normalized, ok := normalizeEmail(requestedEmail)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid email")
			return
		}
		email = normalized
	}
	filter, err := parseAIWalletRecordFilter(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := boundedQueryInt(r, "page_size", 20, 1, 100)
	page := boundedQueryInt(r, "page", 1, 1, 100000)
	records, total, err := s.wallet.ListRecords(email, limit, (page-1)*limit, filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed load ai records")
		return
	}
	items := make([]map[string]any, 0, len(records))
	for _, record := range records {
		items = append(items, publicAIWalletRecord(record))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"email":    email,
		"records":  items,
		"total":    total,
		"page":     page,
		"pageSize": limit,
	})
}

// parseAIWalletRecordFilter 按北京时间解释筛选日期，结束日期包含当天所有流水。
func parseAIWalletRecordFilter(query url.Values) (AIWalletRecordFilter, error) {
	filter := AIWalletRecordFilter{
		Category: strings.TrimSpace(query.Get("category")),
		Model:    strings.TrimSpace(query.Get("model")),
	}
	if len(filter.Category) > 100 || len(filter.Model) > 400 || strings.ContainsRune(filter.Category+filter.Model, 0) {
		return filter, errors.New("流水类型或模型筛选值无效。")
	}
	location := chinaLocation()
	if value := strings.TrimSpace(query.Get("start_date")); value != "" {
		start, err := time.ParseInLocation(time.DateOnly, value, location)
		if err != nil {
			return filter, errors.New("开始日期格式有误。")
		}
		filter.StartAt = start
	}
	if value := strings.TrimSpace(query.Get("end_date")); value != "" {
		end, err := time.ParseInLocation(time.DateOnly, value, location)
		if err != nil {
			return filter, errors.New("结束日期格式有误。")
		}
		if !filter.StartAt.IsZero() && end.Before(filter.StartAt) {
			return filter, errors.New("结束日期要在开始日期当天或之后。")
		}
		filter.EndBefore = end.AddDate(0, 0, 1)
	}
	return filter, nil
}

// UseBuiltin 将当前用户的 AI 配置切换为系统内置 AI。
func (s *AIWalletService) UseBuiltin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session invalid or expired")
		return
	}
	config, err := s.ConfigureUserBuiltinAI(session.Email)
	if err != nil {
		if errors.Is(err, ErrBuiltinAIConfigUnavailable) {
			writeError(w, http.StatusServiceUnavailable, ErrBuiltinAIConfigUnavailable.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed use builtin ai")
		return
	}
	balance, err := s.wallet.BalanceUnits(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed load ai balance")
		return
	}
	cfg, err := s.loadBuiltinAIConfig()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, ErrBuiltinAIConfigUnavailable.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"config":          publicUserAIConfig(config),
		"balance_units":   balance,
		"balance_cents":   aiUnitsToCents(balance),
		"balance":         aiUnitsToYuanString(balance),
		"default_model":   cfg.DefaultModel,
		"public_base_url": cfg.PublicBaseURL,
		"models":          cfg.Models,
	})
}

// CompatibleChat 处理 OpenAI 兼容的 Chat Completions 请求。
func (s *AIWalletService) CompatibleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	apiKey := bearerToken(r.Header.Get("Authorization"))
	if apiKey == "" {
		writeError(w, http.StatusUnauthorized, "missing ai key")
		return
	}
	email, funding, balance, cachedConfig, err := s.chatAccount(r.Context(), apiKey)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "AI Key 不太对，我先不敢乱花钱。")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if balance <= 0 {
		writeError(w, http.StatusPaymentRequired, timeAwareBalanceMessage(s.wallet, email, "余额有点紧张啦，先充一点我再继续干活。"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxAICompatibleBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed read ai request")
		return
	}
	// 超出网关传输上限时整单拒绝，不能把截断的对话转发给模型。
	if len(body) > maxAICompatibleBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "本次 AI 请求超过 8 MB，未发送给模型，请分开处理。")
		return
	}
	var cfg builtinAIConfig
	if cachedConfig != nil {
		cfg = *cachedConfig
	} else {
		cfg, err = s.loadBuiltinAIConfig()
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, ErrBuiltinAIConfigUnavailable.Error())
		return
	}
	if strings.TrimSpace(cfg.UpstreamBaseURL) == "" || strings.TrimSpace(cfg.UpstreamAPIKey) == "" {
		writeError(w, http.StatusServiceUnavailable, "内置 AI 还没接上线，我先小声罢工一下。")
		return
	}
	modelID := aiModelFromBody(body, cfg.DefaultModel)
	route := s.newChatRoute(cfg, modelID, email, apiKey)
	body = rewriteAIModel(body, route.model.ID)
	streamRequest := aiRequestWantsStream(body)
	body = disableAIUpstreamStream(body)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, normalizeAIChatCompletionsURL(cfg.UpstreamBaseURL), bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusBadRequest, "AI 接口地址无效")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.UpstreamAPIKey))
	obs, req := observeAIProxy(w, r, req, s.httpClient.Timeout)
	attemptDetails := newAIAttemptDetailsWriter(w, r)
	var profileTrace *onlineProfileTrace
	if r.Header.Get("X-GoodHR-Online-Profile") == "1" && aiOutputMode(body) == "json" {
		profileTrace = &onlineProfileTrace{}
		if store, ok := s.wallet.(*PostgresAIWalletStore); ok {
			defer profileTrace.save(store.db, email, safeAITraceID(r.Header.Get(aiClientRequestIDHeader)))
		}
	}
	var retryCost int64
	retryUnknown := false
	resp, err := doServerAIRequest(s.httpClient, req, serverAIRequestOptions{
		Scoring:      candidateScoringKind(r.Header, body),
		ProfileTrace: profileTrace, Fallback: cfg.Fallback, Route: route, ClientRequestID: r.Header.Get(aiClientRequestIDHeader), AnalysisGroupID: r.Header.Get(aiAnalysisGroupIDHeader), Observe: attemptDetails.observe,
		Before: func(attempt int) error {
			// 仍在实际发出请求前复核原账期，防止读取请求体期间发生退款、扣款或到期。
			balance, balanceErr := balanceForFunding(s.wallet, email, funding)
			if balanceErr != nil {
				return &serverAIRequestError{Attempts: attempt - 1, Status: 422, Reason: "balance_unavailable"}
			}
			if balance <= 0 {
				return &serverAIRequestError{Attempts: attempt - 1, Status: 402, Reason: "balance_insufficient"}
			}
			return nil
		},
		Failed: func(attempt int, response *http.Response, raw []byte) error {
			if obs != nil {
				obs.bytes += int64(len(raw))
			}
			if response == nil || response.StatusCode < 200 || response.StatusCode >= 300 {
				retryUnknown = true
				return nil
			}
			result, _ := readAIWire(raw)
			receipt, settleErr := s.settleAIUsage(email, route.model, result.Prompt, result.Completion, funding)
			if settleErr != nil {
				return &serverAIRequestError{Attempts: attempt, Status: 500, Reason: "billing_failed", Cause: settleErr}
			}
			if receipt.Status == "charged" && receipt.CostUnits != nil {
				var sumErr error
				retryCost, sumErr = checkedAIWalletAdd(retryCost, *receipt.CostUnits)
				if sumErr != nil {
					return &serverAIRequestError{Attempts: attempt, Reason: "billing_total_invalid"}
				}
			} else {
				retryUnknown = true
			}
			return nil
		},
	})
	if err != nil {
		attemptDetails.stop(err)
		status, phase, reason, upstreamStatus := http.StatusUnprocessableEntity, "", aiProxyReason(err, "transport_error"), 0
		var failure *serverAIRequestError
		if errors.As(err, &failure) {
			upstreamStatus = failure.Status
			w.Header().Set("X-GoodHR-AI-Attempts", strconv.Itoa(failure.Attempts))
			if failure.Status == 402 {
				status = 402
			}
			if failure.Reason == "read_stream" || failure.Reason == "read_body" {
				phase, reason = failure.Reason, aiProxyReason(failure.Cause, "stream_interrupted")
			} else if failure.Reason == "http_status" {
				phase, reason = "upstream_status", "http_status"
			} else if failure.Reason != "transport_error" {
				phase, reason = "validate_response", failure.Reason
			}
		}
		obs.report(w, phase, reason, upstreamStatus, false)
		// 旧版会把422正文里的model/额度等词误判为致命错误；424同属不可重试4xx，保留实际明文也不改变旧暂停保护。
		if status == http.StatusUnprocessableEntity && r.Header.Get("X-GoodHR-AI-Error-Details") != "1" {
			status = http.StatusFailedDependency
		}
		writeJSON(w, status, aiFinalFailureBody(err, attemptDetails.attempts))
		return
	}
	w.Header().Set("X-GoodHR-AI-Attempts", resp.Header.Get("X-GoodHR-Upstream-Attempts"))
	resp.Header.Del("X-GoodHR-Upstream-Attempts")
	resp.Header.Del("X-GoodHR-AI-Attempts")
	defer resp.Body.Close()
	// 上游不能代替本代理声明 GoodHR 诊断协议或覆盖故障分类。
	resp.Header.Del(aiDiagnosticHeader)
	resp.Header.Del(aiUpstreamFailureHeader)
	resp.Header.Del(aiAttemptDetailsHeader)
	resp.Header.Del(aiClientRequestIDHeader)
	resp.Header.Del(aiAnalysisGroupIDHeader)
	knownCredentials := []string{cfg.UpstreamAPIKey}
	if cfg.Fallback != nil {
		knownCredentials = append(knownCredentials, cfg.Fallback.APIKey)
	}
	omitCredentialRequestIDHeaders(resp.Header, knownCredentials...)
	var upstream io.Reader = resp.Body
	// 上游已经完整返回后才适配旧 SSE 客户端，所有主备请求仍统一是非流式。
	if streamRequest && resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		raw, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			writeError(w, http.StatusBadGateway, "failed read ai response")
			return
		}
		converted, convertErr := completedAIJSONStream(raw)
		if convertErr != nil {
			writeError(w, http.StatusBadGateway, "AI 完整结果转换失败")
			return
		}
		upstream = bytes.NewReader(converted)
		resp.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
		for _, key := range []string{"Content-Length", "ETag", "Content-MD5", "Digest"} {
			resp.Header.Del(key)
		}
	}
	if obs != nil {
		upstream = io.TeeReader(upstream, obs)
	}
	wantsBilling := r.Header.Get("X-GoodHR-Billing") == "1"
	if streamRequest && !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		copyHeader(w.Header(), resp.Header)
		if wantsBilling {
			w.Header().Set("X-GoodHR-Billing", "1")
		}
		w.Header().Del("Content-Length")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(resp.StatusCode)
		promptTokens, completionTokens, upstreamIncomplete, err := proxyAIStreamAndUsage(w, upstream, wantsBilling, obs != nil)
		if upstreamIncomplete {
			reason := "completion_unknown"
			if err != nil {
				reason = aiProxyReason(err, "stream_interrupted")
			}
			obs.report(w, "read_stream", reason, resp.StatusCode, true)
		}
		if err != nil {
			log.Printf("[内置AI] 流式响应转发失败 user=%s model=%s err=%v", email, route.model.ID, err)
			if wantsBilling {
				writeAIBillingStream(w, aiBillingReceipt{Status: "unavailable", Model: route.model.ID})
			}
			return
		}
		if promptTokens+completionTokens == 0 {
			log.Printf("[内置AI] 流式响应未返回 usage，无法扣费 user=%s model=%s", email, route.model.ID)
			if wantsBilling {
				writeAIBillingStream(w, aiBillingReceipt{Status: "unavailable", Model: route.model.ID})
			}
			return
		}
		receipt, err := s.settleAIUsage(email, route.model, promptTokens, completionTokens, funding)
		receipt = mergeAIRetryBilling(receipt, retryCost, retryUnknown)
		if err != nil {
			obs.report(w, "billing", "billing_failed", resp.StatusCode, true)
			log.Printf("[内置AI] 流式扣费记录写入失败 user=%s model=%s prompt_tokens=%d completion_tokens=%d err=%v", email, route.model.ID, promptTokens, completionTokens, err)
		}
		if wantsBilling {
			writeAIBillingStream(w, receipt)
		}
		return
	}
	respBody, err := io.ReadAll(io.LimitReader(upstream, maxAICompatibleBodyBytes))
	if err != nil {
		obs.report(w, "read_body", aiProxyReason(err, "transport_error"), resp.StatusCode, false)
		writeError(w, http.StatusBadGateway, "failed read ai response")
		return
	}
	var receipt aiBillingReceipt
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		promptTokens, completionTokens := aiUsageFromResponse(respBody)
		receipt, err = s.settleAIUsage(email, route.model, promptTokens, completionTokens, funding)
		receipt = mergeAIRetryBilling(receipt, retryCost, retryUnknown)
		if err != nil {
			obs.report(w, "billing", "billing_failed", resp.StatusCode, false)
			log.Printf("[内置AI] 扣费记录写入失败 user=%s model=%s prompt_tokens=%d completion_tokens=%d err=%v", email, route.model.ID, promptTokens, completionTokens, err)
			writeError(w, http.StatusInternalServerError, "AI 已返回，但扣费记录没写成功。我先拦一下，免得账本乱掉。")
			return
		}
	}
	if resp.StatusCode >= 400 {
		obs.report(w, "upstream_status", "http_status", resp.StatusCode, false)
	}
	copyHeader(w.Header(), resp.Header)
	if wantsBilling && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		w.Header().Set("X-GoodHR-Billing", "1")
		respBody = withAIBillingJSON(respBody, receipt)
		w.Header().Del("Content-Length")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

// chargeAIUsage 根据 token 用量扣除用户内置 AI 余额。
// email 为用户邮箱，model 为计费模型，promptTokens 和 completionTokens 为本次用量。
func (s *AIWalletService) chargeAIUsage(email string, model builtinAIModel, promptTokens int, completionTokens int, funding ...aiUsageFunding) error {
	cost := aiUsageCostUnits(model, promptTokens, completionTokens)
	if cost <= 0 {
		return nil
	}
	record := AIWalletRecord{
		UserEmail:        email,
		ChangeUnits:      -cost,
		Category:         "ai_usage",
		Reason:           "内置AI调用扣费",
		ModelID:          model.ID,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
	}
	if len(funding) > 0 {
		funding[0].bind(&record)
	}
	_, err := s.wallet.AdjustBalance(record)
	return err
}

// ConfigureUserBuiltinAI 为用户保存系统内置 AI 配置，已有内置 Key 时尽量复用。
func (s *AIWalletService) ConfigureUserBuiltinAI(email string) (AIConfig, error) {
	if s == nil || s.aiConfigs == nil || s.wallet == nil {
		return AIConfig{}, errors.New("内置 AI 服务未初始化")
	}
	cfg, err := s.loadBuiltinAIConfig()
	if err != nil {
		return AIConfig{}, err
	}
	current, err := s.aiConfigs.UserConfig(email)
	hasConfig := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return AIConfig{}, err
	}
	apiKey := strings.TrimSpace(current.APIKey)
	if !hasConfig || !strings.HasPrefix(apiKey, "ghai_") || strings.TrimSpace(current.BaseURL) != strings.TrimSpace(cfg.PublicBaseURL) {
		apiKey, err = generateBuiltinAIKey()
		if err != nil {
			return AIConfig{}, err
		}
	}
	saved, err := s.aiConfigs.SaveUserConfig(email, AIConfig{
		BaseURL:     cfg.PublicBaseURL,
		Model:       cfg.DefaultModel,
		APIKey:      apiKey,
		Temperature: 0,
		Enabled:     true,
	})
	if err != nil {
		return AIConfig{}, err
	}
	if memory, ok := s.wallet.(*MemoryAIWalletStore); ok {
		memory.BindAIKey(apiKey, email)
	}
	if !hasConfig {
		bonus := cfg.SignupBonusCents
		if bonus <= 0 {
			bonus = defaultSignupBonusCents
		}
		if _, err := s.wallet.AdjustBalance(AIWalletRecord{
			UserEmail:   email,
			ChangeUnits: centsToAIUnits(bonus),
			Category:    "signup_bonus",
			Reason:      "注册赠送内置AI余额",
		}); err != nil {
			return AIConfig{}, err
		}
	}
	return saved, nil
}

// EnsureUserDefaultAI 确保用户有默认内置 AI 配置，并在首次初始化时赠送余额。
func (s *AIWalletService) EnsureUserDefaultAI(email string) error {
	if s == nil || s.aiConfigs == nil || s.wallet == nil {
		return nil
	}
	if config, err := s.aiConfigs.UserConfig(email); err == nil && strings.TrimSpace(config.BaseURL) != "" && strings.TrimSpace(config.Model) != "" && strings.TrimSpace(config.APIKey) != "" {
		return nil
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	cfg, err := s.loadBuiltinAIConfig()
	if err != nil {
		return err
	}
	apiKey, err := generateBuiltinAIKey()
	if err != nil {
		return err
	}
	_, err = s.aiConfigs.SaveUserConfig(email, AIConfig{
		BaseURL:     cfg.PublicBaseURL,
		Model:       cfg.DefaultModel,
		APIKey:      apiKey,
		Temperature: 0,
		Enabled:     true,
	})
	if err != nil {
		return err
	}
	if memory, ok := s.wallet.(*MemoryAIWalletStore); ok {
		memory.BindAIKey(apiKey, email)
	}
	bonus := cfg.SignupBonusCents
	if bonus <= 0 {
		bonus = defaultSignupBonusCents
	}
	_, err = s.wallet.AdjustBalance(AIWalletRecord{
		UserEmail:   email,
		ChangeUnits: centsToAIUnits(bonus),
		Category:    "signup_bonus",
		Reason:      "注册赠送内置AI余额",
	})
	return err
}

// loadBuiltinAIConfig 从 system.app_config 读取内置 AI 配置。
func (s *AIWalletService) loadBuiltinAIConfig() (builtinAIConfig, error) {
	if s == nil {
		return loadBuiltinAIConfig(nil)
	}
	return loadBuiltinAIConfig(s.systemConfigs)
}

// builtinAIPublicURL 将旧直连 AI 地址换回官网，测试和私有部署继续使用自身接口，避免跨环境请求。
func builtinAIPublicURL(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), legacyBuiltinAIBaseURL) {
		value = defaultBuiltinAIBaseURL
	}
	return environmentPublicURL(value)
}

// loadBuiltinAIConfig 读取公共系统配置，并统一使用有效模型列表的第一项作为默认模型。
func loadBuiltinAIConfig(systemConfigs SystemConfigStore) (builtinAIConfig, error) {
	cfg := builtinAIConfig{
		PublicBaseURL:    builtinAIPublicURL(defaultBuiltinAIBaseURL),
		DefaultModel:     defaultBuiltinAIModel,
		SignupBonusCents: defaultSignupBonusCents,
		Models: []builtinAIModel{{
			ID:                    defaultBuiltinAIModel,
			Name:                  "通义千问 Plus",
			Description:           "适合日常筛选，先稳稳开工",
			InputPricePer1MCents:  100,
			OutputPricePer1MCents: 400,
		}},
	}
	if systemConfigs == nil {
		return cfg, nil
	}
	item, err := systemConfigs.Get("system.app_config")
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			return cfg, nil
		}
		return builtinAIConfig{}, fmt.Errorf("%w: %v", ErrBuiltinAIConfigUnavailable, err)
	}
	return parseBuiltinAIConfig(cfg, item.ConfigValue)
}

// parseBuiltinAIConfig 复用原有默认值和主备模型校验，不把上游凭据存入 Redis。
func parseBuiltinAIConfig(cfg builtinAIConfig, value string) (builtinAIConfig, error) {
	var app map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &app); err != nil {
		return builtinAIConfig{}, fmt.Errorf("%w: %v", ErrBuiltinAIConfigUnavailable, err)
	}
	if app == nil {
		return builtinAIConfig{}, fmt.Errorf("%w: 公共配置必须是对象", ErrBuiltinAIConfigUnavailable)
	}
	raw, ok := app["builtin_ai"]
	if !ok {
		return cfg, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return builtinAIConfig{}, fmt.Errorf("%w: 内置 AI 配置必须是对象", ErrBuiltinAIConfigUnavailable)
	}
	// 备用字段独立容错，旧配置手写坏备用时不能拖垮原主用模型与计费配置。
	type primaryConfig builtinAIConfig
	wire := struct {
		*primaryConfig
		Fallback json.RawMessage `json:"fallback"`
	}{primaryConfig: (*primaryConfig)(&cfg)}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return builtinAIConfig{}, fmt.Errorf("%w: %v", ErrBuiltinAIConfigUnavailable, err)
	}
	cfg.Fallback = nil
	if len(wire.Fallback) > 0 {
		var fallback BuiltinAIFallbackConfig
		if json.Unmarshal(wire.Fallback, &fallback) == nil {
			cfg.Fallback = &fallback
		}
	}
	cfg.PublicBaseURL = builtinAIPublicURL(cfg.PublicBaseURL)
	if strings.TrimSpace(cfg.PublicBaseURL) == "" {
		cfg.PublicBaseURL = builtinAIPublicURL(defaultBuiltinAIBaseURL)
	}
	cfg.DefaultModel = strings.TrimSpace(cfg.DefaultModel)
	if cfg.DefaultModel == "" {
		cfg.DefaultModel = defaultBuiltinAIModel
	}
	if cfg.SignupBonusCents <= 0 {
		cfg.SignupBonusCents = defaultSignupBonusCents
	}
	models := make([]builtinAIModel, 0, len(cfg.Models))
	seen := make(map[string]bool, len(cfg.Models))
	for _, model := range cfg.Models {
		model.ID = strings.TrimSpace(model.ID)
		if model.ID == "" || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		model.Name = strings.TrimSpace(model.Name)
		if model.Name == "" {
			model.Name = model.ID
		}
		model.Description = strings.TrimSpace(model.Description)
		models = append(models, model)
	}
	cfg.Models = models
	if len(cfg.Models) == 0 {
		cfg.Models = []builtinAIModel{{ID: cfg.DefaultModel, Name: cfg.DefaultModel, InputPricePer1MCents: 100, OutputPricePer1MCents: 400}}
	}
	cfg.DefaultModel = cfg.Models[0].ID
	return cfg, nil
}

// modelByID 按模型 ID 读取模型计费配置。
func (c builtinAIConfig) modelByID(modelID string) (builtinAIModel, bool) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		modelID = c.DefaultModel
	}
	for _, model := range c.Models {
		if model.ID == modelID {
			return model, true
		}
	}
	return builtinAIModel{}, false
}

// modelIDs 返回当前内置 AI 配置中允许使用的模型 ID。
func (c builtinAIConfig) modelIDs() []string {
	ids := make([]string, 0, len(c.Models))
	for _, model := range c.Models {
		if strings.TrimSpace(model.ID) != "" {
			ids = append(ids, model.ID)
		}
	}
	return ids
}

// MemoryAIWalletStore 在内存中保存 AI 余额，用于开发环境。
type MemoryAIWalletStore struct {
	mu           sync.Mutex
	balances     map[string]int64
	records      []AIWalletRecord
	aiKeys       map[string]string
	ledgers      map[string]aiWalletLedger
	usageDaily   map[string]aiUsageDaily
	nextRecordID int64
	timePackages AITimeStore
}

// NewMemoryAIWalletStore 创建内存 AI 钱包存储。
func NewMemoryAIWalletStore() *MemoryAIWalletStore {
	return &MemoryAIWalletStore{balances: map[string]int64{}, aiKeys: map[string]string{}, ledgers: map[string]aiWalletLedger{}}
}

// BalanceUnits 读取内存中的 AI 余额。
func (s *MemoryAIWalletStore) BalanceUnits(email string) (int64, error) {
	if balance, active, err := timeBalanceSnapshot(s.timePackages, email); active || err != nil {
		return balance, err
	}
	return s.regularBalanceUnits(email)
}

// regularBalanceUnits 仅检查按量资金，时间套餐在途请求不能借用这部分本金。
func (s *MemoryAIWalletStore) regularBalanceUnits(email string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.balances[email], nil
}

// AdjustBalance 调整内存中的 AI 余额并写流水。
func (s *MemoryAIWalletStore) AdjustBalance(record AIWalletRecord) (int64, error) {
	if balance, handled, err := routeTimeAdjustment(s.timePackages, record); handled {
		return balance, err
	}
	return s.adjustLedgerBalance(record)
}

// ListRecords 按筛选条件读取并分页内存中的 AI 余额流水。
func (s *MemoryAIWalletStore) ListRecords(email string, limit int, offset int, filter AIWalletRecordFilter) ([]AIWalletRecord, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := make([]AIWalletRecord, 0, len(s.records))
	model := strings.ToLower(filter.Model)
	for i := len(s.records) - 1; i >= 0; i-- {
		record := s.records[i]
		if record.UserEmail == email &&
			(filter.Category == "" || record.Category == filter.Category) &&
			(model == "" || strings.Contains(strings.ToLower(record.ModelID), model)) &&
			(filter.StartAt.IsZero() || !record.CreatedAt.Before(filter.StartAt)) &&
			(filter.EndBefore.IsZero() || record.CreatedAt.Before(filter.EndBefore)) {
			filtered = append(filtered, record)
		}
	}
	total := len(filtered)
	if offset >= total {
		return []AIWalletRecord{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return append([]AIWalletRecord{}, filtered[offset:end]...), total, nil
}

// UsageUnitsBetween 汇总内存流水中指定时间区间的 AI 调用扣费，不包含充值、赠送和退款。
// start 为包含的起始时间，end 为不包含的结束时间；统计不受用户筛选或流水分页影响。
func (s *MemoryAIWalletStore) UsageUnitsBetween(start time.Time, end time.Time) (int64, error) {
	return s.usageWithDailyEnd(start, end, end)
}

// usageWithDailyEnd 旧明细按实际截止时刻筛选，月累计读取当天截至当前已提交的日汇总。
func (s *MemoryAIWalletStore) usageWithDailyEnd(start, end, dailyEnd time.Time) (int64, error) {
	if !start.Before(end) {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var units int64
	for _, daily := range s.usageDaily {
		if !daily.Day.Before(dailyEnd) || !daily.Day.AddDate(0, 0, 1).After(start) {
			continue
		}
		if daily.Day.Before(start) || daily.Day.AddDate(0, 0, 1).After(dailyEnd) {
			return 0, errors.New("历史消费按日汇总，请使用完整北京时间日期查询")
		}
		var err error
		units, err = checkedAIWalletAdd(units, daily.Units)
		if err != nil {
			return 0, err
		}
	}
	for _, record := range s.records {
		if record.Category != "ai_usage" || record.ChangeUnits >= 0 || record.CreatedAt.Before(start) || !record.CreatedAt.Before(end) {
			continue
		}
		if record.ChangeUnits == math.MinInt64 {
			return 0, errors.New("AI 消费金额超出了可统计范围。")
		}
		var err error
		units, err = checkedAIWalletAdd(units, -record.ChangeUnits)
		if err != nil {
			return 0, err
		}
	}
	return units, nil
}

// UserEmailByAIKey 通过内存 AI Key 查找用户邮箱。
func (s *MemoryAIWalletStore) UserEmailByAIKey(_ context.Context, apiKey string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	email, ok := s.aiKeys[apiKey]
	if !ok {
		return "", ErrNotFound
	}
	return email, nil
}

// BindAIKey 在内存环境中绑定用户专属 AI Key。
func (s *MemoryAIWalletStore) BindAIKey(apiKey string, email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aiKeys[apiKey] = email
}

// PostgresAIWalletStore 使用 PostgreSQL 保存 AI 钱包数据。
type PostgresAIWalletStore struct {
	accountCache *aiAccountCache
	timePackages AITimeStore
	db           *sql.DB
}

// NewPostgresAIWalletStore 创建 PostgreSQL AI 钱包存储。
func NewPostgresAIWalletStore(db *sql.DB) *PostgresAIWalletStore {
	return &PostgresAIWalletStore{db: db}
}

// BalanceUnits 读取 PostgreSQL 中的 AI 余额。
func (s *PostgresAIWalletStore) BalanceUnits(email string) (int64, error) {
	if balance, active, err := timeBalanceSnapshot(s.timePackages, email); active || err != nil {
		return balance, err
	}
	return s.regularBalanceUnits(email)
}

// regularBalanceUnits 仅检查按量资金，时间套餐在途请求不能借用这部分本金。
func (s *PostgresAIWalletStore) regularBalanceUnits(email string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := ensureUserID(ctx, s.db, email); err != nil {
		return 0, err
	}
	var balance int64
	err := s.db.QueryRowContext(ctx, `SELECT ai_balance_units FROM users WHERE email=$1`, email).Scan(&balance)
	return balance, err
}

// AdjustBalance 调整 PostgreSQL 中的 AI 余额并写流水。
func (s *PostgresAIWalletStore) AdjustBalance(record AIWalletRecord) (int64, error) {
	if balance, handled, err := routeTimeAdjustment(s.timePackages, record); handled {
		return balance, err
	}
	return s.adjustLedgerBalance(record)
}

// ListRecords 按相同条件查询 PostgreSQL 流水总数和当前页。
func (s *PostgresAIWalletStore) ListRecords(email string, limit int, offset int, filter AIWalletRecordFilter) ([]AIWalletRecord, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	userID, err := ensureUserID(ctx, s.db, email)
	if err != nil {
		return nil, 0, err
	}
	const where = ` WHERE user_id=$1 AND user_email=$2
		AND ($3='' OR category=$3)
		AND ($4='' OR strpos(lower(model_id), lower($4))>0)
		AND ($5::timestamptz IS NULL OR created_at >= $5)
		AND ($6::timestamptz IS NULL OR created_at < $6)`
	args := []any{userID, email, filter.Category, filter.Model,
		sql.NullTime{Time: filter.StartAt, Valid: !filter.StartAt.IsZero()},
		sql.NullTime{Time: filter.EndBefore, Valid: !filter.EndBefore.IsZero()}}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_balance_records`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `
	SELECT id::text, user_email, change_units, balance_after_units, bonus_change_units, bonus_balance_after_units, wallet_ledger_version, category, reason,
		       related_order_no, model_id, prompt_tokens, completion_tokens, created_at
		FROM ai_balance_records`+where+`
		ORDER BY created_at DESC, id DESC
		LIMIT $7 OFFSET $8
	`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	records := []AIWalletRecord{}
	for rows.Next() {
		var record AIWalletRecord
		if err := rows.Scan(&record.ID, &record.UserEmail, &record.ChangeUnits, &record.BalanceAfterUnits, &record.BonusChangeUnits, &record.BonusBalanceAfterUnits, &record.WalletLedgerVersion, &record.Category, &record.Reason, &record.RelatedOrderNo, &record.ModelID, &record.PromptTokens, &record.CompletionTokens, &record.CreatedAt); err != nil {
			return nil, 0, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return records, total, nil
}

// UsageUnitsBetween 在 PostgreSQL 中汇总全部用户的实际 AI 扣费，使用整数单位保留账本精度。
// start 为包含的起始时间，end 为不包含的结束时间；没有扣费记录时返回零，读取失败时返回错误。
func (s *PostgresAIWalletStore) UsageUnitsBetween(start time.Time, end time.Time) (int64, error) {
	return s.usageWithDailyEnd(start, end, end)
}

// usageWithDailyEnd 旧明细按实际截止时刻筛选，月累计读取当天截至当前已提交的日汇总。
func (s *PostgresAIWalletStore) usageWithDailyEnd(start, end, dailyEnd time.Time) (int64, error) {
	if !start.Before(end) {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var units int64
	var partial bool
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(units), 0), COALESCE(BOOL_OR(partial), false) FROM (
		 SELECT -change_units::numeric AS units, false AS partial FROM ai_balance_records
		 WHERE category='ai_usage' AND change_units<0 AND created_at >= $1 AND created_at < $2
		 UNION ALL
		 SELECT usage_units::numeric,
		   (usage_day::timestamp AT TIME ZONE 'Asia/Shanghai') < $1 OR ((usage_day+1)::timestamp AT TIME ZONE 'Asia/Shanghai') > $3
		 FROM ai_usage_daily
		 WHERE (usage_day::timestamp AT TIME ZONE 'Asia/Shanghai') < $3 AND ((usage_day+1)::timestamp AT TIME ZONE 'Asia/Shanghai') > $1
		) combined
	`, start, end, dailyEnd).Scan(&units, &partial)
	if err == nil && partial {
		return 0, errors.New("历史消费按日汇总，请使用完整北京时间日期查询")
	}
	return units, err
}

// generateBuiltinAIKey 生成用户专属内置 AI Key。
func generateBuiltinAIKey() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "ghai_" + hex.EncodeToString(buf), nil
}

// aiModelFromBody 从 OpenAI 兼容请求体中读取模型 ID。
func aiModelFromBody(body []byte, fallback string) string {
	var payload struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &payload)
	if strings.TrimSpace(payload.Model) == "" {
		return fallback
	}
	return strings.TrimSpace(payload.Model)
}

// rewriteAIModel 将请求体中的模型统一改成系统允许的模型 ID。
func rewriteAIModel(body []byte, modelID string) []byte {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil || payload == nil {
		return body
	}
	payload["model"] = modelID
	rewritten, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return rewritten
}

// aiRequestWantsStream 判断 OpenAI 兼容请求是否启用了流式输出。
// body 为原始请求体 JSON。
func aiRequestWantsStream(body []byte) bool {
	var payload struct {
		Stream bool `json:"stream"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	return payload.Stream
}

// ensureAIStreamUsage 为流式请求补充 usage 返回开关。
// body 为原始请求体 JSON，返回补充后的请求体。
func ensureAIStreamUsage(body []byte) []byte {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return body
	}
	options := mapFromAny(payload["stream_options"])
	options["include_usage"] = true
	payload["stream_options"] = options
	rewritten, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return rewritten
}

// mapFromAny 将任意值安全转换为字符串键 map。
// value 为原始 JSON 字段值，无法转换时返回空 map。
func mapFromAny(value any) map[string]any {
	if item, ok := value.(map[string]any); ok {
		return item
	}
	return map[string]any{}
}

// proxyAIStreamAndUsage 转发上游 SSE 流，并从分片中提取 token 用量。
// w 为客户端响应，reader 为上游响应体；holdDone 为真时延后结束标记，待扣费确认后由调用方发送。
func proxyAIStreamAndUsage(w http.ResponseWriter, reader io.Reader, holdDone, diagnose bool) (int, int, bool, error) {
	flusher, _ := w.(http.Flusher)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), maxAICompatibleBodyBytes)
	promptTokens := 0
	completionTokens := 0
	terminal := false
	for scanner.Scan() {
		line := scanner.Text()
		if payload, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
			if strings.TrimSpace(payload) == "[DONE]" {
				terminal = true
				if holdDone {
					continue
				}
			} else if diagnose {
				// 先按 JSON 语义解析顶层键，防止上游通过转义或大小写伪造代理私有诊断。
				var frame map[string]json.RawMessage
				if json.Unmarshal([]byte(payload), &frame) == nil {
					changed := false
					for key := range frame {
						if strings.EqualFold(key, "goodhr_upstream_failure") {
							delete(frame, key)
							changed = true
						}
					}
					if changed {
						safe, _ := json.Marshal(frame)
						line = "data: " + string(safe)
					}
					if !terminal && frame["choices"] != nil {
						var choices []struct {
							FinishReason string `json:"finish_reason"`
						}
						if json.Unmarshal(frame["choices"], &choices) == nil {
							for _, choice := range choices {
								if choice.FinishReason != "" {
									terminal = true
									break
								}
							}
						}
					}
				}
			}
		}
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return promptTokens, completionTokens, false, err
		}
		if flusher != nil {
			flusher.Flush()
		}
		if prompt, completion := aiUsageFromStreamLine(line); prompt+completion > 0 {
			promptTokens = prompt
			completionTokens = completion
		}
	}
	if err := scanner.Err(); err != nil {
		return promptTokens, completionTokens, true, err
	}
	return promptTokens, completionTokens, diagnose && !terminal, nil
}

// aiUsageFromStreamLine 从单行 SSE data 中读取 token 用量。
// line 为上游流式响应中的一行文本。
func aiUsageFromStreamLine(line string) (int, int) {
	data := strings.TrimSpace(line)
	if !strings.HasPrefix(data, "data:") {
		return 0, 0
	}
	data = strings.TrimSpace(strings.TrimPrefix(data, "data:"))
	if data == "" || data == "[DONE]" {
		return 0, 0
	}
	return aiUsageFromResponse([]byte(data))
}

// aiUsageFromResponse 从 OpenAI 兼容响应中读取 token 用量。
func aiUsageFromResponse(body []byte) (int, int) {
	var payload struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return 0, 0
	}
	return payload.Usage.PromptTokens, payload.Usage.CompletionTokens
}

// aiUsageCostUnits 按模型价格和 token 用量计算本次费用，单位为 0.0001 元。
func aiUsageCostUnits(model builtinAIModel, promptTokens int, completionTokens int) int64 {
	cost := float64(promptTokens)*float64(model.InputPricePer1MCents)*aiWalletUnitsPerCent/1_000_000 +
		float64(completionTokens)*float64(model.OutputPricePer1MCents)*aiWalletUnitsPerCent/1_000_000
	if cost <= 0 && promptTokens+completionTokens > 0 {
		return 1
	}
	return int64(math.Ceil(cost))
}

// publicAIWalletRecord 将 AI 余额流水转换为前端展示结构。
func publicAIWalletRecord(record AIWalletRecord) map[string]any {
	return map[string]any{
		"id":                        record.ID,
		"user_email":                record.UserEmail,
		"change_units":              record.ChangeUnits,
		"change_cents":              aiUnitsToCents(record.ChangeUnits),
		"change":                    aiUnitsToYuanString(record.ChangeUnits),
		"balance_after_units":       record.BalanceAfterUnits,
		"balance_after_cents":       aiUnitsToCents(record.BalanceAfterUnits),
		"balance_after":             aiUnitsToYuanString(record.BalanceAfterUnits),
		"bonus_change_units":        record.BonusChangeUnits,
		"bonus_balance_after_units": record.BonusBalanceAfterUnits,
		"wallet_ledger_version":     record.WalletLedgerVersion,
		"category":                  record.Category,
		"reason":                    record.Reason,
		"related_order_no":          record.RelatedOrderNo,
		"model_id":                  record.ModelID,
		"prompt_tokens":             record.PromptTokens,
		"completion_tokens":         record.CompletionTokens,
		"total_tokens":              record.PromptTokens + record.CompletionTokens,
		"created_at":                record.CreatedAt,
	}
}

// boundedQueryInt 读取带上下限的分页参数。
func boundedQueryInt(r *http.Request, key string, fallback int, minValue int, maxValue int) int {
	value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(key)))
	if err != nil || value < minValue {
		return fallback
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

// copyHeader 复制上游响应头。
func copyHeader(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}
