// 本文件验证同账号跨设备的启动互斥及猎聘故障日志从 HTTP 写入 Redis 后可通过分享读取。
package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestPositionStartAndGreetingDiagnosticsPostgres 只连接显式的回环测试库，覆盖原子启动和持久化分享。
func TestPositionStartAndGreetingDiagnosticsPostgres(t *testing.T) {
	raw := os.Getenv("GOODHR_STATISTICS_TEST_DSN")
	if raw == "" {
		t.Skip("未配置回环 PostgreSQL 测试库")
	}
	target, err := url.Parse(raw)
	if err != nil || target.Scheme != "postgres" || target.Hostname() != "127.0.0.1" || !strings.HasSuffix(target.Path, "_test") {
		t.Fatal("仅允许回环 PostgreSQL 测试库")
	}
	db, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	schema := fmt.Sprintf("job_start_diagnostic_%d", time.Now().UnixNano())
	statisticsTestExec(t, db, "CREATE SCHEMA "+schema)
	t.Cleanup(func() { _, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE") })
	q := target.Query()
	q.Set("options", "-csearch_path="+schema+",public")
	target.RawQuery = q.Encode()
	t.Chdir(filepath.Join("..", ".."))
	t.Setenv("GOODHR_PG_DSN", target.String())
	redisClient := vectorRedisForTest(t)
	t.Setenv("GOODHR_REDIS_ADDR", redisClient.Options().Addr)
	t.Setenv("GOODHR_REDIS_PASSWORD", "")
	t.Setenv("GOODHR_REDIS_DB", "0")
	t.Setenv("GOODHR_SMTP_HOST", "")
	server := mustNewServer(t)
	routes := server.Routes()
	token := loginForTest(t, routes, "start-diagnostics@example.com")
	positions := []string{
		createPositionWithConfigForTest(t, routes, token, "跨设备岗位一", `{"mode_default":"keyword"}`),
		createPositionWithConfigForTest(t, routes, token, "跨设备岗位二", `{"mode_default":"keyword"}`),
	}
	binding := postPositionExecutionForTest(t, routes, token, "/api/agents/bind", `{"machine_id":"goodhr-device-v1-legacy"}`)
	if binding.Code != 200 {
		t.Fatalf("旧客户端没有收到兼容回执：%s", binding.Body)
	}
	var registrations int
	if err = db.QueryRow("SELECT count(*) FROM " + schema + ".local_agents").Scan(&registrations); err != nil || registrations != 0 {
		t.Fatalf("兼容接口写入了设备绑定：%d %v", registrations, err)
	}
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, len(positions))
	start := make(chan struct{})
	for index, positionID := range positions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			payload := fmt.Sprintf(`{"quota_version":1,"task_type":"greeting","machine_id":"goodhr-device-v1-fixture%d"}`, index)
			results[index] = postPositionExecutionForTest(t, routes, token, "/api/positions/"+positionID+"/start", payload)
		}()
	}
	close(start)
	wg.Wait()
	var running string
	var conflicts int
	for index, result := range results {
		switch result.Code {
		case http.StatusOK:
			running = positions[index]
		case http.StatusConflict:
			if positionStartErrorCodeForTest(t, result) == "POSITION_TASK_CONFLICT" {
				conflicts++
			}
		default:
			t.Fatalf("跨设备启动响应异常：%d %s", result.Code, result.Body)
		}
	}
	if running != "" {
		checkGreetingLedger(t, server.positionExecution.store, "start-diagnostics@example.com", running)
		// 模拟发布前已经在运行的任务，重复结束回执只能补记一次。
		statisticsTestExec(t, db, "UPDATE "+schema+".positions SET started_at=now()-interval '1 day' WHERE id=$1", running)
		for range 2 {
			if err := server.positionExecution.store.FinishPositionRun(running, "completed", 2); err != nil {
				t.Fatal(err)
			}
		}
		var legacyCount int
		if err := db.QueryRow("SELECT COALESCE(sum(units),0) FROM " + schema + ".greeting_quota_entries WHERE attempt_id LIKE 'legacy:%'").Scan(&legacyCount); err != nil || legacyCount != 2 {
			t.Fatalf("升级前的任务未正确计数 %d %v", legacyCount, err)
		}
		if err := server.positionExecution.store.ClaimPositionStart("start-diagnostics@example.com", running); err != nil {
			t.Fatal(err)
		}
	}

	if running == "" || conflicts != 1 {
		t.Fatalf("同账号两个设备应只允许一个启动：%+v", results)
	}
	logs := fmt.Sprintf(`{"logs":[{"timestamp":%q,"category":"错误","is_error":true,"message":"猎聘选岗失败","action":"platform","step":"greet_candidate","status":"failed","output":{"greeting_job_diagnostic":{"stage":"click_and_verify","recent_scrolls":[{"observed_y_delta":133}],"click":{"rendered_count":3,"same_display_title_after_failure":1}}}}]}`, time.Now().UTC().Format(time.RFC3339Nano))
	logPath := "/api/positions/" + running + "/logs"
	req := httptest.NewRequest(http.MethodPut, logPath, bytes.NewBufferString(logs))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	routes.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("诊断日志没进入云端接口：%d %s", res.Code, res.Body)
	}
	read := httptest.NewRequest(http.MethodGet, logPath, nil)
	read.Header.Set("Authorization", "Bearer "+token)
	result := httptest.NewRecorder()
	routes.ServeHTTP(result, read)
	stored := result.Body.String()
	if result.Code != 200 || !strings.Contains(stored, "observed_y_delta") || !strings.Contains(stored, "same_display_title_after_failure") {
		t.Fatalf("Redis 缺少滚动或定位明细：%s", stored)
	}
	share := postPositionExecutionForTest(t, routes, token, logPath+"/share", `{}`)
	var grant struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(share.Body.Bytes(), &grant); share.Code != 200 || err != nil || grant.Token == "" {
		t.Fatalf("创建诊断分享失败：%d %v %s", share.Code, err, share.Body)
	}
	public := httptest.NewRecorder()
	routes.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/api/public/position-log-shares/"+grant.Token, nil))
	if public.Code != 200 || !strings.Contains(public.Body.String(), "greeting_job_diagnostic") || !strings.Contains(public.Body.String(), "observed_y_delta") {
		t.Fatalf("诊断分享丢失数据库明细：%d %s", public.Code, public.Body)
	}
}
