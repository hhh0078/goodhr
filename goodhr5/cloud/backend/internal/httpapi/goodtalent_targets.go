// 本文件集中限制目标表、同团队外键和历史作者映射，防止导入或撤回跨团队操作。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// gtFingerprint 只查询后端固定表，锁定实际目标行后比较完整业务内容，绝不接受任意SQL表名。
func gtFingerprint(ctx context.Context, tx *sql.Tx, tenant, table, id string, lock bool) (string, error) {
	var query, locking string
	switch table {
	case "positions":
		query = `SELECT to_jsonb(t)::text FROM positions t JOIN users u ON u.id=t.user_id WHERE u.tenant_id=$1 AND t.id::text=$2`
		locking = "t,u"
	case "candidate_profiles", "headhunter_customers", "headhunter_projects", "candidate_recommendations", "candidate_tags", "goodtalent_business_notes", "goodtalent_documents", "goodtalent_file_links":
		query = fmt.Sprintf(`SELECT to_jsonb(t)::text FROM %s t WHERE t.tenant_id=$1 AND t.id::text=$2`, table)
		locking = "t"
	case "candidate_notes":
		query = `SELECT to_jsonb(t)::text FROM candidate_notes t WHERE t.tenant_id=$1 AND t.id::text=$2`
		locking = "t"
	case "candidate_recommendation_events":
		query = `SELECT to_jsonb(t)::text FROM candidate_recommendation_events t JOIN candidate_recommendations p ON p.id=t.recommendation_id WHERE p.tenant_id=$1 AND t.id::text=$2`
		locking = "t,p"
	case "candidate_tag_links":
		query = `SELECT to_jsonb(t)::text FROM candidate_tag_links t WHERE t.tenant_id=$1 AND t.candidate_id::text||':'||t.tag_id::text=$2`
		locking = "t"
	default:
		return "", gtFail(422, "INVALID_TARGET", "这个目标类型不在迁移范围里")
	}
	if lock {
		query += " FOR UPDATE OF " + locking
	}
	var raw string
	err := tx.QueryRowContext(ctx, query, tenant, id).Scan(&raw)
	if err != nil {
		return "", err
	}
	return gtSHA([]byte(raw)), nil
}

// gtMapped 将来源编号解析为本批提交或明确复用的真实目标，跨批次仍限制集成、部署和团队。
func gtMapped(ctx context.Context, tx *sql.Tx, b gtBatch, kind, source string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(nullif(target_id,''),nullif(resolution_id,''),nullif(phone_target_id,''),'') FROM goodtalent_items WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, kind, source).Scan(&id)
	if err == nil && id != "" && id != "!separate" {
		if _, err = gtFingerprint(ctx, tx, b.Tenant, gtTable(kind), id, true); err != nil {
			return "", err
		}
		return id, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT target_id FROM goodtalent_mappings WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND target_tenant=$4 AND entity_type=$5 AND source_id=$6 AND active`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, kind, source).Scan(&id)
	if err != nil {
		return "", err
	}
	_, err = gtFingerprint(ctx, tx, b.Tenant, gtTable(kind), id, true)
	return id, err
}

// gtNewID 在当前事务获取不可猜测的真实UUID，不使用源编号冒充现有业务ID。
func gtNewID(ctx context.Context, tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT gen_random_uuid()::text`).Scan(&id)
	return id, err
}

// owner 将仍有效且已属于接收团队的同邮箱源成员映射为负责人，否则交给批准接收的管理员。
func (s *GoodTalentService) owner(ctx context.Context, tx *sql.Tx, b gtBatch, sourceID string) (string, string, error) {
	id := b.Approved.String
	var email string
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT payload FROM goodtalent_items WHERE batch_id=$1 AND entity_type='user_snapshots' AND source_id=$2`, b.ID, sourceID).Scan(&raw)
	if err == nil {
		p, e := gtPayload(raw)
		if e != nil {
			return "", "", e
		}
		if status := gtText(p, "status"); status == "enabled" || status == "active" {
			var matching string
			e = tx.QueryRowContext(ctx, `SELECT id::text FROM users WHERE lower(email)=$1 AND tenant_id=$2 AND status='active' FOR SHARE`, gtEmail(gtText(p, "email")), b.Tenant).Scan(&matching)
			if e == nil {
				id = matching
			} else if !errors.Is(e, sql.ErrNoRows) {
				return "", "", e
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id=$1 AND tenant_id=$2 AND status='active' FOR SHARE`, id, b.Tenant).Scan(&email)
	return id, email, err
}

