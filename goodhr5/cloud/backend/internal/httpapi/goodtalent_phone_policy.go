// 本文件仅在冻结策略和双方唯一手机号匹配下覆盖简历字段；原关系不动，覆盖前版本与事务账本一起保存。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

// phoneTargets 使用现有号码清洗规则检查实际号码，兼容历史未清洗字段且不相信过期的查重缓存。
func (s *GoodTalentService) phoneTargets(ctx context.Context, tx *sql.Tx, tenant, phone string, policy bool) ([]string, error) {
	targets := []string{}
	if phone == "" {
		return targets, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,phone FROM candidate_profiles WHERE tenant_id=$1`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		key := gtPhone(raw)
		if policy {
			key = gtConflictPhone(raw)
		}
		if key == phone {
			targets = append(targets, id)
		}
	}
	return targets, rows.Err()
}

// uniquePhoneTarget 同时核对冻结源快照与目标团队各自唯一，歧义和空号永不自动覆盖。
func (s *GoodTalentService) uniquePhoneTarget(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) (string, error) {
	phone := gtConflictPhone(gtText(item.Payload, "phone"))
	if b.PhonePolicy == "manual" || phone == "" || item.Kind != "candidates" {
		return "", nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT coalesce(payload->>'phone','') FROM goodtalent_items WHERE batch_id=$1 AND entity_type='candidates'`, b.ID)
	if err != nil {
		return "", err
	}
	count := 0
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			break
		}
		key := gtConflictPhone(raw)
		if key == phone {
			count++
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil || count != 1 {
		return "", err
	}
	targets, err := s.phoneTargets(ctx, tx, b.Tenant, phone, true)
	if err != nil || len(targets) != 1 {
		return "", err
	}
	return targets[0], nil
}

// overwriteCandidate 复用简历库字段写入方法，仅修改来源明确提供的字段并保存覆盖前主体与映射。
func (s *GoodTalentService) overwriteCandidate(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem, target string) error {
	scope := CandidateLibraryScope{TenantID: b.Tenant, IsAdmin: true}
	old, err := candidateReadTx(ctx, tx, scope, target, true)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE goodtalent_items i SET overwrite_before=jsonb_build_object('profile',(SELECT to_jsonb(cp) FROM candidate_profiles cp WHERE cp.tenant_id=$4 AND cp.id::text=$5),'mapping',(SELECT to_jsonb(m) FROM goodtalent_mappings m WHERE m.integration_id=$6 AND m.source_instance=$7 AND m.source_tenant=$8 AND m.target_tenant=$4 AND m.entity_type=$2 AND m.source_id=$3)) WHERE i.batch_id=$1 AND i.entity_type=$2 AND i.source_id=$3 AND i.overwrite_before IS NULL`, b.ID, item.Kind, item.ID, b.Tenant, target, b.Integration, b.Instance, b.SourceTenant); err != nil {
		return err
	}
	fields := gtSourceFields(item.Payload)
	// 原平台身份、创建人和附件仍属于原简历；迁入来源由专用映射保留。
	delete(fields, "source_type")
	fields["phone"] = gtConflictPhone(gtText(item.Payload, "phone"))
	if err = candidateWriteTx(ctx, tx, scope, "", target, old, fields, true); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE candidate_profiles SET normalized_phone=$3 WHERE tenant_id=$1 AND id::text=$2`, b.Tenant, target, gtConflictPhone(gtText(item.Payload, "phone")))
	return err
}

