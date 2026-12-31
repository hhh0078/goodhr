// 本文件在隔离 PostgreSQL 及模拟服务中验证自动回复工作台、试答、收件邮箱和多岗位复用。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/cloudruntime"
)

// runReplyAction 用合成登录身份访问指定处理器，不连接招聘浏览器或第三方服务。
func runReplyAction(t *testing.T, handler http.HandlerFunc, method, path string, body any, code int) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	r.Header.Set("Authorization", "Bearer rollout-web-token")
	w := httptest.NewRecorder()
	handler(w, r)
	if w.Code != code {
		t.Fatalf("%s %s 应为 %d，得到 %d %s", method, path, code, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// TestReplyCustomFAQ 校验题目上限、重复检测、空白处理及与静默和移除话术的兼容性。
func TestReplyCustomFAQ(t *testing.T) {
	for _, bad := range []map[string]string{
		{"custom:？": ""}, {"custom:每周休几天?": "重复"}, {"custom:AB？": "", "custom:a b": "重复"},
		{"custom:带\n回车": "不行"}, {"custom:测试": "回答\n换行"}, {"custom:" + strings.Repeat("长", 101): "超长"},
		{"custom:测试": strings.Repeat("长", 301)}, {"unknown": "未知"},
	} {
		if validateReplyAnswers(bad) == nil {
			t.Fatalf("非法问题被接受: %v", bad)
		}
	}
	faq := map[string]string{"hours": " "}
	for i := 1; i <= maxCustomQuestions; i++ {
		faq["custom:"+strings.Repeat("问", i)] = " "
	}
	if validateReplyAnswers(faq) != nil || len(faq) != maxCustomQuestions || withReplyAnswers("原文", faq) != "原文" {
		t.Fatal("空白题目进入运行资料或保存失败")
	}
	faq["custom:新增"] = "超过限制"
	if validateReplyAnswers(faq) == nil {
		t.Fatal("缺少题目上限")
	}
	lib := emptyPhraseLibrary()
	silent, removed := lib.Phrases[1], lib.Phrases[2]
	silent.Content = ""
	removed.Deleted, removed.Content = true, ""
	cfg := PositionAutoReplyConfig{FAQ: map[string]string{"custom:B": "第二个", "custom:A": "第一个"}, PhraseOverrides: []ReplyPhrase{silent, removed}}
	if err := prepareReplyOverrides(&cfg, nil, lib); err != nil {
		t.Fatal(err)
	}
	snapshot := cfg.forAgent()
	if !strings.HasSuffix(snapshot.PositionDescription, "问：A　答：第一个\n问：B　答：第二个") || len(snapshot.Phrases) != 3 || snapshot.Phrases[1].Content != "" || !snapshot.Phrases[2].Deleted || snapshot.Phrases[2].Content != "" {
		t.Fatalf("问答顺序或静默和移除话术错误: %+v", snapshot)
	}
}

// TestReplyCustomLimit 检查保存问答、编辑话术和修改岗位说明均不能静默截掉自定义答案。
func TestReplyCustomLimit(t *testing.T) {
	f, _, _ := newQuestionMailFixture(t)
	ctx := context.Background()
	const email = "fact-hr@example.test"
	answers := map[string]string{"custom:需要自备电脑吗？": "公司提供电脑"}
	cfg, err := f.store.GetPositionAutoReplyConfig(ctx, f.tenant, f.pos)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`UPDATE position_auto_reply_configs SET faq_answers='{"custom:需要自备电脑吗？":"公司提供电脑"}' WHERE position_id=$1`, f.pos); err != nil {
		t.Fatal(err)
	}
	cfg.PhraseOverrides = []ReplyPhrase{{ID: "job_project", Category: "入职", Title: "原有话术", Scene: "入职时", Content: "欢迎加入"}}
	saved, err := f.store.SavePositionAutoReplyConfig(ctx, email, cfg, cfg.Version)
	if err != nil || saved.FAQ["custom:需要自备电脑吗？"] != "公司提供电脑" {
		t.Fatal("保存话术丢失已填问答", err)
	}
	saved.PositionDescription = strings.Repeat("岗", 20000)
	saved, err = f.store.SavePositionAutoReplyConfig(ctx, email, saved, saved.Version)
	if err != nil || saved.forAgent().PositionDescription != withReplyAnswers(strings.Repeat("岗", 20000), answers) {
		t.Fatal("长岗位说明没有完整保留末尾的问答", err)
	}
	saved.PositionDescription += "超"
	if _, err = f.store.SavePositionAutoReplyConfig(ctx, email, saved, saved.Version); err == nil {
		t.Fatal("原有岗位说明填写上限失效")
	}
}

// TestReplyWorkspaceAtomic 验证遗漏、越权、版本冲突及开关撤销，旧正文和显式问答分别存放。
func TestReplyWorkspaceAtomic(t *testing.T) {
	f, s, _ := newQuestionMailFixture(t)
	ctx := context.Background()
	if _, err := f.db.Exec(`ALTER TABLE positions ADD COLUMN IF NOT EXISTS is_open BOOLEAN DEFAULT true,ADD COLUMN IF NOT EXISTS automation_configured BOOLEAN DEFAULT true,ADD COLUMN IF NOT EXISTS ai_config JSONB DEFAULT '{}'`); err != nil {
		t.Fatal(err)
	}
	var second string
	if err := f.db.QueryRow("INSERT INTO positions(user_id,name) VALUES($1,'课程助教') RETURNING id", f.user).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`WITH colleague AS(INSERT INTO users(tenant_id,email) VALUES($1,'other@example.test') RETURNING id)
 INSERT INTO positions(user_id,name) SELECT id,'不应读到' FROM colleague`, f.tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO positions(user_id,name,is_open,automation_configured) VALUES($1,'已关闭',false,true),($1,'未配置平台',true,false)`, f.user); err != nil {
		t.Fatal(err)
	}
	const path = "/api/auto-reply/workspace"
	var response struct {
		Jobs []replyWorkspaceJob `json:"jobs"`
	}
	raw := runReplyAction(t, s.Workspace, "GET", path, nil, 200)
	if err := json.Unmarshal([]byte(raw), &response); err != nil || len(response.Jobs) != 2 || strings.Contains(raw, "不应读到") {
		t.Fatal(raw, err)
	}
	first := map[string]any{"id": f.pos, "version": 1, "enabled": true, "company_profile_id": f.company, "faq_answers": map[string]string{"rest": " 周末双休 ", "custom:提供班车吗？": " 有，地铁口接送 ", "custom:能带宠物吗？": ""}}
	next := map[string]any{"id": second, "version": 0, "enabled": true, "company_profile_id": f.company, "faq_answers": map[string]string{"hours": "朝九晚五"}}
	body := map[string]any{"platform_id": "liepin", "jobs": []any{first}}
	runReplyAction(t, s.Workspace, "PUT", path, body, 409)
	body["jobs"] = []any{first, next}
	next["version"] = 1
	runReplyAction(t, s.Workspace, "PUT", path, body, 409)
	next["version"] = 0
	next["company_profile_id"] = f.tenant
	runReplyAction(t, s.Workspace, "PUT", path, body, 403)
	next["company_profile_id"] = f.company
	next["faq_answers"] = map[string]string{"hidden": "拒绝"}
	runReplyAction(t, s.Workspace, "PUT", path, body, 400)
	next["faq_answers"] = map[string]string{"hours": "朝九晚五"}
	runReplyAction(t, s.Workspace, "PUT", path, body, 200)
	runReplyAction(t, s.Workspace, "PUT", path, body, 409)
	cfg, err := f.store.GetPositionAutoReplyConfig(ctx, f.tenant, f.pos)
	if err != nil || cfg.Version != 2 || cfg.PositionDescription != "原有岗位职责" || cfg.FAQ["rest"] != "周末双休" || cfg.FAQ["custom:提供班车吗？"] != "有，地铁口接送" || !strings.Contains(cfg.forAgent().PositionDescription, "问：提供班车吗？　答：有，地铁口接送") || strings.Contains(cfg.forAgent().PositionDescription, "宠物") || !strings.Contains(cfg.forAgent().PositionDescription, "每周休息安排：周末双休") || cfg.forAgent().FAQ != nil {
		t.Fatal("问答快照不正确", cfg, err)
	}
	first["version"] = 2
	next["version"] = 1
	next["enabled"] = false
	runReplyAction(t, s.Workspace, "PUT", path, body, 200)
	other, err := f.store.GetPositionAutoReplyConfig(ctx, f.tenant, second)
	if err != nil || other.Enabled || other.FAQ["hours"] != "朝九晚五" {
		t.Fatal("撤销选择未保留问答", other, err)
	}
	q, _, err := f.store.beginQuestionAnswer(ctx, f.tenant, f.pos, f.question.ID, "周一面试", f.question.Version)
	if err != nil {
		t.Fatal(err)
	}
	material, err := f.store.questionFactContext(ctx, f.tenant, f.pos)
	if err != nil {
		t.Fatal(err)
	}
	const fact = "周一面试。"
	q, err = f.store.finishQuestionAnswer(ctx, f.tenant, f.pos, q.ID, q.Version, f.company, "position", fact, "", material)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE positions SET is_open=false WHERE id=$1", f.pos); err != nil {
		t.Fatal(err)
	}
	if pending, err := f.store.pendingAnswers(ctx, f.tenant, f.user, "device", "liepin", "account"); err != nil || len(pending) > 0 {
		t.Fatal("关闭岗位不应再对外补答", pending, err)
	}
	if _, err = f.db.Exec("UPDATE positions SET is_open=true WHERE id=$1", f.pos); err != nil {
		t.Fatal(err)
	}
	if pending, err := f.store.pendingAnswers(ctx, f.tenant, f.user, "device", "liepin", "account"); err != nil || len(pending) != 1 {
		t.Fatal("已选岗位应有一条补答", pending, err)
	}
	const shared = "/api/auto-reply/supplements"
	facts := runReplyAction(t, s.Supplements, "GET", shared, nil, 200)
	if !strings.Contains(facts, fact) || strings.Contains(facts, "候选人") {
		t.Fatal(facts)
	}
	target := map[string]any{"id": second, "version": other.Version}
	copyBody := map[string]any{"id": q.ID, "version": q.Version, "targets": []any{target}}
	if _, err = f.db.Exec("UPDATE position_auto_reply_configs SET company_profile_id=NULL WHERE position_id=$1", second); err != nil {
		t.Fatal(err)
	}
	runReplyAction(t, s.Supplements, "POST", shared, copyBody, 409)
	if _, err = f.db.Exec("UPDATE position_auto_reply_configs SET company_profile_id=$2 WHERE position_id=$1", second, f.company); err != nil {
		t.Fatal(err)
	}
	runReplyAction(t, s.Supplements, "POST", shared, copyBody, 200)
	runReplyAction(t, s.Supplements, "POST", shared, copyBody, 409)
	target["version"] = other.Version + 1
	runReplyAction(t, s.Supplements, "POST", shared, copyBody, 200)
	other, err = f.store.GetPositionAutoReplyConfig(ctx, f.tenant, second)
	if err != nil || other.Enabled || strings.Count(other.PositionDescription, fact) != 1 || other.FAQ["hours"] != "朝九晚五" {
		t.Fatal("复用改变其它资料或重复写入", err, other)
	}
	if _, err = f.db.Exec("UPDATE position_auto_reply_configs SET position_description='' WHERE position_id=$1", f.pos); err != nil {
		t.Fatal(err)
	}
	runReplyAction(t, s.Supplements, "POST", shared, copyBody, 409)
}

// TestReplyWorkspacePreview 验证试答仅使用公开资料，用户草稿不写入正式岗位。
func TestReplyWorkspacePreview(t *testing.T) {
	f, s, _ := newQuestionMailFixture(t)
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "example", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	calls := 0
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		var payload struct{ Messages []AIMsg }
		var question struct {
			History  []replyPreviewTurn `json:"前几轮模拟问答"`
			Question string             `json:"候选人提问"`
		}
		if json.Unmarshal(b, &payload) != nil || len(payload.Messages) != 3 ||
			json.Unmarshal([]byte(payload.Messages[2].Content), &question) != nil ||
			question.Question != "休几天？" || len(question.History) != 1 || question.History[0].Answer != "只是假设" {
			t.Fatal("本轮提问和之前的模拟对话应单独传入")
		}
		public := payload.Messages[1].Content
		if !strings.Contains(public, "提供班车吗") || !strings.Contains(public, "地铁口接送") || strings.Contains(public, "带宠物") || !strings.Contains(public, "周末双休") || !strings.Contains(public, "原有岗位职责") ||
			strings.Contains(public, "只是假设") || strings.Contains(public, "休几天？") {
			t.Error("岗位事实应包含公开说明与非空问答，不包含模拟对话")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"双休"}}]}`))}, nil
	})
	path := "/api/auto-reply/positions/" + f.pos + "/preview"
	body := map[string]any{"version": 1, "company_profile_id": f.company, "question": "休几天？", "faq_answers": map[string]string{"rest": "周末双休", "custom:提供班车吗？": "地铁口接送", "custom:能带宠物吗？": ""}}
	body["history"] = []replyPreviewTurn{{Question: "有额外假期吗？", Answer: "只是假设"}}
	if raw := runReplyAction(t, s.Position, "POST", path, body, 200); !strings.Contains(raw, "双休") {
		t.Fatal(raw)
	}
	body["version"] = 0
	runReplyAction(t, s.Position, "POST", path, body, 409)
	cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, f.pos)
	if err != nil || calls != 1 || len(cfg.FAQ) != 0 || cfg.Version != 1 {
		t.Fatal("试答影响真实配置", calls, cfg.Version, err)
	}
}

