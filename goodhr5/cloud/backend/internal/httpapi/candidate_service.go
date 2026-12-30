// 本文件负责提供简历库候选人列表 HTTP API。
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CandidateService 处理简历库和岗位候选人查询请求。
type CandidateService struct {
	exports       candidateExportGate
	autoReply     *PostgresAutoReplyStore
	auth          *AuthService
	store         CandidateStore
	tenantStore   TenantStore
	positionStore PositionStore
}

type candidateNoteRequest struct {
	Content        string `json:"content"`
	IdempotencyKey string `json:"idempotency_key"`
	OccurredAt     string `json:"occurred_at"`
}

// NewCandidateService 创建候选人查询服务。
// auth 用于认证当前用户，store 用于读取候选人，tenantStore 用于限定团队范围。
func NewCandidateService(auth *AuthService, store CandidateStore, tenantStore TenantStore, positions ...PositionStore) *CandidateService {
	service := &CandidateService{auth: auth, store: store, tenantStore: tenantStore}
	if len(positions) > 0 {
		service.positionStore = positions[0]
	}
	return service
}

// Collection 处理简历库候选人列表请求。
// 支持通过 position_id 查询某个岗位下的候选人，否则返回当前团队候选人。
func (s *CandidateService) Collection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.Save(w, r)
		return
	}
	if r.Method == http.MethodDelete {
		// 全库旧入口接受无参数请求；明确的单份编号或版本不能解释为清空团队。
		keys := []string{"id", "candidate_id", "candidate_ids", "candidateId", "row_version", "rowVersion"}
		single := false
		for _, key := range keys {
			if r.URL.Query().Has(key) {
				single = true
			}
		}
		if !single && r.Body != nil && r.ContentLength != 0 {
			var body map[string]any
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
			if err := dec.Decode(&body); err != nil && err != io.EOF {
				single = true
			} else {
				for _, key := range keys {
					if _, ok := body[key]; ok {
						single = true
					}
				}
			}
		}
		if single {
			writeError(w, 400, "缺少要删除的简历编号，请回到简历详情再试")
			return
		}
		s.ClearTeam(w, r)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	if s.store == nil || s.tenantStore == nil {
		writeError(w, http.StatusInternalServerError, "candidate store is not ready")
		return
	}
	tenant, err := s.tenantStore.GetOrCreateTenant(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get tenant")
		return
	}

	if !validCandidateDate(r.URL.Query().Get("created_from")) || !validCandidateDate(r.URL.Query().Get("created_to")) {
		writeError(w, http.StatusBadRequest, "入库日期请使用 YYYY-MM-DD 格式")
		return
	}
	isAdmin, _ := s.tenantStore.IsTenantAdmin(tenant.ID, session.Email)
	query := candidateListQuery(r.URL.Query(), session.Email, isAdmin)
	items, result, builtinTotal, err := s.listWithBuiltin(tenant.ID, query)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list candidates")
		return
	}
	scope := CandidateLibraryScope{UserEmail: session.Email, IsAdmin: isAdmin, IsExtension: session.Kind == extensionSessionKind}
	for _, item := range items {
		item["can_delete"] = canPurgeCandidate(scope, candidateString(item, "id"), candidateString(item, "user_email"), item["readonly"] == true)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"candidates":    items,
		"total":         result.Total + builtinTotal,
		"real_total":    result.Total,
		"builtin_total": builtinTotal,
		"page":          result.Page,
		"page_size":     result.PageSize,
	})
}

// candidateListQuery 统一简历列表与导出的已生效筛选，团队、操作者和成员范围只取登录上下文。
func candidateListQuery(params url.Values, actor string, isAdmin bool) PositionCandidateQuery {
	query := PositionCandidateQuery{
		FolderID:    strings.TrimSpace(params.Get("folder_id")),
		ActorEmail:  actor,
		Phone:       strings.TrimSpace(params.Get("phone")),
		SourceType:  strings.TrimSpace(params.Get("source_type")),
		Region:      strings.TrimSpace(params.Get("region")),
		Education:   strings.TrimSpace(params.Get("education_level")),
		WorkYears:   strings.TrimSpace(params.Get("work_years")),
		WorkStatus:  strings.TrimSpace(params.Get("work_status")),
		Tag:         firstNonEmpty(strings.TrimSpace(params.Get("tag")), strings.TrimSpace(params.Get("tags"))),
		Creator:     strings.TrimSpace(params.Get("creator")),
		CreatedFrom: params.Get("created_from"),
		CreatedTo:   params.Get("created_to"),
		PositionID:  strings.TrimSpace(params.Get("position_id")),
		Keyword:     firstNonEmpty(strings.TrimSpace(params.Get("keyword")), strings.TrimSpace(params.Get("q"))),
		Page:        parsePositiveInt(params.Get("page")),
		PageSize:    parsePositiveInt(params.Get("page_size")),
	}
	if !isAdmin {
		query.UserEmail = actor
	}
	return query
}

