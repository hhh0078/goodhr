// 本文件负责提供会员订阅支付的 HTTP API 和统一支付业务逻辑。
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultPaymentProvider = wechatPayProviderName

type createPaymentOrderRequest struct {
	PlanID string `json:"plan_id"`
}

type createAIBalanceOrderRequest struct {
	AmountCents int    `json:"amount_cents"`
	AmountYuan  string `json:"amount_yuan"`
}

// subscriptionPaymentQuote 表示创建订阅订单前计算出的实付金额和套餐切换信息。
type subscriptionPaymentQuote struct {
	AmountCents        int
	UpgradeFromType    string
	UpgradeCreditCents int
}

// PaymentService 处理会员订阅支付、AI 充值、退款、回调和支付记录查询。
type PaymentService struct {
	auth          *AuthService
	orders        PaymentStore
	subscriptions SubscriptionStore
	systemConfigs SystemConfigStore
	invitations   InvitationStore
	mailer        Mailer
	aiWallet      AIWalletStore
	providers     map[string]PaymentProvider
	refundMu      sync.Mutex
}

// NewPaymentService 创建支付服务。
func NewPaymentService(auth *AuthService, orders PaymentStore, subscriptions SubscriptionStore, systemConfigs SystemConfigStore, invitations InvitationStore, mailer Mailer, aiWallet AIWalletStore, providers ...PaymentProvider) *PaymentService {
	providerMap := map[string]PaymentProvider{}
	for _, provider := range providers {
		if provider == nil {
			continue
		}
		providerMap[provider.Name()] = provider
	}
	return &PaymentService{
		auth:          auth,
		orders:        orders,
		subscriptions: subscriptions,
		systemConfigs: systemConfigs,
		invitations:   invitations,
		mailer:        mailer,
		aiWallet:      aiWallet,
		providers:     providerMap,
	}
}

// Orders 按请求方法处理用户支付记录列表和创建订单。
func (s *PaymentService) Orders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.ListMyOrders(w, r)
	case http.MethodPost:
		s.CreateOrder(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// CreateOrder 为当前用户创建订阅支付订单。
func (s *PaymentService) CreateOrder(w http.ResponseWriter, r *http.Request) {
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}

	var req createPaymentOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	plan, err := s.subscriptionPlanByID(req.PlanID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "subscription plan not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load subscription plan")
		return
	}
	current, err := s.subscriptions.UserSubscription(session.Email)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "会员状态暂时没查清楚，这次我先不乱下单")
		return
	}
	plans, err := loadSubscriptionPlans(s.systemConfigs)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "会员套餐配置暂时没读明白，请稍后再试")
		return
	}
	quote, err := buildSubscriptionPaymentQuote(plans, current, plan, time.Now())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if quote.AmountCents < 0 {
		writeError(w, http.StatusBadRequest, "subscription plan amount is invalid")
		return
	}

	orderNo := generatePaymentOrderNo()
	expiredAt := time.Now().Add(30 * time.Minute)
	paymentProvider := defaultPaymentProvider
	if quote.AmountCents == 0 {
		paymentProvider = "upgrade_credit"
	}
	order, err := s.orders.Create(PaymentOrder{
		OrderNo:             orderNo,
		UserEmail:           session.Email,
		PlanID:              plan.ID,
		PlanName:            plan.Name,
		MemberType:          defaultString(plan.MemberType, defaultMemberType),
		DurationDays:        plan.DurationDays,
		OriginalAmountCents: priceToCents(plan.OriginalPrice),
		DiscountAmountCents: priceToCents(plan.DiscountAmount),
		UpgradeFromType:     quote.UpgradeFromType,
		UpgradeCreditCents:  quote.UpgradeCreditCents,
		AmountCents:         quote.AmountCents,
		PaymentProvider:     paymentProvider,
		Status:              "pending",
		ExpiredAt:           &expiredAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create payment order")
		return
	}

	if quote.AmountCents == 0 {
		paidOrder, changed, markErr := s.orders.MarkPaid(order.OrderNo, "upgrade-credit", "{}")
		if markErr != nil {
			writeError(w, http.StatusInternalServerError, "升级订单暂时没记好，请稍后再试")
			return
		}
		if changed {
			if applyErr := s.applyPaidSubscriptionOrder(paidOrder); applyErr != nil {
				writeError(w, http.StatusInternalServerError, applyErr.Error())
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"payment_completed": true,
			"order":             publicPaymentOrder(paidOrder),
		})
		return
	}

	provider, ok := s.providers[defaultPaymentProvider]
	if !ok {
		writeError(w, http.StatusInternalServerError, "payment provider is not configured")
		return
	}
	payResult, err := provider.CreateOrder(r.Context(), PaymentProviderOrderInput{
		OrderNo:     order.OrderNo,
		Title:       "GoodHR " + order.PlanName,
		AmountCents: order.AmountCents,
		Remark:      "user:" + session.Email + ",plan:" + order.PlanID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"order":   publicPaymentOrder(order),
		"payment": payResult,
	})
}