// TestReplyPreviewMatchesAgentSnapshot 对照真实岗位快照和试答请求，覆盖长正文、已保存问答、公开联系方式及显式清空。
func TestReplyPreviewMatchesAgentSnapshot(t *testing.T) {
	f, s, machine := newQuestionMailFixture(t)
	const email = "fact-hr@example.test"
	s.subscriptions.(*MemorySubscriptionStore).items[email] = Subscription{MemberType: memberTypePlus, ExpiresAt: time.Now().Add(time.Hour)}
	jd := strings.Repeat("岗", 19996) + "岗位末尾"
	overview := strings.Repeat("公", 9996) + "公司末尾"
	extra := strings.Repeat("补", 9996) + "补充末尾"
	if _, err := f.db.Exec(`UPDATE tenant_company_profiles SET overview=$2,extra_info=$3,contact='recruit@example.test' WHERE id=$1`, f.company, overview, extra); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE position_auto_reply_configs SET position_description=$2,faq_answers='{"custom:有班车吗？":"园区东门发车"}',ai_note='称呼用亲' WHERE position_id=$1`, f.pos, jd); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/auto-reply/agent/positions/"+f.pos+"/snapshot", nil)
	req.Header.Set("Authorization", "Bearer rollout-web-token")
	req.Header.Set("X-GoodHR-Machine-ID", machine)
	w := httptest.NewRecorder()
	s.Agent(w, req)
	if w.Code != 200 {
		t.Fatalf("真实快照读取失败：%d %s", w.Code, w.Body.String())
	}
	fixed, err := cloudruntime.ReplyPositionPrompt(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{jd, overview, extra, "园区东门发车", "验收公司", "recruit@example.test", "request_resume"} {
		if !strings.Contains(fixed, want) {
			t.Fatal("岗位快照缺少当前正文、问答、话术或公开公司资料")
		}
	}
	for _, private := range []string{f.tenant, f.pos, f.company, f.user, "称呼用亲", "开发工程师"} {
		if strings.Contains(fixed, private) {
			t.Fatal("内部字段混入了对外资料")
		}
	}
	store := NewMemoryAIConfigStore()
	if _, err = store.SaveUserConfig(email, AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "example", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	calls := 0
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Messages []AIMsg
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || len(payload.Messages) != 3 || payload.Tools != nil {
			t.Fatal("试答应仅包含三段文字", err)
		}
		system, job, turn := payload.Messages[0].Content, payload.Messages[1].Content, payload.Messages[2].Content
		if !strings.HasPrefix(system, cloudruntime.ReplyFactRules) || !strings.Contains(system, "称呼用亲") || !strings.Contains(turn, "几点发车") || strings.Contains(turn, "岗位末尾") {
			t.Fatal("共同规则、备注或提问位置错误")
		}
		if calls == 0 && job != fixed {
			t.Fatal("相同岗位的试答和正式快照未使用完全相同的资料")
		}
		if calls == 1 && (strings.Contains(job, "园区东门发车") || !strings.Contains(job, jd)) {
			t.Fatal("显式清空的问答仍进入试答，或岗位原文丢失")
		}
		calls++
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"我确认一下。"}}]}`))}, nil
	})
	path := "/api/auto-reply/positions/" + f.pos + "/preview"
	body := map[string]any{"question": "几点发车？", "version": 1, "company_profile_id": f.company}
	runReplyAction(t, s.Position, "POST", path, body, 200)
	body["faq_answers"] = map[string]string{}
	runReplyAction(t, s.Position, "POST", path, body, 200)
	if calls != 2 {
		t.Fatalf("收到%d次试答请求", calls)
	}
}

