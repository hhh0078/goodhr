// 本文件负责候选人主体、触达上下文和事件流水的存储接口及内存实现。
package httpapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// PositionCandidate 表示简历库候选人展示记录。
type PositionCandidate struct {
	TenantID            string
	CreatorName         string
	LibraryFields       map[string]any
	ManualFields        []string
	RowVersion          int64
	Sources             []CandidateSource
	Recommendations     []CandidateRecommendation
	FolderIDs           []string
	FolderDetails       []CandidateFolder
	ID                  string
	EngagementID        string
	EngagementStatus    string
	PositionID          string
	PositionName        string
	PlatformAccountID   string
	UserEmail           string
	PlatformID          string
	PlatformCandidateID string
	CandidateName       string
	BirthYM             string
	Phone               string
	Email               string
	WorkRegion          string
	WorkYears           string
	ExpectedSalaryMin   *float64
	ExpectedSalaryMax   *float64
	BasicInfo           string
	EducationLevel      string
	ExpectedPosition    string
	OnlineStatus        string
	PersonalDescription string
	WorkStatus          string
	RawText             string
	FilterText          string
	WorkExperiences     []CandidateWorkExperience
	Educations          []CandidateEducation
	Certificates        []CandidateCertificate
	Honors              []CandidateHonor
	ProjectExperiences  []CandidateProjectExperience
	Communications      []CandidateCommunication
	ResumeURL           string
	ResumeText          string
	AIDetailReason      string
	AIDetailScore       *float64
	AIGreetReason       string
	AIGreetScore        *float64
	AIReviewReason      string
	AIReviewScore       *float64
	Ext                 map[string]any
	FirstSeenAt         *time.Time
	DetailFetchedAt     *time.Time
	GreetedAt           *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
	Notes               []CandidateNote
	Events              []CandidateEvent
}

// CandidateProfileInput 表示候选人主体保存参数。
type CandidateProfileInput struct {
	OnlineProfileCandidateID string                // 仅服务器在线资料流程可引用已确认的当前代简历库编号。
	OnlineProfileKey         string                // 与上述编号配对的服务端在线资料指纹，不能由姓名推测。
	OnlineProfileMachineID   string                // 已验证请求头中的实际设备，不从HTTP正文接收。
	ReopenProof              *candidateReopenProof // 仅经认证的自动回复写入入口可设置新消息和附件摘要。
	ReopenPlatformAccount    string                // 本次真实招聘账号绑定标记，用于限制代次收据重放。
	ReopenIsAdmin            bool                  // 经服务端验证的团队管理权限，供删除事件授权校验。
	ReopenServerWitness      bool                  // 仅持服务凭证的云编排可引用已入库的平台命令收据核对旧删除代次。
	AutoReplyPositionID      string                // 云端核实过的自动回复岗位，用于建立本次沟通与结构化简历的关联。
	// Tags 仅保存平台或AI提供的原始简历技能标签，不参与收藏夹创建和关联。
	Tags                []string
	TenantID            string
	UserEmail           string
	PlatformID          string
	PlatformCandidateID string
	CandidateName       string
	BirthYM             string
	Phone               string
	Email               string
	WorkRegion          string
	WorkYears           string
	ExpectedSalaryMin   *float64
	ExpectedSalaryMax   *float64
	BasicInfo           string
	EducationLevel      string
	ExpectedPosition    string
	OnlineStatus        string
	PersonalDescription string
	WorkStatus          string
	RawText             string
	FilterText          string
	WorkExperiences     []CandidateWorkExperience
	Educations          []CandidateEducation
	Certificates        []CandidateCertificate
	Honors              []CandidateHonor
	ProjectExperiences  []CandidateProjectExperience
	Communications      []CandidateCommunication
	ResumeURL           string
	ResumeText          string
	AIDetailReason      string
	AIDetailScore       *float64
	AIGreetReason       string
	AIGreetScore        *float64
	Ext                 map[string]any
	FirstSeenAt         *time.Time
}

