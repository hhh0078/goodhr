// 本文件为服务器维护命令补录指定会话的旧在线简历，复用正式身份校验、删除边界与账号版本锁。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// BackfillReplyProfile 仅从给定运行所属成员读取一条已采集资料，禁止传入候选人内容或跳过收据校验。
func BackfillReplyProfile(ctx context.Context, db *sql.DB, runID, conversationID string) (string, error) {
	var in onlineProfileStoreInput
	in.RequireCache = true
	in.Request.ConversationID = conversationID
	var row AutoReplyStateChange
	var version int64
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT o.tenant_id::text,o.user_id::text,u.email,o.version,r.payload->>'machine_id',
 cv.payload->>'position_id',cv.payload->>'platform_id',cv.payload->>'platform_account_id',i.payload->>'platform_candidate_id',
 c.id,c.payload,c.revision,c.sequence,c.payload#>'{online_profile,profile}'
 FROM auto_reply_cloud_entities r
 JOIN auto_reply_state_owners o USING(tenant_id,user_id)
 JOIN users u ON u.tenant_id=o.tenant_id AND u.id=o.user_id AND u.status='active'
 JOIN auto_reply_cloud_entities cv ON cv.tenant_id=o.tenant_id AND cv.user_id=o.user_id AND cv.kind='conversations' AND cv.id=$2
 JOIN positions p ON p.id::text=cv.payload->>'position_id' AND p.user_id=o.user_id
 JOIN auto_reply_cloud_entities c ON c.tenant_id=o.tenant_id AND c.user_id=o.user_id AND c.kind='candidates' AND c.id=cv.payload->>'candidate_id'
 JOIN auto_reply_cloud_entities i ON i.tenant_id=o.tenant_id AND i.user_id=o.user_id AND i.kind='identities' AND i.id=cv.payload->>'platform_identity_id'
 WHERE r.kind='runtime_runs' AND r.payload->>'id'=$1 AND c.payload#>>'{online_profile,profile_key}'<>''`, runID, conversationID).Scan(&in.Scope.TenantID, &in.UserID, &in.Scope.UserEmail, &version, &in.MachineID,
		&in.Request.PositionID, &in.Request.PlatformID, &in.Request.PlatformAccountID, &in.Request.PlatformCandidateID,
		&row.ID, &row.Payload, &row.Revision, &row.Sequence, &raw)
	if err != nil {
		return "", err
	}
	if in.MachineID == "" || json.Unmarshal(raw, &in.Request.Profile) != nil || in.Request.Profile.SourceKey == "" || in.Request.Profile.RawText == "" || in.Request.Profile.CandidateName == "" {
		return "", ErrAutoReplyForbidden
	}
	var candidate map[string]json.RawMessage
	var cache map[string]json.RawMessage
	if json.Unmarshal(row.Payload, &candidate) != nil || json.Unmarshal(candidate["online_profile"], &cache) != nil || cache == nil {
		return "", ErrAutoReplyForbidden
	}
	store := NewPostgresCandidateStore(db)
	result, err := store.saveOnlineProfile(ctx, in)
	if err != nil {
		return "", err
	}
	if result.CandidateID == "" {
		return "", errors.New("未能核实简历编号")
	}
	var previous string
	if value := cache["candidate_id"]; len(value) > 0 {
		if err = json.Unmarshal(value, &previous); err != nil {
			return "", err
		}
	}
	if previous != "" && previous != result.CandidateID {
		return "", ErrCandidateDuplicate
	}
	if previous == "" {
		cache["candidate_id"], _ = json.Marshal(result.CandidateID)
		cache["match_status"], _ = json.Marshal(result.MatchStatus)
		candidate["online_profile"], err = json.Marshal(cache)
		if err != nil {
			return "", err
		}
		row.Payload, err = json.Marshal(candidate)
		if err != nil {
			return "", err
		}
		row.Kind = "candidates"
		row.Revision++
		row.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if _, err = NewPostgresAutoReplyStore(db).CommitAutoReplyState(ctx, in.Scope.TenantID, in.UserID, version, []AutoReplyStateChange{row}); err != nil {
			return "", err
		}
	}
	// 已解析的附件沿用同一资料续写证明，按白名单只补空字段；未经核验的账号与手机号不能覆盖原档。
	var extra struct {
		Phone, Email, BirthYM, WorkRegion, WorkYears, ExpectedPosition, PersonalDescription, WorkStatus, Gender, Wechat string
		ResumeStructured                                                                                                bool `json:"resume_structured"`
		WorkExperiences                                                                                                 []CandidateWorkExperience
		Educations                                                                                                      []CandidateEducation
		Certificates                                                                                                    []CandidateCertificate
		Honors                                                                                                          []CandidateHonor
		ProjectExperiences                                                                                              []CandidateProjectExperience
	}
	if err = json.Unmarshal(row.Payload, &extra); err != nil {
		return "", err
	}
	if extra.ResumeStructured || extra.Phone != "" {
		fields, err := autoReplyResumeFields(map[string]any{"candidate_name": in.Request.Profile.CandidateName, "phone": extra.Phone, "gender": extra.Gender, "wechat": extra.Wechat}, true)
		if err != nil {
			return "", err
		}
		_, err = store.SaveCandidateProfile(CandidateProfileInput{
			TenantID: in.Scope.TenantID, UserEmail: in.Scope.UserEmail, PlatformID: in.Request.PlatformID, PlatformCandidateID: in.Request.PlatformCandidateID, AutoReplyPositionID: in.Request.PositionID,
			ReopenPlatformAccount: in.Request.PlatformAccountID, ReopenServerWitness: true, OnlineProfileCandidateID: result.CandidateID, OnlineProfileKey: result.ProfileKey, OnlineProfileMachineID: in.MachineID,
			CandidateName: in.Request.Profile.CandidateName, Phone: candidateString(fields, "phone"), Email: extra.Email, BirthYM: extra.BirthYM, WorkRegion: extra.WorkRegion, WorkYears: extra.WorkYears, ExpectedPosition: extra.ExpectedPosition, PersonalDescription: extra.PersonalDescription, WorkStatus: extra.WorkStatus,
			WorkExperiences: extra.WorkExperiences, Educations: extra.Educations, Certificates: extra.Certificates, Honors: extra.Honors, ProjectExperiences: extra.ProjectExperiences, Ext: map[string]any{"structured_fields": fields},
		})
		if err != nil {
			return "", err
		}
	}
	return result.CandidateID, nil
}
