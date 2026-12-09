// 本文件用数据库租约和逐项事务执行迁移；进程重启复用持久账本，撤回请求先封住后续写入。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

// Start 在HTTP服务启动后处理已授权批次，取消上下文立即停止领取工作。
func (s *GoodTalentService) Start(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	s.once.Do(func() {
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					s.work(ctx)
				}
			}
		}()
	})
}

// work 使用行锁和租约领取一个批次；实际业务写入仍在每个事务重查状态与权限。
func (s *GoodTalentService) work(ctx context.Context) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM goodtalent_batches WHERE (status='rolling_back' OR (integration_id=$1 AND source_instance=$2 AND status='importing')) AND (lease_until IS NULL OR lease_until<now()) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`, s.keyID, s.instance).Scan(&id)
	if err != nil {
		return
	}
	_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET lease_until=now()+interval '2 minutes' WHERE id=$1`, id)
	if err != nil {
		return
	}
	if err = tx.Commit(); err != nil {
		return
	}
	for ctx.Err() == nil {
		done, err := s.step(ctx, id)
		if err != nil || done {
			return
		}
	}
}

// gtSortItems 保持父实体先写、历史按原序写；撤回按相反依赖顺序执行。
func gtSortItems(items []gtItem) {
	ranks := map[string]int{}
	for i, k := range gtOrder {
		ranks[k] = i
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ranks[a.Kind] != ranks[b.Kind] {
			return ranks[a.Kind] < ranks[b.Kind]
		}
		if a.Kind == "customers" && (a.CustomerPlan.Action == "merge_customer") != (b.CustomerPlan.Action == "merge_customer") {
			return a.CustomerPlan.Action != "merge_customer"
		}
		if a.Kind == "recommendation_events" {
			ar, br := gtText(a.Payload, "recommendationId"), gtText(b.Payload, "recommendationId")
			if ar != br {
				return ar < br
			}
			return gtNumber(a.Payload, "index") < gtNumber(b.Payload, "index")
		}
		return a.ID < b.ID
	})
}

// step 在同一事务新增业务行和来源映射，失败只标记本来源项，不把未提交内容计入进度。
func (s *GoodTalentService) step(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return true, err
	}
	defer tx.Rollback()
	b, err := s.loadBatch(ctx, tx, id, true)
	if err != nil {
		return true, err
	}
	if b.Status != "importing" && b.Status != "rolling_back" {
		return true, nil
	}
	if err = s.approved(ctx, tx, b); err != nil {
		return true, s.stop(ctx, tx, b, nil, err)
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "goodtalent:"+b.Tenant); err != nil {
		return true, err
	}
	items, err := gtLoadItems(ctx, tx, b.ID)
	if err != nil {
		return true, err
	}
	gtSortItems(items)
	if b.Status == "rolling_back" {
		return s.rollbackStep(ctx, tx, b, items)
	}
	var item *gtItem
	created := 0
	for i := range items {
		if items[i].State == "created" {
			created++
		}
		if item == nil && (items[i].State == "validated" || items[i].State == "failed") {
			item = &items[i]
		}
	}
	if item == nil {
		_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET status='completed',lease_until=NULL,updated_at=now() WHERE id=$1`, b.ID)
		if err == nil {
			err = tx.Commit()
		}
		return true, err
	}
	if s.failAfter > 0 && created >= s.failAfter {
		return true, s.stop(ctx, tx, b, item, gtFail(500, "TEST_INTERRUPTED", "隔离测试主动中断"))
	}
	// 保存点保证单条SQL失败后仍可写入失败回执，业务和账本不会出现半条记录。
	if _, err = tx.ExecContext(ctx, "SAVEPOINT goodtalent_item"); err != nil {
		return true, err
	}
	if err = s.apply(ctx, tx, b, item); err != nil {
		if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT goodtalent_item"); rollbackErr != nil {
			return true, rollbackErr
		}
		return true, s.stop(ctx, tx, b, item, err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE goodtalent_batches SET lease_until=now()+interval '2 minutes',updated_at=now() WHERE id=$1`, b.ID)
	if err == nil {
		err = tx.Commit()
	}
	return false, err
}

