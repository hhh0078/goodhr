// 本文件用本机真实PostgreSQL验证手机号策略、旧端兼容、精确覆盖恢复及人工编辑保护，不连接生产数据库。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// gtPolicySeed 创建同团队已有简历、备注、推荐和原附件来源，返回主体编号及不含业务关系的原字段快照。
func gtPolicySeed(t *testing.T, s *GoodTalentService, email, phone string) (string, string) {
	t.Helper()
	var id, before string
	err := s.db.QueryRow(`INSERT INTO candidate_profiles(tenant_id,created_by_user_id,source_platform_id,source_platform_candidate_id,candidate_name,phone,normalized_phone,personal_description,library_fields,manual_fields) SELECT tenant_id,id,'manual',gen_random_uuid()::text,'原始合成简历',$2,$2,'原描述','{"avatar_data_url":"/synthetic/original.png","original_attachment":"/synthetic/original.pdf","gender":"原值"}','["candidate_name"]' FROM users WHERE email=$1 RETURNING id::text`, email, phone).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO candidate_notes(tenant_id,candidate_id,content,author_email,author_name) SELECT tenant_id,$2,'原备注',email,'原作者' FROM users WHERE email=$1`, email, id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO candidate_recommendations(tenant_id,candidate_id,position_key,position_name,stage) SELECT tenant_id,$2,'original-position','原岗位','interview' FROM users WHERE email=$1`, email, id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO candidate_profile_sources(tenant_id,candidate_id,platform_id,platform_candidate_id,source_type,source_url) SELECT tenant_id,$2::uuid,'manual',$2::text,'attachment','/synthetic/original.pdf' FROM users WHERE email=$1`, email, id); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT (to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	return id, before
}

// gtPolicyAssertOriginal 验证既有备注、推荐、附件来源和自定义附件字段仍保持原值。
func gtPolicyAssertOriginal(t *testing.T, s *GoodTalentService, id string) {
	t.Helper()
	var n int
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM candidate_notes WHERE candidate_id=$1 AND content='原备注')+(SELECT count(*) FROM candidate_recommendations WHERE candidate_id=$1 AND position_key='original-position' AND stage='interview')+(SELECT count(*) FROM candidate_profile_sources WHERE candidate_id=$1 AND source_url='/synthetic/original.pdf')+(SELECT count(*) FROM candidate_profiles WHERE id=$1 AND library_fields->>'original_attachment'='/synthetic/original.pdf' AND library_fields->>'avatar_data_url'='/synthetic/original.png')`, id).Scan(&n)
	if err != nil || n != 4 {
		t.Fatalf("原备注、推荐或附件被更改: %d %v", n, err)
	}
}