// TestReplyPreviewQuestions 验证出题只用公开草稿，一次返回整组，服务端不自动试答也不写入真实岗位。
func TestReplyPreviewQuestions(t *testing.T) {
	f, s, _ := newQuestionMailFixture(t)
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "example", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	questions := make([]string, previewQuestionCount)
	for i := range questions {
		questions[i] = fmt.Sprintf(" 第%d个班次几点开始？ ", i+1)
	}
	calls := 0
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(b), "json_object") || !strings.Contains(string(b), "课程招生") || !strings.Contains(string(b), "双休") ||
			strings.Contains(string(b), "内部备注") || strings.Contains(string(b), "联系方式样例") {
			t.Error("出题没有按当前岗位公开草稿和结构化格式请求")
		}
		content, _ := json.Marshal(map[string]any{"questions": questions})
		raw, _ := json.Marshal(string(content))
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":` + string(raw) + `}}]}`))}, nil
	})
	path := "/api/auto-reply/positions/" + f.pos + "/preview"
	body := map[string]any{"version": 1, "company_profile_id": f.company, "generate_questions": true,
		"profile": replyDraftCompany{ID: f.company, Name: "教育公司", Contact: "联系方式样例"}, "position_description": "课程招生",
		"ai_note": "内部备注", "faq_answers": map[string]string{"rest": "双休"}}
	var out struct {
		Questions []string `json:"questions"`
	}
	raw := runReplyAction(t, s.Position, http.MethodPost, path, body, 200)
	if json.Unmarshal([]byte(raw), &out) != nil || len(out.Questions) != 20 || out.Questions[19] != "第20个班次几点开始？" || calls != 1 {
		t.Fatal("出题数量或顺序不正确", calls, raw)
	}
	for _, invalid := range []string{"第 1 个班次几点开始?", " ", strings.Repeat("问", 501), "两行\n问题"} {
		questions[19] = invalid
		runReplyAction(t, s.Position, http.MethodPost, path, body, 502)
	}
	questions = questions[:19]
	runReplyAction(t, s.Position, http.MethodPost, path, body, 502)
	body["question"] = "同时试答"
	runReplyAction(t, s.Position, http.MethodPost, path, body, 400)
	delete(body, "question")
	body["version"] = 0
	runReplyAction(t, s.Position, http.MethodPost, path, body, 409)
	cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, f.pos)
	if err != nil || calls != 6 || cfg.Version != 1 || len(cfg.FAQ) != 0 || cfg.PositionDescription == "课程招生" {
		t.Fatal("出题修改了岗位或执行了额外请求", calls, err)
	}
}

