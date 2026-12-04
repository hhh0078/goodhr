// 本文件验证消费流水筛选、北京时间边界、分页及用户隔离。
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"
)

const aiWalletFilterTestOwner = "recharge-http@example.com"

// aiWalletFilterFixture 返回跨越北京时间日界且属于不同用户的模拟流水。
func aiWalletFilterFixture() []AIWalletRecord {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, chinaLocation())
	return []AIWalletRecord{
		{UserEmail: aiWalletFilterTestOwner, Category: "ai_usage", ModelID: "qwen-fast", Reason: "前一日", CreatedAt: start.Add(-time.Second)},
		{UserEmail: aiWalletFilterTestOwner, Category: "ai_usage", ModelID: "qwen-fast", Reason: "零点", CreatedAt: start},
		{UserEmail: aiWalletFilterTestOwner, Category: "recharge", Reason: "充值", CreatedAt: start.Add(time.Hour)},
		{UserEmail: aiWalletFilterTestOwner, Category: "ai_usage", ModelID: "vision", Reason: "其他模型", CreatedAt: start.Add(2 * time.Hour)},
		{UserEmail: aiWalletFilterTestOwner, Category: "ai_usage", ModelID: "qwen-fast", Reason: "当天最后一笔", CreatedAt: start.Add(24*time.Hour - time.Second)},
		{UserEmail: "other@example.com", Category: "ai_usage", ModelID: "qwen-fast", Reason: "他人流水", CreatedAt: start.Add(24*time.Hour - time.Second)},
		{UserEmail: aiWalletFilterTestOwner, Category: "ai_usage", ModelID: "qwen-fast", Reason: "次日零点", CreatedAt: start.Add(24 * time.Hour)},
	}
}

const aiWalletFilterTestQuery = "start_date=2026-12-02&end_date=2026-12-02&category=ai_usage&model=QWEN"

// TestAIWalletRecordsFilter 验证路由在分页前组合筛选并拒绝无效日期。
func TestAIWalletRecordsFilter(t *testing.T) {
	server, routes, token, _ := newRechargeHTTPTest(t)
	server.aiWallet.wallet.(*MemoryAIWalletStore).records = aiWalletFilterFixture()
	path := "/api/ai-wallet/records?" + aiWalletFilterTestQuery + "&page_size=1&page=2"
	response := rechargeTestRequest(routes, token, http.MethodGet, path, "")
	var got struct {
		Total   int `json:"total"`
		Records []struct {
			Reason string `json:"reason"`
		} `json:"records"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &got) != nil ||
		got.Total != 2 || len(got.Records) != 1 || got.Records[0].Reason != "零点" {
		t.Fatalf("筛选、分页或权限异常: %d %s", response.Code, response.Body.String())
	}
	for _, query := range []string{"start_date=2026-02-30", "end_date=2026-12-01&start_date=2026-12-02"} {
		response = rechargeTestRequest(routes, token, http.MethodGet, "/api/ai-wallet/records?"+query, "")
		if response.Code != http.StatusBadRequest {
			t.Fatalf("无效日期未被拒绝: %s %d", query, response.Code)
		}
	}
}

// TestAIWalletRecordsFilterPostgres 验证同样的条件可在真实索引表上筛选并计算总数。
func TestAIWalletRecordsFilterPostgres(t *testing.T) {
	db := aiRechargePostgresTestDB(t, false)
	for _, record := range aiWalletFilterFixture() {
		userID, err := ensureUserID(context.Background(), db, record.UserEmail)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO ai_balance_records(user_id,user_email,category,model_id,reason,created_at)
			VALUES($1,$2,$3,$4,$5,$6)`, userID, record.UserEmail, record.Category, record.ModelID, record.Reason, record.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
	}
	params, err := url.ParseQuery(aiWalletFilterTestQuery)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := parseAIWalletRecordFilter(params)
	if err != nil {
		t.Fatal(err)
	}
	wallet := &PostgresAIWalletStore{db: db}
	records, total, err := wallet.ListRecords(aiWalletFilterTestOwner, 1, 1, filter)
	if err != nil || total != 2 || len(records) != 1 || records[0].Reason != "零点" {
		t.Fatalf("PostgreSQL 筛选或分页异常: %v %d %v", records, total, err)
	}
}
