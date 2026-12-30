// 本文件验证简历分批导出的实际行数、顺序、权限变化及资源保护。
package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// TestCandidateExportBatchHTTP 验证同一时刻入库的边界、旧页面保护、续传校验以及并发限制。
func TestCandidateExportBatchHTTP(t *testing.T) {
	srv := mustNewServer(t)
	routes := srv.Routes()
	const email = "batch-export@example.com"
	token := loginForTest(t, routes, email)
	other := loginForTest(t, routes, "batch-other@example.com")
	team, err := srv.candidates.tenantStore.GetOrCreateTenant(email)
	if err != nil {
		t.Fatal(err)
	}
	store := srv.candidates.store.(*MemoryCandidateStore)
	created := time.Date(2026, 10, 2, 10, 0, 0, 123456000, time.UTC)
	for i := 0; i <= 10000; i++ {
		id := fmt.Sprintf("c%05d", i)
		store.profiles[id] = PositionCandidate{ID: id, TenantID: team.ID, UserEmail: email, CreatedAt: created, CandidateName: id}
	}
	body := candidateExportRequest{Filters: map[string]string{"created_from": "2010-01-01", "created_to": "2026-12-31"}, Fields: []string{"candidate_name"}}
	gate := &srv.candidates.exports
	if !gate.acquire(email) || !gate.acquire("second") || gate.acquire("third") {
		t.Fatal("未限制并发导出")
	}
	gate.release("second")
	requestCandidateExport(t, routes, token, body, 429)
	gate.release(email)
	requestCandidateExport(t, routes, token, body, 422)
	body.Batch = true
	res := requestCandidateExport(t, routes, token, body, 200)
	var meta candidateExportFile
	if err := json.Unmarshal([]byte(res.Header().Get(candidateExportHeader)), &meta); err != nil || meta.Count != 10000 || meta.Next == "" {
		t.Fatal("首批信息错误", err)
	}
	body.Cursor = meta.Next
	requestCandidateExport(t, routes, other, body, 400)
	changed := body
	changed.Fields = []string{"phone"}
	requestCandidateExport(t, routes, token, changed, 400)
	changed = body
	changed.Filters = map[string]string{"created_from": "2026-01-01", "created_to": "2026-12-31"}
	requestCandidateExport(t, routes, token, changed, 400)
	changed = body
	changed.Cursor = "bad!"
	requestCandidateExport(t, routes, token, changed, 400)
	// 中途新增更晚的简历不应导致第二批重复，重试应再次得到同一条。
	store.profiles["new"] = PositionCandidate{ID: "new", TenantID: team.ID, UserEmail: email, CreatedAt: created.Add(time.Minute), CandidateName: "新增"}
	for range 2 {
		res = requestCandidateExport(t, routes, token, body, 200)
		rows := readCandidateWorkbook(t, res.Body)
		if err := json.Unmarshal([]byte(res.Header().Get(candidateExportHeader)), &meta); err != nil || meta.Count != 1 || meta.Next != "" || len(rows) != 2 || rows[1][0] != "c10000" {
			t.Fatalf("末批结果不正确 %v %v", rows, err)
		}
	}
	delete(store.profiles, "new")
	delete(store.profiles, "c10000")
	body.Cursor = ""
	res = requestCandidateExport(t, routes, token, body, 200)
	if err := json.Unmarshal([]byte(res.Header().Get(candidateExportHeader)), &meta); err != nil || meta.Count != 10000 || meta.Next != "" {
		t.Fatal("刚好一万条时不应提示下一批", err)
	}
}

// TestCandidateExportByteLimit 核对超长内容提前分批时的首行衔接、单元格长度限制及取消处理。
func TestCandidateExportByteLimit(t *testing.T) {
	store := mustNewServer(t).candidates.store.(*MemoryCandidateStore)
	created := time.Now().UTC()
	text := strings.Repeat("甲", 8192)
	const tenant = "test"
	limit := candidateExportBytes / len(text)
	for i := 0; i <= limit; i++ {
		id := fmt.Sprintf("%05d", i)
		store.profiles[id] = PositionCandidate{ID: id, TenantID: tenant, CreatedAt: created, CandidateName: text}
	}
	page := candidateExportPage{Fields: []string{"candidate_name"}}
	file, err := candidateWorkbook(context.Background(), store, tenant, page)
	if err != nil || file.Count != limit || file.Next == "" {
		t.Fatalf("应提前分批 %v", err)
	}
	cursor, err := base64.RawURLEncoding.DecodeString(file.Next)
	if err != nil || json.Unmarshal(cursor, &page.After) != nil {
		t.Fatal("续传信息不可读")
	}
	file, err = candidateWorkbook(context.Background(), store, tenant, page)
	if err != nil || file.Count != 1 || file.Next != "" {
		t.Fatalf("续传丢失或重复 %v", err)
	}
	store.profiles["zz"] = PositionCandidate{ID: "zz", TenantID: tenant, CreatedAt: created, CandidateName: strings.Repeat("A", excelize.TotalCellChars+1)}
	if _, err = candidateWorkbook(context.Background(), store, tenant, page); !errors.Is(err, errExportCell) {
		t.Fatal("不应截断超长内容", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = candidateWorkbook(ctx, store, tenant, page); !errors.Is(err, context.Canceled) {
		t.Fatal("取消后仍生成文件", err)
	}
}

// TestCandidatePostgresExportBatches 通过真实查询和工作簿逐行核对同秒入库的两万零一份简历，包含跨年和空联系方式。
func TestCandidatePostgresExportBatches(t *testing.T) {
	db := candidatePostgresTestDB(t)
	scope := CandidateLibraryScope{UserEmail: "member-batch@example.com"}
	if err := db.QueryRow("INSERT INTO tenants DEFAULT VALUES RETURNING id::text").Scan(&scope.TenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users(email,tenant_id) VALUES($1,$2)", scope.UserEmail, scope.TenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO candidate_profiles(tenant_id,created_by_user_id,source_platform_id,source_platform_candidate_id,candidate_name,created_at)
	SELECT tenant_id,id,'demo',i::text,'模拟'||i,'2026-10-01 12:00:00.123456+08'::timestamptz FROM users CROSS JOIN generate_series(1,20001) i`); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresCandidateStore(db)
	body := candidateExportRequest{Batch: true, Filters: map[string]string{"created_from": "2010-01-01", "created_to": "2026-12-31"}, Fields: []string{"candidate_name", "phone", "email"}}
	seen := make(map[string]bool)
	for i, want := range []int{10000, 10000, 1} {
		page, err := body.page(scope)
		if err != nil {
			t.Fatal(err)
		}
		file, err := candidateWorkbook(context.Background(), store, scope.TenantID, page)
		if err != nil {
			t.Fatal(err)
		}
		if file.Count != want || (file.Next == "") != (i == 2) {
			t.Fatalf("第%d批共%d行，预期%d行", i+1, file.Count, want)
		}
		book, err := excelize.OpenReader(file.content)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := book.GetRows("简历库")
		book.Close()
		if err != nil || len(rows) != want+1 {
			t.Fatalf("第%d批表格行数错误 %d %v", i+1, len(rows), err)
		}
		for _, row := range rows[1:] {
			if len(row) == 0 || seen[row[0]] {
				t.Fatalf("简历为空或重复 %v", row)
			}
			seen[row[0]] = true
		}
		body.Cursor = file.Next
	}
	for n := 1; n <= 20001; n++ {
		if !seen[fmt.Sprintf("模拟%d", n)] {
			t.Fatalf("漏掉第%d份简历", n)
		}
	}
}
