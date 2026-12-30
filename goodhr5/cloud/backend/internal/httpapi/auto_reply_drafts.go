// 本文件将公司、岗位设置、筛选条件、沟通话术和常见问答放在同一次工作台保存中。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type replyWorkspaceSave struct {
	Platform       string                 `json:"platform_id"`
	OtherPlatforms []string               `json:"other_platforms"`
	Jobs           []replyWorkspaceChange `json:"jobs"`
	Companies      []replyDraftCompany    `json:"companies"`
}

type replyDraftSettings struct {
	AINote      *string                  `json:"ai_note,omitempty"`
	Description string                   `json:"position_description"`
	Interval    int                      `json:"poll_interval_seconds"`
	Limit       int                      `json:"max_threads_per_checkpoint"`
	Library     string                   `json:"phrases_version"`
	Conditions  []PositionReplyCondition `json:"conditions"`
	Overrides   []ReplyPhrase            `json:"phrase_overrides"`
}

type replyDraftCompany struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Contact  string `json:"contact"`
	Overview string `json:"overview"`
	Extra    string `json:"extra_info"`
	Updated  string `json:"updated_at"`
	Deleted  bool   `json:"deleted,omitempty"`
}

// profile 将网页允许编辑的公司字段转换为档案；不接受客户端提交的团队或作者身份。
func (d replyDraftCompany) profile() CompanyProfile {
	updated, _ := time.Parse(time.RFC3339Nano, d.Updated)
	return CompanyProfile{ID: d.ID, Name: d.Name, Address: d.Address, Contact: d.Contact, Overview: d.Overview, ExtraInfo: d.Extra, UpdatedAt: updated}
}

// config 从当前账号已核对的岗位构造写入数据，只保留允许编辑的字段。
func (d replyDraftSettings) config(id, tenant, company string, enabled bool) PositionAutoReplyConfig {
	return PositionAutoReplyConfig{PositionID: id, TenantID: tenant, CompanyProfileID: company, Enabled: enabled, PositionDescription: d.Description, AINote: d.AINote, ResumeRequestMessage: AutoReplyDefaultResumeRequestMessage, PollIntervalSeconds: d.Interval, MaxThreadsPerCheckpoint: d.Limit, PhrasesVersion: d.Library, PhraseOverrides: d.Overrides, Conditions: d.Conditions}
}

// loadReplySettings 在同一读取快照批量加载本人岗位的设置，共享话术库只传一份。
func loadReplySettings(ctx context.Context, tx *sql.Tx, tenant string, jobs []replyWorkspaceJob) (autoReplyLibrary, error) {
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT config_value::text FROM system_configs WHERE config_key=$1 AND enabled", autoReplyLibraryKey).Scan(&raw); err != nil {
		return autoReplyLibrary{}, err
	}
	lib, err := parseAutoReplyLibrary(raw)
	if err != nil || len(jobs) == 0 {
		return lib, err
	}
	rev := lib.revision()
	byID := map[string]*replyDraftSettings{}
	ids := make([]string, len(jobs))
	for i, j := range jobs {
		d := &replyDraftSettings{Description: j.Description, Interval: 5, Limit: 3, Library: rev, Overrides: []ReplyPhrase{}, Conditions: []PositionReplyCondition{}}
		ids[i] = j.ID
		byID[j.ID] = d
		jobs[i].Settings = d
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return lib, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.position_id, c.poll_interval_seconds,c.max_threads_per_checkpoint,c.ai_note,c.phrase_overrides,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',k.id,'type',k.condition_type,'content',k.content,'sort_order',k.sort_order,'enabled',k.enabled) ORDER BY k.sort_order,k.id)
 FROM position_reply_conditions k WHERE k.tenant_id=c.tenant_id AND k.position_id=c.position_id),'[]'::jsonb)
 FROM position_auto_reply_configs c WHERE c.tenant_id=$1 AND c.position_id IN (SELECT jsonb_array_elements_text($2::jsonb)::uuid)`, tenant, string(encoded))
	if err != nil {
		return lib, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var interval, limit int
		var note string
		var overrides, conditions []byte
		if err = rows.Scan(&id, &interval, &limit, &note, &overrides, &conditions); err != nil {
			return lib, err
		}
		d := byID[id]
		if d == nil {
			return lib, errReplyStateConflict
		}
		d.Interval, d.Limit, d.AINote = interval, limit, &note
		if err = json.Unmarshal(overrides, &d.Overrides); err != nil {
			return lib, err
		}
		if err = json.Unmarshal(conditions, &d.Conditions); err != nil {
			return lib, err
		}
	}
	return lib, rows.Err()
}

// saveDraftCompanies 在原事务里核对团队、删除权限、更新时间与关联岗位。临时编号只用于把新档案关联到本次草稿。
func saveDraftCompanies(ctx context.Context, tx *sql.Tx, tenant, uid string, admin bool, list []replyDraftCompany) (map[string]string, error) {
	ids := map[string]string{}
	for _, d := range list {
		if d.ID == "" || ids[d.ID] != "" {
			return nil, errReplyStateConflict
		}
		ids[d.ID] = d.ID
		item := d.profile()
		if strings.HasPrefix(d.ID, "new_") {
			if d.Deleted || d.Updated != "" {
				return nil, errReplyStateConflict
			}
			item.ID = ""
		} else if item.UpdatedAt.IsZero() {
			return nil, errReplyStateConflict
		}
		if d.Deleted {
			if !admin {
				return nil, ErrAutoReplyForbidden
			}
			var id string
			err := tx.QueryRowContext(ctx, `SELECT id FROM tenant_company_profiles WHERE tenant_id=$1 AND id::text=$2 AND updated_at=$3 FOR UPDATE`, tenant, d.ID, item.UpdatedAt).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errReplyStateConflict
			}
			if err != nil {
				return nil, err
			}
			result, err := tx.ExecContext(ctx, `DELETE FROM tenant_company_profiles p WHERE tenant_id=$1 AND p.id=$2 AND NOT EXISTS(SELECT 1 FROM position_auto_reply_configs c WHERE c.company_profile_id=p.id)`, tenant, id)
			if err != nil {
				return nil, err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return nil, newAutoReplyValidationError("公司还有岗位在用，没删除。请先核对所属岗位。")
			}
			continue
		}
		if err := validateCompanyProfile(item); err != nil {
			return nil, err
		}
		saved, err := saveReplyCompany(ctx, tx, tenant, uid, item)
		if err != nil {
			return nil, err
		}
		ids[d.ID] = saved.ID
	}
	return ids, nil
}