// TestGoodTalentPhonePolicyPostgres 验证覆盖、跳过及旧端人工确认，覆盖恢复不物理删除原简历。
func TestGoodTalentPhonePolicyPostgres(t *testing.T) {
	for _, policy := range []string{"overwrite", "skip", "manual"} {
		t.Run(policy, func(t *testing.T) {
			s, email := gtTestService(t)
			target, before := gtPolicySeed(t, s, email, "+86 13219132171")
			batch := gtTestBatch(t, s, email, func(p *gtPrepare, _ *[]byte) { p.PhonePolicy = policy })
			status, _ := s.status(context.Background(), batch)
			if status["candidate_phone_conflict_policy"] != policy {
				t.Fatal("策略没有回显")
			}
			if policy == "manual" {
				if status["status"] != "needs_resolution" {
					t.Fatal("旧发送端必须人工确认")
				}
				return
			}
			code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
			if code != 200 {
				t.Fatal(res)
			}
			status = gtTestRun(t, s, batch)
			if status["status"] != "completed" {
				t.Fatal(status)
			}
			var mapped, name string
			if err := s.db.QueryRow(`SELECT target_id FROM goodtalent_items WHERE batch_id=$1 AND entity_type='candidates' AND source_id='11'`, batch).Scan(&mapped); err != nil || mapped != target {
				t.Fatal("未关联既有简历", err)
			}
			_ = s.db.QueryRow(`SELECT candidate_name FROM candidate_profiles WHERE id=$1`, target).Scan(&name)
			if (policy == "overwrite") == (name == "原始合成简历") {
				t.Fatalf("策略未生效 %s %s", policy, name)
			}
			counts := status["counts"].(map[string]any)["candidates"].(map[string]any)
			if (policy == "overwrite" && (counts["overwritten"] != float64(1) || counts["reused"] != float64(0))) || (policy == "skip" && (counts["overwritten"] != float64(0) || counts["reused"] != float64(1))) {
				t.Fatal(counts)
			}
			if status["last_committed_seq"] != float64(1) {
				t.Fatal("覆盖未计入已提交回执")
			}
			gtPolicyAssertOriginal(t, s, target)
			if policy == "overwrite" {
				if _, err := s.db.Exec(`UPDATE goodtalent_items SET state='rolled_back' WHERE batch_id=$1 AND entity_type='candidates' AND source_id='11'`, batch); err == nil {
					t.Fatal("旧程序不能丢弃尚未恢复的覆盖版本")
				}
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/rollback", []byte("{}"), false)
			status = gtTestRun(t, s, batch)
			if status["status"] != "rolled_back" {
				t.Fatal(status)
			}
			restored := status["rollback"].(map[string]any)["restored"]
			if (policy == "overwrite" && restored != float64(1)) || (policy == "skip" && restored != float64(0)) {
				t.Fatal("恢复计数不正确", status)
			}
			var after string
			if err := s.db.QueryRow(`SELECT (to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, target).Scan(&after); err != nil || after != before {
				t.Fatal("没有完整恢复原字段", err)
			}
			gtPolicyAssertOriginal(t, s, target)
		})
	}
}

// TestGoodTalentPhonePolicyEditAndFailure 验证部分写入失败也可恢复，人工后续编辑则保留并报告冲突。
func TestGoodTalentPhonePolicyEditAndFailure(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprint(edited), func(t *testing.T) {
			s, email := gtTestService(t)
			target, before := gtPolicySeed(t, s, email, "13219132171")
			batch := gtTestBatch(t, s, email, func(p *gtPrepare, _ *[]byte) { p.PhonePolicy = "overwrite" })
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
			found := false
			for i := 0; i < 60; i++ {
				if _, err := s.step(context.Background(), batch); err != nil {
					t.Fatal(err)
				}
				var state string
				_ = s.db.QueryRow(`SELECT state FROM goodtalent_items WHERE batch_id=$1 AND entity_type='candidates' AND source_id='11'`, batch).Scan(&state)
				if state == "overwritten" {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("未实际执行覆盖")
			}
			s.failAfter = 1
			status := gtTestRun(t, s, batch)
			if status["status"] != "partial_failed" {
				t.Fatal("未出现真实部分失败", status)
			}
			if edited {
				if _, err := s.db.Exec(`UPDATE candidate_profiles SET candidate_name='人工后续编辑',row_version=row_version+1 WHERE id=$1`, target); err != nil {
					t.Fatal(err)
				}
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/rollback", []byte("{}"), false)
			status = gtTestRun(t, s, batch)
			var name, after string
			_ = s.db.QueryRow(`SELECT candidate_name,(to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, target).Scan(&name, &after)
			rollback := status["rollback"].(map[string]any)
			if edited {
				if name != "人工后续编辑" || status["status"] != "rollback_conflict" || rollback["restored"] != float64(0) || rollback["preserved_conflicts"].(float64) < 1 {
					t.Fatal(status)
				}
			} else if after != before || rollback["restored"] != float64(1) {
				t.Fatal("失败撤回未恢复原字段", status)
			}
			gtPolicyAssertOriginal(t, s, target)
		})
	}
}

// gtPolicyRewire 修改合成载荷并同步每层原始字节摘要，不重编码后验证旧摘要。
func gtPolicyRewire(t *testing.T, p *gtPrepare, raw *[]byte, change func([]gtRecord)) {
	t.Helper()
	var chunk struct {
		Records []gtRecord `json:"records"`
	}
	if err := json.Unmarshal(*raw, &chunk); err != nil {
		t.Fatal(err)
	}
	change(chunk.Records)
	for i := range chunk.Records {
		chunk.Records[i].Digest = gtSHA(chunk.Records[i].Raw)
	}
	records, err := json.Marshal(chunk.Records)
	if err != nil {
		t.Fatal(err)
	}
	digest := gtSHA(records)
	*raw = []byte(fmt.Sprintf(`{"chunk_seq":1,"chunk_sha256":%q,"records":%s}`, digest, records))
	manifest := pManifest(t, *p)
	manifest.Chunks[0].Digest = digest
	p.Manifest, _ = json.Marshal(manifest)
	p.Digest = gtSHA(p.Manifest)
}

// TestGoodTalentPhonePolicyAmbiguousAndChanged 验证源重复、目标重复、空号及预检后发生变化时不自动覆盖。
func TestGoodTalentPhonePolicyAmbiguousAndChanged(t *testing.T) {
	for _, kind := range []string{"source_duplicate", "target_duplicate", "target_changed", "target_inserted", "cross_team"} {
		t.Run(kind, func(t *testing.T) {
			s, email := gtTestService(t)
			targetEmail := email
			if kind == "cross_team" {
				_, targetEmail = gtTestService(t)
			}
			target, before := gtPolicySeed(t, s, targetEmail, "13219132171")
			if kind == "target_duplicate" {
				gtPolicySeed(t, s, email, "+86 13219132171")
			}
			batch := gtTestBatch(t, s, email, func(p *gtPrepare, raw *[]byte) {
				p.PhonePolicy = "overwrite"
				if kind == "source_duplicate" {
					gtPolicyRewire(t, p, raw, func(records []gtRecord) {
						for i := range records {
							if records[i].Kind == "candidates" && records[i].ID == "12" {
								payload, _ := gtPayload(records[i].Raw)
								payload["phone"] = "+86 13219132171"
								records[i].Raw, _ = json.Marshal(payload)
							}
						}
					})
				}
			})
			status, _ := s.status(context.Background(), batch)
			if kind == "source_duplicate" || kind == "target_duplicate" {
				if status["status"] != "needs_resolution" {
					t.Fatal("歧义必须暂停")
				}
				return
			}
			if kind == "target_changed" {
				_, _ = s.db.Exec(`UPDATE candidate_profiles SET phone='13900000001',normalized_phone='13900000001' WHERE id=$1`, target)
			}
			if kind == "target_inserted" {
				gtPolicySeed(t, s, email, "13219132171")
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
			status = gtTestRun(t, s, batch)
			if kind == "cross_team" {
				if status["status"] != "completed" {
					t.Fatal(status)
				}
			} else if status["status"] != "partial_failed" {
				t.Fatal("变更应阻止覆盖", status)
			}
			var name, after string
			_ = s.db.QueryRow(`SELECT candidate_name,(to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, target).Scan(&name, &after)
			if name != "原始合成简历" || (kind == "cross_team" && before != after) {
				t.Fatal("覆盖了错误目标")
			}
		})
	}
}

// TestGoodTalentPhonePolicyPrepareCompatibility 验证旧端省略字段人工确认，新批策略不可被同快照重试偷偷改变。
func TestGoodTalentPhonePolicyPrepareCompatibility(t *testing.T) {
	s, email := gtTestService(t)
	batch := gtTestBatch(t, s, email)
	raw, _ := os.ReadFile("testdata/goodtalent/prepare.wire.json")
	var p gtPrepare
	_ = json.Unmarshal(raw, &p)
	p.Email = email
	_ = s.db.QueryRow(`SELECT snapshot_id FROM goodtalent_batches WHERE id=$1`, batch).Scan(&p.Snapshot)
	for _, policy := range []string{"", "manual", "overwrite", "skip", "invalid"} {
		p.PhonePolicy = policy
		raw, _ = json.Marshal(p)
		code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches", raw, false)
		expected := 200
		if policy == "overwrite" || policy == "skip" {
			expected = 409
		}
		if policy == "invalid" {
			expected = 400
		}
		if code != expected {
			t.Fatalf("策略%s %d %v", policy, code, res)
		}
	}
}

// TestGoodTalentConflictPhoneKeys 验证与源端一致的全加号、Unicode空白、前缀86、国际长号码和前导零规则。
func TestGoodTalentConflictPhoneKeys(t *testing.T) {
	for raw, want := range map[string]string{"+86 13219132171": "13219132171", "86\u300013219132171": "13219132171", "+44 7700900123": "447700900123", "0044 7700900123": "00447700900123", "00123": "00123", "+123456789012345678901": "123456789012345678901", "13+2 19132171": "13219132171", "86": "", "": "", "13****2171": "", "abc123": ""} {
		if got := gtConflictPhone(raw); got != want {
			t.Fatalf("%q => %q want %q", raw, got, want)
		}
	}
}

// TestGoodTalentPhonePolicyPreviousMapping 验证覆盖可恢复旧来源映射，旧批次原有引用不应被误判为后来使用。
func TestGoodTalentPhonePolicyPreviousMapping(t *testing.T) {
	s, email := gtTestService(t)
	target, before := gtPolicySeed(t, s, email, "13219132171")
	batch := gtTestBatch(t, s, email, func(p *gtPrepare, _ *[]byte) { p.PhonePolicy = "overwrite" })
	var prior string
	err := s.db.QueryRow(`INSERT INTO goodtalent_batches(integration_id,source_instance,source_tenant,source_actor,target_tenant,target_user,target_email,snapshot_id,snapshot_hash,manifest,source_admin,status,approved_by) SELECT integration_id,source_instance,source_tenant,source_actor,target_tenant,target_user,target_email,snapshot_id||'-prior',snapshot_hash,manifest,source_admin,'completed',approved_by FROM goodtalent_batches WHERE id=$1 RETURNING id::text`, batch).Scan(&prior)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO goodtalent_mappings(integration_id,source_instance,source_tenant,target_tenant,entity_type,source_id,target_table,target_id,digest,created_batch) SELECT integration_id,source_instance,source_tenant,target_tenant,'candidates','11','candidate_profiles',$2,'prior-source-digest',$3 FROM goodtalent_batches WHERE id=$1`, batch, target, prior)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO goodtalent_items(batch_id,entity_type,source_id,seq,source_revision,digest,payload,state,target_table,target_id,committed_at) VALUES($1,'candidates','11',1,'prior','prior-source-digest','{}','reused','candidate_profiles',$2,clock_timestamp()-interval '1 day')`, prior, target)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
	status := gtTestRun(t, s, batch)
	if status["status"] != "completed" {
		t.Fatal(status)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/rollback", []byte("{}"), false)
	status = gtTestRun(t, s, batch)
	if status["status"] != "rolled_back" || status["rollback"].(map[string]any)["restored"] != float64(1) {
		t.Fatal(status)
	}
	var digest, createdBatch, after string
	err = s.db.QueryRow(`SELECT digest,created_batch::text FROM goodtalent_mappings WHERE target_id=$1 AND entity_type='candidates' AND source_id='11'`, target).Scan(&digest, &createdBatch)
	if err != nil || digest != "prior-source-digest" || createdBatch != prior {
		t.Fatal("旧来源映射未恢复", err)
	}
	_ = s.db.QueryRow(`SELECT (to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, target).Scan(&after)
	if after != before {
		t.Fatal("原字段未恢复")
	}
}

// TestGoodTalentPhonePolicyDeletionSeal 验证覆盖和跳过同样尊重删除封印，不把删除前的旧来源写进新档案。
func TestGoodTalentPhonePolicyDeletionSeal(t *testing.T) {
	for _, policy := range []string{"overwrite", "skip"} {
		t.Run(policy, func(t *testing.T) {
			s, email := gtTestService(t)
			target, before := gtPolicySeed(t, s, email, "13219132171")
			batch := gtTestBatch(t, s, email, func(p *gtPrepare, _ *[]byte) { p.PhonePolicy = policy })
			var tenant string
			_ = s.db.QueryRow(`SELECT target_tenant::text FROM goodtalent_batches WHERE id=$1`, batch).Scan(&tenant)
			if _, err := s.db.Exec(`INSERT INTO candidate_deletion_keys(tenant_id,kind,identity_hash) VALUES($1,'phone',$2)`, tenant, purgeDigest(tenant, "13219132171")); err != nil {
				t.Fatal(err)
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
			status := gtTestRun(t, s, batch)
			if status["status"] != "partial_failed" {
				t.Fatal("删除封印未生效", status)
			}
			var after string
			_ = s.db.QueryRow(`SELECT (to_jsonb(cp)-'updated_at'-'row_version')::text FROM candidate_profiles cp WHERE id=$1`, target).Scan(&after)
			if before != after {
				t.Fatal("旧资料覆盖了已保护的档案")
			}
		})
	}
}
