// 本文件限定邮件凭证的收件人、待确认问题和可写版本，领取答复与凭证更新共用事务。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

type questionMailGrant struct {
	Question     replyQuestion
	TenantID     string
	PositionName string
	Email        string
}

type questionMailField struct {
	Question string
	Token    string
	URL      string
}

// createQuestionMailGrants 只为当前收件人自己岗位中的待补问题签发随机凭证。
func (s *PostgresAutoReplyStore) createQuestionMailGrants(ctx context.Context, noticeID string, ids []string) ([]questionMailField, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 只回收已过期的专用凭证，发信摘要及答复历史仍由现有流程保留。
	if _, err = tx.ExecContext(ctx, `DELETE FROM auto_reply_question_mail_grants WHERE expires_at<=now()`); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT q.id,q.version,q.question FROM auto_reply_notice_summaries n
	 JOIN auto_reply_cloud_questions q ON q.tenant_id=n.tenant_id AND q.position_id=n.position_id
	 JOIN positions p ON p.id=n.position_id
	 JOIN users u ON u.id=p.user_id AND u.tenant_id=n.tenant_id AND u.status='active' AND lower(n.recipient_email)=lower(COALESCE((SELECT m.email FROM auto_reply_mailboxes m WHERE m.user_id=u.id AND m.verified_at IS NOT NULL AND m.email<>''),u.email))
 AND NOT EXISTS(SELECT 1 FROM auto_reply_mailboxes m WHERE m.user_id=u.id AND m.verified_at>n.created_at)
	 WHERE n.id=$1 AND n.status='pending' AND q.id::text=ANY($2::text[]) AND q.question<>'' AND q.status IN ('pending','failed')
	   AND EXISTS(SELECT 1 FROM auto_reply_cloud_question_sources x WHERE x.question_id=q.id AND x.tenant_id=n.tenant_id AND x.user_id=u.id)
	 ORDER BY array_position($2::text[],q.id::text)`, noticeID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var questions []replyQuestion
	for rows.Next() {
		var q replyQuestion
		if err = rows.Scan(&q.ID, &q.Version, &q.Question); err != nil {
			return nil, err
		}
		questions = append(questions, q)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	fields := make([]questionMailField, 0, len(questions))
	for _, q := range questions {
		token, tokenErr := randomToken()
		if tokenErr != nil {
			return nil, tokenErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO auto_reply_question_mail_grants(token_hash,notice_id,question_id,question_version) VALUES($1,$2,$3,$4)`,
			replyImportHash(token), noticeID, q.ID, q.Version); err != nil {
			return nil, err
		}
		fields = append(fields, questionMailField{Question: q.Question, Token: token})
	}
	return fields, tx.Commit()
}

const questionMailGrantQuery = `SELECT n.tenant_id,p.name,u.email,q.id,q.position_id,q.question,q.status,q.version,q.updated_at
 FROM auto_reply_question_mail_grants g
 JOIN auto_reply_notice_summaries n ON n.id=g.notice_id
 JOIN auto_reply_cloud_questions q ON q.id=g.question_id AND q.tenant_id=n.tenant_id AND q.position_id=n.position_id AND q.version=g.question_version
 JOIN positions p ON p.id=n.position_id
 JOIN users u ON u.id=p.user_id AND u.tenant_id=n.tenant_id AND u.status='active' AND lower(n.recipient_email)=lower(COALESCE((SELECT m.email FROM auto_reply_mailboxes m WHERE m.user_id=u.id AND m.verified_at IS NOT NULL AND m.email<>''),u.email))
 AND NOT EXISTS(SELECT 1 FROM auto_reply_mailboxes m WHERE m.user_id=u.id AND m.verified_at>n.created_at)
 WHERE g.token_hash=$1 AND g.expires_at>now() AND q.question<>''
   AND EXISTS(SELECT 1 FROM auto_reply_cloud_question_sources x WHERE x.question_id=q.id AND x.tenant_id=n.tenant_id AND x.user_id=u.id)`

// scanQuestionMailGrant 读取仍然属于当前岗位负责人的有效凭证，统一处理过期和版本失效。
func scanQuestionMailGrant(row *sql.Row) (g questionMailGrant, err error) {
	q := &g.Question
	err = row.Scan(&g.TenantID, &g.PositionName, &g.Email, &q.ID, &q.PositionID, &q.Question, &q.Status, &q.Version, &q.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// beginMailQuestionAnswer 在问题和凭证行锁下领取答复，重试只能使用自己领取过且仍有效的版本。
func (s *PostgresAutoReplyStore) beginMailQuestionAnswer(ctx context.Context, hash, answer string) (questionMailGrant, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return questionMailGrant{}, false, err
	}
	defer tx.Rollback()
	g, err := scanQuestionMailGrant(tx.QueryRowContext(ctx, questionMailGrantQuery+` FOR UPDATE OF g,q`, hash))
	if err != nil {
		return g, false, err
	}
	q := g.Question
	if q.Status == "resolved" {
		return g, false, nil
	}
	if q.Status == "processing" && time.Since(q.UpdatedAt) < 2*time.Minute {
		return g, false, errReplyStateConflict
	}
	q, claimed, err := claimQuestionAnswer(ctx, tx, g.TenantID, q.PositionID, q.ID, answer, q.Version)
	if err != nil {
		return g, false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE auto_reply_question_mail_grants SET question_version=$2 WHERE token_hash=$1`, hash, q.Version); err != nil {
		return g, false, err
	}
	g.Question = q
	return g, claimed, tx.Commit()
}
