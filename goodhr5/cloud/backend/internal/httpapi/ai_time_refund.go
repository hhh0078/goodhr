// 本文件核对时间套餐的实付订单和有效账期，按剩余整天原路退款，不触碰旧会员或按量钱包。
package httpapi

import (
	"errors"
	"time"
)

const refundTypeAITime = "ai_time"

var errTimeRefundChanged = errors.New("可退天数或订单有变化，请重新打开退款窗口核对。")

// timeRefundEligibility 使用下单时的实付分和天数，已用不足一天算一天；不足一分的部分舍去。
func timeRefundEligibility(order PaymentOrder, account AITimeAccount, now time.Time) paymentRefundEligibility {
	if order.OrderType != refundTypeAITime || order.PaymentProvider != wechatPayProviderName || order.Status != "paid" ||
		order.PaidAt == nil || order.PaidAt.After(now) || order.AmountCents <= 0 || order.DurationDays <= 0 ||
		order.UserEmail != account.UserEmail || !account.active(now) {
		return paymentRefundEligibility{}
	}
	const day = 24 * time.Hour
	used := 1
	if elapsed := now.Sub(*order.PaidAt); elapsed > 0 {
		used = int((elapsed-1)/day) + 1
	}
	remaining := max(0, min(order.DurationDays-used, int(account.ExpiresAt.Sub(now)/day)))
	return paymentRefundEligibility{Order: order, DeductedDays: remaining, AvailableCents: int(int64(order.AmountCents) * int64(remaining) / int64(order.DurationDays))}
}

// timeRefundQuoteItem 返回当前账期本人可选的原订单，区分无订单和不足一个可退整天。
func (s *PaymentService) timeRefundQuoteItem(email string) map[string]any {
	store := timeStoreOf(s.aiWallet)
	if store == nil {
		return refundQuoteItem(paymentRefundEligibility{}, errors.New("暂时没有可退款的时间套餐。"))
	}
	options, err := store.TimeRefundOptions(email, s.orders)
	if err != nil {
		return refundQuoteItem(paymentRefundEligibility{}, errors.New("套餐订单暂时没查清楚，请稍后再试。"))
	}
	if len(options) == 0 {
		return refundQuoteItem(paymentRefundEligibility{}, errors.New("没有可退的完整套餐天数。已使用不足一天按一天计算，已申请的订单不会重复退款。"))
	}
	items := make([]map[string]any, 0, len(options))
	for _, option := range options {
		item := refundQuoteItem(option, nil)
		item["order_no"], item["plan_name"], item["duration_days"] = option.Order.OrderNo, option.Order.PlanName, option.Order.DurationDays
		item["paid_at"], item["paid_amount"], item["deducted_days"] = option.Order.PaidAt, centsToYuanString(option.Order.AmountCents), option.DeductedDays
		items = append(items, item)
	}
	result := refundQuoteItem(options[0], nil)
	result["orders"] = items
	return result
}

// matchTimeRefund 在用户确认后重新核对订单、可退金额和扣减天数，不接受替换订单或任意金额。
func matchTimeRefund(order PaymentOrder, account AITimeAccount, refund PaymentRefund, now time.Time) bool {
	quote := timeRefundEligibility(order, account, now)
	return refund.RefundType == refundTypeAITime && refund.UserEmail == order.UserEmail && order.OrderNo == refund.OrderNo &&
		refund.AmountCents > 0 && refund.AmountCents == quote.AvailableCents && refund.DeductedDays > 0 && refund.DeductedDays == quote.DeductedDays
}

// validateTimeRefundResult 核实退款权益归属和渠道单号，已确定的结果不能被迟到回调逆转。
func validateTimeRefundResult(refund PaymentRefund, providerID string) error {
	if refund.RefundType != refundTypeAITime || refund.DeductedDays <= 0 || (!refund.RightsReserved && !walletRefundTerminal(refund.Status)) ||
		(providerID != "" && refund.ProviderRefundID != "" && refund.ProviderRefundID != providerID) {
		return errors.New("时间套餐退款记录与原申请不匹配。")
	}
	return nil
}

// timeRefundRestoreTarget 延迟关单时优先补回当前账期，没有新套餐则从此刻补足曾预扣的时间。
func timeRefundRestoreTarget(accounts []AITimeAccount, originalID string, now time.Time) (AITimeAccount, error) {
	var original AITimeAccount
	for _, a := range accounts {
		if a.ID == originalID {
			original = a
		}
	}
	if original.ID == "" {
		return original, errors.New("套餐退款对应的账期不存在。")
	}
	for _, a := range accounts {
		if a.active(now) {
			return a, nil
		}
	}
	original.ExpiresAt = now
	return original, nil
}