// ClearTeam 清空当前团队的全部候选人数据。
// 会删除候选人主体，关联的 AI 事件和触达记录由数据库级联删除。
func (s *CandidateService) ClearTeam(w http.ResponseWriter, r *http.Request) {
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	if s.store == nil || s.tenantStore == nil {
		writeError(w, http.StatusInternalServerError, "candidate store is not ready")
		return
	}
	tenant, err := s.tenantStore.GetOrCreateTenant(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get tenant")
		return
	}
	isAdmin, _ := s.tenantStore.IsTenantAdmin(tenant.ID, session.Email)
	if !isAdmin {
		writeError(w, http.StatusForbidden, "只有团队管理员才能清空简历库")
		return
	}
	deleted, err := s.store.DeleteTeamCandidates(tenant.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to clear candidates")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": deleted,
	})
}

// Detail 处理单个候选人详情请求。
// 路径格式为 /api/candidates/{id}，只允许查看当前团队内候选人。
func (s *CandidateService) Detail(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		s.deleteCandidate(w, r)
		return
	}
	if r.Method == http.MethodPatch {
		s.Save(w, r)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	candidateID := strings.TrimPrefix(r.URL.Path, "/api/candidates/")
	if candidateID == "" || candidateID == r.URL.Path {
		writeError(w, http.StatusBadRequest, "candidate id is required")
		return
	}
	engagementID := strings.TrimSpace(r.URL.Query().Get("engagement_id"))
	tenant, err := s.tenantStore.GetOrCreateTenant(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get tenant")
		return
	}
	isAdmin, _ := s.tenantStore.IsTenantAdmin(tenant.ID, session.Email)
	item, err := s.store.GetPositionCandidate(tenant.ID, candidateID, engagementID, session.Email, isAdmin)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "candidate not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load candidate")
		return
	}
	result := publicPositionCandidate(item)
	result["can_delete"] = canPurgeCandidate(CandidateLibraryScope{UserEmail: session.Email, IsAdmin: isAdmin, IsExtension: session.Kind == extensionSessionKind}, item.ID, item.UserEmail, result["readonly"] == true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"candidate": result,
	})
}

// Notes 处理候选人备注列表和新增请求。
// 路径格式为 /api/candidates/{id}/notes，权限沿用简历详情可见范围。
func (s *CandidateService) Notes(w http.ResponseWriter, r *http.Request) {
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	if s.store == nil || s.tenantStore == nil {
		writeError(w, http.StatusInternalServerError, "candidate store not ready")
		return
	}
	candidateID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/candidates/"), "/notes")
	if candidateID == "" || candidateID == r.URL.Path {
		writeError(w, http.StatusBadRequest, "candidate id required")
		return
	}
	tenant, err := s.tenantStore.GetOrCreateTenant(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed get tenant")
		return
	}
	isAdmin, _ := s.tenantStore.IsTenantAdmin(tenant.ID, session.Email)
	if _, err := s.store.GetPositionCandidate(tenant.ID, candidateID, "", session.Email, isAdmin); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "candidate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed load candidate")
		return
	}
	switch r.Method {
	case http.MethodGet:
		notes, err := s.store.ListCandidateNotes(tenant.ID, candidateID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed list notes")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "notes": publicCandidateNotes(notes)})
	case http.MethodPost:
		var req candidateNoteRequest
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json body")
			return
		}
		content := strings.TrimSpace(req.Content)
		if content == "" {
			writeError(w, http.StatusBadRequest, "备注内容不能为空")
			return
		}
		if len([]rune(content)) > 1000 {
			writeError(w, http.StatusBadRequest, "备注有点长，我先小声拦一下，控制在1000字内")
			return
		}
		key, err := candidateHTTPKey(r, map[string]any{"idempotency_key": req.IdempotencyKey})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var occurredAt time.Time
		if req.OccurredAt != "" {
			occurredAt, err = parseCandidateOccurredAt(req.OccurredAt)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		note, err := s.store.SaveCandidateNote(CandidateLibraryScope{TenantID: tenant.ID, UserEmail: session.Email, AuthorName: session.Email, IsAdmin: isAdmin}, CandidateNote{CandidateID: candidateID, Content: content, OccurredAt: occurredAt, IdempotencyKey: key})
		if err != nil {
			writeCandidateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": publicCandidateNote(note)})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// currentSession 从请求中解析当前登录会话。
func (s *CandidateService) currentSession(w http.ResponseWriter, r *http.Request) (Session, bool) {
	session, err := s.auth.SessionFromRequest(r)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return Session{}, false
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return Session{}, false
	}
	return session, true
}

// parsePositiveInt 解析正整数查询参数。
// value 为 URL 参数原文，解析失败时返回 0。
func parsePositiveInt(value string) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < 0 {
		return 0
	}
	return parsed
}

// publicPositionCandidates 将候选人记录列表转换为前端响应结构。
func publicPositionCandidates(items []PositionCandidate) []map[string]any {
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, publicPositionCandidate(item))
	}
	return result
}

