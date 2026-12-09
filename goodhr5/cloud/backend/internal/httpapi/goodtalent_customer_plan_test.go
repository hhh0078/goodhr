// 本文件用真实隔离PostgreSQL验证原批次客户冲突新建、合并、唯一约束和精确撤回，全部使用合成记录。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// gtCustomerPlanBatch 构造原快照内同名客户且保留岗位推荐引用，等待用户选择，不提前写入业务。
func gtCustomerPlanBatch(t *testing.T, s *GoodTalentService, email string) string {
	t.Helper()
	return gtTestBatch(t, s, email, func(p *gtPrepare, raw *[]byte) {
		gtPolicyRewire(t, p, raw, func(records []gtRecord) {
			for i := range records {
				if records[i].Kind == "customers" {
					payload, err := gtPayload(records[i].Raw)
					if err != nil {
						t.Fatal(err)
					}
					payload["name"] = "原快照同名合成客户"
					payload["scale"] = "来源规模" + records[i].ID
					records[i].Raw, _ = json.Marshal(payload)
				}
			}
		})
	})
}

// gtCustomerPlanPost 通过真实签名路由提交选择，返回完整回执便于验证旧批恢复。
func gtCustomerPlanPost(t *testing.T, s *GoodTalentService, batch string, choices any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"resolutions": choices})
	if err != nil {
		t.Fatal(err)
	}
	return gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/resolutions", raw, false)
}

// TestGoodTalentCustomerPlanPostgres 验证原批次无需重新上传、先计划后新建、合并根排序及岗位推荐保留。
func TestGoodTalentCustomerPlanPostgres(t *testing.T) {
	for _, merge := range []bool{false, true} {
		t.Run(fmt.Sprint(merge), func(t *testing.T) {
			s, email := gtTestService(t)
			batch := gtCustomerPlanBatch(t, s, email)
			status, _ := s.status(context.Background(), batch)
			if status["status"] != "needs_resolution" {
				t.Fatal(status)
			}
			conflicts := status["conflicts"].([]map[string]any)
			if len(conflicts) != 2 || conflicts[0]["customer_name"] != "原快照同名合成客户" || len(conflicts[0]["related_customer_source_ids"].([]string)) != 1 {
				t.Fatal("客户选择字段不全", conflicts)
			}
			var tenant, snapshot string
			if err := s.db.QueryRow(`SELECT target_tenant::text,snapshot_hash FROM goodtalent_batches WHERE id=$1`, batch).Scan(&tenant, &snapshot); err != nil {
				t.Fatal(err)
			}
			choices := []map[string]any{{"entity_type": "customers", "source_id": "22", "resolution": "create_customer", "customer_name": "新建合成客户乙", "customer_code": ""}, {"entity_type": "customers", "source_id": "21", "resolution": "create_customer", "customer_name": "新建合成客户甲", "customer_code": "new-21"}}
			if merge {
				choices[1] = map[string]any{"entity_type": "customers", "source_id": "21", "resolution": "merge_customer", "target_source_id": "22"}
			}
			code, res := gtCustomerPlanPost(t, s, batch, choices)
			if code != 200 || res["data"].(map[string]any)["status"] != "ready" {
				t.Fatal(code, res)
			}
			var count int
			_ = s.db.QueryRow(`SELECT count(*) FROM headhunter_customers WHERE tenant_id=$1`, tenant).Scan(&count)
			if count != 0 {
				t.Fatal("确认计划就提前创建了业务客户")
			}
			// 重校验和重发同一计划仍使用原批次，不改快照摘要和原客户字段。
			code, res = gtCustomerPlanPost(t, s, batch, choices)
			if code != 200 {
				t.Fatal(code, res)
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/validate", []byte("{}"), false)
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
			status = gtTestRun(t, s, batch)
			if status["status"] != "completed" {
				t.Fatal(status)
			}
			var sameSnapshot, originalName bool
			_ = s.db.QueryRow(`SELECT snapshot_hash=$2 FROM goodtalent_batches WHERE id=$1`, batch, snapshot).Scan(&sameSnapshot)
			_ = s.db.QueryRow(`SELECT bool_and(payload->>'name'='原快照同名合成客户') FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers'`, batch).Scan(&originalName)
			if !sameSnapshot || !originalName {
				t.Fatal("冻结来源被修改")
			}
			_ = s.db.QueryRow(`SELECT count(*) FROM headhunter_customers WHERE tenant_id=$1`, tenant).Scan(&count)
			expected := 2
			if merge {
				expected = 1
			}
			if count != expected {
				t.Fatal("客户数量不符", count)
			}
			var distinctCustomers, validJobs, validRecs int
			_ = s.db.QueryRow(`SELECT count(DISTINCT target_id) FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers'`, batch).Scan(&distinctCustomers)
			_ = s.db.QueryRow(`SELECT count(*) FROM positions p JOIN users u ON u.id=p.user_id JOIN headhunter_customers c ON c.id=p.customer_id AND c.tenant_id=u.tenant_id WHERE u.tenant_id=$1`, tenant).Scan(&validJobs)
			_ = s.db.QueryRow(`SELECT count(*) FROM candidate_recommendations r JOIN positions p ON p.id=r.position_id JOIN headhunter_customers c ON c.id=p.customer_id AND c.tenant_id=r.tenant_id WHERE r.tenant_id=$1`, tenant).Scan(&validRecs)
			if distinctCustomers != expected || validJobs != 2 || validRecs != 2 {
				t.Fatal("岗位或推荐关联丢失")
			}
			if merge {
				var scale string
				_ = s.db.QueryRow(`SELECT payload->>'scale' FROM headhunter_customers WHERE tenant_id=$1`, tenant).Scan(&scale)
				if scale != "来源规模22" {
					t.Fatal("未保留所选合并根字段")
				}
			}
			_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/rollback", []byte("{}"), false)
			status = gtTestRun(t, s, batch)
			if status["status"] != "rolled_back" {
				t.Fatal(status)
			}
			_ = s.db.QueryRow(`SELECT count(*) FROM headhunter_customers WHERE tenant_id=$1`, tenant).Scan(&count)
			if count != 0 {
				t.Fatal("本批新建客户未撤回")
			}
			var deleted int
			_ = s.db.QueryRow(`SELECT count(*) FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers' AND rollback_deleted`, batch).Scan(&deleted)
			if deleted != expected {
				t.Fatal("合并客户重复计入物理删除")
			}
		})
	}
}

// TestGoodTalentCustomerPlanRejectsInvalid 验证缺字段、自合并、跨批次/未来目标以及非冲突实体不能擅自新建。
func TestGoodTalentCustomerPlanRejectsInvalid(t *testing.T) {
	s, email := gtTestService(t)
	batch := gtCustomerPlanBatch(t, s, email)
	cases := []any{
		[]map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "create_customer", "customer_name": "缺编码"}},
		[]map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "merge_customer", "target_source_id": "22"}},
		[]map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "merge_customer", "target_source_id": "21"}},
		[]map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "merge_customer", "target_source_id": "999"}, {"entity_type": "customers", "source_id": "999", "resolution": "create_customer", "customer_name": "未来客户", "customer_code": ""}},
		[]map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "create_customer", "customer_name": "甲", "customer_code": ""}, {"entity_type": "customers", "source_id": "21", "resolution": "create_customer", "customer_name": "乙", "customer_code": ""}},
	}
	for _, choices := range cases {
		code, _ := gtCustomerPlanPost(t, s, batch, choices)
		if code != 422 {
			t.Fatalf("无效计划未拒绝: %d", code)
		}
	}
	var plans int
	_ = s.db.QueryRow(`SELECT count(*) FROM goodtalent_items WHERE batch_id=$1 AND customer_plan<>'{}'`, batch).Scan(&plans)
	if plans != 0 {
		t.Fatal("拒绝时计划没有回滚")
	}
}

