// 本文件处理自动回复专用收件邮箱，只影响提醒投递，不修改登录邮箱、微信身份或团队归属。
package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

// replyMailbox 按当前岗位负责人的账号取已验证邮箱，真实邮箱账号在未换绑时沿用登录邮箱。
func (s *PostgresAutoReplyStore) replyMailbox(ctx context.Context, tenant, login string) (string, error) {
	var email string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(m.email,''),u.email) FROM users u LEFT JOIN auto_reply_mailboxes m ON m.user_id=u.id AND m.verified_at IS NOT NULL
 WHERE u.tenant_id=$1 AND lower(u.email)=lower($2) AND u.status='active'`, tenant, login).Scan(&email)
	if isWechatAccount(email) {
		email = ""
	}
	return email, err
}

// mailboxDigest 让不同登录用户、用途及目标邮箱的验证码互相隔离。
func mailboxDigest(uid, address, code string) string {
	sum := sha256.Sum256([]byte("auto-reply-mailbox\x00" + uid + "\x00" + address + "\x00" + code))
	return hex.EncodeToString(sum[:])
}

// issueMailboxCode 对收件地址与申请人同时限流，换绑未完成时继续使用之前验证过的邮箱。
func (s *PostgresAutoReplyStore) issueMailboxCode(ctx context.Context, uid, address, code string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", "reply-mail:"+address); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO auto_reply_mailboxes AS m(user_id,pending_email,code_hash,sent_at)
 SELECT $1,$2,$3,now() WHERE NOT EXISTS(SELECT 1 FROM auto_reply_mailboxes WHERE pending_email=$2 AND sent_at>now()-interval '60 seconds')
 ON CONFLICT(user_id) DO UPDATE SET pending_email=$2,code_hash=$3,sent_at=now(),failures=0
 WHERE m.sent_at IS NULL OR m.sent_at<=now()-interval '60 seconds'`, uid, address, mailboxDigest(uid, address, code))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return newAutoReplyValidationError("刚发过验证码，请稍等一分钟再试")
	}
	return tx.Commit()
}

// verifyMailboxCode 一次更新完成过期检查、计错、成功绑定与验证码消费，失败不替换已验证的邮箱。
func (s *PostgresAutoReplyStore) verifyMailboxCode(ctx context.Context, uid, address, code string) error {
	var success bool
	err := s.db.QueryRowContext(ctx, `UPDATE auto_reply_mailboxes SET
   email=CASE WHEN code_hash=$3 THEN pending_email ELSE email END,
   verified_at=CASE WHEN code_hash=$3 THEN now() ELSE verified_at END,
   pending_email=CASE WHEN code_hash=$3 THEN '' ELSE pending_email END,
   failures=CASE WHEN code_hash=$3 THEN 0 ELSE failures+1 END,
   code_hash=CASE WHEN code_hash=$3 THEN '' ELSE code_hash END
 WHERE user_id=$1 AND pending_email=$2 AND code_hash<>'' AND sent_at>now()-interval '10 minutes' AND failures<5 RETURNING code_hash=''`, uid, address, mailboxDigest(uid, address, code)).Scan(&success)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !success {
		return newAutoReplyValidationError("验证码不正确或已失效，请核对邮箱后重试")
	}
	return err
}

// Mailbox 只接受登录用户主动申请和确认的专用验证码，邮件服务异常不影响启动自动回复。
func (s *AutoReplyService) Mailbox(w http.ResponseWriter, r *http.Request) {
	a, ok := s.currentRequestContext(w, r, false, false)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		email, err := s.store.replyMailbox(ctx, a.Tenant.ID, a.Session.Email)
		if err != nil {
			writeAutoReplyStoreError(w, err, "提醒邮箱暂时没读到")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "email": email})
		return
	}
	if r.Method != http.MethodPost {
		writeAutoReplyError(w, 405, "METHOD_NOT_ALLOWED", "请从提醒邮箱入口操作")
		return
	}
	var in struct {
		Action string `json:"action"`
		Email  string `json:"email"`
		Code   string `json:"code"`
	}
	if decodeAutoReplyJSON(w, r, &in) != nil {
		return
	}
	email := gtEmail(in.Email)
	if email == "" || len(email) > 254 || isWechatAccount(email) || strings.HasSuffix(email, ".invalid") || !s.auth.emailDomainAllowed(email) {
		writeAutoReplyError(w, 400, "INVALID_EMAIL", "请填写可收信的常用邮箱，例如 QQ 或 163 邮箱")
		return
	}
	uid, err := s.store.activeTenantUserID(ctx, a.Tenant.ID, a.Session.Email)
	if err != nil {
		writeAutoReplyStoreError(w, err, "没找到当前账号")
		return
	}
	switch in.Action {
	case "send":
		code, err := randomDigits(6)
		if err != nil || s.mailer == nil {
			writeAutoReplyError(w, 503, "MAIL_UNAVAILABLE", "暂时无法发送，可以先跳过")
			return
		}
		if err = s.store.issueMailboxCode(ctx, uid, email, code); err != nil {
			writeAutoReplyStoreError(w, err, "验证码暂时没准备好")
			return
		}
		plain := "自动回复提醒邮箱的验证码是 " + code + "，10 分钟内有效。仅用于接收 GoodHR 招聘问题提醒，不能登录。若非本人操作请忽略，不要转发验证码。"
		if err = s.mailer.SendCustomHTML(email, "GoodHR 自动回复提醒邮箱验证", "<p>"+plain+"</p>", plain); err != nil {
			writeAutoReplyError(w, 502, "MAIL_SEND_FAILED", "验证码暂时没发出去，可以稍后重试或先跳过")
			return
		}
	case "verify":
		if err = s.store.verifyMailboxCode(ctx, uid, email, strings.TrimSpace(in.Code)); err != nil {
			writeAutoReplyStoreError(w, err, "邮箱验证没完成")
			return
		}
	default:
		writeAutoReplyError(w, 400, "INVALID_ACTION", "请重新打开邮箱设置")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "email": email})
}
