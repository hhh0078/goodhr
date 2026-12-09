// 本文件按独立新增账本逆序撤回，任何后来编辑、业务引用或其他批次复用都会保护保留，不调用简历级联清除接口。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// rollbackStep 每次只清理一个已确认的新增项，业务删除和账本状态在同一事务提交。
func (s *GoodTalentService) rollbackStep(ctx context.Context, tx *sql.Tx, b gtBatch, items []gtItem) (bool, error) {
	var item *gtItem
	for i := len(items) - 1; i >= 0; i-- {
		if !gtContains([]string{"rolled_back", "restored", "preserved"}, items[i].State) {
			item = &items[i]
			break
		}
	}
	if item == nil {
		var preserved int
		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goodtalent_items WHERE batch_id=$1 AND state='preserved'`, b.ID).Scan(&preserved)
		if err != nil {
			return true, err
		}
		status := "rolled_back"
		if preserved > 0 {
			status = "rollback_conflict"
		}
		_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET status=$2,lease_until=NULL,updated_at=now() WHERE id=$1`, b.ID, status)
		if err == nil {
			err = tx.Commit()
		}
		return true, err
	}
	state, code, message := "rolled_back", "", ""
	var removePath string
	deleted := false
	if item.State == "overwritten" {
		restored, err := s.restoreCandidate(ctx, tx, b, *item)
		if err != nil {
			return true, err
		}
		if restored {
			state = "restored"
		} else {
			state, code, message = "preserved", "ROLLBACK_EDIT_CONFLICT", "覆盖后的简历已被编辑或再次使用，已保留，请人工核对"
		}
	}
	if item.Created && item.Table != "" {
		fingerprint, err := gtFingerprint(ctx, tx, b.Tenant, item.Table, item.Target, true)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return true, err
		}
		if err == nil {
			protected := fingerprint != item.Fingerprint
			var used bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_items WHERE batch_id<>$1 AND target_table=$2 AND target_id=$3 AND state IN ('created','reused','overwritten','preserved'))`, b.ID, item.Table, item.Target).Scan(&used); err != nil {
				return true, err
			}
			protected = protected || used
			if !protected {
				protected, err = s.hasReferences(ctx, tx, b, *item)
				if err != nil {
					return true, err
				}
			}
			if protected {
				state, code, message = "preserved", "ROLLBACK_REFERENCE_CONFLICT", "这条记录后来被编辑或引用，已保留，请人工核对"
			} else {
				if item.Table == "candidate_profiles" {
					// 唯一允许一起清理的内部来源行，是同事务创建且没有被后来编辑的本迁移来源。
					_, err = tx.ExecContext(ctx, `DELETE FROM candidate_profile_sources WHERE tenant_id=$1 AND candidate_id::text=$2 AND platform_id='goodtalent' AND platform_candidate_id=$3 AND source_type='goodtalent' AND source_url='' AND created_at=updated_at`, b.Tenant, item.Target, b.Instance+":"+b.SourceTenant+":"+item.ID)
					if err != nil {
						return true, err
					}
				}
				query := fmt.Sprintf(`DELETE FROM %s WHERE id::text=$1`, gtQuote(item.Table))
				if item.Table == "candidate_tag_links" {
					query = `DELETE FROM candidate_tag_links WHERE candidate_id::text||':'||tag_id::text=$1`
				}
				if _, err = tx.ExecContext(ctx, query, item.Target); err != nil {
					return true, err
				}
				deleted = true
				if _, err = tx.ExecContext(ctx, `UPDATE goodtalent_mappings SET active=false WHERE target_table=$1 AND target_id=$2 AND target_tenant=$3`, item.Table, item.Target, b.Tenant); err != nil {
					return true, err
				}
			}
		}
	}
	if item.Kind == "files" {
		var used bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_file_links WHERE batch_id=$1 AND file_source_id=$2 UNION ALL SELECT 1 FROM goodtalent_documents WHERE batch_id=$1 AND file_source_id=$2)`, b.ID, item.ID).Scan(&used)
		if err != nil {
			return true, err
		}
		if used {
			state, code, message = "preserved", "ROLLBACK_REFERENCE_CONFLICT", "附件仍有业务引用，已保留"
		} else {
			var digest string
			err = tx.QueryRowContext(ctx, `UPDATE goodtalent_files SET removed=true WHERE batch_id=$1 AND source_id=$2 RETURNING digest`, b.ID, item.ID).Scan(&digest)
			if err != nil {
				return true, err
			}
			var sameDigestInUse bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_files WHERE batch_id=$1 AND digest=$2 AND NOT removed)`, b.ID, digest).Scan(&sameDigestInUse); err != nil {
				return true, err
			}
			if !sameDigestInUse {
				removePath, err = s.filePath(b.ID, digest)
				if err != nil {
					return true, err
				}
			}
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE goodtalent_items SET state=$4,error_code=$5,error_message=$6,rollback_deleted=$7 WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, item.Kind, item.ID, state, code, message, deleted)
	if err != nil {
		return true, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET lease_until=now()+interval '2 minutes',updated_at=now() WHERE id=$1`, b.ID)
	if err == nil {
		err = tx.Commit()
	}
	if err == nil && removePath != "" {
		_ = os.Remove(removePath)
	}
	return false, err
}

