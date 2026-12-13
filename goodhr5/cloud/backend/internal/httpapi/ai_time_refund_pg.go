// 本文件在 PostgreSQL 账号事务内预扣、恢复时间套餐天数，并复用原微信退款流水和对账状态。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// pgTimeRefundOptions 只接受本账期已发放且没有占用退款的微信订单，按支付时间倒序返回。
func pgTimeRefundOptions(ctx context.Context, tx *sql.Tx, account AITimeAccount, now time.Time) ([]paymentRefundEligibility, error) {
	rows, err := tx.QueryContext(ctx, `SELECT o.order_no,o.user_email,o.order_type,o.payment_provider,o.status,o.plan_name,o.amount_cents,o.duration_days,o.paid_at
 FROM ai_time_grants g JOIN payment_orders o ON o.order_no=g.order_no
 WHERE g.account_id=$1 AND o.user_email=$2 AND o.order_type='ai_time' AND o.status='paid'
 AND NOT EXISTS (SELECT 1 FROM payment_refunds f WHERE f.order_no=o.order_no AND f.status NOT IN ('failed','closed'))
 ORDER BY o.paid_at DESC,o.order_no DESC`, account.ID, account.UserEmail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var options []paymentRefundEligibility
	for rows.Next() {
		var o PaymentOrder
		if err = rows.Scan(&o.OrderNo, &o.UserEmail, &o.OrderType, &o.PaymentProvider, &o.Status, &o.PlanName, &o.AmountCents, &o.DurationDays, &o.PaidAt); err != nil {
			return nil, err
		}
		option := timeRefundEligibility(o, account, now)
		if option.AvailableCents > 0 {
			options = append(options, option)
		}
	}
	return options, rows.Err()
}

// TimeRefundOptions 查询本人当前有效账期，不结算或修改任何余额。
func (s *PostgresAITimeStore) TimeRefundOptions(email string, _ PaymentStore) ([]paymentRefundEligibility, error) {
	var options []paymentRefundEligibility
	_, err := s.transaction(email, func(ctx context.Context, tx *sql.Tx, accounts []AITimeAccount) (AITimeAccount, error) {
		now := time.Now()
		if len(accounts) == 0 || !accounts[0].active(now) {
			return AITimeAccount{}, nil
		}
		var err error
		options, err = pgTimeRefundOptions(ctx, tx, accounts[0], now)
		return accounts[0], err
	})
	return options, err
}

// ReserveTimeRefund 用续费同一事务锁复核订单及整天数，防止跨天旧报价、并发退款和重复扣减。
func (s *PostgresAITimeStore) ReserveTimeRefund(refund PaymentRefund, _ PaymentStore) (PaymentRefund, error) {
	var stored PaymentRefund
	_, err := s.transaction(refund.UserEmail, func(ctx context.Context, tx *sql.Tx, accounts []AITimeAccount) (AITimeAccount, error) {
		now := time.Now()
		if len(accounts) == 0 {
			return AITimeAccount{}, errTimeRefundChanged
		}
		a := accounts[0]
		options, err := pgTimeRefundOptions(ctx, tx, a, now)
		if err != nil {
			return a, err
		}
		for _, option := range options {
			if !matchTimeRefund(option.Order, a, refund, now) {
				continue
			}
			stored, err = scanPaymentRefund(tx.QueryRowContext(ctx, `INSERT INTO payment_refunds(refund_no,order_no,user_id,user_email,refund_type,amount_cents,deducted_days,rights_reserved,status)
   SELECT $1,order_no,user_id,user_email,'ai_time',$3,$4,true,'pending' FROM payment_orders
   WHERE order_no=$2 AND user_email=$5 AND status='paid' AND order_type='ai_time' RETURNING `+paymentRefundColumns, refund.RefundNo, refund.OrderNo, refund.AmountCents, refund.DeductedDays, refund.UserEmail))
			if err != nil {
				return a, err
			}
			a.ExpiresAt = a.ExpiresAt.Add(-time.Duration(refund.DeductedDays) * 24 * time.Hour)
			_, err = tx.ExecContext(ctx, `UPDATE ai_time_accounts SET expires_at=$2,updated_at=$3 WHERE id=$1`, a.ID, a.ExpiresAt, now)
			return a, err
		}
		return a, errTimeRefundChanged
	})
	return stored, err
}

// restorePGTimeRefund 仅在明确失败时补足预扣天数；如等待期间套餐已过期，一并恢复当时回收的额度。
func restorePGTimeRefund(ctx context.Context, tx *sql.Tx, accounts []AITimeAccount, refund PaymentRefund, now time.Time) error {
	var original string
	if err := tx.QueryRowContext(ctx, `SELECT account_id FROM ai_time_grants WHERE order_no=$1`, refund.OrderNo).Scan(&original); err != nil {
		return err
	}
	target, err := timeRefundRestoreTarget(accounts, original, now)
	if err != nil {
		return err
	}
	target.ExpiresAt = target.ExpiresAt.Add(time.Duration(refund.DeductedDays) * 24 * time.Hour)
	if !accounts[0].active(now) && target.BalanceUnits == 0 {
		var units int64
		err = tx.QueryRowContext(ctx, `SELECT -change_units FROM ai_balance_records WHERE user_email=$1 AND related_order_no=$2
  AND category='time_package_expiry' AND created_at>=$3 AND change_units<0 ORDER BY created_at DESC LIMIT 1`, refund.UserEmail, target.ID, refund.CreatedAt).Scan(&units)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if units > 0 {
			target.BalanceUnits = units
			return savePGTimeRecord(ctx, tx, target, AIWalletRecord{Category: "time_package_adjust", Reason: "退款未完成，恢复到期回收的套餐额度", ChangeUnits: units}, now)
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_time_accounts SET expires_at=$2,updated_at=$3 WHERE id=$1`, target.ID, target.ExpiresAt, now)
	return err
}

// ResolveTimeRefund 将退款终态与天数返还原子提交，通知乱序或重复时不会重复恢复。
func (s *PostgresAITimeStore) ResolveTimeRefund(ref PaymentRefund, status, providerID, raw string, _ PaymentStore) (PaymentRefund, error) {
	var stored PaymentRefund
	_, err := s.transaction(ref.UserEmail, func(ctx context.Context, tx *sql.Tx, accounts []AITimeAccount) (AITimeAccount, error) {
		var empty AITimeAccount
		refund, err := scanPaymentRefund(tx.QueryRowContext(ctx, `SELECT `+paymentRefundColumns+` FROM payment_refunds WHERE refund_no=$1 AND user_email=$2 FOR UPDATE`, ref.RefundNo, ref.UserEmail))
		if err != nil {
			return empty, err
		}
		if err = validateTimeRefundResult(refund, providerID); err != nil {
			return empty, err
		}
		if walletRefundTerminal(refund.Status) {
			stored = refund
			return empty, nil
		}
		status = normalizeWalletRefundStatus(status)
		if status == "failed" || status == "closed" {
			if err = restorePGTimeRefund(ctx, tx, accounts, refund, time.Now()); err != nil {
				return empty, err
			}
		}
		if providerID == "" {
			providerID = refund.ProviderRefundID
		}
		stored, err = scanPaymentRefund(tx.QueryRowContext(ctx, `UPDATE payment_refunds SET status=$2,provider_refund_id=$3,response_data=$4::jsonb,
   rights_reserved=$2 NOT IN ('failed','closed'),updated_at=NOW(),completed_at=CASE WHEN $2='success' THEN NOW() ELSE completed_at END
   WHERE refund_no=$1 RETURNING `+paymentRefundColumns, refund.RefundNo, status, providerID, safeJSONText(raw)))
		return empty, err
	})
	return stored, err
}
