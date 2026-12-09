// 本文件从持久账本生成权威进度、错误和恢复回执，上传成功不代表业务导入完成。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

// replyStatus 在事务结束后读取已提交进度，绝不返回尚未提交的成功回执。
func (s *GoodTalentService) replyStatus(w http.ResponseWriter, r *http.Request, id string) {
	data, err := s.status(r.Context(), id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	gtReply(w, 200, data)
}

// status 按实体和附件分别计数，保留部分失败与撤回冲突，不把失败展示成零或全部成功。
func (s *GoodTalentService) status(ctx context.Context, id string) (map[string]any, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	b, err := s.loadBatch(ctx, tx, id, false)
	if err != nil {
		return nil, err
	}
	counts := map[string]map[string]int64{}
	for kind, expected := range b.Manifest.Counts {
		counts[kind] = map[string]int64{"expected": int64(expected), "received": 0, "validated": 0, "created": 0, "reused": 0, "overwritten": 0, "conflict": 0, "failed": 0}
	}
	rows, err := tx.QueryContext(ctx, `SELECT entity_type,count(*),count(*) FILTER(WHERE state NOT IN ('staged','conflict','failed')),count(*) FILTER(WHERE state='created'),count(*) FILTER(WHERE state='reused'),count(*) FILTER(WHERE state='overwritten'),count(*) FILTER(WHERE state IN ('conflict','preserved')),count(*) FILTER(WHERE state='failed') FROM goodtalent_items WHERE batch_id=$1 GROUP BY entity_type`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind string
		var received, validated, created, reused, overwritten, conflicts, failed int64
		if err = rows.Scan(&kind, &received, &validated, &created, &reused, &overwritten, &conflicts, &failed); err != nil {
			rows.Close()
			return nil, err
		}
		if counts[kind] == nil {
			counts[kind] = map[string]int64{}
		}
		for key, value := range map[string]int64{"received": received, "validated": validated, "created": created, "reused": reused, "overwritten": overwritten, "conflict": conflicts, "failed": failed} {
			counts[kind][key] = value
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	receipts := []map[string]any{}
	lastAccepted, lastCommitted := 0, 0
	rows, err = tx.QueryContext(ctx, `SELECT c.seq,c.digest,c.record_count,NOT EXISTS(SELECT 1 FROM goodtalent_items i WHERE i.batch_id=c.batch_id AND i.seq=c.seq AND i.state NOT IN ('created','reused','overwritten')) FROM goodtalent_chunks c WHERE c.batch_id=$1 ORDER BY c.seq`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var seq, count int
		var digest string
		var committed bool
		if err = rows.Scan(&seq, &digest, &count, &committed); err != nil {
			rows.Close()
			return nil, err
		}
		receipts = append(receipts, map[string]any{"chunk_seq": seq, "chunk_sha256": digest, "record_count": count, "committed": committed})
		if seq == lastAccepted+1 {
			lastAccepted = seq
		}
		if committed && seq == lastCommitted+1 {
			lastCommitted = seq
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	conflicts := []map[string]any{}
	var errorCount int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM goodtalent_items WHERE batch_id=$1 AND error_code<>''`, id).Scan(&errorCount); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT entity_type,source_id,error_code,error_message,conflict_targets FROM goodtalent_items WHERE batch_id=$1 AND error_code<>'' ORDER BY entity_type,source_id LIMIT 200`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, source, code, message string
		var raw []byte
		if err = rows.Scan(&kind, &source, &code, &message, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var targets []string
		_ = json.Unmarshal(raw, &targets)
		if targets == nil {
			targets = []string{}
		}
		conflicts = append(conflicts, map[string]any{"entity_type": kind, "source_id": source, "code": code, "message": message, "target_ids": targets})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = customerConflictDetails(ctx, tx, id, conflicts); err != nil {
		return nil, err
	}
	var fileCount, verified, bytes int64
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE verified),count(*) FILTER(WHERE verified),coalesce(sum(size_bytes) FILTER(WHERE verified),0) FROM goodtalent_files WHERE batch_id=$1`, id).Scan(&fileCount, &verified, &bytes); err != nil {
		return nil, err
	}
	var deleted, preserved, discarded, restored int64
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE rollback_deleted),count(*) FILTER(WHERE state='preserved'),count(*) FILTER(WHERE state='rolled_back' AND NOT rollback_deleted),count(*) FILTER(WHERE state='restored') FROM goodtalent_items WHERE batch_id=$1`, id).Scan(&deleted, &preserved, &discarded, &restored); err != nil {
		return nil, err
	}
	var approve any
	if b.Status == "awaiting_approval" {
		approve = s.publicURL + "/admin/migrations/goodtalent/" + b.ID
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"batch_id": b.ID, "candidate_phone_conflict_policy": b.PhonePolicy, "status": b.Status, "target_email": b.Email, "target_tenant_id": b.Tenant, "snapshot_id": b.Snapshot, "approve_url": approve, "counts": counts, "files": map[string]any{"expected": len(b.Manifest.Files), "received": fileCount, "verified": verified, "bytes_expected": b.Manifest.Bytes, "bytes_received": bytes, "bytes_verified": bytes}, "receipts": receipts, "last_accepted_seq": lastAccepted, "last_committed_seq": lastCommitted, "conflicts": conflicts, "error_count": errorCount, "error_code": b.ErrorCode, "message": b.ErrorMessage, "rollback": map[string]int64{"deleted": deleted, "restored": restored, "discarded_records": discarded, "preserved_conflicts": preserved}, "limits": map[string]any{"max_records_per_chunk": 50, "max_chunk_bytes": gtJSONLimit, "max_file_bytes": s.maxFile}}, nil
}

// loadItems 只读取指定批次，并保留来源字段快照及逐项提交证据。
func gtLoadItems(ctx context.Context, tx *sql.Tx, id string) ([]gtItem, error) {
	rows, err := tx.QueryContext(ctx, `SELECT entity_type,source_id,seq,source_revision,digest,payload,state,target_table,target_id,created_here,target_fingerprint,resolution_id,error_code,error_message,phone_target_id,customer_plan FROM goodtalent_items WHERE batch_id=$1 ORDER BY entity_type,source_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []gtItem{}
	for rows.Next() {
		item := gtItem{}
		var seq int
		var plan []byte
		if err = rows.Scan(&item.Kind, &item.ID, &seq, &item.Revision, &item.Digest, &item.Raw, &item.State, &item.Table, &item.Target, &item.Created, &item.Fingerprint, &item.Resolution, &item.ErrorCode, &item.ErrorMessage, &item.PhoneTarget, &plan); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(plan, &item.CustomerPlan); err != nil {
			return nil, err
		}
		if item.Payload, err = gtPayload(item.Raw); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
