// Package httpapi 本文件在首次创建邮箱或微信账号时赠送独立的两天体验套餐，不增加按量本金或可退金额。
package httpapi

import (
	"context"
	"database/sql"
	"time"
)

const (
	signupTrialDays  = 2
	signupTrialCents = 99900
)

// newSignupTrial 固定注册当时的权益，不受在售套餐改价、下架或旧赠送配置影响。
func newSignupTrial(id, email string, now time.Time) (AITimeAccount, AIWalletRecord) {
	account := AITimeAccount{
		ID: id, UserEmail: email, PlanID: "signup_trial", PlanName: "新人体验套餐",
		ExpiresAt: now.Add(signupTrialDays * 24 * time.Hour), BalanceUnits: centsToAIUnits(signupTrialCents),
	}
	record := AIWalletRecord{Category: "time_package_grant", ChangeUnits: account.BalanceUnits, Reason: "新用户注册赠送 2 天体验套餐"}
	return account, record
}

// grantSignupTrial 在账号创建锁内发放一次体验额度，后续按普通时间套餐消费、续费和回收。
func (s *MemoryAITimeStore) grantSignupTrial(email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	account, record := newSignupTrial("trial-"+generatePaymentOrderNo(), email, now)
	s.accounts[account.ID] = account
	s.appendRecordLocked(account, record, now)
}

// grantSignupTrial 在创建用户的同一事务内发放。账期外键需要订单号，用用户唯一编号生成零元赠送凭据，不标记实付。
func (s *PostgresAITimeStore) grantSignupTrial(ctx context.Context, tx *sql.Tx, email string) error {
	var id string
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT 'trial-' || id::text, NOW() FROM users WHERE email=$1`, email).Scan(&id, &now); err != nil {
		return err
	}
	account, record := newSignupTrial(id, email, now)
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_orders
		(order_no, order_type, user_id, user_email, plan_id, plan_name, member_type, duration_days, amount_cents, payment_provider, status)
		SELECT $1, 'signup_trial', id, email, $3, $4, $5, $6, 0, 'system', 'gifted' FROM users WHERE email=$2`,
		account.ID, email, account.PlanID, account.PlanName, memberTypeMax, signupTrialDays); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO ai_time_accounts(id,user_email,plan_id,plan_name,expires_at,balance_units)
		VALUES($1,$2,$3,$4,$5,$6)`, account.ID, email, account.PlanID, account.PlanName, account.ExpiresAt, account.BalanceUnits); err != nil {
		return err
	}
	return savePGTimeRecord(ctx, tx, account, record, now)
}