// AIBalanceOrder 为当前用户创建内置 AI 余额充值订单。
func (s *PaymentService) AIBalanceOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	var req createAIBalanceOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	amountCents := req.AmountCents
	if amountCents < 0 {
		writeError(w, http.StatusBadRequest, "充值金额得大于 0，我先小声拦一下。")
		return
	}
	if amountCents <= 0 && strings.TrimSpace(req.AmountYuan) != "" {
		amountCents, err = yuanTextToCents(req.AmountYuan)
		if err != nil || amountCents <= 0 {
			writeError(w, http.StatusBadRequest, "充值金额不太对，我没敢收。")
			return
		}
	}
	if amountCents <= 0 {
		amountCents = defaultAIRechargeAmountCents
	}
	if amountCents < 100 || amountCents > 100000 {
		writeError(w, http.StatusBadRequest, "充值金额建议在 1 元到 1000 元之间。")
		return
	}
	promotions, err := loadAIRechargePromotions(s.systemConfigs)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "充值活动暂时没查清楚，这次我先不乱下单。")
		return
	}
	bonusCents := rechargeBonusCents(promotions, amountCents)
	provider, ok := s.providers[defaultPaymentProvider]
	if !ok {
		writeError(w, http.StatusInternalServerError, "payment provider not configured")
		return
	}
	orderNo := generatePaymentOrderNo()
	expiredAt := time.Now().Add(30 * time.Minute)
	order, err := s.orders.Create(PaymentOrder{
		OrderNo:             orderNo,
		OrderType:           "ai_balance",
		UserEmail:           session.Email,
		PlanID:              "ai_balance",
		PlanName:            "AI余额充值",
		MemberType:          "",
		DurationDays:        0,
		OriginalAmountCents: amountCents,
		DiscountAmountCents: 0,
		AmountCents:         amountCents,
		BonusAmountCents:    bonusCents,
		PaymentProvider:     defaultPaymentProvider,
		Status:              "pending",
		ExpiredAt:           &expiredAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed create payment order")
		return
	}
	payResult, err := provider.CreateOrder(r.Context(), PaymentProviderOrderInput{
		OrderNo:     order.OrderNo,
		Title:       "GoodHR AI余额充值",
		AmountCents: order.AmountCents,
		Remark:      "user:" + session.Email + ",type:ai_balance",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order": publicPaymentOrder(order), "payment": payResult})
}

// ListMyOrders 返回当前用户自己的支付记录。
func (s *PaymentService) ListMyOrders(w http.ResponseWriter, r *http.Request) {
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	orders, err := s.orders.ListByUser(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list payment orders")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "orders": publicPaymentOrders(orders)})
}

// ListAdminOrders 返回全部支付记录和本月全局 AI 消费，只有超级管理员可访问。
// 月消费按北京时间从月初统计到查询时刻，按完整自然日读取实际消费汇总及遗留明细，不受支付订单分页影响。
func (s *PaymentService) ListAdminOrders(w http.ResponseWriter, r *http.Request) {
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "super admin access required")
		return
	}
	orders, err := s.orders.ListAll()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list payment orders")
		return
	}
	if s.aiWallet == nil {
		writeError(w, http.StatusInternalServerError, "AI 消费账本还没接上，请稍后刷新。")
		return
	}
	now := time.Now().In(chinaLocation())
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	var consumptionUnits int64
	if wallet, ok := s.aiWallet.(interface {
		usageWithDailyEnd(time.Time, time.Time, time.Time) (int64, error)
	}); ok {
		consumptionUnits, err = wallet.usageWithDailyEnd(monthStart, now, aiUsageDay(now).AddDate(0, 0, 1))
	} else {
		consumptionUnits, err = s.aiWallet.UsageUnitsBetween(monthStart, now)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "本月 AI 消费暂时没查到，请稍后刷新。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "orders": publicPaymentOrders(orders),
		"stats": map[string]any{
			"month":                        now.Format("2006-01"),
			"timezone":                     chinaTimezoneName,
			"as_of":                        now,
			"monthly_ai_consumption_units": consumptionUnits,
			"monthly_ai_consumption":       aiUnitsToYuanString(consumptionUnits),
		},
	})
}