// TestReplyArchiveReason 区分未形成事实、无效返回和可用答复，保留失败输入且允许重新提交。
func TestReplyArchiveReason(t *testing.T) {
	f, s, _ := newQuestionMailFixture(t)
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "mock", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	path := "/api/auto-reply/positions/" + f.pos + "/questions/reply"
	q := f.question
	for _, tc := range []struct{ answer, content, expected string }{
		{"测试", `{"publish_target":"","fact":""}`, "还没看出明确答案"},
		{"地址在南区", `{"other":"invalid"}`, "AI 返回的内容不完整"},
		{"地址在南区", `{"publish_target":"company","fact":"办公地址在南区。"}`, ""},
	} {
		s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(request), "json_object") {
				t.Error("未指定结构化返回")
			}
			content, _ := json.Marshal(tc.content)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":` + string(content) + `}}]}`))}, nil
		})
		raw := runReplyAction(t, s.Position, "POST", path, map[string]any{"id": q.ID, "version": q.Version, "answer": tc.answer, "position_only": true}, 200)
		var out struct{ Question replyQuestion }
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		q = out.Question
		if q.Answer != tc.answer || (tc.expected != "" && (q.Status != "failed" || !strings.Contains(q.Error, tc.expected))) || (tc.expected == "" && (q.Status != "resolved" || q.Error != "")) {
			t.Fatalf("答复状态或原因不符 %s", raw)
		}
	}
}

