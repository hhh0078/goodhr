// 本文件验证在线简历的代码框解析、真实重试记录、敏感数据过滤和账号隔离。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestProfileTraceAndJSON 验证只接受单独的JSON对象，保留真实错误格式，屏蔽姓名、正文和图片。
func TestProfileTraceAndJSON(t *testing.T) {
	object := `{"raw_text":"完整履历13911112222","candidate_name":"某某某","age":null}`
	fenced := "```json\n" + object + "\n```"
	raw := []byte(serverAIEnvelope(fenced, false))
	wire, err := readAIWire(unwrapOnlineProfileJSON(raw))
	if err != nil || wire.Content != object || wire.Prompt != 10 {
		t.Fatal(wire, err)
	}
	for _, bad := range []string{"前言" + fenced, fenced + "多余说明", fenced + fenced, "```json\n{\n```"} {
		data := serverAIEnvelope(bad, false)
		if string(unwrapOnlineProfileJSON([]byte(data))) != data {
			t.Fatal("误接收错误返回")
		}
	}
	trace := onlineProfileTrace{}
	trace.record(serverAIAttemptEvent{ServerAttempt: 1, Model: "actual", HTTPStatus: 200}, []byte(`{"messages":[{"role":"system","content":"JSON KEY_SECRET"},{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,PRIVATE_IMAGE"}}]}]}`), raw, "KEY_SECRET")
	b, _ := json.Marshal(trace)
	for _, secret := range []string{"某某某", "完整履历", "13911112222", "PRIVATE_IMAGE", "KEY_SECRET"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("脱敏遗漏", secret)
		}
	}
	if !strings.Contains(string(b), "actual") || !strings.Contains(string(b), "```json") || !strings.Contains(string(b), "raw_text") {
		t.Fatal("未保留结构")
	}
}

// TestProfileTraceLogHTTP 验证只有同一用户、同一运行的请求能读到脱敏诊断，失败项可直接展开。
func TestProfileTraceLogHTTP(t *testing.T) {
	_, routes, token, db := runtimeAIHTTPFixture(t)
	raw, err := os.ReadFile("../../db/migrations/0129_auto_reply_logs.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO auto_reply_state_owners(tenant_id,user_id) VALUES($1,$2)", runtimeAITenantForTest, runtimeAIOwnerForTest); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"start", "end"} {
		_, err = db.Exec(`INSERT INTO auto_reply_cloud_entities(tenant_id,user_id,kind,id,payload,revision,sequence,updated_at,parents)
        VALUES($1,$2,'runtime_events',$3,jsonb_build_object('run_id','test-run','title','ai_request_attempt','ai_request_attempt',jsonb_build_object('phase',$3::text,'layer','client','operation','AI 在线简历识别','client_request_id','airq_test')),1,1,'','{}')`, runtimeAITenantForTest, runtimeAIOwnerForTest, phase)
		if err != nil {
			t.Fatal(err)
		}
	}
	trace := onlineProfileTrace{Attempts: []profileExchange{{Attempt: 1, Response: "json-format", Request: json.RawMessage(`{"model":"actual"}`)}}}
	for _, email := range []string{"other@example.com", runtimeAIEmailForTest} {
		trace.save(db, email, "airq_test")
		req := httptest.NewRequest("GET", "/api/auto-reply/logs", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), "json-format") != (email == runtimeAIEmailForTest) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

// TestProfileProxyRoundTrip 覆盖内置代理的单次调用、返回解包、计费数据及普通请求隔离。
func TestProfileProxyRoundTrip(t *testing.T) {
	calls := 0
	service, _ := embeddingFixture(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("X-GoodHR-Online-Profile") != "" {
			t.Error("私有标识传给了上游")
		}
		raw := serverAIEnvelope("```json\n{\"raw_text\":\"示例\"}\n```", false)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(raw))}, nil
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/ai-compatible/v1/chat/completions", strings.NewReader(`{"model":"first-model","stream":true,"response_format":{"type":"json_object"},"messages":[{"role":"system","content":"请逐行输出JSON"}]}`))
	req.Header.Set("Authorization", "Bearer embedding-user-key")
	req.Header.Set("X-GoodHR-Online-Profile", "1")
	w := httptest.NewRecorder()
	service.CompatibleChat(w, req)
	wire, err := readAIWire(w.Body.Bytes())
	if err != nil || w.Code != 200 || calls != 1 || wire.Content != `{"raw_text":"示例"}` || wire.Prompt != 10 {
		t.Fatal(w.Code, calls, wire, err)
	}
}