// gtQuote 仅转义数据库目录和后端白名单中的标识符，从不接受来源记录作为表或列名。
func gtQuote(identifier string) string { return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"` }

// hasReferences 同时检查真实外键和业务作用域引用；先锁父行使后续外键插入不能绕过检查。
func (s *GoodTalentService) hasReferences(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) (bool, error) {
	if item.Table == "candidate_tag_links" {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT ns.nspname,c.relname,a.attname FROM pg_constraint fk JOIN pg_class c ON c.oid=fk.conrelid JOIN pg_namespace ns ON ns.oid=c.relnamespace JOIN LATERAL unnest(fk.conkey,fk.confkey) keys(child,parent) ON true JOIN pg_attribute a ON a.attrelid=fk.conrelid AND a.attnum=keys.child JOIN pg_attribute pa ON pa.attrelid=fk.confrelid AND pa.attnum=keys.parent WHERE fk.contype='f' AND fk.confrelid=to_regclass($1) AND pa.attname='id'`, item.Table)
	if err != nil {
		return true, err
	}
	type reference struct{ schema, table, column string }
	refs := []reference{}
	for rows.Next() {
		var ref reference
		if err = rows.Scan(&ref.schema, &ref.table, &ref.column); err != nil {
			break
		}
		refs = append(refs, ref)
	}
	if rowErr := rows.Err(); err == nil {
		err = rowErr
	}
	rows.Close()
	if err != nil {
		return true, err
	}
	for _, ref := range refs {
		query := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s.%s WHERE %s::text=$1`, gtQuote(ref.schema), gtQuote(ref.table), gtQuote(ref.column))
		args := []any{item.Target}
		if item.Table == "candidate_profiles" && ref.table == "candidate_profile_sources" {
			query += ` AND NOT(platform_id='goodtalent' AND platform_candidate_id=$2 AND source_type='goodtalent' AND source_url='' AND created_at=updated_at)`
			args = append(args, b.Instance+":"+b.SourceTenant+":"+item.ID)
		}
		query += ")"
		var used bool
		if err = tx.QueryRowContext(ctx, query, args...).Scan(&used); err != nil {
			return true, err
		}
		if used {
			return true, nil
		}
	}
	kind := ""
	for _, k := range []string{"customers", "projects", "jobs", "candidates", "recommendations"} {
		if gtTable(k) == item.Table {
			kind = k
			break
		}
	}
	if kind != "" {
		var used bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_file_links WHERE tenant_id=$1 AND entity_type=$2 AND entity_id=$3 UNION ALL SELECT 1 FROM goodtalent_business_notes WHERE tenant_id=$1 AND entity_type=$2 AND entity_id=$3)`, b.Tenant, kind, item.Target).Scan(&used)
		if err != nil || used {
			return used, err
		}
	}
	return false, nil
}