// restoreCandidate 只恢复未被后来编辑或其他批次使用的覆盖版本，不删除原简历或它已有的任何关系。
func (s *GoodTalentService) restoreCandidate(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) (bool, error) {
	fingerprint, err := gtFingerprint(ctx, tx, b.Tenant, "candidate_profiles", item.Target, true)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fingerprint != item.Fingerprint {
		return false, nil
	}
	var used bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_items WHERE batch_id<>$1 AND target_table='candidate_profiles' AND target_id=$2 AND state IN ('created','reused','overwritten','preserved') AND committed_at>(SELECT committed_at FROM goodtalent_items WHERE batch_id=$1 AND entity_type='candidates' AND source_id=$3))`, b.ID, item.Target, item.ID).Scan(&used); err != nil || used {
		return false, err
	}
	var before []byte
	if err = tx.QueryRowContext(ctx, `SELECT overwrite_before FROM goodtalent_items WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, item.Kind, item.ID).Scan(&before); err != nil {
		return false, err
	}
	var snapshot struct {
		Profile json.RawMessage `json:"profile"`
		Mapping json.RawMessage `json:"mapping"`
	}
	if err = json.Unmarshal(before, &snapshot); err != nil {
		return false, err
	}
	if len(snapshot.Profile) == 0 || string(snapshot.Profile) == "null" {
		return false, gtFail(409, "RESTORE_SNAPSHOT_MISSING", "覆盖前版本暂时无法核对，原简历已保留")
	}
	columns := append(append([]string{}, candidateTextColumns...), candidateArrayColumns...)
	columns = append(columns, "expected_salary_min", "expected_salary_max", "library_fields", "manual_fields", "normalized_phone")
	sets := []string{}
	for _, column := range columns {
		sets = append(sets, gtQuote(column)+"=prior."+gtQuote(column))
	}
	sets = append(sets, "row_version=cp.row_version+1", "updated_at=now()")
	if _, err = tx.ExecContext(ctx, `UPDATE candidate_profiles cp SET `+strings.Join(sets, ",")+` FROM jsonb_populate_record(NULL::candidate_profiles,$3::jsonb) prior WHERE cp.tenant_id=$1 AND cp.id::text=$2`, b.Tenant, item.Target, string(snapshot.Profile)); err != nil {
		return false, err
	}
	if len(snapshot.Mapping) == 0 || string(snapshot.Mapping) == "null" {
		_, err = tx.ExecContext(ctx, `DELETE FROM goodtalent_mappings WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND target_tenant=$4 AND entity_type=$5 AND source_id=$6 AND created_batch=$7 AND digest=$8`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, item.Kind, item.ID, b.ID, item.Digest)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE goodtalent_mappings m SET digest=prior.digest,created_batch=prior.created_batch,active=prior.active FROM jsonb_populate_record(NULL::goodtalent_mappings,$7::jsonb) prior WHERE m.integration_id=$1 AND m.source_instance=$2 AND m.source_tenant=$3 AND m.target_tenant=$4 AND m.entity_type=$5 AND m.source_id=$6 AND m.digest=$8`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, item.Kind, item.ID, string(snapshot.Mapping), item.Digest)
	}
	return err == nil, err
}

// gtConflictPhone 与源端NormalizePhoneInput一致，仅用于冻结手机号策略的精确比较，不猜测缺失号码。
func gtConflictPhone(value string) string {
	var key strings.Builder
	for _, r := range value {
		if r == '+' || unicode.IsSpace(r) {
			continue
		}
		if r < '0' || r > '9' {
			return ""
		}
		key.WriteRune(r)
	}
	return strings.TrimPrefix(key.String(), "86")
}

// gtBatchPhone 为旧端保留原查重规则，新策略使用两端一致的数字比较键。
func gtBatchPhone(b gtBatch, value string) string {
	if b.PhonePolicy == "manual" {
		return gtPhone(value)
	}
	return gtConflictPhone(value)
}

// gtCandidateImportAllowed 沿用新增简历的删除封印检查，覆盖或跳过也不能让删除前的旧资料绕过保护。
func gtCandidateImportAllowed(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) error {
	if err := lockCandidateDeletion(ctx, tx, b.Tenant, false); err != nil {
		return err
	}
	if err := rejectPurgedKey(ctx, tx, b.Tenant, "source", purgeSourceHash("goodtalent", b.Instance+":"+b.SourceTenant+":"+item.ID)); err != nil {
		return err
	}
	if phone := gtPhone(gtText(item.Payload, "phone")); phone != "" {
		return rejectPurgedKey(ctx, tx, b.Tenant, "phone", purgeDigest(b.Tenant, phone))
	}
	return nil
}
