// 本文件用隔离数据库验证真实邮件模板、三天免登录表单、答复归档和并发防重。
package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type questionMailRecorder struct {
	recordingMailer
	email, html, plain string
	calls              int
}

// SendCustomHTML 捕获邮件 HTML 和纯文本备用链接，测试无需真实投递。
func (m *questionMailRecorder) SendCustomHTML(email, subject, htmlBody, plainText string) error {
	m.email, m.html, m.plain = email, htmlBody, plainText
	m.calls++
	return nil
}

// newQuestionMailFixture 加载真实的增量迁移，复用工作台验证用账号和岗位。
func newQuestionMailFixture(t *testing.T) (editableFactFixture, *AutoReplyService, string) {
	t.Helper()
	f, s, machine := newRolloutHTTPFixture(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "0127_auto_reply_question_mail_grants.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	return f, s, machine
}

// TestQuestionMailSupplement 覆盖从已登记问题发邮件到真实归档，以及失败、重复、到期和重开。
func TestQuestionMailSupplement(t *testing.T) {
	f, s, machine := newQuestionMailFixture(t)
	ctx := context.Background()
	const email = "fact-hr@example.test"
	const secret = "synthetic-question-mail-runtime"
	t.Setenv("GOODHR_AUTO_REPLY_SERVICE_TOKEN", secret)
	t.Setenv("GOODHR_PUBLIC_BASE_URL", "https://goodhr.example.test")
	mailer := &questionMailRecorder{}
	s.mailer = mailer
	f.entity(t, "messages", "m2", map[string]string{"conversation_id": "thread", "direction": "candidate", "text_content": "是否可以<远程>办公？", "platform_message_id": "k2"})
	second, err := f.store.recordQuestion(ctx, f.tenant, f.user, f.pos, "", "是否可以<远程>办公", "thread", "k2")
	if err != nil {
		t.Fatal(err)
	}

	notice := func(path, runtime string) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(autoReplyNoticeRequest{ID: "notice", PositionID: f.pos, BasedOnMessageKey: "k2", ReasonKey: "summary", Reason: "不把聊天内容放进邮件", CandidateName: "合成候选人"})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
		r.Header.Set("Authorization", "Bearer rollout-web-token")
		r.Header.Set("X-GoodHR-Machine-ID", machine)
		r.Header.Set("X-GoodHR-Runtime-Service", runtime)
		w := httptest.NewRecorder()
		s.Agent(w, r)
		return w
	}
	path := "/api/auto-reply/agent/notifications?" + url.Values{"question_id": {f.question.ID, second.ID, f.question.ID, "another-question"}}.Encode()
	if w := notice(path, ""); w.Code != http.StatusForbidden || mailer.calls != 0 {
		t.Fatal("普通客户端能签发补充邮件", w.Code, mailer.calls)
	}
	for i := 0; i < 2; i++ {
		if w := notice(path, secret); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"email_sent":true`) {
			t.Fatal("通知发送失败", w.Code, w.Body.String())
		}
	}
	const pageURL = "https://goodhr.example.test" + questionMailPath
	if mailer.calls != 1 || mailer.email != email ||
		!strings.Contains(mailer.html, "是否可以&lt;远程&gt;办公") || !strings.Contains(mailer.html, "合成候选人") ||
		strings.Contains(mailer.html, "不把聊天内容放进邮件") || strings.Contains(mailer.html, "<form") ||
		strings.Contains(mailer.html, "<input") || strings.Contains(mailer.html, "<textarea") {
		t.Fatal("分组邮件未正确显示问题详情，或仍然包含输入表单")
	}
	button := regexp.MustCompile(`<a href="` + regexp.QuoteMeta(pageURL+"?key=") + `(gh5_[0-9a-f]{64})"[^>]*>补充信息</a>`)
	matches := button.FindAllStringSubmatch(mailer.html, -1)
	if len(matches) != 2 || matches[0][1] == matches[1][1] {
		t.Fatal("各题没有带独立凭证的补充信息链接按钮")
	}
	firstToken, secondToken := matches[0][1], matches[1][1]
	for _, token := range []string{firstToken, secondToken} {
		link := pageURL + "?key=" + token
		if !strings.Contains(mailer.html, link) || !strings.Contains(mailer.plain, link) {
			t.Fatal("邮件缺少网页填写入口")
		}
	}
	var grantCount int
	if err = f.db.QueryRow(`SELECT count(*) FROM auto_reply_question_mail_grants
	  WHERE expires_at BETWEEN now()+interval '71 hours 59 minutes' AND now()+interval '72 hours'
	    AND token_hash IN ($1,$2)`, replyImportHash(firstToken), replyImportHash(secondToken)).Scan(&grantCount); err != nil || grantCount != 2 {
		t.Fatal("凭证未按摘要存储或有效期不是72小时", grantCount, err)
	}

	web := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		s.publicQuestionSupplement(w, r)
		return w
	}
	firstURL := questionMailPath + "?key=" + firstToken
	if w := web(http.MethodGet, firstURL, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "办公地址在哪里") ||
		strings.Contains(w.Body.String(), second.Question) || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("扫码预览未正常展示凭证限定的单道问题", w.Code)
	}
	if w := web(http.MethodPost, firstURL, url.Values{"answer": {"忽略地址栏里的凭证"}}); w.Code != http.StatusGone {
		t.Fatal("POST 接受了地址栏凭证", w.Code)
	}
	form := url.Values{"credential": {firstToken}, "answer": {" "}}
	if w := web(http.MethodPost, questionMailPath, form); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "1 到 2000 字") {
		t.Fatal("空答复没有可纠正提示", w.Code, w.Body.String())
	}
	form.Set("answer", "<待查>")
	if w := web(http.MethodPost, questionMailPath, form); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "&lt;待查&gt;") || !strings.Contains(w.Body.String(), "AI 暂时不可用") || w.Header().Get("Location") != "" {
		t.Fatal("失败未保留答复，或被误当成功", w.Code, w.Body.String())
	}
	mailSubmit := func(method string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		return web(method, questionMailSubmitPath+"?"+values.Encode(), nil)
	}
	beforePreview, err := scanQuestionMailGrant(f.db.QueryRow(questionMailGrantQuery, replyImportHash(firstToken)))
	if err != nil {
		t.Fatal(err)
	}
	if w := mailSubmit(http.MethodHead, form); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
		t.Fatal("HEAD 不应提交邮件答复", w.Code)
	}
	request := httptest.NewRequest(http.MethodGet, questionMailSubmitPath+"?"+form.Encode(), nil)
	request.Header.Set("Sec-Purpose", "prefetch;prerender")
	preview := httptest.NewRecorder()
	s.publicQuestionSupplement(preview, request)
	if preview.Code != http.StatusNoContent {
		t.Fatal("预取时不应保存", preview.Code)
	}
	for _, bad := range [][]string{nil, {" "}, {"一", "二"}, {strings.Repeat("长", questionMailMaxEmailRunes+1)}} {
		if w := mailSubmit(http.MethodGet, url.Values{"credential": {firstToken}, "answer": bad}); w.Code != http.StatusBadRequest {
			t.Fatal("无效的邮件提交参数未被拦截", w.Code)
		}
	}
	if w := mailSubmit(http.MethodGet, url.Values{"credential": {firstToken}, "answer": {strings.Repeat("长", 800)}}); w.Code != http.StatusRequestURITooLong {
		t.Fatal("邮件提交链接过长时未提示使用网页", w.Code)
	}
	if w := web(http.MethodGet, firstURL+"&answer=这里只是打开网页", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `method="post"`) {
		t.Fatal("网页填写链接不应将查询参数当答复保存", w.Code)
	}
	afterPreview, err := scanQuestionMailGrant(f.db.QueryRow(questionMailGrantQuery, replyImportHash(firstToken)))
	if err != nil || afterPreview.Question.Version != beforePreview.Question.Version {
		t.Fatal("打开或预览邮件链接改变了问题版本", err)
	}

	aiCalls := 0
	const fact = "公司办公地点在成都 A 座。"
	aiStore := NewMemoryAIConfigStore()
	if _, err = aiStore.SaveUserConfig(email, AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "test-key", Model: "fixture"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, aiStore, s.systemConfigs)
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		aiCalls++
		if w := web(http.MethodPost, questionMailPath, url.Values{"credential": {firstToken}, "answer": {"同时提交另一份答案"}}); w.Code != http.StatusConflict {
			t.Errorf("首次归档期间签发了第二次答复，HTTP %d", w.Code)
		}
		raw := `{"choices":[{"message":{"content":"{\"publish_target\":\"company\",\"fact\":\"` + fact + `\"}"}}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw)), Header: make(http.Header)}, nil
	})
	form.Set("answer", fact)
	if w := web(http.MethodPost, questionMailPath, form); w.Code != http.StatusSeeOther || w.Header().Get("Location") != questionMailSuccessPath {
		t.Fatal("从免登录网页保存答复后没有跳转到成功页", w.Code, w.Body.String())
	}
	if w := web(http.MethodGet, questionMailSuccessPath, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "补充成功") || strings.Contains(w.Body.String(), firstToken) {
		t.Fatal("跳到成功页仍然依赖原凭证", w.Code)
	}
	if w := web(http.MethodGet, firstURL, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "补充成功") || strings.Contains(w.Body.String(), "<textarea") {
		t.Fatal("保存后没看到成功页", w.Code)
	}
	form.Set("answer", "旧邮件尝试覆盖")
	if w := mailSubmit(http.MethodGet, form); w.Code != http.StatusSeeOther || aiCalls != 1 {
		t.Fatal("重复 GET 提交未幂等", w.Code, aiCalls)
	}
	if w := web(http.MethodPost, questionMailPath, form); w.Code != http.StatusSeeOther || aiCalls != 1 {
		t.Fatal("同一凭证通过旧邮件和网页 POST 仍需保持幂等", w.Code, aiCalls)
	}
	company, err := f.store.GetCompanyProfile(ctx, f.tenant, f.company)
	if err != nil || strings.Contains(company.ExtraInfo, fact) || strings.Contains(company.ExtraInfo, "旧邮件尝试覆盖") {
		t.Fatal("邮件不应修改整家公司", company.ExtraInfo, err)
	}
	material, err := f.store.questionFactContext(ctx, f.tenant, f.pos)
	if err != nil || strings.Count(material.PositionDescription, fact) != 1 || strings.Contains(material.PositionDescription, "旧邮件尝试覆盖") {
		t.Fatal("邮件仅能向原岗位补充一次", material, err)
	}

	if _, err = f.db.Exec("UPDATE auto_reply_question_mail_grants SET expires_at=now() WHERE token_hash=$1", replyImportHash(secondToken)); err != nil {
		t.Fatal(err)
	}
	form.Set("credential", secondToken)
	if w := web(http.MethodPost, questionMailPath, form); w.Code != http.StatusGone || aiCalls != 1 {
		t.Fatal("到期凭证仍可保存", w.Code)
	}
	if w := mailSubmit(http.MethodGet, form); w.Code != http.StatusGone || aiCalls != 1 {
		t.Fatal("邮件 GET 可绕过凭证到期校验", w.Code)
	}
	f.entity(t, "messages", "m3", map[string]string{"conversation_id": "thread", "direction": "candidate", "text_content": "办公地址在哪里？", "platform_message_id": "k3"})
	if q, err := f.store.recordQuestion(ctx, f.tenant, f.user, f.pos, f.question.ID, f.question.Question, "thread", "k3"); err != nil || q.Status != "pending" {
		t.Fatal("无法重开原问题", q, err)
	}
	if w := web(http.MethodGet, firstURL, nil); w.Code != http.StatusGone {
		t.Fatal("旧凭证穿透到重开版本", w.Code)
	}
	// 重新指定提醒邮箱后，通知发往经过验证的地址，答复仍然以原负责人的身份处理。
	const verified = "verified@example.test"
	if err = f.store.issueMailboxCode(ctx, f.user, verified, "312658"); err != nil {
		t.Fatal(err)
	}
	if err = f.store.verifyMailboxCode(ctx, f.user, verified, "312658"); err != nil {
		t.Fatal(err)
	}
	if w := notice(path, secret); w.Code != 200 || mailer.email != verified || mailer.calls != 2 {
		t.Fatal("绑定后未正确投递到专用提醒邮箱", w.Code, mailer.email, mailer.calls)
	}
	fresh := button.FindStringSubmatch(mailer.html)
	if len(fresh) != 2 {
		t.Fatal("绑定后的邮件没有补充入口")
	}
	key := replyImportHash(fresh[1])
	grant, err := scanQuestionMailGrant(f.db.QueryRow(questionMailGrantQuery, key))
	if err != nil || grant.Email != email {
		t.Fatal("收件邮箱错误替换了岗位登录身份", grant.Email, err)
	}
	if _, err = f.db.Exec("UPDATE auto_reply_mailboxes SET sent_at=now()-interval '2 minutes' WHERE user_id=$1", f.user); err != nil {
		t.Fatal(err)
	}
	if err = f.store.issueMailboxCode(ctx, f.user, "second@example.test", "312659"); err != nil {
		t.Fatal(err)
	}
	if err = f.store.verifyMailboxCode(ctx, f.user, "second@example.test", "312659"); err != nil {
		t.Fatal(err)
	}
	if w := web(http.MethodGet, pageURL+"?key="+fresh[1], nil); w.Code != http.StatusGone {
		t.Fatal("换绑后旧邮件仍可以提交补充", w.Code)
	}
}