// author 只保留原作者快照，不为离职作者创建账户或伪造当前登录人。
func (s *GoodTalentService) author(ctx context.Context, tx *sql.Tx, b gtBatch, p map[string]any, field string) (string, string, error) {
	var raw []byte
	source := gtText(p, field)
	err := tx.QueryRowContext(ctx, `SELECT payload FROM goodtalent_items WHERE batch_id=$1 AND entity_type='user_snapshots' AND source_id=$2`, b.ID, source).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", firstNonEmpty(gtText(p, "communicatorName"), "历史成员（来源 "+source+"）"), nil
	}
	if err != nil {
		return "", "", err
	}
	user, err := gtPayload(raw)
	if err != nil {
		return "", "", err
	}
	return gtEmail(gtText(user, "email")), firstNonEmpty(gtText(user, "name"), firstNonEmpty(gtText(p, "communicatorName"), "历史成员")), nil
}

// gtNodeName 读取冻结字典中的原节点名字，不推断原流程等于GoodHR默认阶段。
func gtNodeName(ctx context.Context, tx *sql.Tx, b gtBatch, node string) (string, error) {
	var name string
	err := tx.QueryRowContext(ctx, `SELECT payload->>'name' FROM goodtalent_items WHERE batch_id=$1 AND entity_type='pipeline_nodes' AND payload->>'nodeId'=$2 ORDER BY source_id LIMIT 1`, b.ID, node).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", gtFail(422, "MISSING_REFERENCE", "原推进节点未找到")
	}
	return firstNonEmpty(name, node), err
}

// gtSourceFields 将camelCase经历转换为既有snake_case字段，完整原值仍保留在独立来源账本。
func gtSourceFields(p map[string]any) map[string]any {
	fields := map[string]any{}
	mapping := map[string]string{"name": "candidate_name", "birthYm": "birth_ym", "gender": "gender", "email": "email", "workRegion": "work_region", "educationLevel": "education_level", "expectedPosition": "expected_position", "onlineStatus": "online_status", "personalDescription": "personal_description", "workStatus": "work_status", "aiSummary": "ai_summary", "currentPosition": "current_position", "expectedCity": "expected_region", "city": "current_region", "currentSalary": "current_salary_text", "expectedSalary": "expected_salary_text", "status": "library_status"}
	for source, target := range mapping {
		if value, ok := p[source]; ok {
			fields[target] = value
		}
	}
	fields["expected_position"] = firstNonEmpty(gtText(p, "expectedPosition"), gtText(p, "expectedRole"))
	fields["work_years"] = ""
	if gtNumber(p, "workYears") > 0 {
		fields["work_years"] = fmt.Sprint(p["workYears"])
	}
	if p["workYears"] == nil {
		fields["work_years"] = ""
	}
	fields["age"] = ""
	if gtNumber(p, "age") > 0 {
		fields["age"] = fmt.Sprint(p["age"])
	}
	if p["age"] == nil {
		fields["age"] = ""
	}
	fields["phone"] = firstNonEmpty(normalizeCandidatePhone(gtText(p, "phone")), firstNonEmpty(gtText(p, "phoneRaw"), gtText(p, "phone")))
	fields["source_type"] = "goodtalent"
	for _, pair := range [][2]string{{"expectedSalaryMin", "expected_salary_min"}, {"expectedSalaryMax", "expected_salary_max"}} {
		fields[pair[1]] = nil
		if value := gtNumber(p, pair[0]); value > 0 {
			fields[pair[1]] = value / 1000
		}
	}
	for _, pair := range [][2]string{{"workExperiences", "work_experiences"}, {"educations", "educations"}, {"certificates", "certificates"}, {"honors", "honors"}, {"projectExperiences", "project_experiences"}} {
		rows := []map[string]any{}
		if values, ok := p[pair[0]].([]any); ok {
			for _, value := range values {
				if row, ok := value.(map[string]any); ok {
					converted := map[string]any{}
					for key, v := range row {
						converted[gtSnake(key)] = v
					}
					rows = append(rows, converted)
				}
			}
		}
		fields[pair[1]] = rows
	}
	tags := []string{}
	for _, value := range strings.FieldsFunc(gtText(p, "tags"), func(r rune) bool { return r == ',' || r == '，' || r == '、' }) {
		if value = strings.TrimSpace(value); value != "" {
			tags = append(tags, value)
		}
	}
	fields["tags"] = tags
	return fields
}

// gtSnake 转换源端受限字段名，不把来源文本拼入SQL标识符。
func gtSnake(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
			b.WriteRune(r + 32)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// gtJSON 编码数据库JSON参数，所有调用对象都来自已成功解析的JSON。
func gtJSON(value any) string { raw, _ := json.Marshal(value); return string(raw) }

// gtPhone 保留来源国际号码与前导零，合法历史格式沿用现有标准化，其余只对纯数字建立精确查重键。
func gtPhone(value string) string {
	if normalized := normalizeCandidatePhone(value); normalized != "" {
		return normalized
	}
	value = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
	if value == "" {
		return ""
	}
	for i, r := range value {
		if r == '+' && i == 0 {
			continue
		}
		if r < '0' || r > '9' {
			return ""
		}
	}
	return value
}
