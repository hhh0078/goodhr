// Package cloud 本文件明确自动回复结构化简历和接管提醒可发送到云端的字段。
package cloud

import "net/url"

// autoReplyCandidateRequest 只包含授权的结构化资料，来源消息、头像地址、原始简历和沟通记录留在本机。
type autoReplyCandidateRequest struct {
	OnlineProfileCandidateID string                       `json:"online_profile_candidate_id,omitempty"`
	OnlineProfileKey         string                       `json:"online_profile_key,omitempty"`
	ReopenProof              *AutoReplyReopenProof        `json:"reopen_proof,omitempty"`
	PositionID               string                       `json:"position_id"`
	PlatformID               string                       `json:"platform_id"`
	PlatformAccountID        string                       `json:"platform_account_id,omitempty"`
	PlatformCandidateID      string                       `json:"platform_candidate_id"`
	CandidateName            string                       `json:"candidate_name"`
	Gender                   string                       `json:"gender,omitempty"`
	BirthYM                  string                       `json:"birth_ym,omitempty"`
	BirthYMPrecision         string                       `json:"birth_ym_precision,omitempty"`
	Phone                    string                       `json:"phone"`
	Email                    string                       `json:"email,omitempty"`
	Wechat                   string                       `json:"wechat,omitempty"`
	WorkRegion               string                       `json:"work_region,omitempty"`
	WorkYears                string                       `json:"work_years,omitempty"`
	ExpectedSalaryMin        *float64                     `json:"expected_salary_min,omitempty"`
	ExpectedSalaryMax        *float64                     `json:"expected_salary_max,omitempty"`
	EducationLevel           string                       `json:"education_level,omitempty"`
	ExpectedPosition         string                       `json:"expected_position,omitempty"`
	OnlineStatus             string                       `json:"online_status,omitempty"`
	PersonalDescription      string                       `json:"personal_description,omitempty"`
	WorkStatus               string                       `json:"work_status,omitempty"`
	WorkExperiences          []CandidateWorkExperience    `json:"work_experiences,omitempty"`
	Educations               []CandidateEducation         `json:"educations,omitempty"`
	Certificates             []CandidateCertificate       `json:"certificates,omitempty"`
	Honors                   []CandidateHonor             `json:"honors,omitempty"`
	ProjectExperiences       []CandidateProjectExperience `json:"project_experiences,omitempty"`
}

// candidateCloudRequest 在发送边界从本机资料取出允许字段，旧版本已保存的待办同样经过此处。
func candidateCloudRequest(in AutoReplyCandidateInput) autoReplyCandidateRequest {
	return autoReplyCandidateRequest{
		OnlineProfileCandidateID: in.OnlineProfileCandidateID, OnlineProfileKey: in.OnlineProfileKey,
		ReopenProof: in.ReopenProof,
		PositionID:  in.PositionID, PlatformID: in.PlatformID, PlatformAccountID: in.PlatformAccountID, PlatformCandidateID: in.PlatformCandidateID,
		CandidateName: in.CandidateName, Gender: in.Gender, BirthYM: in.BirthYM, BirthYMPrecision: in.BirthYMPrecision,
		Phone: in.Phone, Email: in.Email, Wechat: in.Wechat, WorkRegion: in.WorkRegion, WorkYears: in.WorkYears,
		ExpectedSalaryMin: in.ExpectedSalaryMin, ExpectedSalaryMax: in.ExpectedSalaryMax, EducationLevel: in.EducationLevel,
		ExpectedPosition: in.ExpectedPosition, OnlineStatus: in.OnlineStatus, PersonalDescription: in.PersonalDescription, WorkStatus: in.WorkStatus,
		WorkExperiences: in.WorkExperiences, Educations: in.Educations, Certificates: in.Certificates, Honors: in.Honors, ProjectExperiences: in.ProjectExperiences,
	}
}

// autoReplyNoticeRequest 只包含接管提醒的幂等标识和固定摘要，邮件发送状态由云端记录。
type autoReplyNoticeRequest struct {
	ID                string `json:"id"`
	PositionID        string `json:"position_id"`
	BasedOnMessageKey string `json:"based_on_message_key"`
	ReasonKey         string `json:"reason_key"`
	CandidateName     string `json:"candidate_name"`
	Gender            string `json:"gender"`
	PlatformID        string `json:"platform_id"`
	Reason            string `json:"reason"`
}

// autoReplyNoticeID 复用会话、消息和原因的原有组合，使旧待办重放仍使用同一封提醒编号。
func autoReplyNoticeID(in AutoReplyNotification) string {
	return "notice:" + autoReplyDigest(in.ConversationID+"\x00"+in.BasedOnMessageKey+"\x00"+in.ReasonKey)
}

// handoffNoticeReason 根据实际业务原因说明处理建议，不向邮件转发原始异常和聊天正文。
func handoffNoticeReason(in AutoReplyNotification) string {
	switch in.ReasonKey {
	case "goal_send_unknown", "send_unknown":
		return "已尝试发送回复，但平台没有及时确认。请先查看聊天末条，确认没发出再补发，避免重复。"
	case "candidate_message_keeps_changing":
		return "候选人连续发来消息，原回复已暂停。请查看最新消息后回复。"
	case "ai_tool_arguments", "ai_tool_limit":
		return "AI 多次尝试后仍未生成可用回复。请查看候选人最新问题并手动回复。"
	case "missing_recruitment_info":
		return "岗位资料不足，无法准确回答候选人的问题。请打开待补充消息填写答案。"
	case "personal_attribute_review":
		return "这次判断涉及个人属性，未自动发送拒绝消息。请按岗位实际要求核对。"
	case "position_unresolved":
		return "聊天中的职位没有匹配到已开启自动回复的岗位。请核对职位和岗位设置。"
	}
	return "AI 无法确定该如何答复，已暂停这条消息。请查看最新对话并手动回复。"
}

// noticeCloudRequest 按云端契约构造提醒，隐藏聊天正文、原始原因、来源消息编号和本地投递记录。
func noticeCloudRequest(id string, in AutoReplyNotification) autoReplyNoticeRequest {
	return autoReplyNoticeRequest{
		ID: id, PositionID: in.PositionID, BasedOnMessageKey: autoReplyDigest(in.BasedOnMessageKey), ReasonKey: autoReplyDigest(in.ReasonKey),
		CandidateName: in.CandidateName, Gender: in.Gender, PlatformID: in.PlatformID, Reason: handoffNoticeReason(in),
	}
}

// autoReplyNoticePath 将已登记问题编号作为可选参数传给云端，旧后端仍可解析原通知正文。
func autoReplyNoticePath(questionIDs []string) string {
	path := autoReplyAgentBasePath + "/notifications"
	if len(questionIDs) == 0 {
		return path
	}
	return path + "?" + url.Values{"question_id": questionIDs}.Encode()
}
