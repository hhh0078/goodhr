// 本文件负责本人已核实答复的选择性复用，只复制公开事实，不复制候选人对话和发送任务。
package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"sort"
	"unicode/utf8"
)

type replySupplement struct {
	ID       string `json:"id"`
	Position string `json:"position_id"`
	Name     string `json:"position_name"`
	Company  string `json:"company_profile_id"`
	Version  int    `json:"version"`
	Fact     string `json:"fact"`
}
type replySupplementRequest struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Targets []struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	} `json:"targets"`
}

// replySupplementQuery 仅允许从仍保存在原岗位正文的独立片段复用，改过公司、删除原文或重新归档后旧记录失效。
const replySupplementQuery = `SELECT q.id,q.position_id,p.name,c.company_profile_id,q.version,q.applied_fact
 FROM auto_reply_cloud_questions q JOIN positions p ON p.id=q.position_id
 JOIN users u ON u.id=p.user_id AND u.tenant_id=q.tenant_id AND u.status='active'
 JOIN position_auto_reply_configs c ON c.position_id=p.id AND c.tenant_id=q.tenant_id AND c.company_profile_id=q.applied_company_profile_id
 WHERE u.tenant_id=$1 AND lower(u.email)=lower($2) AND q.status='resolved' AND q.applied_target='position'
 AND q.applied_fact<>'' AND strpos(chr(10)||trim(c.position_description)||chr(10),chr(10)||q.applied_fact||chr(10))>0`

// copyReplySupplement 在同一事务逐个验证本人岗位、当前公司和版本，不覆盖任何原有问答或开关。
func (s *PostgresAutoReplyStore) copyReplySupplement(ctx context.Context, tenant, email string, in replySupplementRequest) error {
	if len(in.Targets) == 0 || in.ID == "" {
		return newAutoReplyValidationError("请选中要补充的岗位")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var src replySupplement
	err = tx.QueryRowContext(ctx, replySupplementQuery+" AND q.id::text=$3 AND q.version=$4 FOR SHARE OF q,c,p", tenant, email, in.ID, in.Version).Scan(&src.ID, &src.Position, &src.Name, &src.Company, &src.Version, &src.Fact)
	if err == sql.ErrNoRows {
		return errReplyStateConflict
	}
	if err != nil {
		return err
	}
	sort.Slice(in.Targets, func(i, j int) bool { return in.Targets[i].ID < in.Targets[j].ID })
	for i, t := range in.Targets {
		if t.ID == src.Position || (i > 0 && t.ID == in.Targets[i-1].ID) {
			return ErrAutoReplyForbidden
		}
		var description string
		err = tx.QueryRowContext(ctx, `SELECT c.position_description FROM position_auto_reply_configs c
 JOIN positions p ON p.id=c.position_id JOIN users u ON u.id=p.user_id AND u.tenant_id=c.tenant_id
 WHERE c.tenant_id=$1 AND lower(u.email)=lower($2) AND c.position_id::text=$3 AND c.company_profile_id=$4
 AND c.version=$5 AND p.is_open AND p.automation_configured AND u.status='active' FOR UPDATE OF c,p`, tenant, email, t.ID, src.Company, t.Version).Scan(&description)
		if err == sql.ErrNoRows {
			return errReplyStateConflict
		}
		if err != nil {
			return err
		}
		merged := mergeEditableReplyFact(description, "", src.Fact)
		if utf8.RuneCountInString(merged) > 20000 {
			return newAutoReplyValidationError("岗位说明太长了，请先整理一下再复用")
		}
		if merged != description {
			_, err = tx.ExecContext(ctx, "UPDATE position_auto_reply_configs SET position_description=$3,version=version+1,updated_at=now() WHERE tenant_id=$1 AND position_id=$2", tenant, t.ID, merged)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Supplements 为登录者列出最近可复用的公开事实，邮件凭证不能代替登录授权。
func (s *AutoReplyService) Supplements(w http.ResponseWriter, r *http.Request) {
	a, ok := s.currentRequestContext(w, r, false, false)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := s.store.db.QueryContext(r.Context(), replySupplementQuery+" ORDER BY q.updated_at DESC,q.id LIMIT 100", a.Tenant.ID, a.Session.Email)
		if err != nil {
			writeAutoReplyStoreError(w, err, "暂时没读到补充资料")
			return
		}
		defer rows.Close()
		items := []replySupplement{}
		for rows.Next() {
			var v replySupplement
			if err = rows.Scan(&v.ID, &v.Position, &v.Name, &v.Company, &v.Version, &v.Fact); err != nil {
				writeAutoReplyStoreError(w, err, "补充资料不完整")
				return
			}
			items = append(items, v)
		}
		if rows.Err() != nil {
			writeAutoReplyStoreError(w, rows.Err(), "暂时没读到补充资料")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "items": items})
	case http.MethodPost:
		var in replySupplementRequest
		if decodeAutoReplyJSON(w, r, &in) != nil {
			return
		}
		if err := s.store.copyReplySupplement(r.Context(), a.Tenant.ID, a.Session.Email, in); err != nil {
			writeAutoReplyStoreError(w, err, "这次没有复用成功，请重新核对岗位")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeAutoReplyError(w, 405, "METHOD_NOT_ALLOWED", "请使用自动回复页面")
	}
}