// OrderDetail 返回当前用户可见的单条支付记录。
func (s *PaymentService) OrderDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	orderNo := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/payment/orders/"), "/")
	if orderNo == "" {
		writeError(w, http.StatusBadRequest, "order no is required")
		return
	}
	order, err := s.orders.ByOrderNo(orderNo)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "payment order not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load payment order")
		return
	}
	if order.UserEmail != session.Email && !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "permission denied")
		return
	}
	if order.Status == "pending" && (order.ExpiredAt == nil || time.Now().Before(*order.ExpiredAt)) {
		if provider, ok := s.providers[order.PaymentProvider]; ok {
			result, queryErr := provider.QueryOrder(r.Context(), order.OrderNo)
			if queryErr != nil {
				log.Printf("[支付] 主动查单失败 order=%s provider=%s err=%v", order.OrderNo, order.PaymentProvider, queryErr)
			} else if result.Paid {
				if completeErr := s.completeProviderTransaction(order.PaymentProvider, result); completeErr != nil {
					log.Printf("[支付] 主动查单到账处理失败 order=%s provider=%s err=%v", order.OrderNo, order.PaymentProvider, completeErr)
				} else if refreshed, refreshErr := s.orders.ByOrderNo(order.OrderNo); refreshErr == nil {
					order = refreshed
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order": publicPaymentOrder(order)})
}

// WechatNotify 处理微信支付回调并返回微信要求的应答格式。
func (s *PaymentService) WechatNotify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "FAIL", "message": "请求方式不支持"})
		return
	}
	provider, ok := s.providers[wechatPayProviderName]
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "FAIL", "message": "微信支付暂未配置"})
		return
	}
	result, err := provider.ParseNotify(r.Context(), r)
	if err == nil {
		err = s.completeProviderTransaction(wechatPayProviderName, result)
	}
	if err != nil {
		log.Printf("[支付] 微信回调处理失败 err=%v", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "FAIL", "message": "支付通知处理失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"code": "SUCCESS", "message": "成功"})
}

// completeProviderTransaction 校验第三方交易并完成到账业务。
func (s *PaymentService) completeProviderTransaction(providerName string, result PaymentProviderTransactionResult) error {
	provider, ok := s.providers[providerName]
	if !ok {
		return fmt.Errorf("payment provider not found")
	}
	if provider.Name() != providerName || !result.Paid {
		return fmt.Errorf("payment is not successful")
	}
	order, err := s.orders.ByOrderNo(strings.TrimSpace(result.OrderNo))
	if err != nil {
		return err
	}
	if order.PaymentProvider != providerName {
		return fmt.Errorf("payment provider mismatch")
	}
	if order.AmountCents != result.AmountCents {
		return fmt.Errorf("payment amount mismatch")
	}
	raw, _ := json.Marshal(result.Raw)
	paidOrder, firstProcessing, err := s.orders.MarkPaid(order.OrderNo, result.TradeNo, string(raw))
	if err != nil {
		return err
	}
	if paidOrder.Status != "paid" {
		return fmt.Errorf("payment order is not pending")
	}
	if paidOrder.OrderType == "ai_time" {
		store := timeStoreOf(s.aiWallet)
		if store == nil {
			return errors.New("套餐账本暂时不可用")
		}
		_, err := store.Grant(paidOrder, time.Now())
		return err
	}
	if paidOrder.OrderType == "ai_balance" {
		if s.aiWallet == nil {
			return fmt.Errorf("ai wallet not configured")
		}
		changeUnits := centsToAIUnits(paidOrder.AmountCents) + centsToAIUnits(paidOrder.BonusAmountCents)
		balanceUnits, err := s.aiWallet.AdjustBalance(AIWalletRecord{
			UserEmail:        paidOrder.UserEmail,
			ChangeUnits:      changeUnits,
			BonusChangeUnits: centsToAIUnits(paidOrder.BonusAmountCents),
			Category:         "recharge",
			Reason:           "AI余额充值成功",
			RelatedOrderNo:   paidOrder.OrderNo,
		})
		if err != nil {
			return err
		}
		// 余额由钱包按订单号去重，重复回调不会重复加钱；提醒邮件只在首次处理这笔订单时发一次。
		if firstProcessing {
			s.notifyAIBalanceRecharge(paidOrder, changeUnits, balanceUnits)
		}
		return nil
	}
	return s.applyPaidSubscriptionOrder(paidOrder)
}

// notifyAIBalanceRecharge 在 AI 余额充值到账后给用户发送到账提醒邮件。
// 邮件只是提醒，发送失败只记日志，不能让支付回调返回错误，否则支付渠道会重复推送回调。
func (s *PaymentService) notifyAIBalanceRecharge(order PaymentOrder, changeUnits int64, balanceUnits int64) {
	if s.mailer == nil {
		return
	}
	err := sendAIBalanceNotice(s.mailer, order.UserEmail, AIBalanceNotice{
		Reason:       "AI余额充值成功",
		ChangeUnits:  changeUnits,
		BalanceUnits: balanceUnits,
	})
	if err != nil {
		log.Printf("[支付] AI余额已到账，但通知邮件发送失败 order=%s user=%s err=%v", order.OrderNo, order.UserEmail, err)
	}
}

// applyPaidSubscriptionOrder 根据普通续费或套餐切换订单更新会员并发送提醒。
func (s *PaymentService) applyPaidSubscriptionOrder(order PaymentOrder) error {
	fromType := normalizeMemberType(order.UpgradeFromType)
	targetType := normalizeMemberType(order.MemberType)
	subscription, changed, err := s.subscriptions.ApplyGrant(SubscriptionGrant{
		OrderNo:        order.OrderNo,
		GrantType:      "buyer",
		Email:          order.UserEmail,
		MemberType:     order.MemberType,
		Days:           order.DurationDays,
		ReplaceFromNow: fromType != "" && fromType != targetType,
	})
	if err != nil {
		return err
	}
	reason := "充值会员成功"
	if fromType == memberTypePlus && targetType == memberTypeMax {
		reason = "Plus 升级 Max 成功"
	} else if fromType == memberTypeMax && targetType == memberTypePlus {
		reason = "Max 转为 Plus 成功"
	}
	if changed {
		if noticeErr := sendSubscriptionRewardNotice(s.mailer, s.systemConfigs, order.UserEmail, SubscriptionRewardNotice{
			Reason:     reason,
			Days:       order.DurationDays,
			MemberType: subscription.MemberType,
			ExpiresAt:  subscription.ExpiresAt,
		}); noticeErr != nil {
			log.Printf("[支付] 会员已到账，但通知邮件发送失败 order=%s user=%s err=%v", order.OrderNo, order.UserEmail, noticeErr)
		}
	}
	return s.applyInvitePaymentReward(order)
}

// applyInvitePaymentReward 在被邀请用户支付成功后给邀请人发放奖励。
func (s *PaymentService) applyInvitePaymentReward(order PaymentOrder) error {
	if s.invitations == nil || s.subscriptions == nil {
		return nil
	}
	inviterEmail, err := s.invitations.InviterEmailByInvitee(order.UserEmail)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	config := loadInviteConfig(s.systemConfigs)
	if config.PaidMonthRewardDays <= 0 {
		return nil
	}
	months := order.DurationDays / 30
	if months <= 0 {
		months = 1
	}
	rewardDays := config.PaidMonthRewardDays * months
	subscription, changed, err := s.subscriptions.ApplyGrant(SubscriptionGrant{
		OrderNo:    order.OrderNo,
		GrantType:  "inviter",
		Email:      inviterEmail,
		MemberType: "",
		Days:       rewardDays,
	})
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if noticeErr := sendSubscriptionRewardNotice(s.mailer, s.systemConfigs, inviterEmail, SubscriptionRewardNotice{
		Reason:       "邀请好友充值成功奖励",
		Days:         rewardDays,
		MemberType:   subscription.MemberType,
		ExpiresAt:    subscription.ExpiresAt,
		RelatedEmail: order.UserEmail,
	}); noticeErr != nil {
		log.Printf("[支付] 邀请奖励已到账，但通知邮件发送失败 order=%s user=%s err=%v", order.OrderNo, inviterEmail, noticeErr)
	}
	return nil
}

// sendSubscriptionRewardNotice 发送会员天数变动提醒邮件。
func sendSubscriptionRewardNotice(mailer Mailer, systemConfigs SystemConfigStore, email string, notice SubscriptionRewardNotice) error {
	if mailer == nil || notice.Days == 0 || isWechatAccount(email) {
		return nil
	}
	access, err := subscriptionAccess(systemConfigs, Subscription{
		MemberType: notice.MemberType,
		ExpiresAt:  notice.ExpiresAt,
	}, time.Now())
	if err != nil {
		return err
	}
	notice.MemberName = access.MemberName
	notice.RemainingDays = access.RemainingDays
	notice.AllowAutoReply = access.AllowAutoReply
	notice.Features = access.Features
	return mailer.SendSubscriptionReward(email, notice)
}

// subscriptionPlanByID 从系统配置中读取指定订阅套餐。
func (s *PaymentService) subscriptionPlanByID(planID string) (subscriptionPlan, error) {
	planID = strings.TrimSpace(planID)
	if planID == "" {
		return subscriptionPlan{}, ErrNotFound
	}
	plans, err := loadSubscriptionPlans(s.systemConfigs)
	if err != nil {
		return subscriptionPlan{}, err
	}
	for _, plan := range plans {
		if plan.ID == planID && plan.DurationDays > 0 {
			return plan, nil
		}
	}
	return subscriptionPlan{}, ErrNotFound
}

// buildSubscriptionPaymentQuote 计算普通购买或套餐切换的实际支付金额。
func buildSubscriptionPaymentQuote(plans []subscriptionPlan, current Subscription, target subscriptionPlan, now time.Time) (subscriptionPaymentQuote, error) {
	targetAmount := priceToCents(target.OriginalPrice) - priceToCents(target.DiscountAmount)
	if targetAmount < 0 {
		return subscriptionPaymentQuote{}, fmt.Errorf("套餐价格配置不正确")
	}
	currentAccess := subscriptionAccessFromPlans(plans, current, now)
	quote := subscriptionPaymentQuote{AmountCents: targetAmount}
	targetType := normalizeMemberType(target.MemberType)
	if currentAccess.Active && currentAccess.MemberType == memberTypeMax && targetType == memberTypePlus {
		quote.UpgradeFromType = memberTypeMax
		return quote, nil
	}
	if !currentAccess.Active ||
		currentAccess.MemberType != memberTypePlus ||
		targetType != memberTypeMax {
		return quote, nil
	}
	plusPlan, ok := subscriptionPlanByMemberType(plans, memberTypePlus)
	if !ok {
		return subscriptionPaymentQuote{}, fmt.Errorf("Plus 基础版套餐配置缺失")
	}
	plusAmount := priceToCents(plusPlan.OriginalPrice) - priceToCents(plusPlan.DiscountAmount)
	if plusAmount <= 0 || plusPlan.DurationDays <= 0 {
		return subscriptionPaymentQuote{}, fmt.Errorf("Plus 基础版价格配置不正确")
	}
	remainingSeconds := math.Max(0, current.ExpiresAt.Sub(now).Seconds())
	periodSeconds := time.Duration(plusPlan.DurationDays) * 24 * time.Hour
	credit := int(math.Floor(float64(plusAmount) * remainingSeconds / periodSeconds.Seconds()))
	if credit > targetAmount {
		credit = targetAmount
	}
	quote.UpgradeFromType = memberTypePlus
	quote.UpgradeCreditCents = credit
	quote.AmountCents = targetAmount - credit
	return quote, nil
}

// publicPaymentOrders 转换支付记录列表为前端响应。
func publicPaymentOrders(orders []PaymentOrder) []map[string]any {
	result := make([]map[string]any, 0, len(orders))
	for _, order := range orders {
		result = append(result, publicPaymentOrder(order))
	}
	return result
}

// publicPaymentOrder 转换单条支付记录为前端响应。
func publicPaymentOrder(order PaymentOrder) map[string]any {
	return map[string]any{
		"id":                       order.ID,
		"order_no":                 order.OrderNo,
		"order_type":               defaultString(order.OrderType, "subscription"),
		"user_email":               order.UserEmail,
		"plan_id":                  order.PlanID,
		"plan_name":                order.PlanName,
		"member_type":              order.MemberType,
		"duration_days":            order.DurationDays,
		"original_amount_cents":    order.OriginalAmountCents,
		"discount_amount_cents":    order.DiscountAmountCents,
		"upgrade_from_member_type": order.UpgradeFromType,
		"upgrade_credit_cents":     order.UpgradeCreditCents,
		"amount_cents":             order.AmountCents,
		"amount":                   centsToYuanString(order.AmountCents),
		"bonus_amount_cents":       order.BonusAmountCents,
		"bonus_amount":             centsToYuanString(order.BonusAmountCents),
		"payment_provider":         order.PaymentProvider,
		"trade_no":                 order.TradeNo,
		"status":                   order.Status,
		"paid_at":                  order.PaidAt,
		"expired_at":               order.ExpiredAt,
		"created_at":               order.CreatedAt,
	}
}

// generatePaymentOrderNo 生成会员订阅订单号。
func generatePaymentOrderNo() string {
	return fmt.Sprintf("S%d", time.Now().UnixNano())
}

// priceToCents 将元价格转换成分。
func priceToCents(value float64) int {
	return int(math.Round(value * 100))
}

// yuanTextToCents 将元字符串转换成分。
func yuanTextToCents(value string) (int, error) {
	text := strings.TrimSpace(value)
	sign := ""
	if strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+") {
		sign, text = text[:1], text[1:]
	}
	parts := strings.Split(text, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("金额格式不正确")
	}
	fraction := "00"
	if len(parts) == 2 {
		if len(parts[1]) > 2 {
			return 0, errors.New("金额最多保留两位小数")
		}
		fraction = (parts[1] + "00")[:2]
	}
	digits := parts[0] + fraction
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return 0, errors.New("金额格式不正确")
		}
	}
	cents, err := strconv.ParseInt(sign+digits, 10, 32)
	if err != nil {
		return 0, errors.New("金额超出可填写范围")
	}
	return int(cents), nil
}

// defaultString 返回非空字符串或默认值。
func defaultString(value string, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
