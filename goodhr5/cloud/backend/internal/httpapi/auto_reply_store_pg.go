// Package httpapi 本文件负责提供自动回复 PostgreSQL 存储的公共连接、身份校验和公司岗位配置能力。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrAutoReplyForbidden 表示当前用户不属于目标团队或没有自动回复数据权限。
var ErrAutoReplyForbidden = errors.New("auto reply forbidden")

// PostgresAutoReplyStore 使用 PostgreSQL 持久化自动回复配置和已生成报告。
type PostgresAutoReplyStore struct {
	db *sql.DB
}

// NewPostgresAutoReplyStore 创建自动回复 PostgreSQL 存储。
func NewPostgresAutoReplyStore(db *sql.DB) *PostgresAutoReplyStore {
	return &PostgresAutoReplyStore{db: db}
}

// SaveCompanyProfile 新增或更新一份团队共享公司档案。
func (s *PostgresAutoReplyStore) SaveCompanyProfile(ctx context.Context, tenantID, userEmail string, item CompanyProfile) (CompanyProfile, error) {
	if err := validateCompanyProfile(item); err != nil {
		return CompanyProfile{}, err
	}
	userID, err := s.activeTenantUserID(ctx, tenantID, userEmail)
	if err != nil {
		return CompanyProfile{}, err
	}
	return saveReplyCompany(ctx, s.db, tenantID, userID, item)
}

// saveReplyCompany 在单独保存与整份草稿中复用公司版本保护，新增时由数据库分配编号。
func saveReplyCompany(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, tenantID, userID string, item CompanyProfile) (CompanyProfile, error) {
	var err error
	var saved CompanyProfile
	if strings.TrimSpace(item.ID) == "" {
		err = db.QueryRowContext(ctx, `
			INSERT INTO tenant_company_profiles (
				tenant_id, name, address, contact, overview, extra_info,
				created_by_user_id, updated_by_user_id
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$7)
			RETURNING id, tenant_id, name, address, contact, overview, extra_info,
				COALESCE(created_by_user_id::text,''), COALESCE(updated_by_user_id::text,''), created_at, updated_at
		`, tenantID, strings.TrimSpace(item.Name), strings.TrimSpace(item.Address), strings.TrimSpace(item.Contact),
			strings.TrimSpace(item.Overview), strings.TrimSpace(item.ExtraInfo), userID).Scan(
			&saved.ID, &saved.TenantID, &saved.Name, &saved.Address, &saved.Contact,
			&saved.Overview, &saved.ExtraInfo, &saved.CreatedByUserID, &saved.UpdatedByUserID,
			&saved.CreatedAt, &saved.UpdatedAt,
		)
	} else {
		if item.UpdatedAt.IsZero() {
			return CompanyProfile{}, errReplyStateConflict
		}
		err = db.QueryRowContext(ctx, `
			UPDATE tenant_company_profiles
			SET name=$3, address=$4, contact=$5, overview=$6, extra_info=$7,
				updated_by_user_id=$8, updated_at=now()
			WHERE id=$1 AND tenant_id=$2 AND updated_at=$9
			RETURNING id, tenant_id, name, address, contact, overview, extra_info,
				COALESCE(created_by_user_id::text,''), COALESCE(updated_by_user_id::text,''), created_at, updated_at
		`, item.ID, tenantID, strings.TrimSpace(item.Name), strings.TrimSpace(item.Address),
			strings.TrimSpace(item.Contact), strings.TrimSpace(item.Overview), strings.TrimSpace(item.ExtraInfo), userID, item.UpdatedAt).Scan(
			&saved.ID, &saved.TenantID, &saved.Name, &saved.Address, &saved.Contact,
			&saved.Overview, &saved.ExtraInfo, &saved.CreatedByUserID, &saved.UpdatedByUserID,
			&saved.CreatedAt, &saved.UpdatedAt,
		)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return CompanyProfile{}, errReplyStateConflict
	}
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return CompanyProfile{}, newAutoReplyValidationError("这个公司档案名称已经存在")
		}
		return CompanyProfile{}, err
	}
	return saved, nil
}