// TestGoodTalentCustomerPlanUniquenessAndRace 验证计划重名不能启动，写前竞态暂停在原批次，可改名后继续。
func TestGoodTalentCustomerPlanUniquenessAndRace(t *testing.T) {
	s, email := gtTestService(t)
	batch := gtCustomerPlanBatch(t, s, email)
	choices := []map[string]any{{"entity_type": "customers", "source_id": "21", "resolution": "create_customer", "customer_name": "两条选了同名", "customer_code": ""}, {"entity_type": "customers", "source_id": "22", "resolution": "create_customer", "customer_name": "两条选了同名", "customer_code": ""}}
	code, res := gtCustomerPlanPost(t, s, batch, choices)
	if code != 200 || res["data"].(map[string]any)["status"] != "needs_resolution" {
		t.Fatal("重复计划未暂停", code, res)
	}
	choices[1]["customer_name"] = "另一条新名"
	code, res = gtCustomerPlanPost(t, s, batch, choices)
	if code != 200 || res["data"].(map[string]any)["status"] != "ready" {
		t.Fatal(code, res)
	}
	var existing string
	err := s.db.QueryRow(`INSERT INTO headhunter_customers(id,tenant_id,name,code,owner_email,status,payload) SELECT gen_random_uuid()::text,tenant_id,'两条选了同名','',email,'potential','{}' FROM users WHERE email=$1 RETURNING id`, email).Scan(&existing)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
	status := gtTestRun(t, s, batch)
	if status["status"] != "needs_resolution" {
		t.Fatal("竞态未回到待选择", status)
	}
	choices[0]["customer_name"] = "避开后来新增的客户"
	code, res = gtCustomerPlanPost(t, s, batch, choices)
	if code != 200 || res["data"].(map[string]any)["status"] != "ready" {
		t.Fatal(code, res)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/finalize", []byte("{}"), false)
	status = gtTestRun(t, s, batch)
	if status["status"] != "completed" {
		t.Fatal(status)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+batch+"/rollback", []byte("{}"), false)
	status = gtTestRun(t, s, batch)
	if status["status"] != "rolled_back" {
		t.Fatal(status)
	}
	var retained bool
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM headhunter_customers WHERE id=$1)`, existing).Scan(&retained)
	if !retained {
		t.Fatal("误删了后来已有客户")
	}
}
