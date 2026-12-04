// 本文件验证迁移鉴权、原始URI、防重放、一次性证明和团队变更并发下的资料访问隔离。
package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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

// TestGoodTalentPostgresScopeLock 验证读取业务资料期间，成员转团队必须等待授权事务结束，不出现校验后的跨团队读取。
func TestGoodTalentPostgresScopeLock(t *testing.T) {
	s, email := gtTestService(t)
	var tenant, member, foreign, position string
	if err := s.db.QueryRow(`SELECT tenant_id::text FROM users WHERE email=$1`, email).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO users(email,tenant_id,role,status) VALUES($1,$2,'user','active') RETURNING id::text`, "member-"+email, tenant).Scan(&member); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES('并发目标团队',$1) RETURNING id::text`, email).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO positions(user_id,name) VALUES($1,'无客户普通岗位') RETURNING id::text`, member).Scan(&position); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	request := httptest.NewRequest("GET", "/api/positions-business/"+position, nil)
	request.Header.Set("Authorization", "Bearer synthetic-target-admin")
	if _, err = s.recordAccess(request, tx, "jobs", position); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err = s.db.ExecContext(ctx, `UPDATE users SET tenant_id=$2 WHERE id=$1`, member, foreign); err == nil {
		t.Fatal("授权事务结束前，负责人可转团队造成读取越权")
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE users SET tenant_id=$2 WHERE id=$1`, member, foreign); err != nil {
		t.Fatal("正常转团队被错误阻止")
	}
	next, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer next.Rollback()
	if _, err = s.recordAccess(request, next, "jobs", position); err == nil {
		t.Fatal("原团队仍能读取已离开团队的岗位")
	}
}

// TestGoodTalentPostgresMigrationRetry 验证DDL成功但账本写入前发生中断时，重复迁移不会覆盖已写入的业务和账本。
func TestGoodTalentPostgresMigrationRetry(t *testing.T) {
	s, email := gtTestService(t)
	var tenant, customer string
	if err := s.db.QueryRow(`SELECT tenant_id::text FROM users WHERE email=$1`, email).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`INSERT INTO headhunter_customers(id,tenant_id,name,owner_email,payload) VALUES(gen_random_uuid()::text,$1,'重复迁移保护客户',$2,'{"scale":"原始规模"}') RETURNING id`, tenant, email).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../db/migrations/0132_goodtalent_migration.sql")
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err = s.db.Exec(string(raw)); err != nil {
			t.Fatalf("迁移重试 %d: %v", attempt, err)
		}
	}
	var scale string
	if err = s.db.QueryRow(`SELECT payload->>'scale' FROM headhunter_customers WHERE id=$1`, customer).Scan(&scale); err != nil || scale != "原始规模" {
		t.Fatal("重复迁移改变了既有资料")
	}
}