// stop 只记录稳定错误码和来源ID，数据库内部错误不连同简历或SQL参数返回。
func (s *GoodTalentService) stop(ctx context.Context, tx *sql.Tx, b gtBatch, item *gtItem, cause error) error {
	issue := &gtError{Code: "IMPORT_WRITE_FAILED", Message: "有一条资料没写成功，可重试或撤回本批新增", Status: 500}
	var known *gtError
	if errors.As(cause, &known) {
		issue = known
	}
	state, status := "failed", "partial_failed"
	if item != nil && item.Kind == "customers" && issue.Code == "DUPLICATE_CONFLICT" {
		state, status = "conflict", "needs_resolution"
	}
	if item != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE goodtalent_items SET state=$6,error_code=$4,error_message=$5 WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, item.Kind, item.ID, issue.Code, issue.Message, state); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE goodtalent_batches SET status=$4,lease_until=NULL,error_code=$2,error_message=$3,updated_at=now() WHERE id=$1`, b.ID, issue.Code, issue.Message, status)
	if err == nil {
		err = tx.Commit()
	}
	return err
}

// apply 先核对跨批次来源映射，再新增真实业务，复用不会覆盖既有行的阶段或作者。
func (s *GoodTalentService) apply(ctx context.Context, tx *sql.Tx, b gtBatch, item *gtItem) error {
	if item.Kind == "candidates" && b.PhonePolicy != "manual" {
		if err := gtCandidateImportAllowed(ctx, tx, b, *item); err != nil {
			return err
		}
		if phone := gtConflictPhone(gtText(item.Payload, "phone")); phone != "" {
			// 人工入口对国际号码保留加号，按固定顺序同时锁两种键，沿用既有手机号互斥约定。
			for _, key := range []string{"+" + phone, phone} {
				if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, b.Tenant+":phone:"+key); err != nil {
					return err
				}
			}
		}
	}
	table := gtTable(item.Kind)
	target := ""
	if item.Kind == "customers" && item.CustomerPlan.Action == "merge_customer" {
		var err error
		target, err = gtMapped(ctx, tx, b, "customers", item.CustomerPlan.Source)
		if err != nil {
			return gtFail(409, "CUSTOMER_PLAN_CHANGED", "本批新建客户尚未成功写入，请先核对")
		}
	}
	created := false
	overwrite := false
	if table != "" {
		var priorTable, priorID, digest string
		err := tx.QueryRowContext(ctx, `SELECT target_table,target_id,digest FROM goodtalent_mappings WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND target_tenant=$4 AND entity_type=$5 AND source_id=$6 AND active FOR UPDATE`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, item.Kind, item.ID).Scan(&priorTable, &priorID, &digest)
		if err == nil {
			table = priorTable
			if digest != item.Digest && item.Resolution != priorID && item.PhoneTarget != priorID {
				return gtFail(409, "DUPLICATE_CONFLICT", "来源内容已有变化，请重新核对复用决定")
			}
			target = priorID
			overwrite = digest != item.Digest && item.PhoneTarget == target && b.PhonePolicy == "overwrite"
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if target == "" && item.PhoneTarget != "" {
			target = item.PhoneTarget
			overwrite = b.PhonePolicy == "overwrite"
		}
		if target == "" && item.Resolution != "" && item.Resolution != "!separate" {
			target = item.Resolution
		}
		if target != "" {
			if _, err = gtFingerprint(ctx, tx, b.Tenant, table, target, true); err != nil {
				return gtFail(409, "SOURCE_TARGET_CHANGED", "已确认的目标记录发生变化，请重新核对")
			}
		}
	}
	if item.PhoneTarget != "" {
		unique, err := s.uniquePhoneTarget(ctx, tx, b, *item)
		if err != nil {
			return err
		}
		if unique != target {
			return gtFail(409, "DUPLICATE_CONFLICT", "手机号匹配已变化，请重新校验后继续")
		}
	}
	if overwrite {
		if err := s.overwriteCandidate(ctx, tx, b, *item, target); err != nil {
			return err
		}
	}
	if target == "" {
		targets, err := s.duplicates(ctx, tx, b, *item)
		if err != nil {
			return err
		}
		if len(targets) > 0 && item.Resolution != "!separate" {
			return gtFail(409, "DUPLICATE_CONFLICT", "接收期间出现相同业务记录，请重新预检")
		}
		table, target, created, err = s.insert(ctx, tx, b, *item)
		if err != nil {
			if item.Kind == "customers" && errors.Is(headhunterPGError(err), ErrHeadhunterDuplicate) {
				return gtFail(409, "DUPLICATE_CONFLICT", "客户名称或编码刚被使用，请重新校验并调整")
			}
			return err
		}
	}
	fingerprint := ""
	var err error
	if table != "" {
		fingerprint, err = gtFingerprint(ctx, tx, b.Tenant, table, target, true)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_mappings(integration_id,source_instance,source_tenant,target_tenant,entity_type,source_id,target_table,target_id,digest,created_batch) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(integration_id,source_instance,source_tenant,target_tenant,entity_type,source_id) DO UPDATE SET target_table=EXCLUDED.target_table,target_id=EXCLUDED.target_id,digest=EXCLUDED.digest,active=true,created_batch=CASE WHEN goodtalent_mappings.active THEN goodtalent_mappings.created_batch ELSE EXCLUDED.created_batch END`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, item.Kind, item.ID, table, target, item.Digest, b.ID)
		if err != nil {
			return err
		}
	}
	state := "reused"
	if created {
		state = "created"
	}
	if overwrite {
		state = "overwritten"
	}
	_, err = tx.ExecContext(ctx, `UPDATE goodtalent_items SET state=$4,target_table=$5,target_id=$6,created_here=$7,target_fingerprint=$8,error_code='',error_message='',committed_at=clock_timestamp() WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, item.Kind, item.ID, state, table, target, created, fingerprint)
	return err
}
