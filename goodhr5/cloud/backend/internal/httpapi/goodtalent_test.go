// 本文件用真实隔离PostgreSQL验证签名、授权、原始字节、业务投影和安全撤回，默认不连接任何数据库。
package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// gtTestService 只接受明确指定的本机专用测试库，创建全新合成团队，不触及已有团队。
func gtTestService(t *testing.T) (*GoodTalentService, string) {
	t.Helper()
	dsn := os.Getenv("GOODHR_GOODTALENT_TEST_DSN")
	if dsn == "" {
		t.Skip("GOODHR_GOODTALENT_TEST_DSN未设置")
	}
	if !strings.Contains(dsn, "127.0.0.1") || !strings.Contains(dsn, "goodhr_goodtalent_test") {
		t.Fatal("仅允许本机专用测试库")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	email := fmt.Sprintf("goodtalent-migration-test-synthetic-%d@example.test", time.Now().UnixNano())
	var tenant, user string
	if err = db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('GoodTalent迁移专用测试团队',$1) RETURNING id::text`, email).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`INSERT INTO users(email,tenant_id,role,status) VALUES($1,$2,'admin','active') RETURNING id::text`, email, tenant).Scan(&user); err != nil {
		t.Fatal(err)
	}
	store := NewMemoryAuthStore()
	_ = store.SaveSession("synthetic-target-admin", Session{Email: email}, time.Hour)
	s := &GoodTalentService{db: db, auth: &AuthService{store: store}, keyID: "synthetic-key", secret: strings.Repeat("s", 40), instance: "goodtalent-qa", filesDir: t.TempDir(), maxFile: 20 << 20, localHTTP: true}
	return s, email
}

// gtTestRequest 对实际请求URI和原始字节签名，网页登录模式不携带集成密钥。
func gtTestRequest(t *testing.T, s *GoodTalentService, method, path string, raw []byte, web bool) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:12345"
	if web {
		r.Header.Set("Authorization", "Bearer synthetic-target-admin")
	} else {
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		stamp := fmt.Sprint(time.Now().Unix())
		digest := gtSHA(raw)
		n := hex.EncodeToString(nonce)
		mac := hmac.New(sha256.New, []byte(s.secret))
		_, _ = mac.Write([]byte(strings.Join([]string{method, r.RequestURI, stamp, n, digest}, "\n")))
		for key, value := range map[string]string{"X-GoodHR-Integration-Key-Id": s.keyID, "X-GoodHR-Timestamp": stamp, "X-GoodHR-Nonce": n, "X-GoodHR-Content-SHA256": digest, "X-GoodHR-Signature": base64.StdEncoding.EncodeToString(mac.Sum(nil))} {
			r.Header.Set(key, value)
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var response map[string]any
	if json.Unmarshal(w.Body.Bytes(), &response) != nil {
		t.Fatalf("响应无法解析：%d", w.Code)
	}
	return w.Code, response
}

// gtTestBatch 保留原始manifest和records字节，完成跨邮箱批准、真实文件上传和预检。
func gtTestBatch(t *testing.T, s *GoodTalentService, email string, customize ...func(*gtPrepare, *[]byte)) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/goodtalent/prepare.wire.json")
	if err != nil {
		t.Fatal(err)
	}
	var p gtPrepare
	if err = json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	items, err := os.ReadFile("testdata/goodtalent/items.wire.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(customize) > 0 {
		customize[0](&p, &items)
	}
	p.Email = email
	p.Snapshot = fmt.Sprint(time.Now().UnixNano())
	raw, err = json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	// Marshal会压缩RawMessage中的空白；夹具已经紧凑编码，摘要必须仍与实际载荷完全一致。
	if gtSHA(p.Manifest) != p.Digest {
		t.Fatal("清单原始摘要变化")
	}
	code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches", raw, false)
	if code != 200 && code != 201 {
		t.Fatalf("prepare: %d %v", code, res)
	}
	data := res["data"].(map[string]any)
	id := data["batch_id"].(string)
	if data["status"] != "awaiting_approval" {
		t.Fatalf("无新鲜证明不能直接批准：%v", data["status"])
	}
	code, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/validate", []byte("{}"), false)
	if code != 403 {
		t.Fatal("未授权竟可上传")
	}
	code, res = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/approve", []byte("{}"), true)
	if code != 200 {
		t.Fatalf("approve %d %v", code, res)
	}
	for attempt := 0; attempt < 2; attempt++ {
		code, res = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/items", items, false)
		if code != 200 {
			t.Fatalf("items %d %v", code, res)
		}
	}
	for _, f := range pManifest(t, p).Files {
		file, err := os.ReadFile("testdata/goodtalent/files/" + f.ID + map[bool]string{true: ".pdf", false: ".docx"}[f.ID == "71" || f.ID == "72"])
		if err != nil {
			t.Fatal(err)
		}
		code, res = gtTestRequest(t, s, "PUT", gtPrefix+"/batches/"+id+"/files/"+f.ID, file, false)
		if code != 200 {
			t.Fatalf("file %d %v", code, res)
		}
	}
	code, res = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/validate", []byte("{}"), false)
	if code != 200 || (res["data"].(map[string]any)["status"] != "ready" && !(len(customize) > 0 && res["data"].(map[string]any)["status"] == "needs_resolution")) {
		t.Fatalf("validate %d %v", code, res)
	}
	return id
}

// pManifest 解码冻结清单，不用重编码结果参与摘要计算。
func pManifest(t *testing.T, p gtPrepare) gtManifest {
	t.Helper()
	var m gtManifest
	if err := json.Unmarshal(p.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// gtTestRun 真正逐事务执行持久任务，任何写入失败都报告稳定错误和来源编号。
func gtTestRun(t *testing.T, s *GoodTalentService, id string) map[string]any {
	t.Helper()
	for n := 0; n < 150; n++ {
		done, err := s.step(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	code, res := gtTestRequest(t, s, "GET", gtPrefix+"/batches/"+id, nil, false)
	if code != 200 {
		t.Fatalf("status %v", res)
	}
	return res["data"].(map[string]any)
}

// TestGoodTalentPostgresCompleteAndRollback 验证45条真实投影、两类岗位、独立项目及仅本批新增撤回。
func TestGoodTalentPostgresCompleteAndRollback(t *testing.T) {
	s, email := gtTestService(t)
	id := gtTestBatch(t, s, email)
	code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/finalize", []byte("{}"), false)
	if code != 200 {
		t.Fatalf("finalize %v", res)
	}
	status := gtTestRun(t, s, id)
	if status["status"] != "completed" {
		t.Fatalf("import %v", status)
	}
	var jobs, projects, recs, events int
	var tenant string
	_ = s.db.QueryRow(`SELECT target_tenant::text FROM goodtalent_batches WHERE id=$1`, id).Scan(&tenant)
	_ = s.db.QueryRow(`SELECT count(*) FROM positions p JOIN users u ON u.id=p.user_id WHERE u.tenant_id=$1 AND p.customer_id IS NOT NULL AND NOT p.automation_configured AND p.platform_id=''`, tenant).Scan(&jobs)
	_ = s.db.QueryRow(`SELECT count(*) FROM headhunter_projects WHERE tenant_id=$1`, tenant).Scan(&projects)
	_ = s.db.QueryRow(`SELECT count(*) FROM candidate_recommendations WHERE tenant_id=$1 AND stage LIKE 'goodtalent:%'`, tenant).Scan(&recs)
	_ = s.db.QueryRow(`SELECT count(*) FROM candidate_recommendation_events e JOIN candidate_recommendations r ON r.id=e.recommendation_id WHERE r.tenant_id=$1`, tenant).Scan(&events)
	var preservedTags int
	if err := s.db.QueryRow(`SELECT count(*) FROM candidate_tags WHERE tenant_id=$1 AND ((name='合成团队标签 51' AND color='#ffe4de' AND sort_order=1) OR (name='合成团队标签 52' AND color='#e5f2df' AND sort_order=2))`, tenant).Scan(&preservedTags); err != nil || preservedTags != 2 {
		t.Fatal("标签原颜色或顺序未保留")
	}
	if jobs != 2 || projects != 2 || recs != 2 || events != 4 {
		t.Fatalf("投影数量 %d %d %d %d", jobs, projects, recs, events)
	}
	var linkID string
	if err := s.db.QueryRow(`SELECT id::text FROM goodtalent_file_links WHERE batch_id=$1 AND file_source_id='71' LIMIT 1`, id).Scan(&linkID); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", gtPrefix+"/file-links/"+linkID, nil)
	request.Header.Set("Authorization", "Bearer synthetic-target-admin")
	response := httptest.NewRecorder()
	s.ServeHTTP(response, request)
	original, err := os.ReadFile("testdata/goodtalent/files/71.pdf")
	if err != nil || response.Code != 200 || gtSHA(response.Body.Bytes()) != gtSHA(original) {
		t.Fatal("下载后的真实附件摘要不一致")
	}
	var orderCount, orderSum int
	if err := s.db.QueryRow(`SELECT count(e.source_order),sum(e.source_order) FROM candidate_recommendation_events e JOIN candidate_recommendations r ON r.id=e.recommendation_id WHERE r.tenant_id=$1`, tenant).Scan(&orderCount, &orderSum); err != nil || orderCount != 4 || orderSum != 2 {
		t.Fatal("原历史数组顺序未保存")
	}
	var salary float64
	_ = s.db.QueryRow(`SELECT expected_salary_min FROM candidate_profiles WHERE tenant_id=$1 AND candidate_name='合成候选人 11'`, tenant).Scan(&salary)
	if salary != 30 {
		t.Fatalf("月薪换算 %v", salary)
	}
	code, res = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/rollback", []byte("{}"), false)
	if code != 200 {
		t.Fatalf("rollback %v", res)
	}
	status = gtTestRun(t, s, id)
	if status["status"] != "rolled_back" {
		t.Fatalf("rollback status %v", status)
	}
	var remaining int
	_ = s.db.QueryRow(`SELECT count(*) FROM candidate_profiles WHERE tenant_id=$1`, tenant).Scan(&remaining)
	if remaining != 0 {
		t.Fatal("候选人撤回不完整")
	}
}

// TestGoodTalentPostgresPartialAndEdited 验证部分提交后中断，后来编辑的岗位不会被批次撤回删除。
func TestGoodTalentPostgresPartialAndEdited(t *testing.T) {
	s, email := gtTestService(t)
	id := gtTestBatch(t, s, email)
	s.failAfter = 17
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/finalize", []byte("{}"), false)
	status := gtTestRun(t, s, id)
	if status["status"] != "partial_failed" {
		t.Fatalf("应为真实部分失败：%v", status)
	}
	var position string
	err := s.db.QueryRow(`UPDATE positions SET name='后来人工编辑的岗位' WHERE id::text IN(SELECT target_id FROM goodtalent_items WHERE batch_id=$1 AND entity_type='jobs' AND state='created') RETURNING id::text`, id).Scan(&position)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/rollback", []byte("{}"), true)
	status = gtTestRun(t, s, id)
	if status["status"] != "rollback_conflict" {
		t.Fatalf("人工编辑必须保留 %v", status)
	}
	var count int
	_ = s.db.QueryRow(`SELECT count(*) FROM positions WHERE id=$1 AND name='后来人工编辑的岗位'`, position).Scan(&count)
	if count != 1 {
		t.Fatal("后来编辑的岗位被删除")
	}
}

// gtTestMutateRecords 构造新的合成发送字节和对应摘要，不修改实际接收后的冻结载荷。
func gtTestMutateRecords(t *testing.T, mutate func(*gtRecord)) func(*gtPrepare, *[]byte) {
	return func(p *gtPrepare, raw *[]byte) {
		var envelope struct {
			Records []gtRecord `json:"records"`
		}
		if err := json.Unmarshal(*raw, &envelope); err != nil {
			t.Fatal(err)
		}
		for i := range envelope.Records {
			mutate(&envelope.Records[i])
		}
		records, _ := json.Marshal(envelope.Records)
		manifest := pManifest(t, *p)
		manifest.Chunks[0].Digest = gtSHA(records)
		p.Manifest, _ = json.Marshal(manifest)
		p.Digest = gtSHA(p.Manifest)
		*raw, _ = json.Marshal(map[string]any{"chunk_seq": 1, "chunk_sha256": gtSHA(records), "records": json.RawMessage(records)})
	}
}

// TestGoodTalentPostgresSourceCustomerCollision 验证空目标中的同名或非空同编码客户在预检暂停，不先写再失败。
func TestGoodTalentPostgresSourceCustomerCollision(t *testing.T) {
	for _, field := range []string{"name", "code"} {
		t.Run(field, func(t *testing.T) {
			s, email := gtTestService(t)
			id := gtTestBatch(t, s, email, gtTestMutateRecords(t, func(record *gtRecord) {
				if record.Kind == "customers" {
					value, _ := gtPayload(record.Raw)
					value[field] = "合成碰撞"
					record.Raw, _ = json.Marshal(value)
					record.Digest = gtSHA(record.Raw)
				}
			}))
			code, res := gtTestRequest(t, s, "GET", gtPrefix+"/batches/"+id, nil, false)
			if code != 200 || res["data"].(map[string]any)["status"] != "needs_resolution" {
				t.Fatal("源内客户碰撞没有在预检停住")
			}
			var count int
			if err := s.db.QueryRow(`SELECT count(*) FROM goodtalent_items WHERE batch_id=$1 AND (state='created' OR state='reused')`, id).Scan(&count); err != nil || count != 0 {
				t.Fatal("碰撞预检前已写入业务")
			}
			code, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/finalize", []byte("{}"), false)
			if code != 409 {
				t.Fatal("碰撞仍可开始落库")
			}
		})
	}
}

// TestGoodTalentPostgresCanonicalCustomer 验证两个源客户显式复用一个目标客户，目标公司规模和原数据始终保持。
func TestGoodTalentPostgresCanonicalCustomer(t *testing.T) {
	s, email := gtTestService(t)
	var tenant, target string
	if err := s.db.QueryRow(`SELECT tenant_id::text FROM users WHERE email=$1`, email).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO headhunter_customers(id,tenant_id,name,owner_email,payload) VALUES(gen_random_uuid()::text,$1,'合成同名公司',$2,'{"scale":"100-500人","remark":"预建客户原文"}') RETURNING id`, tenant, email).Scan(&target); err != nil {
		t.Fatal(err)
	}
	id := gtTestBatch(t, s, email, func(p *gtPrepare, raw *[]byte) {
		var envelope struct {
			Records []gtRecord `json:"records"`
		}
		if err := json.Unmarshal(*raw, &envelope); err != nil {
			t.Fatal(err)
		}
		for i := range envelope.Records {
			record := &envelope.Records[i]
			if record.Kind == "customers" {
				value, _ := gtPayload(record.Raw)
				value["name"] = "合成同名公司"
				record.Raw, _ = json.Marshal(value)
				record.Digest = gtSHA(record.Raw)
			}
		}
		records, _ := json.Marshal(envelope.Records)
		manifest := pManifest(t, *p)
		manifest.Chunks[0].Digest = gtSHA(records)
		p.Manifest, _ = json.Marshal(manifest)
		p.Digest = gtSHA(p.Manifest)
		*raw, _ = json.Marshal(map[string]any{"chunk_seq": 1, "chunk_sha256": gtSHA(records), "records": json.RawMessage(records)})
	})
	resolutions, _ := json.Marshal(map[string]any{"resolutions": []any{map[string]string{"entity_type": "customers", "source_id": "21", "resolution": "reuse", "target_id": target}, map[string]string{"entity_type": "customers", "source_id": "22", "resolution": "reuse", "target_id": target}}})
	code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/resolutions", resolutions, false)
	if code != 200 || res["data"].(map[string]any)["status"] != "ready" {
		t.Fatalf("reuse %v", res)
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/finalize", []byte("{}"), false)
	status := gtTestRun(t, s, id)
	if status["status"] != "completed" {
		t.Fatalf("canonical import %v", status)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM positions p JOIN users u ON u.id=p.user_id WHERE u.tenant_id=$1 AND p.customer_id=$2`, tenant, target).Scan(&count); err != nil || count != 2 {
		t.Fatal("两个源客户的岗位没有挂到同一目标")
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/rollback", []byte("{}"), false)
	status = gtTestRun(t, s, id)
	if status["status"] != "rolled_back" {
		t.Fatalf("canonical rollback %v", status)
	}
	var scale, remark string
	if err := s.db.QueryRow(`SELECT payload->>'scale',payload->>'remark' FROM headhunter_customers WHERE id=$1`, target).Scan(&scale, &remark); err != nil || scale != "100-500人" || remark != "预建客户原文" {
		t.Fatal("复用目标被覆盖或删除")
	}
}

// TestGoodTalentPostgresSignatureIsolation 验证真实查询串签名、防重放、不同团队批准和正文摘要不可绕过。
func TestGoodTalentPostgresSignatureIsolation(t *testing.T) {
	s, email := gtTestService(t)
	id := gtTestBatch(t, s, email)
	path := gtPrefix + "/batches/" + id + "?cursor=a%2Fb&seq=1"
	stamp := fmt.Sprint(time.Now().Unix())
	nonceBytes := make([]byte, 16)
	_, _ = rand.Read(nonceBytes)
	nonce := hex.EncodeToString(nonceBytes)
	digest := gtSHA(nil)
	mac := hmac.New(sha256.New, []byte(s.secret))
	_, _ = mac.Write([]byte(strings.Join([]string{"GET", path, stamp, nonce, digest}, "\n")))
	// request 显式复用签名检查重放；改变查询编码会签名失败而非被自动规范化。
	request := func(uri string) int {
		r := httptest.NewRequest("GET", uri, nil)
		r.RemoteAddr = "127.0.0.1:1"
		for k, v := range map[string]string{"X-GoodHR-Integration-Key-Id": s.keyID, "X-GoodHR-Timestamp": stamp, "X-GoodHR-Nonce": nonce, "X-GoodHR-Content-SHA256": digest, "X-GoodHR-Signature": base64.StdEncoding.EncodeToString(mac.Sum(nil))} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if request(strings.Replace(path, "a%2Fb", "a/b", 1)) != 401 || request(path) != 200 || request(path) != 401 {
		t.Fatal("签名未绑定真实查询串或随机数可重放")
	}
	badBody := httptest.NewRequest("POST", gtPrefix+"/batches/"+id+"/validate", strings.NewReader(`{"tampered":true}`))
	badBody.RemoteAddr = "127.0.0.1:1"
	bodyDigest := gtSHA([]byte("{}"))
	badNonce := make([]byte, 16)
	_, _ = rand.Read(badNonce)
	n := hex.EncodeToString(badNonce)
	bodyMAC := hmac.New(sha256.New, []byte(s.secret))
	_, _ = bodyMAC.Write([]byte(strings.Join([]string{"POST", badBody.RequestURI, stamp, n, bodyDigest}, "\n")))
	for k, v := range map[string]string{"X-GoodHR-Integration-Key-Id": s.keyID, "X-GoodHR-Timestamp": stamp, "X-GoodHR-Nonce": n, "X-GoodHR-Content-SHA256": bodyDigest, "X-GoodHR-Signature": base64.StdEncoding.EncodeToString(bodyMAC.Sum(nil))} {
		badBody.Header.Set(k, v)
	}
	badResponse := httptest.NewRecorder()
	s.ServeHTTP(badResponse, badBody)
	if badResponse.Code != 422 {
		t.Fatal("声明签名正确时仍未拒绝被篡改的实际正文")
	}
	outsider := fmt.Sprintf("outsider-%d@example.test", time.Now().UnixNano())
	var other string
	if err := s.db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('其他合成团队',$1) RETURNING id::text`, outsider).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO users(email,tenant_id,role,status) VALUES($1,$2,'admin','active')`, outsider, other); err != nil {
		t.Fatal(err)
	}
	_ = s.auth.store.SaveSession("synthetic-target-admin", Session{Email: outsider}, time.Hour)
	if code, _ := gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/approve", []byte("{}"), true); code != 403 {
		t.Fatal("其他团队管理员可以批准本团队迁移")
	}
}

// TestGoodTalentPostgresLaterReference 验证后来新增的普通备注保护候选人，同时拒绝跨团队客户和负责人转团队。
func TestGoodTalentPostgresLaterReference(t *testing.T) {
	s, email := gtTestService(t)
	id := gtTestBatch(t, s, email)
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/finalize", []byte("{}"), false)
	if status := gtTestRun(t, s, id); status["status"] != "completed" {
		t.Fatal(status)
	}
	var tenant, user, candidate, position, foreign, foreignCustomer string
	if err := s.db.QueryRow(`SELECT tenant_id::text,id::text FROM users WHERE email=$1`, email).Scan(&tenant, &user); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT target_id FROM goodtalent_items WHERE batch_id=$1 AND entity_type='candidates' AND source_id='12'`, id).Scan(&candidate); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT target_id FROM goodtalent_items WHERE batch_id=$1 AND entity_type='jobs' AND source_id='31'`, id).Scan(&position); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO candidate_notes(tenant_id,candidate_id,content,author_email) VALUES($1,$2,'后来录入的普通备注',$3)`, tenant, candidate, email); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('其他合成团队','other@example.test') RETURNING id::text`).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO headhunter_customers(id,tenant_id,name,owner_email) VALUES(gen_random_uuid()::text,$1,'另一团队客户','other@example.test') RETURNING id`, foreign).Scan(&foreignCustomer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE positions SET customer_id=$2 WHERE id=$1`, position, foreignCustomer); err == nil {
		t.Fatal("数据库允许岗位关联其他团队客户")
	}
	if _, err := s.db.Exec(`UPDATE users SET tenant_id=$2 WHERE id=$1`, user, foreign); err == nil {
		t.Fatal("数据库允许关联客户岗位被跨团队带走")
	}
	if err := NewPostgresPositionStore(s.db).ClaimPositionStart(email, position); err == nil {
		t.Fatal("未配置平台的业务岗位可以启动")
	}
	_, _ = gtTestRequest(t, s, "POST", gtPrefix+"/batches/"+id+"/rollback", []byte("{}"), false)
	status := gtTestRun(t, s, id)
	if status["status"] != "rollback_conflict" {
		t.Fatalf("后来备注应保护候选人 %v", status)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM candidate_notes n JOIN candidate_profiles c ON c.id=n.candidate_id WHERE c.id=$1 AND n.content='后来录入的普通备注'`, candidate).Scan(&count); err != nil || count != 1 {
		t.Fatal("后来的备注或候选人被删")
	}
}