// TestReplyMailboxIdentity 验证原邮箱直接使用，验证码只能用一次，换绑不更改登录邮箱及未验证的收件地址。
func TestReplyMailboxIdentity(t *testing.T) {
	f, s, _ := newQuestionMailFixture(t)
	mailer := &questionMailRecorder{}
	s.mailer = mailer
	s.auth.systemConfigs = s.systemConfigs
	if err := s.systemConfigs.Save(SystemConfig{ConfigKey: "system.app_config", ConfigValue: `{"email_domain_whitelist":["qq.com"]}`, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/auto-reply/mailbox"
	const login = "fact-hr@example.test"
	if raw := runReplyAction(t, s.Mailbox, "GET", path, nil, 200); !strings.Contains(raw, login) {
		t.Fatal(raw)
	}
	in := map[string]string{"action": "send", "email": "fake@example.test"}
	runReplyAction(t, s.Mailbox, "POST", path, in, 400)
	in["email"] = "test-only@qq.com"
	runReplyAction(t, s.Mailbox, "POST", path, in, 200)
	runReplyAction(t, s.Mailbox, "POST", path, in, 400)
	code := regexp.MustCompile("[0-9]{6}").FindString(mailer.plain)
	if code == "" || mailer.calls != 1 || mailer.email != in["email"] {
		t.Fatal("模拟邮件内容错误")
	}
	in["action"] = "verify"
	in["code"] = "wrong"
	runReplyAction(t, s.Mailbox, "POST", path, in, 400)
	if raw := runReplyAction(t, s.Mailbox, "GET", path, nil, 200); !strings.Contains(raw, login) {
		t.Fatal(raw)
	}
	in["code"] = code
	runReplyAction(t, s.Mailbox, "POST", path, in, 200)
	runReplyAction(t, s.Mailbox, "POST", path, in, 400)
	if raw := runReplyAction(t, s.Mailbox, "GET", path, nil, 200); !strings.Contains(raw, in["email"]) {
		t.Fatal(raw)
	}
	wx := "synthetic@" + wechatAccountDomain
	if _, err := f.db.Exec("INSERT INTO users(tenant_id,email) VALUES($1,$2)", f.tenant, wx); err != nil {
		t.Fatal(err)
	}
	if address, err := f.store.replyMailbox(context.Background(), f.tenant, wx); err != nil || address != "" {
		t.Fatal("微信内部账号不能作为收件地址", address, err)
	}
}
