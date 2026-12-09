// 本文件校验冻结来源关联和真实重复项，复用与覆盖只按冻结策略及精确身份，不以姓名猜测。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

// gtEntityKind 将四类业务作用域转换为固定协议类型，不能由请求提供表名。
func gtEntityKind(value string) string {
	return map[string]string{"candidate": "candidates", "customer": "customers", "job": "jobs", "position": "jobs", "project": "projects", "recommendation": "recommendations", "recommendation_document": "recommendation_documents"}[value]
}

// gtTable 返回实际业务表白名单，源岗位只有一个目标positions。
func gtTable(kind string) string {
	return map[string]string{"customers": "headhunter_customers", "projects": "headhunter_projects", "jobs": "positions", "candidates": "candidate_profiles", "labels": "candidate_tags", "label_assignments": "candidate_tag_links", "notes": "goodtalent_business_notes", "recommendations": "candidate_recommendations", "recommendation_events": "candidate_recommendation_events", "recommendation_documents": "goodtalent_documents", "file_links": "goodtalent_file_links"}[kind]
}

// gtKey 构造进程内来源索引，编号不可含NUL，避免两个实体拼接冲突。
func gtKey(kind, id string) string { return kind + "\x00" + id }

// gtExternalURL 只保存明确的http链接，不抓取目标内容，也不接受存储密钥或磁盘路径。
func gtExternalURL(p map[string]any) string {
	value := gtText(p, "externalUrl")
	u, err := url.Parse(value)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	return value
}

