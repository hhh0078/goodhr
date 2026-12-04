// 本文件生成可直接填写的待补充邮件，并提供同一凭证的免登录网页补充入口。
package httpapi

import (
	"bytes"
	"context"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

const (
	questionMailPath        = "/api/public/auto-reply-supplement"
	questionMailSuccessPath = questionMailPath + "/success"
)

//go:embed auto_reply_question_mail_email.html auto_reply_question_mail_page.html
var questionMailFiles embed.FS

var questionMailTemplates = template.Must(template.ParseFS(questionMailFiles, "*.html"))

type questionMailPage struct {
	Title, Message, Position, Question, Answer, Token string
	ShowWorkspace                                     bool
}

// sendQuestionSupplementEmail 通过既有投递器发送原生表单及各问题的免登录网页入口。
func (s *AutoReplyService) sendQuestionSupplementEmail(ctx context.Context, noticeID, position, candidate, email string, ids []string) (bool, error) {
	fields, err := s.store.createQuestionMailGrants(ctx, noticeID, ids)
	if err != nil || len(fields) == 0 {
		return false, err
	}
	data := struct {
		Action, Position, Candidate string
		Fields                      []questionMailField
	}{Action: deploymentPublicBaseURL() + questionMailPath, Position: position, Candidate: candidate, Fields: fields}
	lines := []string{"有几个招聘问题想请你帮忙补一下。", "岗位：" + position}
	if candidate != "" {
		lines = append(lines, "候选人："+candidate)
	}
	for i := range data.Fields {
		field := &data.Fields[i]
		field.URL = data.Action + "?key=" + url.QueryEscape(field.Token)
		lines = append(lines, "", field.Question, "打开网页补充："+field.URL)
	}
	lines = append(lines, "", "链接发出后 72 小时内有效，打开即可填写。")
	var body bytes.Buffer
	if err = questionMailTemplates.ExecuteTemplate(&body, "auto_reply_question_mail_email.html", data); err != nil {
		return false, err
	}
	err = s.mailer.SendCustomHTML(email, "GoodHR 有待补充的问题："+position, body.String(), strings.Join(lines, "\n"))
	return err == nil, err
}

// publicQuestionSupplement 只在表单 POST 时尝试归档，归档完成后跳转到可刷新的成功页。
func (s *AutoReplyService) publicQuestionSupplement(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	successPage := questionMailPage{Title: "补充成功", Message: "答复已保存，可以关掉这个页面了。"}
	if r.URL.Path == questionMailSuccessPath && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		renderQuestionMailPage(w, http.StatusOK, successPage)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		renderQuestionMailPage(w, http.StatusMethodNotAllowed, questionMailPage{Title: "这个入口只用于补充答复", Message: "可以回到邮件重新打开填写链接。"})
		return
	}
	if s.store == nil {
		renderQuestionMailPage(w, http.StatusServiceUnavailable, questionMailPage{Title: "暂时没打开补充页面", Message: "稍后再试一次就好。"})
		return
	}

	token, answer := r.URL.Query().Get("key"), ""
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if err := r.ParseForm(); err != nil {
			renderQuestionMailPage(w, http.StatusBadRequest, questionMailPage{Title: "这次表单没读明白", Message: "从邮件打开网页填写，再试一次。"})
			return
		}
		token, answer = r.PostForm.Get("credential"), r.PostForm.Get("answer")
	}
	if !strings.HasPrefix(token, "gh5_") || len(token) != 68 {
		renderUnavailableQuestionMail(w)
		return
	}
	if _, err := hex.DecodeString(token[4:]); err != nil {
		renderUnavailableQuestionMail(w)
		return
	}

	ctx, hash := r.Context(), replyImportHash(token)
	var grant questionMailGrant
	var claimed bool
	var err error
	if r.Method == http.MethodPost {
		grant, claimed, err = s.store.beginMailQuestionAnswer(ctx, hash, answer)
	} else {
		grant, err = scanQuestionMailGrant(s.store.db.QueryRowContext(ctx, questionMailGrantQuery, hash))
	}
	if errors.Is(err, ErrNotFound) {
		renderUnavailableQuestionMail(w)
		return
	}
	page := questionMailPage{Title: "补充岗位信息", Position: grant.PositionName, Question: grant.Question.Question, Token: token, Answer: answer}
	var invalid *autoReplyValidationError
	switch {
	case errors.As(err, &invalid):
		page.Message = invalid.message
		renderQuestionMailPage(w, http.StatusBadRequest, page)
		return
	case errors.Is(err, errReplyStateConflict):
		page.Message = "这条答复正在保存，稍等一下再查看。"
		renderQuestionMailPage(w, http.StatusConflict, page)
		return
	case err != nil:
		slog.Warn("自动回复邮件凭证读取失败", "error", err)
		renderQuestionMailPage(w, http.StatusServiceUnavailable, questionMailPage{Title: "暂时没打开补充页面", Message: "可以回到邮件，稍后再试一次。"})
		return
	}
	q := grant.Question
	if claimed {
		q, err = s.archiveQuestionAnswer(ctx, grant.TenantID, grant.Email, grant.PositionName, q)
		if err != nil || q.Status != "resolved" {
			page.Message = q.Error
			if page.Message == "" {
				page.Message = "这次没保存好，答案还在下方，可以再试一次。"
			}
			renderQuestionMailPage(w, http.StatusUnprocessableEntity, page)
			return
		}
	}
	if q.Status == "resolved" {
		if r.Method == http.MethodPost {
			http.Redirect(w, r, questionMailSuccessPath, http.StatusSeeOther)
			return
		}
		renderQuestionMailPage(w, http.StatusOK, successPage)
		return
	}
	renderQuestionMailPage(w, http.StatusOK, page)
}

// renderUnavailableQuestionMail 提示收件人使用新邮件，或回到现有工作台查看待办。
func renderUnavailableQuestionMail(w http.ResponseWriter) {
	renderQuestionMailPage(w, http.StatusGone, questionMailPage{Title: "这个补充链接已失效", Message: "链接有效期是 72 小时。你可以查看最新邮件，或到 GoodHR 工作台处理。", ShowWorkspace: true})
}

// renderQuestionMailPage 输出适配移动端的填写、错误或成功页面。
func renderQuestionMailPage(w http.ResponseWriter, status int, data questionMailPage) {
	var body bytes.Buffer
	if err := questionMailTemplates.ExecuteTemplate(&body, "auto_reply_question_mail_page.html", data); err != nil {
		http.Error(w, "页面暂时没打开，请稍后再试。", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}