// publicPositionCandidate 将候选人记录转换为前端响应结构。
func publicPositionCandidate(item PositionCandidate) map[string]any {
	response := map[string]any{
		"folder_ids": safeSlice(item.FolderIDs), "folder_details": safeSlice(item.FolderDetails),
		"row_version": item.RowVersion, "creator_name": item.CreatorName, "sources": safeSlice(item.Sources), "recommendations": safeSlice(item.Recommendations), "recommendation_count": len(item.Recommendations),
		"id":                       item.ID,
		"engagement_id":            item.EngagementID,
		"engagement_status":        item.EngagementStatus,
		"position_id":              item.PositionID,
		"position_name":            item.PositionName,
		"platform_account_id":      item.PlatformAccountID,
		"user_email":               item.UserEmail,
		"platform_id":              item.PlatformID,
		"platform_candidate_id":    item.PlatformCandidateID,
		"candidate_name":           item.CandidateName,
		"birth_ym":                 item.BirthYM,
		"phone":                    item.Phone,
		"email":                    item.Email,
		"work_region":              item.WorkRegion,
		"work_years":               item.WorkYears,
		"expected_salary_min":      item.ExpectedSalaryMin,
		"expected_salary_max":      item.ExpectedSalaryMax,
		"basic_info":               item.BasicInfo,
		"education_level":          item.EducationLevel,
		"expected_position":        item.ExpectedPosition,
		"online_status":            item.OnlineStatus,
		"personal_description":     item.PersonalDescription,
		"work_status":              item.WorkStatus,
		"work_experiences":         safeSlice(item.WorkExperiences),
		"educations":               safeSlice(item.Educations),
		"certificates":             safeSlice(item.Certificates),
		"honors":                   safeSlice(item.Honors),
		"project_experiences":      safeSlice(item.ProjectExperiences),
		"colleague_communications": safeSlice(item.Communications),
		"ai": map[string]any{
			"detail": map[string]any{"score": item.AIDetailScore, "reason": item.AIDetailReason},
			"greet":  map[string]any{"score": item.AIGreetScore, "reason": item.AIGreetReason},
		},
		"notes":             publicCandidateNotes(item.Notes),
		"raw_text":          item.RawText,
		"first_seen_at":     item.FirstSeenAt,
		"detail_fetched_at": item.DetailFetchedAt,
		"greeted_at":        item.GreetedAt,
		"created_at":        item.CreatedAt,
		"updated_at":        item.UpdatedAt,
	}
	for _, key := range candidateExtraFields {
		if value, ok := item.LibraryFields[key]; ok {
			response[key] = value
		} else if key == "tags" {
			response[key] = []string{}
		} else {
			response[key] = ""
		}
	}
	response["source_type"] = firstNonEmpty(candidateString(item.LibraryFields, "source_type"), "automatic")
	response["latest_note"] = nil
	if len(item.Notes) > 0 {
		response["latest_note"] = publicCandidateNote(item.Notes[0])
	}
	events := []map[string]any{}
	for _, event := range item.Events {
		if event.EventType == "manual_note" {
			continue
		}
		events = append(events, map[string]any{"id": event.ID, "event_type": event.EventType, "position_id": event.PositionID, "score": event.Score, "reason": event.Reason, "message_text": event.MessageText, "model": event.Model, "created_at": event.CreatedAt})
	}
	response["events"] = events
	return response
}

// publicCandidateNotes 将备注列表转换为前端响应结构。
// items 为候选人备注记录，返回安全数组。
func publicCandidateNotes(items []CandidateNote) []map[string]any {
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, publicCandidateNote(item))
	}
	return result
}

// publicCandidateNote 将单条备注转换为前端响应结构。
// item 为候选人备注记录。
func publicCandidateNote(item CandidateNote) map[string]any {
	return map[string]any{
		"id":           item.ID,
		"candidate_id": item.CandidateID,
		"content":      item.Content,
		"author_email": item.AuthorEmail,
		"author_name":  firstNonEmpty(item.AuthorName, item.AuthorEmail),
		"created_at":   item.CreatedAt,
		"occurred_at":  item.OccurredAt,
	}
}

// safeSlice 确保前端收到数组而不是 null。
func safeSlice[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// safeMap 确保前端收到对象而不是 null。
func safeMap(value map[string]any) map[string]any {
	if value == nil {
		return map[string]any{}
	}
	return value
}