// validate 在业务写入前检查完整分类计数、文件和来源外键，冲突持久记录供界面逐项处理。
func (s *GoodTalentService) validate(ctx context.Context, tx *sql.Tx, b gtBatch) error {
	if b.Status != "uploading" && b.Status != "needs_resolution" && b.Status != "ready" && b.Status != "partial_failed" {
		return gtFail(409, "BATCH_STATE_CONFLICT", "这批数据已开始处理，请先查看当前进度")
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goodtalent_chunks WHERE batch_id=$1`, b.ID).Scan(&count); err != nil {
		return err
	}
	if count != len(b.Manifest.Chunks) {
		return gtFail(409, "UPLOAD_INCOMPLETE", "还有分片没传完，请按原批次继续")
	}
	var missing int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goodtalent_files WHERE batch_id=$1 AND NOT verified`, b.ID).Scan(&missing); err != nil {
		return err
	}
	if missing > 0 {
		return gtFail(409, "FILES_INCOMPLETE", "还有附件没核验完成，请继续上传")
	}
	items, err := gtLoadItems(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	index := map[string]gtItem{}
	counts := map[string]int{}
	phones := map[string]int{}
	customerNames := map[string]int{}
	customerCodes := map[string]int{}
	nodes := map[string]bool{}
	for _, item := range items {
		index[gtKey(item.Kind, item.ID)] = item
		counts[item.Kind]++
		if item.Kind == "customers" {
			if item.CustomerPlan.Action != "merge_customer" {
				cp := gtCustomerPayload(item)
				customerNames[strings.ToLower(strings.TrimSpace(gtText(cp, "name")))]++
				if code := strings.ToLower(strings.TrimSpace(gtText(cp, "code"))); code != "" {
					customerCodes[code]++
				}
			}
		}
		if item.Kind == "candidates" {
			if phone := gtBatchPhone(b, gtText(item.Payload, "phone")); phone != "" {
				phones[phone]++
			}
		}
		if item.Kind == "pipeline_nodes" {
			nodes[gtText(item.Payload, "nodeId")] = true
		}
	}
	for kind, expected := range b.Manifest.Counts {
		if counts[kind] != expected {
			return gtFail(422, "MANIFEST_COUNT_MISMATCH", "来源分类数量与冻结清单不一致")
		}
	}
	conflicts := 0
	for _, item := range items {
		if item.State == "created" || item.State == "reused" || item.State == "overwritten" {
			continue
		}
		var issue error
		for _, key := range []string{"createdAt", "updatedAt", "recommendedAt", "lastFollowAt", "occurredAt", "time"} {
			if value := gtText(item.Payload, key); value != "" {
				if _, e := time.Parse(time.RFC3339Nano, value); e != nil {
					issue = gtFail(422, "INVALID_TIMESTAMP", "历史时间格式不完整，请保留原时间后重新导出")
					break
				}
			}
		}
		for _, key := range []string{"age", "workYears", "expectedSalaryMin", "expectedSalaryMax", "salaryMin", "salaryMax", "headcount", "size", "index", "version", "sortOrder"} {
			if value, ok := item.Payload[key]; ok && value != nil {
				if _, valid := value.(float64); !valid {
					issue = gtFail(422, "INVALID_RECORD", "数值字段格式不符，请按冻结协议重新导出")
				}
			}
			if gtNumber(item.Payload, key) < 0 {
				issue = gtFail(422, "INVALID_RECORD", "薪资或人数不能小于零")
			}
		}
		targets := []string{}
		phoneTarget := ""
		if strings.ContainsRune(item.ID, 0) || len(item.Raw) > gtJSONLimit {
			issue = gtFail(422, "FIELD_TOO_LARGE", "这条记录超出接收范围")
		}
		if issue == nil {
			issue = gtReferences(item, index, nodes)
		}
		if issue == nil && (item.Kind == "customers" || item.Kind == "projects" || item.Kind == "jobs" || item.Kind == "candidates") {
			key := "name"
			limit := 160
			if item.Kind == "jobs" {
				key = "title"
			}
			if item.Kind == "candidates" {
				limit = 20000
			}
			if strings.TrimSpace(gtText(item.Payload, key)) == "" || len([]rune(gtText(item.Payload, key))) > limit {
				issue = gtFail(422, "FIELD_TOO_LARGE", "名称为空或超过目标字段限制")
			}
		}
		if issue == nil && item.Kind == "labels" {
			if name := strings.TrimSpace(gtText(item.Payload, "name")); name == "" || len([]rune(name)) > 50 {
				issue = gtFail(422, "FIELD_TOO_LARGE", "团队分类名称请控制在50字内")
			}
		}
		if issue == nil && item.Kind == "files" {
			var digest string
			var size int64
			err = tx.QueryRowContext(ctx, `SELECT digest,size_bytes FROM goodtalent_files WHERE batch_id=$1 AND source_id=$2`, b.ID, item.ID).Scan(&digest, &size)
			if errors.Is(err, sql.ErrNoRows) {
				issue = gtFail(422, "MISSING_REFERENCE", "附件记录未登记在冻结清单里")
			} else if err != nil {
				return err
			} else if digest != gtText(item.Payload, "sha256") || size != int64(gtNumber(item.Payload, "size")) {
				issue = gtFail(422, "FILE_HASH_MISMATCH", "附件记录与已上传文件清单不一致")
			}
		}
		if issue == nil && item.Kind == "customers" {
			issue = gtCheckCustomerPlan(item, index)
		}
		if issue == nil {
			targets, err = s.duplicates(ctx, tx, b, item)
			if err != nil {
				return err
			}
			if item.Kind == "candidates" && b.PhonePolicy != "manual" && item.Resolution == "" && len(targets) == 1 {
				phoneTarget, err = s.uniquePhoneTarget(ctx, tx, b, item)
				if err != nil {
					return err
				}
				if phoneTarget != targets[0] {
					phoneTarget = ""
				}
			}
			if len(targets) > 0 && item.CustomerPlan.Action != "merge_customer" && phoneTarget == "" && item.Resolution != "!separate" && !gtContains(targets, item.Resolution) {
				issue = gtFail(409, "DUPLICATE_CONFLICT", "找到已存在或已迁入的记录，请明确选择复用或独立保留")
			}
			if item.Kind == "customers" && item.CustomerPlan.Action != "merge_customer" && item.Resolution == "" && (customerNames[strings.ToLower(strings.TrimSpace(gtText(gtCustomerPayload(item), "name")))] > 1 || customerCodes[strings.ToLower(strings.TrimSpace(gtText(gtCustomerPayload(item), "code")))] > 1) {
				issue = gtFail(409, "DUPLICATE_CONFLICT", "源快照有同名或同编码客户，请选择合并新建、分别新建或复用已有客户")
			}
			if item.Kind == "candidates" && phones[gtBatchPhone(b, gtText(item.Payload, "phone"))] > 1 && item.Resolution == "" {
				issue = gtFail(409, "DUPLICATE_CONFLICT", "源快照里有同手机号简历，请明确确认处理方式")
			}
			if item.Resolution == "!separate" && item.Kind != "candidates" {
				issue = gtFail(409, "DUPLICATE_CONFLICT", "这个实体只能明确复用已有记录，或修正源快照")
			}
		}
		state, code, message := "validated", "", ""
		if issue != nil {
			state = "conflict"
			var business *gtError
			if errors.As(issue, &business) {
				code, message = business.Code, business.Message
			} else {
				return issue
			}
			conflicts++
		}
		rawTargets, _ := json.Marshal(targets)
		if _, err = tx.ExecContext(ctx, `UPDATE goodtalent_items SET state=$4,error_code=$5,error_message=$6,conflict_targets=$7,phone_target_id=$8 WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, item.Kind, item.ID, state, code, message, string(rawTargets), phoneTarget); err != nil {
			return err
		}
	}
	state := "ready"
	if conflicts > 0 {
		state = "needs_resolution"
	}
	_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET status=$2,error_code='',error_message='',updated_at=now() WHERE id=$1`, b.ID, state)
	return err
}

// gtReferences 校验真实源业务关系；历史作者缺失不冒充账号，业务父对象缺失必须阻止成功。
func gtReferences(item gtItem, index map[string]gtItem, nodes map[string]bool) error {
	p := item.Payload
	required := map[string]string{}
	switch item.Kind {
	case "jobs":
		required["customerId"] = "customers"
	case "label_assignments":
		required["candidateId"] = "candidates"
		required["labelId"] = "labels"
	case "recommendations":
		required["candidateId"] = "candidates"
		required["jobId"] = "jobs"
		required["customerId"] = "customers"
	case "recommendation_events":
		required["recommendationId"] = "recommendations"
	case "recommendation_documents":
		required["recommendationId"] = "recommendations"
		required["candidateId"] = "candidates"
		required["jobId"] = "jobs"
		required["customerId"] = "customers"
		required["fileId"] = "files"
	case "notes", "file_links":
		kind := gtEntityKind(gtText(p, "entityType"))
		if kind == "" {
			return gtFail(422, "MISSING_REFERENCE", "业务作用域没对应上")
		}
		required["entityId"] = kind
		if item.Kind == "file_links" && gtText(p, "fileId") != "" {
			required["fileId"] = "files"
		} else if item.Kind == "file_links" && gtExternalURL(p) == "" {
			return gtFail(422, "FILE_NOT_OWNED", "文件归属无法证明，或明确外链缺失")
		}
	}
	for field, kind := range required {
		if _, ok := index[gtKey(kind, gtText(p, field))]; !ok {
			return &gtError{Status: 422, Code: "MISSING_REFERENCE", Message: "有业务关联未找到，请核对源编号", Details: []map[string]string{{"entity_type": item.Kind, "source_id": item.ID, "field": field}}}
		}
	}
	if item.Kind == "recommendations" {
		job := index[gtKey("jobs", gtText(p, "jobId"))]
		if gtText(job.Payload, "customerId") != gtText(p, "customerId") {
			return gtFail(422, "CUSTOMER_REFERENCE_MISMATCH", "推荐客户与岗位所属客户不一致")
		}
	}
	if item.Kind == "recommendation_documents" {
		rec := index[gtKey("recommendations", gtText(p, "recommendationId"))]
		for _, field := range []string{"candidateId", "jobId", "customerId"} {
			if gtText(rec.Payload, field) != gtText(p, field) {
				return gtFail(422, "MISSING_REFERENCE", "推荐稿与真实推荐的业务关联不一致")
			}
		}
	}
	if (item.Kind == "recommendations" || item.Kind == "recommendation_events") && !nodes[gtText(p, "nodeId")] {
		return gtFail(422, "MISSING_REFERENCE", "原推进节点字典不完整，请保留历史节点")
	}
	return nil
}

// duplicates 查来源映射及目标团队精确身份，不按姓名模糊合并，也不向其他团队泄露存在性。
func (s *GoodTalentService) duplicates(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) ([]string, error) {
	if item.Kind == "customers" && item.CustomerPlan.Action == "merge_customer" {
		return []string{}, nil
	}
	var table, id, digest string
	err := tx.QueryRowContext(ctx, `SELECT target_table,target_id,digest FROM goodtalent_mappings WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND target_tenant=$4 AND entity_type=$5 AND source_id=$6 AND active`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, item.Kind, item.ID).Scan(&table, &id, &digest)
	if err == nil {
		if _, err = gtFingerprint(ctx, tx, b.Tenant, table, id, false); errors.Is(err, sql.ErrNoRows) {
			return nil, gtFail(409, "SOURCE_TARGET_CHANGED", "之前的目标已删除，不能用旧快照复活，请重新核对")
		}
		if err != nil {
			return nil, err
		}
		if digest == item.Digest {
			return []string{}, nil
		}
		return []string{id}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var query string
	args := []any{b.Tenant}
	p := gtCustomerPayload(item)
	switch item.Kind {
	case "candidates":
		return s.phoneTargets(ctx, tx, b.Tenant, gtBatchPhone(b, gtText(p, "phone")), b.PhonePolicy != "manual")
	case "customers":
		query = `SELECT id FROM headhunter_customers WHERE tenant_id=$1 AND (lower(name)=lower($2) OR ($3<>'' AND lower(code)=lower($3)))`
		args = append(args, gtText(p, "name"), gtText(p, "code"))
	case "labels":
		query = `SELECT id::text FROM candidate_tags WHERE tenant_id=$1 AND scope='team' AND lower(name)=lower($2)`
		args = append(args, gtText(p, "name"))
	case "recommendations":
		candidate, e := gtMapped(ctx, tx, b, "candidates", gtText(p, "candidateId"))
		if errors.Is(e, sql.ErrNoRows) {
			return []string{}, nil
		}
		if e != nil {
			return nil, e
		}
		position, e := gtMapped(ctx, tx, b, "jobs", gtText(p, "jobId"))
		if errors.Is(e, sql.ErrNoRows) {
			return []string{}, nil
		}
		if e != nil {
			return nil, e
		}
		query = `SELECT id::text FROM candidate_recommendations WHERE tenant_id=$1 AND candidate_id::text=$2 AND position_key=$3`
		args = append(args, candidate, position)
	}
	if query == "" {
		return []string{}, nil
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := []string{}
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return nil, err
		}
		targets = append(targets, value)
	}
	return targets, rows.Err()
}

// resolve 只接受明确的复用目标或候选人独立保留；目标仍由同一事务校验团队和重复依据。
func (s *GoodTalentService) resolve(ctx context.Context, tx *sql.Tx, b gtBatch, raw []byte) error {
	if b.Status != "needs_resolution" && b.Status != "ready" && b.Status != "partial_failed" {
		return gtFail(409, "BATCH_STATE_CONFLICT", "请先完成预检，再处理重复项")
	}
	var req struct {
		Resolutions []gtResolution `json:"resolutions"`
	}

	if json.Unmarshal(raw, &req) != nil || len(req.Resolutions) == 0 || len(req.Resolutions) > 200 {
		return gtFail(422, "INVALID_RESOLUTION", "请明确选择需要处理的来源记录")
	}
	creates := map[string]bool{}
	seen := map[string]bool{}
	for _, resolution := range req.Resolutions {
		key := gtKey(resolution.Kind, resolution.ID)
		if seen[key] {
			return gtFail(422, "INVALID_RESOLUTION", "同一条来源请只选择一种处理方式")
		}
		seen[key] = true
		if resolution.Kind == "customers" && resolution.Action == "create_customer" {
			creates[resolution.ID] = true
		}
	}
	for _, resolution := range req.Resolutions {
		var targets []byte
		var p, planRaw []byte
		var code string
		err := tx.QueryRowContext(ctx, `SELECT conflict_targets,payload,error_code,customer_plan FROM goodtalent_items WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3 AND state IN ('conflict','validated','failed') FOR UPDATE`, b.ID, resolution.Kind, resolution.ID).Scan(&targets, &p, &code, &planRaw)
		if errors.Is(err, sql.ErrNoRows) {
			return gtFail(404, "INVALID_RESOLUTION", "这条待处理记录不存在")
		}
		if err != nil {
			return err
		}
		if resolution.Action == "create_customer" || resolution.Action == "merge_customer" {
			var old gtCustomerPlan
			if err = json.Unmarshal(planRaw, &old); err != nil {
				return err
			}
			if err = s.saveCustomerPlan(ctx, tx, b, resolution, creates, p, code, old); err != nil {
				return err
			}
			continue
		}
		var allowed []string
		_ = json.Unmarshal(targets, &allowed)
		target := resolution.Target
		if resolution.Action == "keep_separate" && resolution.Kind == "candidates" {
			target = "!separate"
		} else if resolution.Action != "reuse" || !gtContains(allowed, target) {
			return gtFail(422, "INVALID_RESOLUTION", "只能复用本次预检明确找到的同团队记录")
		}
		if _, err = tx.ExecContext(ctx, `UPDATE goodtalent_items SET resolution_id=$4,customer_plan='{}' WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, resolution.Kind, resolution.ID, target); err != nil {
			return err
		}
	}
	return s.validate(ctx, tx, b)
}

// gtNumber 读取明确的JSON数值，未知或空值保持零值供各字段按原语义处理。
func gtNumber(p map[string]any, key string) float64 { v, _ := p[key].(float64); return v }