// CandidateEngagement 表示一次岗位和账号下的触达上下文。
type CandidateEngagement struct {
	ID                string
	CandidateID       string
	UserEmail         string
	PositionID        string
	PlatformAccountID string
	PlatformID        string
	Status            string
	FirstSeenAt       *time.Time
	DetailFetchedAt   *time.Time
	GreetedAt         *time.Time
	LastEventAt       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CandidateEvent 表示候选人触达过程中的一条事件流水。
type CandidateEvent struct {
	ID                string         `json:"id"`
	EngagementID      string         `json:"engagement_id"`
	CandidateID       string         `json:"candidate_id"`
	PositionID        string         `json:"position_id"`
	PlatformAccountID string         `json:"platform_account_id"`
	PlatformID        string         `json:"platform_id"`
	EventType         string         `json:"event_type"`
	Score             *float64       `json:"score"`
	Reason            string         `json:"reason"`
	InputText         string         `json:"input_text"`
	OutputText        string         `json:"output_text"`
	MessageText       string         `json:"message_text"`
	Model             string         `json:"model"`
	TokenUsage        int            `json:"token_usage"`
	Metadata          map[string]any `json:"metadata"`
	CreatedAt         time.Time      `json:"created_at"`
}

// CandidateNote 表示人工添加的候选人备注。
type CandidateNote struct {
	TenantID       string    `json:"-"`
	IdempotencyKey string    `json:"-"`
	ID             string    `json:"id"`
	CandidateID    string    `json:"candidate_id"`
	Content        string    `json:"content"`
	AuthorEmail    string    `json:"author_email"`
	AuthorName     string    `json:"author_name"`
	OccurredAt     time.Time `json:"occurred_at"`
	CreatedAt      time.Time `json:"created_at"`
}

// CandidateStore 定义候选人主体、触达上下文和事件流水能力。
type CandidateStore interface {
	SaveCandidateProfile(item CandidateProfileInput) (PositionCandidate, error)
	UpsertCandidateEngagement(item CandidateEngagement) (CandidateEngagement, error)
	SaveCandidateEvent(item CandidateEvent) (CandidateEvent, error)
	SaveCandidateNote(scope CandidateLibraryScope, item CandidateNote) (CandidateNote, error)
	UpdateCandidateEngagementStatus(engagementID string, status string, detailFetchedAt *time.Time, greetedAt *time.Time) error
	ListPositionCandidates(tenantID string, query PositionCandidateQuery) (PositionCandidateListResult, error)
	GetPositionCandidate(tenantID string, candidateID string, engagementID string, userEmail string, isAdmin bool) (PositionCandidate, error)
	ListCandidateNotes(tenantID string, candidateID string) ([]CandidateNote, error)
	DeleteTeamCandidates(tenantID string) (int, error)
}

// PositionCandidateQuery 表示候选人列表查询条件。
type PositionCandidateQuery struct {
	FolderID, ActorEmail                                                                              string
	Phone, SourceType, Region, Education, WorkYears, WorkStatus, Tag, Creator, CreatedFrom, CreatedTo string
	PositionID                                                                                        string
	Keyword                                                                                           string
	UserEmail                                                                                         string
	Page                                                                                              int
	PageSize                                                                                          int
	// Offset 仅供服务端虚拟示例调整真实记录起点，不从HTTP查询参数读取。
	Offset *int
}

// PositionCandidateListResult 表示候选人分页查询结果。
type PositionCandidateListResult struct {
	Items    []PositionCandidate
	Total    int
	Page     int
	PageSize int
}

// MemoryCandidateStore 提供开发期候选人内存存储。
type MemoryCandidateStore struct {
	reopenReceipts  map[string]candidateReopenReceipt
	deletions       []memoryCandidateDeletion
	purgeLinks      memoryCandidatePurgeLinks
	purgeKeys       map[string]bool
	mu              sync.Mutex
	profiles        map[string]PositionCandidate
	engagements     map[string]CandidateEngagement
	events          map[string][]CandidateEvent
	notes           map[string][]CandidateNote
	requests        map[string]candidateRequestReceipt
	recommendations map[string]CandidateRecommendation
	folders         map[string]CandidateFolder
	folderLinks     map[string]map[string]bool
	now             func() time.Time
	nextID          func(prefix string) string
}

// NewMemoryCandidateStore 创建候选人内存存储。
func NewMemoryCandidateStore() *MemoryCandidateStore {
	seq := 0
	return &MemoryCandidateStore{
		reopenReceipts: map[string]candidateReopenReceipt{}, purgeKeys: map[string]bool{}, profiles: map[string]PositionCandidate{},
		folders:         map[string]CandidateFolder{},
		folderLinks:     map[string]map[string]bool{},
		engagements:     map[string]CandidateEngagement{},
		events:          map[string][]CandidateEvent{},
		notes:           map[string][]CandidateNote{},
		requests:        map[string]candidateRequestReceipt{},
		recommendations: map[string]CandidateRecommendation{},
		now:             time.Now,
		nextID: func(prefix string) string {
			seq++
			return fmt.Sprintf("%s_%d", prefix, seq)
		},
	}
}

// SaveCandidateProfile 新增或更新候选人主体。
// item 为候选人简历字段，返回保存后的简历库记录。
func (s *MemoryCandidateStore) SaveCandidateProfile(item CandidateProfileInput) (PositionCandidate, error) {
	if item.OnlineProfileCandidateID != "" || item.OnlineProfileKey != "" {
		return PositionCandidate{}, ErrAutoReplyForbidden // 在线续写只使用带真实命令证据的PostgreSQL权威存储。
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sourceHash := purgeSourceHash(item.PlatformID, candidateIdentityKey(item))
	var receipt candidateReopenReceipt
	if item.ReopenProof != nil {
		verified, replay, err := s.verifyMemoryReopenLocked(item, sourceHash)
		if err != nil {
			return PositionCandidate{}, err
		}
		receipt = verified
		if replay {
			s.linkMemoryAutoReplyPositionLocked(receipt.candidateID, item)
			return s.decorateCandidateFoldersLocked(CandidateLibraryScope{TenantID: item.TenantID, UserEmail: item.UserEmail, IsAdmin: true}, s.profiles[receipt.candidateID]), nil
		}
	} else {
		if s.purgeKeys[item.TenantID+"|source|"+purgeSourceHash(item.PlatformID, candidateIdentityKey(item))] {
			return PositionCandidate{}, errCandidateDeleted
		}
		if phone := normalizeCandidatePhone(item.Phone); phone != "" && s.purgeKeys[item.TenantID+"|phone|"+purgeDigest(item.TenantID, phone)] {
			return PositionCandidate{}, errCandidateDeleted
		}
	}
	if structuredCandidateInput(item) {
		matches := map[string]bool{}
		phone := normalizeCandidatePhone(item.Phone)
		for id, existing := range s.profiles {
			if existing.TenantID != item.TenantID {
				continue
			}
			samePhone := phone != "" && normalizeCandidatePhone(existing.Phone) == phone
			sameSource := existing.PlatformID == item.PlatformID && existing.PlatformCandidateID == item.PlatformCandidateID
			for _, source := range existing.Sources {
				if source.PlatformID == item.PlatformID && source.PlatformCandidateID == item.PlatformCandidateID && item.PlatformCandidateID != "" {
					sameSource = true
				}
			}
			if samePhone || sameSource {
				matches[id] = true
			}
		}
		if len(matches) > 1 {
			return PositionCandidate{}, ErrCandidateDuplicate
		}
	}
	now := s.now()
	id := s.nextID("candidate")
	profile := PositionCandidate{
		ID:                  id,
		TenantID:            item.TenantID,
		RowVersion:          1,
		LibraryFields:       map[string]any{},
		Sources:             []CandidateSource{{PlatformID: item.PlatformID, PlatformCandidateID: item.PlatformCandidateID, SourceType: "automatic"}},
		UserEmail:           item.UserEmail,
		PlatformID:          item.PlatformID,
		PlatformCandidateID: item.PlatformCandidateID,
		CandidateName:       item.CandidateName,
		BirthYM:             item.BirthYM,
		Phone:               item.Phone,
		Email:               item.Email,
		WorkRegion:          item.WorkRegion,
		WorkYears:           item.WorkYears,
		ExpectedSalaryMin:   item.ExpectedSalaryMin,
		ExpectedSalaryMax:   item.ExpectedSalaryMax,
		BasicInfo:           item.BasicInfo,
		EducationLevel:      item.EducationLevel,
		ExpectedPosition:    item.ExpectedPosition,
		OnlineStatus:        item.OnlineStatus,
		PersonalDescription: item.PersonalDescription,
		WorkStatus:          item.WorkStatus,
		RawText:             item.RawText,
		FilterText:          item.FilterText,
		WorkExperiences:     item.WorkExperiences,
		Educations:          item.Educations,
		Certificates:        item.Certificates,
		Honors:              item.Honors,
		ProjectExperiences:  item.ProjectExperiences,
		Communications:      item.Communications,
		ResumeURL:           item.ResumeURL,
		ResumeText:          item.ResumeText,
		Ext:                 item.Ext,
		AIDetailReason:      item.AIDetailReason,
		AIDetailScore:       item.AIDetailScore,
		AIGreetReason:       item.AIGreetReason,
		AIGreetScore:        item.AIGreetScore,
		FirstSeenAt:         item.FirstSeenAt,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	for key, value := range automaticCandidateExtraFields(item) {
		profile.LibraryFields[key] = value
	}
	if item.Tags != nil {
		profile.LibraryFields["tags"] = append([]string{}, item.Tags...)
	}
	saved := s.saveAutomaticProfileLocked(profile)
	s.linkMemoryAutoReplyPositionLocked(saved.ID, item)
	if item.ReopenProof != nil {
		receipt.candidateID = saved.ID
		s.reopenReceipts[item.TenantID+"|"+sourceHash] = receipt
		s.purgeKeys[item.TenantID+"|reusedSource|"+sourceHash] = true
	}
	return s.decorateCandidateFoldersLocked(CandidateLibraryScope{TenantID: item.TenantID, UserEmail: item.UserEmail, IsAdmin: true}, saved), nil
}

// linkMemoryAutoReplyPositionLocked 在首次入库及同代重试时幂等建立本次已授权的岗位关联。
func (s *MemoryCandidateStore) linkMemoryAutoReplyPositionLocked(candidateID string, item CandidateProfileInput) {
	if item.AutoReplyPositionID != "" {
		found := false
		for _, existing := range s.engagements {
			if existing.CandidateID == candidateID && existing.PositionID == item.AutoReplyPositionID {
				found = true
				break
			}
		}
		if !found {
			id := s.nextID("engagement")
			s.engagements[id] = CandidateEngagement{ID: id, CandidateID: candidateID, PositionID: item.AutoReplyPositionID, UserEmail: item.UserEmail, PlatformID: item.PlatformID, Status: "auto_reply", CreatedAt: s.now(), UpdatedAt: s.now()}
		}
	}
}

// UpsertCandidateEngagement 新增或更新触达上下文。
// item 为岗位、岗位和账号上下文，返回保存后的触达记录。
func (s *MemoryCandidateStore) UpsertCandidateEngagement(item CandidateEngagement) (CandidateEngagement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	item.ID = s.nextID("engagement")
	item.CreatedAt = now
	item.UpdatedAt = now
	s.engagements[item.ID] = item
	return item, nil
}

// SaveCandidateEvent 保存候选人事件流水。
// item 为事件内容，返回保存后的事件。
func (s *MemoryCandidateStore) SaveCandidateEvent(item CandidateEvent) (CandidateEvent, error) {
	// 兼容旧内部人工备注调用，实际写入专用表而不是自动事件集合。
	if item.EventType == "manual_note" {
		s.mu.Lock()
		profile, exists := s.profiles[item.CandidateID]
		s.mu.Unlock()
		if !exists {
			return CandidateEvent{}, ErrNotFound
		}
		scope := CandidateLibraryScope{TenantID: profile.TenantID, UserEmail: firstNonEmpty(stringFromMap(item.Metadata, "author_email"), profile.UserEmail), AuthorName: stringFromMap(item.Metadata, "author_name")}
		note, err := s.SaveCandidateNote(scope, CandidateNote{CandidateID: item.CandidateID, Content: item.MessageText, IdempotencyKey: stringFromMap(item.Metadata, "idempotency_key")})
		item.ID, item.CreatedAt = note.ID, note.CreatedAt
		return item, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if key := stringFromMap(item.Metadata, "idempotency_key"); key != "" {
		for _, event := range s.events[item.CandidateID] {
			if event.EventType == item.EventType && candidateNoteRequestIdentity(event.Metadata) == candidateNoteRequestIdentity(item.Metadata) {
				if event.MessageText != item.MessageText || stringFromMap(event.Metadata, "author_email") != stringFromMap(item.Metadata, "author_email") {
					return CandidateEvent{}, ErrCandidateRequest
				}
				return event, nil
			}
		}
	}
	item.ID = s.nextID("event")
	item.CreatedAt = s.now()
	s.events[item.CandidateID] = append(s.events[item.CandidateID], item)
	return item, nil
}

// ListCandidateNotes 读取内存候选人的人工备注。
// tenantID 为团队 ID，candidateID 为候选人 ID，返回最新备注在前的列表。
func (s *MemoryCandidateStore) ListCandidateNotes(tenantID string, candidateID string) ([]CandidateNote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item, ok := s.profiles[candidateID]; !ok || item.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return s.candidateNotesLocked(candidateID), nil
}

// UpdateCandidateEngagementStatus 更新触达上下文状态。
// engagementID 为触达ID，status 为目标状态，时间字段为空时不覆盖。
func (s *MemoryCandidateStore) UpdateCandidateEngagementStatus(engagementID string, status string, detailFetchedAt *time.Time, greetedAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.engagements[engagementID]
	if !ok {
		return ErrNotFound
	}
	if status != "" {
		item.Status = status
	}
	if detailFetchedAt != nil {
		item.DetailFetchedAt = detailFetchedAt
	}
	if greetedAt != nil {
		item.GreetedAt = greetedAt
	}
	now := s.now()
	item.LastEventAt = &now
	item.UpdatedAt = now
	s.engagements[engagementID] = item
	return nil
}

// ListPositionCandidates 按条件分页列出内存候选人记录。
// tenantID 为团队 ID，内存实现不区分团队；query 为岗位、岗位和关键词筛选。
func (s *MemoryCandidateStore) ListPositionCandidates(tenantID string, query PositionCandidateQuery) (PositionCandidateListResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	page, pageSize := normalizeCandidatePage(query.Page, query.PageSize)
	items := s.matchingCandidatesLocked(tenantID, query)
	total := len(items)
	start := (page - 1) * pageSize
	if query.Offset != nil && *query.Offset >= 0 {
		start = *query.Offset
	}
	if start >= total {
		items = []PositionCandidate{}
	} else {
		end := start + pageSize
		if end > total {
			end = total
		}
		items = items[start:end]
	}
	return PositionCandidateListResult{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// matchingCandidatesLocked 复用内存简历库权限、筛选与排序。调用方应先获取存储锁。
func (s *MemoryCandidateStore) matchingCandidatesLocked(tenantID string, query PositionCandidateQuery) []PositionCandidate {
	items := make([]PositionCandidate, 0)
	for _, item := range s.profiles {
		if item.TenantID != tenantID {
			continue
		}
		if query.UserEmail != "" && item.UserEmail != query.UserEmail {
			continue
		}
		item = s.decorateCandidateFoldersLocked(CandidateLibraryScope{TenantID: tenantID, UserEmail: firstNonEmpty(query.ActorEmail, query.UserEmail), IsAdmin: query.UserEmail == ""}, s.decorateLibraryCandidateLocked(item))
		if query.PositionID != "" {
			for _, relation := range s.engagements {
				if relation.CandidateID == item.ID && relation.PositionID == query.PositionID {
					item.PositionID, item.EngagementID, item.EngagementStatus = relation.PositionID, relation.ID, relation.Status
					break
				}
			}
		}
		if !candidateMatchesFilters(item, query) {
			continue
		}
		if query.Keyword != "" && !candidateContainsKeyword(item, query.Keyword) {
			continue
		}
		item = s.decorateLibraryCandidateLocked(item)
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		// 同时入库的记录按ID保持稳定顺序，翻页不能重复或遗漏。
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	return items
}

// GetPositionCandidate 读取单个内存候选人记录。
// tenantID 为团队 ID，candidateID 为候选人 ID，userEmail 为空或管理员时不限制创建人。
func (s *MemoryCandidateStore) GetPositionCandidate(tenantID string, candidateID string, engagementID string, userEmail string, isAdmin bool) (PositionCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.profiles[candidateID]
	if !ok || item.TenantID != tenantID {
		return PositionCandidate{}, ErrNotFound
	}
	if !isAdmin && userEmail != "" && item.UserEmail != userEmail {
		return PositionCandidate{}, ErrNotFound
	}
	events := s.events[candidateID]
	if strings.TrimSpace(engagementID) != "" {
		events = make([]CandidateEvent, 0, len(s.events[candidateID]))
		for _, event := range s.events[candidateID] {
			if event.EngagementID == engagementID {
				events = append(events, event)
			}
		}
	}
	item.Events = append([]CandidateEvent{}, events...)
	return s.decorateCandidateFoldersLocked(CandidateLibraryScope{TenantID: tenantID, UserEmail: userEmail, IsAdmin: isAdmin}, s.decorateLibraryCandidateLocked(item)), nil
}

// DeleteTeamCandidates 清空团队候选人数据。
// tenantID 为团队 ID，内存实现会清空全部候选人、触达和事件记录。
func (s *MemoryCandidateStore) DeleteTeamCandidates(tenantID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	deleted := 0
	for id, item := range s.profiles {
		if item.TenantID == tenantID {
			delete(s.profiles, id)
			delete(s.events, id)
			delete(s.notes, id)
			delete(s.folderLinks, id)
			deleted++
			for key, rec := range s.recommendations {
				if rec.CandidateID == id {
					delete(s.recommendations, key)
				}
			}
			for key, eng := range s.engagements {
				if eng.CandidateID == id {
					delete(s.engagements, key)
				}
			}
		}
	}

	return deleted, nil
}

// normalizeCandidatePage 规范候选人分页参数。
// page 和 pageSize 为前端传入分页值，返回安全范围内的分页值。
func normalizeCandidatePage(page int, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	if page > int(^uint(0)>>1)/pageSize {
		page = int(^uint(0)>>1) / pageSize
	}
	return page, pageSize
}

// candidateContainsKeyword 判断候选人是否命中搜索关键词。
// item 为候选人记录，keyword 为前端搜索词。
func candidateContainsKeyword(item PositionCandidate, keyword string) bool {
	text := item.CandidateName + " " + item.Phone + " " + item.Email + " " + item.WorkRegion + " " + item.WorkYears + " " + item.BasicInfo + " " + item.EducationLevel + " " + item.ExpectedPosition + " " + item.PersonalDescription + " " + item.RawText + " " + item.FilterText + " " + item.ResumeText
	text += " " + candidateString(item.LibraryFields, "current_position")
	for _, value := range []any{item.WorkExperiences, item.Educations, item.ProjectExperiences} {
		raw, _ := json.Marshal(value)
		text += " " + string(raw)
	}
	return strings.Contains(strings.ToLower(text), strings.ToLower(keyword))
}

func toJSONB(value any) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		return []byte("null")
	}
	return raw
}

// stringFromMap 从 map 中读取字符串字段。
// value 为扩展字段对象，key 为目标字段名；不存在时返回空字符串。
func stringFromMap(value map[string]any, key string) string {
	if value == nil {
		return ""
	}
	if text, ok := value[key].(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}
