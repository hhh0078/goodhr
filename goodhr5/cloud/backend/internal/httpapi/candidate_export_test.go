// 本文件验证简历导出的真实路由、账号权限、日期边界、表格内容与数据库筛选一致性。
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// requestCandidateExport 用真实会话提交导出条件，同时保留二进制文件和错误消息。
func requestCandidateExport(t *testing.T, routes http.Handler, token string, body any, status int) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/candidates/export", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("导出状态 %d，期望 %d，返回 %.160q", rec.Code, status, rec.Body.String())
	}
	if status == 200 {
		if !strings.Contains(rec.Header().Get("Content-Type"), "spreadsheetml.sheet") || !strings.Contains(rec.Header().Get("Content-Disposition"), ".xlsx") || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("下载响应头不正确")
		}
	} else if rec.Header().Get("Content-Disposition") != "" || !json.Valid(rec.Body.Bytes()) {
		t.Fatal("失败时应返回 JSON，不应生成下载文件")
	}
	return rec
}

// readCandidateWorkbook 重新打开生成的工作簿，核对工作表、表头固定和单元格实际类型。
func readCandidateWorkbook(t *testing.T, buf *bytes.Buffer) [][]string {
	t.Helper()
	book, err := excelize.OpenReader(buf)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if !reflect.DeepEqual(book.GetSheetList(), []string{"简历库"}) {
		t.Fatal("工作表数量或名称不正确")
	}
	panes, err := book.GetPanes("简历库")
	if err != nil || !panes.Freeze || panes.YSplit != 1 {
		t.Fatal("表头未冻结", err)
	}
	rows, err := book.GetRows("简历库")
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		for j := range row {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			if formula, err := book.GetCellFormula("简历库", cell); err != nil || formula != "" {
				t.Fatalf("意外公式 %s: %s %v", cell, formula, err)
			}
		}
	}
	return rows
}

