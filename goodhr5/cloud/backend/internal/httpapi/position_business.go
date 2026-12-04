// 本文件维护岗位与客户的直接关系及独立项目列表，复用现有岗位权限，不删除旧客户岗位和绑定。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// positionBusiness 按当前岗位权限保存同团队客户和业务资料；显式配置平台须已存在本人平台账号。
func (s *GoodTalentService) positionBusiness(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.db == nil {
		gtWriteError(w, gtFail(503, "STORAGE_UNAVAILABLE", "数据库暂时不可用"))
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/positions-business/")
	if id == "" || strings.Contains(id, "/") {
		gtWriteError(w, gtFail(404, "NOT_FOUND", "岗位暂时找不到"))
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	tenant, err := s.recordAccess(r, tx, "jobs", id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	var customer, owner, platform, runtimeStatus string
	var business []byte
	var configured bool
	err = tx.QueryRowContext(r.Context(), `SELECT coalesce(customer_id,''),business_config,automation_configured,user_id::text,platform_id,status FROM positions WHERE id::text=$1 FOR UPDATE`, id).Scan(&customer, &business, &configured, &owner, &platform, &runtimeStatus)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	if r.Method == "PATCH" {
		var req struct {
			Customer   *string         `json:"customer_id"`
			Business   json.RawMessage `json:"business_config"`
			Configured *bool           `json:"automation_configured"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, gtJSONLimit)).Decode(&req) != nil {
			gtWriteError(w, gtFail(422, "INVALID_RECORD", "岗位资料没读完整"))
			return
		}
		if req.Customer != nil {
			customer = strings.TrimSpace(*req.Customer)
			if customer != "" {
				var exists bool
				err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM headhunter_customers WHERE id=$1 AND tenant_id=$2 FOR SHARE)`, customer, tenant).Scan(&exists)
				if err != nil {
					gtWriteError(w, err)
					return
				}
				if !exists {
					gtWriteError(w, gtFail(422, "CUSTOMER_REFERENCE_MISMATCH", "请选择当前团队的客户"))
					return
				}
			}
		}
		if len(req.Business) > 0 {
			p, e := gtPayload(req.Business)
			if e != nil {
				gtWriteError(w, gtFail(422, "INVALID_RECORD", "岗位业务资料应为完整对象"))
				return
			}
			if len(gtText(p, "description")) > 500000 || len(gtText(p, "requirement")) > 500000 {
				gtWriteError(w, gtFail(413, "FIELD_TOO_LARGE", "岗位资料太长，请分开整理"))
				return
			}
			state := gtText(p, "status")
			if state != "" && !gtContains([]string{"open", "paused", "closed"}, state) {
				gtWriteError(w, gtFail(422, "INVALID_RECORD", "请选择招聘中、暂停或关闭"))
				return
			}
			if runtimeStatus == "running" && state != "open" && state != "" {
				gtWriteError(w, gtFail(409, "BATCH_STATE_CONFLICT", "先停止正在运行的岗位，再调整业务状态"))
				return
			}
			business = req.Business
		}
		if req.Configured != nil {
			configured = *req.Configured
			if configured {
				var account bool
				err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM platform_accounts WHERE user_id=$1 AND platform_id=$2)`, owner, platform).Scan(&account)
				if err != nil {
					gtWriteError(w, err)
					return
				}
				if platform == "" || !account {
					gtWriteError(w, gtFail(409, "PLATFORM_CONFIGURATION_REQUIRED", "先在岗位配置里选择平台，并登录对应平台账号"))
					return
				}
			}
		}
		_, err = tx.ExecContext(r.Context(), `UPDATE positions SET customer_id=nullif($2,''),business_config=$3,automation_configured=$4,is_open=CASE WHEN $3::jsonb->>'status' IN ('open','paused','closed') THEN $3::jsonb->>'status'='open' ELSE is_open END,updated_at=now() WHERE id::text=$1`, id, customer, string(business), configured)
		if err != nil {
			gtWriteError(w, err)
			return
		}
	} else if r.Method != "GET" {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "这个入口仅支持查看和保存"))
		return
	}
	var data any
	if json.Unmarshal(business, &data) != nil {
		data = map[string]any{}
	}
	if err = tx.Commit(); err != nil {
		gtWriteError(w, err)
		return
	}
	gtReply(w, 200, map[string]any{"customer_id": customer, "business_config": data, "automation_configured": configured})
}

// projects 分页读取独立项目，不虚构客户或岗位外键；非管理员只返回本人负责的项目。
func (s *GoodTalentService) projects(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "项目资料暂时仅支持查看"))
		return
	}
	if s == nil || s.db == nil {
		gtWriteError(w, gtFail(503, "STORAGE_UNAVAILABLE", "数据库暂时不可用"))
		return
	}
	session, err := s.webSession(r)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	page, size = normalizeCandidatePage(page, size)
	where := ` FROM headhunter_projects p JOIN users u ON u.tenant_id=p.tenant_id WHERE lower(u.email)=lower($1) AND u.status='active' AND (u.role='admin' OR lower(p.owner_email)=lower(u.email))`
	where += ` AND (p.payload->>'name' ILIKE $2 OR p.payload->>'overview' ILIKE $2)`
	keyword := "%" + r.URL.Query().Get("q") + "%"
	var total int
	if err = s.db.QueryRowContext(r.Context(), `SELECT count(*)`+where, session.Email, keyword).Scan(&total); err != nil {
		gtWriteError(w, err)
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT p.id::text,p.payload,p.owner_email`+where+` ORDER BY p.updated_at DESC,p.id LIMIT $3 OFFSET $4`, session.Email, keyword, size, (page-1)*size)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, owner string
		var raw []byte
		if err = rows.Scan(&id, &raw, &owner); err != nil {
			break
		}
		p, e := gtPayload(raw)
		if e != nil {
			err = e
			break
		}
		items = append(items, map[string]any{"id": id, "name": gtText(p, "name"), "overview": gtText(p, "overview"), "owner_email": owner})
	}
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	gtReply(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": size})
}