// ListCompanyProfiles 返回当前团队的全部公司档案。
func (s *PostgresAutoReplyStore) ListCompanyProfiles(ctx context.Context, tenantID string) ([]CompanyProfile, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tenant_id, name, address, contact, overview, extra_info,
			COALESCE(created_by_user_id::text,''), COALESCE(updated_by_user_id::text,''), created_at, updated_at
		FROM tenant_company_profiles
		WHERE tenant_id=$1
		ORDER BY updated_at DESC, id
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]CompanyProfile, 0)
	for rows.Next() {
		var item CompanyProfile
		if err = rows.Scan(&item.ID, &item.TenantID, &item.Name, &item.Address, &item.Contact,
			&item.Overview, &item.ExtraInfo, &item.CreatedByUserID, &item.UpdatedByUserID,
			&item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetCompanyProfile 返回当前团队指定公司档案。
func (s *PostgresAutoReplyStore) GetCompanyProfile(ctx context.Context, tenantID, profileID string) (CompanyProfile, error) {
	var item CompanyProfile
	err := s.db.QueryRowContext(ctx, `
		SELECT id, tenant_id, name, address, contact, overview, extra_info,
			COALESCE(created_by_user_id::text,''), COALESCE(updated_by_user_id::text,''), created_at, updated_at
		FROM tenant_company_profiles
		WHERE tenant_id=$1 AND id=$2
	`, tenantID, profileID).Scan(
		&item.ID, &item.TenantID, &item.Name, &item.Address, &item.Contact,
		&item.Overview, &item.ExtraInfo, &item.CreatedByUserID, &item.UpdatedByUserID,
		&item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return CompanyProfile{}, ErrNotFound
	}
	return item, err
}

// DeleteCompanyProfile 删除没有被岗位引用的团队公司档案。
func (s *PostgresAutoReplyStore) DeleteCompanyProfile(ctx context.Context, tenantID, profileID string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM tenant_company_profiles WHERE tenant_id=$1 AND id=$2`, tenantID, profileID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "foreign key") {
			return newAutoReplyValidationError("这个公司档案还有岗位在用，暂时不能删除")
		}
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SavePositionAutoReplyConfig 原子保存岗位自动回复配置并全量替换条件。
func (s *PostgresAutoReplyStore) SavePositionAutoReplyConfig(ctx context.Context, userEmail string, item PositionAutoReplyConfig, expectedVersion ...int) (PositionAutoReplyConfig, error) {
	legacyResumeMessage := item.ResumeRequestMessage
	applyAutoReplyConfigDefaults(&item)
	if err := validatePositionAutoReplyConfig(item); err != nil {
		return PositionAutoReplyConfig{}, err
	}
	userID, err := s.activeTenantUserID(ctx, item.TenantID, userEmail)
	if err != nil {
		return PositionAutoReplyConfig{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PositionAutoReplyConfig{}, err
	}
	defer tx.Rollback()
	lib, err := writePositionReplyTx(ctx, tx, userID, item, legacyResumeMessage, nil, expectedVersion...)
	if err != nil {
		return PositionAutoReplyConfig{}, err
	}
	if err = tx.Commit(); err != nil {
		return PositionAutoReplyConfig{}, err
	}
	saved, err := s.GetPositionAutoReplyConfig(ctx, item.TenantID, item.PositionID)
	if err == nil {
		applyReplyLibrary(&saved, lib)
	}
	return saved, err
}

// writePositionReplyTx 让单岗和批量编辑复用同一套版本、话术及条件校验。仅工作台显式传入本次问答，旧入口仍保留历史答案。
func writePositionReplyTx(ctx context.Context, tx *sql.Tx, userID string, item PositionAutoReplyConfig, legacyResumeMessage string, answers map[string]string, expectedVersion ...int) (autoReplyLibrary, error) {
	var err error
	if err = ensurePositionAndCompanyForAutoReply(ctx, tx, item); err != nil {
		return autoReplyLibrary{}, err
	}
	// 同一岗位串行保存；配置尚不存在时也由岗位行锁保护首次写入。
	var lockedID, platformID string
	if err = tx.QueryRowContext(ctx, `SELECT id::text,platform_id FROM positions WHERE id=$1 FOR UPDATE`, item.PositionID).Scan(&lockedID, &platformID); err != nil {
		return autoReplyLibrary{}, err
	}
	var currentVersion int
	var previouslyEnabled bool
	var previousJSON, previousFAQ []byte
	var previousCompany, previousDescription string
	// 与 HR 补充归档锁定同一配置行；版本核对到写入之间不能插入一次新归档。
	// 顺序固定为岗位、配置、话术库；归档不会反向锁岗位，避免引入互相等待。
	err = tx.QueryRowContext(ctx, `SELECT version,phrase_overrides,enabled,faq_answers,coalesce(company_profile_id::text,''),position_description FROM position_auto_reply_configs WHERE position_id=$1 FOR UPDATE`, item.PositionID).Scan(&currentVersion, &previousJSON, &previouslyEnabled, &previousFAQ, &previousCompany, &previousDescription)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return autoReplyLibrary{}, err
	}
	// 在同一行锁内判定真正的开启变化，旧客户端省略版本也不能竞态开启；已有开启配置仍可编辑或关闭。
	if !autoReplyPlatformOpen(platformID) && item.Enabled && !previouslyEnabled {
		return autoReplyLibrary{}, errAutoReplyRolloutClosed
	}
	version, compareVersion := item.Version, item.Version > 0
	// 新客户端明确传入0时也保护首次保存；未传版本的旧客户端保持兼容。
	if len(expectedVersion) > 0 {
		version, compareVersion = expectedVersion[0], true
	}
	if compareVersion && version != currentVersion {
		return autoReplyLibrary{}, newAutoReplyValidationError("岗位配置刚刚有更新，请重新打开设置后再保存")
	}
	// 同公司改写对外说明时按数据库现有问答核对，切换公司会清空原问答，不受旧内容限制。
	if answers != nil {
		if err = validateCustomFAQSize(item.PositionDescription, answers, ""); err != nil {
			return autoReplyLibrary{}, err
		}
	} else if previousCompany == item.CompanyProfileID && strings.TrimSpace(item.PositionDescription) != previousDescription && len(previousFAQ) > 0 {
		var answers map[string]string
		if err = json.Unmarshal(previousFAQ, &answers); err != nil {
			return autoReplyLibrary{}, err
		}
		if err = validateCustomFAQSize(item.PositionDescription, answers, ""); err != nil {
			return autoReplyLibrary{}, err
		}
	}
	// 与管理员更新使用同一行锁，避免基于旧默认值保存覆盖。
	var rawLibrary string
	if err = tx.QueryRowContext(ctx, `SELECT config_value::text FROM system_configs WHERE config_key=$1 AND enabled FOR SHARE`, autoReplyLibraryKey).Scan(&rawLibrary); err != nil {
		return autoReplyLibrary{}, err
	}
	lib, err := parseAutoReplyLibrary(rawLibrary)
	if err != nil {
		return autoReplyLibrary{}, err
	}
	if (answers != nil || item.PhrasesVersion != "") && item.PhrasesVersion != lib.revision() {
		return autoReplyLibrary{}, errAutoReplyLibraryConflict
	}
	var previous []ReplyPhrase
	if len(previousJSON) > 0 {
		if err = json.Unmarshal(previousJSON, &previous); err != nil {
			return autoReplyLibrary{}, err
		}
	}
	item.ResumeRequestMessage = legacyResumeMessage
	if err = prepareReplyOverrides(&item, previous, lib); err != nil {
		return autoReplyLibrary{}, err
	}
	overrides, err := json.Marshal(item.PhraseOverrides)
	if err != nil {
		return autoReplyLibrary{}, err
	}
	if err = preserveAutoReplyConditionIDs(ctx, tx, &item); err != nil {
		return autoReplyLibrary{}, err
	}
	var rawAnswers any
	if answers != nil {
		raw, marshalErr := json.Marshal(answers)
		if marshalErr != nil {
			return autoReplyLibrary{}, marshalErr
		}
		rawAnswers = string(raw)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO position_auto_reply_configs (
			position_id, tenant_id, company_profile_id, enabled, position_description,
			resume_request_message, poll_interval_seconds, max_threads_per_checkpoint,
			version, updated_by_user_id, phrase_overrides, faq_answers, ai_note
		) VALUES ($1,$2,NULLIF($3,'')::uuid,$4,$5,$6,$7,$8,1,$9,$10::jsonb,COALESCE($11::jsonb,'{}'::jsonb),COALESCE($12::text,''))
		ON CONFLICT (position_id) DO UPDATE SET
			tenant_id=EXCLUDED.tenant_id,
			company_profile_id=EXCLUDED.company_profile_id,
			faq_answers=COALESCE($11::jsonb, CASE WHEN position_auto_reply_configs.company_profile_id IS DISTINCT FROM EXCLUDED.company_profile_id THEN '{}'::jsonb ELSE position_auto_reply_configs.faq_answers END),
			enabled=EXCLUDED.enabled,
			position_description=EXCLUDED.position_description,
			ai_note=COALESCE($12::text,position_auto_reply_configs.ai_note),
			resume_request_message=EXCLUDED.resume_request_message,
			phrase_overrides=EXCLUDED.phrase_overrides,
			poll_interval_seconds=EXCLUDED.poll_interval_seconds,
			max_threads_per_checkpoint=EXCLUDED.max_threads_per_checkpoint,
			version=position_auto_reply_configs.version+1,
			updated_by_user_id=EXCLUDED.updated_by_user_id,
			updated_at=now()
	`, item.PositionID, item.TenantID, item.CompanyProfileID, item.Enabled,
		strings.TrimSpace(item.PositionDescription), strings.TrimSpace(item.ResumeRequestMessage),
		item.PollIntervalSeconds, item.MaxThreadsPerCheckpoint, userID, string(overrides), rawAnswers, item.AINote)
	if err != nil {
		return autoReplyLibrary{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM position_reply_conditions WHERE position_id=$1`, item.PositionID); err != nil {
		return autoReplyLibrary{}, err
	}
	for index, condition := range item.Conditions {
		condition.SortOrder = index
		createdAt := condition.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		createdBy := condition.CreatedByUserID
		if createdBy == "" {
			createdBy = userID
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO position_reply_conditions (
				id, tenant_id, position_id, condition_type, content, dedupe_key,
				sort_order, enabled, created_by_user_id, updated_by_user_id, created_at
			) VALUES (COALESCE(NULLIF($9,'')::uuid,gen_random_uuid()),$1,$2,$3,$4,$5,$6,$7,$10,$8,$11)
		`, item.TenantID, item.PositionID, condition.Type, strings.TrimSpace(condition.Content),
			normalizeAutoReplyDedupeKey(condition.Content), index, condition.Enabled, userID, condition.ID, createdBy, createdAt)
		if err != nil {
			return autoReplyLibrary{}, err
		}
	}
	return lib, nil
}

// preserveAutoReplyConditionIDs 保留当前岗位条件的稳定编号，兼容未提交编号的旧客户端，拒绝外部或重复编号。
func preserveAutoReplyConditionIDs(ctx context.Context, tx *sql.Tx, item *PositionAutoReplyConfig) error {
	rows, err := tx.QueryContext(ctx, `SELECT id::text,dedupe_key,COALESCE(created_by_user_id::text,''),created_at FROM position_reply_conditions WHERE position_id=$1`, item.PositionID)
	if err != nil {
		return err
	}
	ids, contents := map[string]PositionReplyCondition{}, map[string]string{}
	for rows.Next() {
		var saved PositionReplyCondition
		if err = rows.Scan(&saved.ID, &saved.DedupeKey, &saved.CreatedByUserID, &saved.CreatedAt); err != nil {
			rows.Close()
			return err
		}
		ids[saved.ID], contents[saved.DedupeKey] = saved, saved.ID
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for index := range item.Conditions {
		condition := &item.Conditions[index]
		condition.CreatedAt, condition.CreatedByUserID = time.Time{}, ""
		condition.ID = strings.TrimSpace(condition.ID)
		if condition.ID == "" {
			condition.ID = contents[normalizeAutoReplyDedupeKey(condition.Content)]
		}
		if condition.ID == "" {
			continue
		}
		saved, exists := ids[condition.ID]
		if !exists || used[condition.ID] {
			return newAutoReplyValidationError("岗位条件已变化，请重新打开设置后再保存")
		}
		used[condition.ID] = true
		condition.CreatedAt, condition.CreatedByUserID = saved.CreatedAt, saved.CreatedByUserID
	}
	return nil
}

// GetPositionAutoReplyConfig 读取岗位自动回复配置和有序条件。
func (s *PostgresAutoReplyStore) GetPositionAutoReplyConfig(ctx context.Context, tenantID, positionID string) (PositionAutoReplyConfig, error) {
	var item PositionAutoReplyConfig
	var overrides, faq []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT position_id, tenant_id, COALESCE(company_profile_id::text,''), enabled,
			position_description, resume_request_message, poll_interval_seconds,
			max_threads_per_checkpoint, version, COALESCE(updated_by_user_id::text,''), created_at, updated_at, phrase_overrides, faq_answers, ai_note
		FROM position_auto_reply_configs
		WHERE tenant_id=$1 AND position_id=$2
	`, tenantID, positionID).Scan(
		&item.PositionID, &item.TenantID, &item.CompanyProfileID, &item.Enabled,
		&item.PositionDescription, &item.ResumeRequestMessage, &item.PollIntervalSeconds,
		&item.MaxThreadsPerCheckpoint, &item.Version, &item.UpdatedByUserID,
		&item.CreatedAt, &item.UpdatedAt, &overrides, &faq, &item.AINote,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PositionAutoReplyConfig{}, ErrNotFound
	}
	if err != nil {
		return PositionAutoReplyConfig{}, err
	}
	if err = json.Unmarshal(faq, &item.FAQ); err != nil {
		return item, err
	}
	if err = json.Unmarshal(overrides, &item.PhraseOverrides); err != nil {
		return item, err
	}
	item.Conditions, err = s.listPositionReplyConditions(ctx, tenantID, positionID)
	return item, err
}

// listPositionReplyConditions 读取岗位有序自动回复条件。
func (s *PostgresAutoReplyStore) listPositionReplyConditions(ctx context.Context, tenantID, positionID string) ([]PositionReplyCondition, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tenant_id, position_id, condition_type, content, dedupe_key,
			sort_order, enabled, COALESCE(created_by_user_id::text,''), COALESCE(updated_by_user_id::text,''), created_at, updated_at
		FROM position_reply_conditions
		WHERE tenant_id=$1 AND position_id=$2
		ORDER BY sort_order, created_at, id
	`, tenantID, positionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]PositionReplyCondition, 0)
	for rows.Next() {
		var item PositionReplyCondition
		if err = rows.Scan(&item.ID, &item.TenantID, &item.PositionID, &item.Type, &item.Content,
			&item.DedupeKey, &item.SortOrder, &item.Enabled, &item.CreatedByUserID,
			&item.UpdatedByUserID, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// activeTenantUserID 确认当前邮箱是团队有效成员并返回用户标识。
func (s *PostgresAutoReplyStore) activeTenantUserID(ctx context.Context, tenantID, userEmail string) (string, error) {
	var userID string
	err := s.db.QueryRowContext(ctx, `
		SELECT id FROM users
		WHERE tenant_id=$1 AND LOWER(email)=LOWER($2) AND status='active'
	`, tenantID, strings.TrimSpace(userEmail)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrAutoReplyForbidden
	}
	return userID, err
}

// ensurePositionAndCompanyForAutoReply 确认岗位和公司档案都属于配置中的团队。
func ensurePositionAndCompanyForAutoReply(ctx context.Context, tx *sql.Tx, item PositionAutoReplyConfig) error {
	var positionExists bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM positions p
			JOIN users u ON u.id=p.user_id
			WHERE p.id=$1 AND u.tenant_id=$2 AND u.status='active'
		)
	`, item.PositionID, item.TenantID).Scan(&positionExists)
	if err != nil {
		return err
	}
	if !positionExists {
		return ErrNotFound
	}
	if strings.TrimSpace(item.CompanyProfileID) == "" {
		return nil
	}
	var companyExists bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM tenant_company_profiles WHERE id=$1 AND tenant_id=$2)
	`, item.CompanyProfileID, item.TenantID).Scan(&companyExists)
	if err != nil {
		return err
	}
	if !companyExists {
		return newAutoReplyValidationError("选择的公司档案不在当前团队")
	}
	return nil
}

// applyAutoReplyConfigDefaults 为旧数据和空请求补齐安全默认值。
func applyAutoReplyConfigDefaults(item *PositionAutoReplyConfig) {
	if strings.TrimSpace(item.ResumeRequestMessage) == "" {
		item.ResumeRequestMessage = AutoReplyDefaultResumeRequestMessage
	}
	if item.PollIntervalSeconds == 0 {
		item.PollIntervalSeconds = 5
	}
	if item.MaxThreadsPerCheckpoint == 0 {
		item.MaxThreadsPerCheckpoint = 3
	}
}