// TestCandidateExportHTTP 验证成员仅看本人，管理员仅看本团队，排除示例并跨页保留首尾日期、前导零和加号。
func TestCandidateExportHTTP(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	const owner = "owner-export@example.com"
	const member = "member-export@example.com"
	adminToken := loginForTest(t, routes, owner)
	memberToken := loginForTest(t, routes, member)
	tenants := server.candidates.tenantStore
	team, err := tenants.GetOrCreateTenant(owner)
	if err != nil {
		t.Fatal(err)
	}
	invitation, _, err := tenants.InviteMember(team.ID, member, "member", owner)
	if err != nil {
		t.Fatal(err)
	}
	if err = tenants.AcceptInvitation(invitation.ID, member); err != nil {
		t.Fatal(err)
	}
	store := server.candidates.store.(*MemoryCandidateStore)
	start := time.Date(2026, 10, 1, 16, 0, 0, 0, time.UTC)
	end := start.Add(48 * time.Hour)
	first := PositionCandidate{ID: "first", TenantID: team.ID, UserEmail: member, CreatedAt: start, CandidateName: "=1+1", Phone: "001234567890123456", Email: "test@example.invalid", EducationLevel: "本科", RawText: "不可导出全文"}
	store.profiles[first.ID] = first
	last := first
	last.ID, last.CandidateName, last.Phone, last.CreatedAt = "last", "模拟候选人", "+442000000000", end.Add(-time.Microsecond)
	store.profiles[last.ID] = last
	for _, id := range []string{"early", "late", "foreign", "filtered", builtinCandidateID} {
		item := first
		item.ID = id
		switch id {
		case "early":
			item.CreatedAt = start.Add(-time.Microsecond)
		case "late":
			item.CreatedAt = end
		case "foreign":
			item.TenantID = "other"
		case "filtered":
			item.EducationLevel = "大专"
		}
		store.profiles[id] = item
	}
	for i := 0; i < 105; i++ {
		item := first
		item.ID = fmt.Sprintf("admin-%03d", i)
		item.UserEmail = owner
		item.CreatedAt = start.Add(time.Hour)
		item.CandidateName = item.ID
		store.profiles[item.ID] = item
	}
	filters := map[string]string{"created_from": "2026-10-02", "created_to": "2026-10-03", "education_level": "本科"}
	body := candidateExportRequest{Filters: filters, Fields: []string{"phone", "candidate_name", "wechat", "created_at"}}
	rows := readCandidateWorkbook(t, requestCandidateExport(t, routes, memberToken, body, 200).Body)
	want := [][]string{{"手机号", "姓名", "微信号", "入库时间"}, {last.Phone, last.CandidateName, "", "2026-10-03 23:59:59"}, {first.Phone, first.CandidateName, "", "2026-10-02 00:00:00"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("成员导出结果不符 %v", rows)
	}
	rows = readCandidateWorkbook(t, requestCandidateExport(t, routes, adminToken, body, 200).Body)
	if len(rows) != 108 || rows[2][1] != "admin-000" || rows[106][1] != "admin-104" {
		t.Fatalf("跨页导出不完整，含表头 %d 行", len(rows))
	}
	filters["creator"] = owner
	requestCandidateExport(t, routes, memberToken, body, 422)
	requestCandidateExport(t, routes, "", body, 401)
	if err := server.auth.store.SaveSession("export-extension", Session{Email: owner, Kind: extensionSessionKind, ExpiresAt: time.Now().Add(time.Hour)}, time.Hour); err != nil {
		t.Fatal(err)
	}
	requestCandidateExport(t, routes, "export-extension", body, 403)
}

// TestCandidateExportValidation 拒绝缺失日期、无效区间、重复或敏感字段及客户端指定权限。
func TestCandidateExportValidation(t *testing.T) {
	routes := mustNewServer(t).Routes()
	token := loginForTest(t, routes, "export-validation@example.com")
	for _, item := range []candidateExportRequest{
		{Fields: []string{"phone"}},
		{Filters: map[string]string{"created_from": "2026-02-29", "created_to": "2026-03-01"}, Fields: []string{"phone"}},
		{Filters: map[string]string{"created_from": "2026-03-02", "created_to": "2026-03-01"}, Fields: []string{"phone"}},
		{Filters: map[string]string{"created_from": "2026-03-01", "created_to": "2026-03-01", "tenant_id": "other"}, Fields: []string{"phone"}},
	} {
		requestCandidateExport(t, routes, token, item, 400)
	}
	filters := map[string]string{"created_from": "2026-03-01", "created_to": "2026-03-01"}
	for _, fields := range [][]string{nil, {"phone", "phone"}, {"raw_text"}, {"ai_summary"}, {"notes"}} {
		requestCandidateExport(t, routes, token, candidateExportRequest{Filters: filters, Fields: fields}, 400)
	}
	requestCandidateExport(t, routes, token, map[string]any{"filters": filters, "fields": []string{"phone"}, "is_admin": true}, 400)
	requestCandidateExport(t, routes, token, candidateExportRequest{Filters: filters, Fields: []string{"candidate_name"}}, 422)
}

// TestCandidatePostgresExport 用真实数据库对照列表与导出，验证数据库时区不同、跨团队、空值及全部可选字段。
func TestCandidatePostgresExport(t *testing.T) {
	db := candidatePostgresTestDB(t)
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("SET TIME ZONE 'America/New_York'"); err != nil {
		t.Fatal(err)
	}
	var team, other string
	for _, dest := range []*string{&team, &other} {
		if err := db.QueryRow("INSERT INTO tenants DEFAULT VALUES RETURNING id::text").Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	const user = "export-pg@example.com"
	const colleague = "export-pg-team@example.com"
	const outsider = "export-pg-other@example.com"
	if _, err := db.Exec(`INSERT INTO users(email,tenant_id) VALUES($1,$2),($3,$2),($4,$5)`, user, team, colleague, outsider, other); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresCandidateStore(db)
	start := time.Date(2026, 10, 1, 16, 0, 0, 0, time.UTC)
	for i, entry := range []struct {
		email  string
		offset time.Duration
		name   string
	}{
		{user, -time.Microsecond, "前一天"}, {user, 0, "样本甲"}, {user, 24*time.Hour - time.Microsecond, "样本乙"},
		{user, 24 * time.Hour, "后一天"}, {colleague, time.Hour, "样本同事"}, {outsider, time.Hour, "样本外部"}, {user, time.Hour, "其他"},
	} {
		candidate, err := store.SaveCandidateProfile(CandidateProfileInput{UserEmail: entry.email, PlatformID: "liepin", PlatformCandidateID: fmt.Sprintf("export-%d", i), CandidateName: entry.name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE candidate_profiles SET created_at=$1, phone='0012345', email='sample@example.invalid',work_region='杭州',
      expected_salary_min=8.5,expected_salary_max=12, work_years='3',education_level='本科',expected_position='运营', work_status='在职',
      library_fields='{"age":26,"wechat":"sample-wx","gender":"female","current_region":"成都","current_position":"编辑"}'::jsonb
      WHERE id=$2`, start.Add(entry.offset), candidate.ID); err != nil {
			t.Fatal(err)
		}
	}
	body := candidateExportRequest{Filters: map[string]string{"created_from": "2026-10-02", "created_to": "2026-10-02", "phone": "2345", "source_type": "automatic", "q": "样本"},
		Fields: []string{"candidate_name", "phone", "email", "wechat", "gender", "age", "education_level", "work_years", "current_region", "current_position", "work_status", "expected_position", "expected_region", "expected_salary", "created_at"}}
	for _, admin := range []bool{false, true} {
		query, err := body.query(CandidateLibraryScope{TenantID: team, UserEmail: user, IsAdmin: admin})
		if err != nil {
			t.Fatal(err)
		}
		list, err := store.ListPositionCandidates(team, query)
		if err != nil {
			t.Fatal(err)
		}
		file, err := candidateWorkbook(context.Background(), store, team, candidateExportPage{Query: query, Fields: body.Fields})
		if err != nil {
			t.Fatal(err)
		}
		rows := readCandidateWorkbook(t, file.content)
		want := 2
		if admin {
			want = 3
		}
		if list.Total != want || len(rows) != want+1 {
			t.Fatalf("管理员=%t，列表 %d 份，导出 %d 份", admin, list.Total, len(rows)-1)
		}
		for i, item := range list.Items {
			if item.CandidateName != rows[i+1][0] {
				t.Fatalf("列表与导出顺序不符 %v", rows)
			}
		}
		if rows[1][0] != "样本乙" || rows[1][14] != "2026-10-02 23:59:59" || !reflect.DeepEqual(rows[want], []string{"样本甲", "0012345", "sample@example.invalid", "sample-wx", "女", "26", "本科", "3年", "成都", "编辑", "在职", "运营", "杭州", "8.5–12K", "2026-10-02 00:00:00"}) {
			t.Fatalf("导出内容不符 %v", rows)
		}
	}
}
