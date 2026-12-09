// 本文件持久创建迁移批次、批准目标授权和校验分片；业务写入必须等待完整预检。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

// gtEmail 只接受规范邮箱地址，不把显示名称或模糊匹配当成接收身份。
func gtEmail(value string) string {
	address, err := mail.ParseAddress(strings.TrimSpace(value))
	if err != nil || !strings.EqualFold(address.Address, strings.TrimSpace(value)) {
		return ""
	}
	return strings.ToLower(address.Address)
}

// gtContains 判断来源类型是否在协议固定白名单中。
func gtContains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// prepare 冻结清单并定位已有账号，不自动创建任何用户或团队。
func (s *GoodTalentService) prepare(w http.ResponseWriter, r *http.Request, raw []byte) {
	var p gtPrepare
	var manifest gtManifest
	if json.Unmarshal(raw, &p) != nil || json.Unmarshal(p.Manifest, &manifest) != nil || p.Version != 1 || p.Instance != s.instance || p.Tenant == "" || len(p.Tenant) > 128 || p.Admin.ID == "" || gtEmail(p.Admin.Email) == "" || p.Snapshot == "" || len(p.Snapshot) > 160 || gtEmail(p.Email) == "" || gtSHA(p.Manifest) != p.Digest {
		gtWriteError(w, gtFail(422, "INVALID_MANIFEST", "快照清单或源身份没核对完整"))
		return
	}
	if p.PhonePolicy == "" {
		p.PhonePolicy = "manual"
	}
	if !gtContains([]string{"manual", "overwrite", "skip"}, p.PhonePolicy) {
		gtWriteError(w, gtFail(400, "INVALID_CONFLICT_POLICY", "请选择手机号重复时覆盖或跳过"))
		return
	}
	total := 0
	files := map[string]bool{}
	var size int64
	for kind, count := range manifest.Counts {
		if !gtContains(gtKinds, kind) || count < 0 || count > 1000000 {
			gtWriteError(w, gtFail(422, "INVALID_MANIFEST", "来源分类或数量不符合协议"))
			return
		}
		total += count
	}
	if total < 1 || total > 1000000 || len(manifest.Chunks) > 100000 || len(manifest.Files) > 100000 {
		gtWriteError(w, gtFail(422, "INVALID_MANIFEST", "这次快照数量不完整或过大"))
		return
	}
	chunks := 0
	for i, c := range manifest.Chunks {
		if c.Seq != i+1 || c.Count < 1 || c.Count > 50 || !gtHex(c.Digest, 32) {
			gtWriteError(w, gtFail(422, "INVALID_MANIFEST", "分片清单需要从1连续编号"))
			return
		}
		chunks += c.Count
	}
	for _, file := range manifest.Files {
		if file.ID == "" || len(file.ID) > 256 || files[file.ID] || file.Size < 1 || file.Size > s.maxFile || !gtHex(file.Digest, 32) {
			gtWriteError(w, gtFail(413, "FILE_TOO_LARGE", "有附件过大、重复或摘要不完整，请先调整清单"))
			return
		}
		files[file.ID] = true
		size += file.Size
	}
	if chunks != total || size != manifest.Bytes || len(manifest.Files) != manifest.Counts["files"] {
		gtWriteError(w, gtFail(422, "INVALID_MANIFEST", "清单数量或附件总字节数没对齐"))
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	var user, tenant string
	err = tx.QueryRowContext(r.Context(), `SELECT id::text,tenant_id::text FROM users WHERE lower(email)=$1 AND status='active' AND tenant_id IS NOT NULL FOR SHARE`, gtEmail(p.Email)).Scan(&user, &tenant)
	if errors.Is(err, sql.ErrNoRows) {
		err = gtFail(404, "TARGET_UNAVAILABLE", "接收账号暂时不可用，请核对邮箱或先在GoodHR注册")
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	admin, _ := json.Marshal(p.Admin)
	var id string
	err = tx.QueryRowContext(r.Context(), `INSERT INTO goodtalent_batches(integration_id,source_instance,source_tenant,source_actor,target_tenant,target_user,target_email,snapshot_id,snapshot_hash,manifest,source_admin,candidate_phone_conflict_policy) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING RETURNING id::text`, s.keyID, p.Instance, p.Tenant, p.Admin.ID, tenant, user, gtEmail(p.Email), p.Snapshot, p.Digest, string(p.Manifest), string(admin), p.PhonePolicy).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(r.Context(), `SELECT id::text FROM goodtalent_batches WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND snapshot_id=$4 AND target_tenant=$5`, s.keyID, p.Instance, p.Tenant, p.Snapshot, tenant).Scan(&id)
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	b, err := s.loadBatch(r.Context(), tx, id, true)
	if err == nil && (b.Digest != p.Digest || b.Actor != p.Admin.ID || b.User != user || b.PhonePolicy != p.PhonePolicy) {
		err = gtFail(409, "SOURCE_SNAPSHOT_CHANGED", "这个快照编号已绑定其他内容，请保留原批次或创建新快照")
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	for _, file := range manifest.Files {
		_, err = tx.ExecContext(r.Context(), `INSERT INTO goodtalent_files(batch_id,source_id,digest,size_bytes) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, file.ID, file.Digest, file.Size)
		if err != nil {
			gtWriteError(w, err)
			return
		}
	}
	// 新鲜证明由已签名源端在当前管理员会话消费；当前目标邮箱仍须是同团队有效管理员。
	verified, parseErr := time.Parse(time.RFC3339Nano, p.Admin.VerifiedAt)
	if b.Status == "awaiting_approval" && gtEmail(p.Admin.Email) == gtEmail(p.Email) && p.Admin.VerificationID != "" && len(p.Admin.VerificationID) <= 160 && parseErr == nil && time.Since(verified) >= -30*time.Second && time.Since(verified) <= 5*time.Minute {
		var active bool
		err = tx.QueryRowContext(r.Context(), `SELECT role='admin' AND status='active' AND tenant_id=$2 FROM users WHERE id=$1 FOR SHARE`, user, tenant).Scan(&active)
		if err == nil && active {
			var proofBatch string
			err = tx.QueryRowContext(r.Context(), `INSERT INTO goodtalent_email_proofs(integration_id,verification_id,batch_id) VALUES($1,$2,$3) ON CONFLICT(integration_id,verification_id) DO UPDATE SET batch_id=goodtalent_email_proofs.batch_id RETURNING batch_id::text`, s.keyID, p.Admin.VerificationID, id).Scan(&proofBatch)
			if err == nil && proofBatch != id {
				err = gtFail(409, "VERIFICATION_ALREADY_USED", "这个邮箱验证证明已用于其他迁移，请重新验证")
			}
			if err == nil {
				_, err = tx.ExecContext(r.Context(), `UPDATE goodtalent_batches SET approved_by=$2,approved_at=now(),status='uploading',updated_at=now() WHERE id=$1`, id, user)
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	s.replyStatus(w, r, id)
}

// approve 由真实目标管理员显式确认，只批准冻结的源团队、接收团队和快照。
func (s *GoodTalentService) approve(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "请点击确认接收后再提交"))
		return
	}
	session, err := s.webSession(r)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	b, err := s.loadBatch(r.Context(), tx, id, true)
	if err == nil {
		err = s.webBatch(r, tx, b, session.Email)
	}
	if err == nil && b.Status != "awaiting_approval" && b.Status != "uploading" {
		err = gtFail(409, "BATCH_STATE_CONFLICT", "这批数据已进入处理阶段，请先查看进度")
	}
	if err == nil {
		_, err = tx.ExecContext(r.Context(), `UPDATE goodtalent_batches SET approved_by=(SELECT id FROM users WHERE lower(email)=lower($2)),approved_at=now(),status='uploading',updated_at=now() WHERE id=$1`, id, session.Email)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	s.replyStatus(w, r, id)
}

// receive 只接受清单里的固定分片，摘要和幂等账本在同一事务完成。
func (s *GoodTalentService) receive(ctx context.Context, tx *sql.Tx, b gtBatch, raw []byte) error {
	var chunk struct {
		Seq     int             `json:"chunk_seq"`
		Digest  string          `json:"chunk_sha256"`
		Records json.RawMessage `json:"records"`
	}
	if json.Unmarshal(raw, &chunk) != nil || chunk.Seq < 1 || chunk.Seq > len(b.Manifest.Chunks) || gtSHA(chunk.Records) != chunk.Digest {
		return gtFail(422, "CHUNK_HASH_MISMATCH", "分片原始字节或序号不匹配")
	}
	expected := b.Manifest.Chunks[chunk.Seq-1]
	if expected.Digest != chunk.Digest {
		return gtFail(409, "IDEMPOTENCY_CONFLICT", "同一个分片编号不能换成另一份内容")
	}
	var old string
	err := tx.QueryRowContext(ctx, `SELECT digest FROM goodtalent_chunks WHERE batch_id=$1 AND seq=$2`, b.ID, chunk.Seq).Scan(&old)
	if err == nil {
		if old != chunk.Digest {
			return gtFail(409, "IDEMPOTENCY_CONFLICT", "这片已接收，请使用原内容续传")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if b.Status != "uploading" {
		return gtFail(409, "BATCH_STATE_CONFLICT", "这批数据已经冻结，暂时不能再上传")
	}
	var records []gtRecord
	if json.Unmarshal(chunk.Records, &records) != nil || len(records) != expected.Count || len(records) > 50 {
		return gtFail(422, "INVALID_RECORD", "记录数量或格式不匹配")
	}
	for _, record := range records {
		if !gtContains(gtKinds, record.Kind) || record.ID == "" || len(record.ID) > 256 || record.Revision == "" || len(record.Revision) > 160 || gtSHA(record.Raw) != record.Digest {
			return gtFail(422, "RECORD_HASH_MISMATCH", "来源记录类型、编号或原始摘要不匹配")
		}
		p, err := gtPayload(record.Raw)
		if err != nil {
			return err
		}
		if tenant := gtText(p, "tenantId"); tenant != "" && tenant != b.SourceTenant {
			return gtFail(403, "SOURCE_TENANT_MISMATCH", "来源记录不属于本次冻结团队")
		}
		if err = gtCheckIDs(p); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_items(batch_id,entity_type,source_id,seq,source_revision,digest,payload) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, b.ID, record.Kind, record.ID, chunk.Seq, record.Revision, record.Digest, string(record.Raw))
		if err != nil {
			return err
		}
		var digest string
		var seq int
		if err = tx.QueryRowContext(ctx, `SELECT digest,seq FROM goodtalent_items WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, record.Kind, record.ID).Scan(&digest, &seq); err != nil {
			return err
		}
		if digest != record.Digest || seq != chunk.Seq {
			return gtFail(409, "IDEMPOTENCY_CONFLICT", "同一个来源编号在清单中出现了冲突")
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_chunks(batch_id,seq,digest,record_count) VALUES($1,$2,$3,$4)`, b.ID, chunk.Seq, chunk.Digest, len(records))
	return err
}

// gtCheckIDs 递归拒绝数字业务ID，避免BIGSERIAL经过浏览器损失精度；快照中的业务原文不参与身份认定。
func gtCheckIDs(p map[string]any) error {
	for _, key := range []string{"id", "tenantId", "userId", "customerId", "jobId", "candidateId", "fileId", "labelId", "recommendationId", "ownerId", "creatorId", "updaterId", "uploaderId", "operatorId", "createdBy", "updatedBy", "templateId", "entityId"} {
		if value, ok := p[key]; ok && value != nil {
			if _, ok = value.(string); !ok {
				return gtFail(422, "INVALID_REFERENCE", "业务编号和引用请使用字符串")
			}
		}
	}
	if history, ok := p["history"].([]any); ok {
		for _, row := range history {
			if record, ok := row.(map[string]any); ok {
				if err := gtCheckIDs(record); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