// TestGoodTalentPostgresFreshProof 验证同邮箱新鲜证明直接批准，旧证明不能被另一个快照重复消费。
func TestGoodTalentPostgresFreshProof(t *testing.T) {
	s, email := gtTestService(t)
	raw, err := os.ReadFile("testdata/goodtalent/prepare.wire.json")
	if err != nil {
		t.Fatal(err)
	}
	var p gtPrepare
	_ = json.Unmarshal(raw, &p)
	p.Email = email
	p.Admin.Email = email
	p.Admin.VerifiedAt = time.Now().UTC().Format(time.RFC3339Nano)
	p.Admin.VerificationID = fmt.Sprint(time.Now().UnixNano())
	p.Snapshot = p.Admin.VerificationID
	raw, _ = json.Marshal(p)
	code, res := gtTestRequest(t, s, "POST", gtPrefix+"/batches", raw, false)
	if code != 200 || res["data"].(map[string]any)["status"] != "uploading" {
		t.Fatalf("新鲜同邮箱证明未批准 %v", res)
	}
	p.Snapshot += "-replay"
	raw, _ = json.Marshal(p)
	code, res = gtTestRequest(t, s, "POST", gtPrefix+"/batches", raw, false)
	if code != 409 {
		t.Fatalf("证明可重复用于其他快照 %v", res)
	}
}
