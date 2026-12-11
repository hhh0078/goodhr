// 本文件验证旧账号补齐短 ID、微信注册发号、站内邀请及邮箱邀请兼容。
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type shortIDTestMailer struct {
	DevMailer
	recipients []string
}

// SendTeamInvitation 记录测试中实际交给邮件组件的邀请地址。
func (m *shortIDTestMailer) SendTeamInvitation(email string, _ TeamInvitationNotice) error {
	m.recipients = append(m.recipients, email)
	return nil
}

// TestUserShortIDPostgres 验证历史数据、微信登录和团队邀请经过真实数据库后的行为。
func TestUserShortIDPostgres(t *testing.T) {
	const migration = "0128_user_short_ids.sql"
	const oldEmail = "wx-legacy@wechat.goodhr.invalid"
	const owner = "short-id-owner@example.com"
	db := statisticsPostgresFixtureBefore(t, migration)
	var originalID string
	if err := db.QueryRow(`INSERT INTO users(email) VALUES($1) RETURNING id::text`, oldEmail).Scan(&originalID); err != nil {
		t.Fatal(err)
	}
	statisticsTestExec(t, db, `INSERT INTO users(email) VALUES($1)`, owner)
	aiRechargeApplyMigration(t, db, migration)
	store := NewPostgresTenantStore(db)
	id, err := store.ShortID(oldEmail)
	if err != nil || !userShortIDPattern.MatchString(id) {
		t.Fatalf("旧账号短 ID 格式无效：%q %v", id, err)
	}
	aiRechargeApplyMigration(t, db, migration)
	if after, err := store.ShortID(oldEmail); err != nil || after != id {
		t.Fatalf("再次应用迁移更改了旧账号短 ID：%q %v", after, err)
	}
	wechat := NewPostgresWechatFollowStore(db)
	newEmail, err := wechat.ResolveWechatLogin(context.Background(), "test-app", "verified-openid")
	if err != nil {
		t.Fatal(err)
	}
	if newID, err := store.ShortID(newEmail); err != nil || !userShortIDPattern.MatchString(newID) || newID == id {
		t.Fatalf("新微信账号未取得独立短 ID：%q %v", newID, err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM user_short_ids`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("短 ID 只应分配给两个免邮箱账号：%d %v", count, err)
	}
	authStore := NewMemoryAuthStore()
	mailer := &shortIDTestMailer{}
	auth := NewAuthService(authStore, NewPostgresPasswordStore(db), mailer, true, store, NewPostgresInvitationStore(db), nil, nil, NewPostgresUserActivityStore(db), nil, nil, 0)
	service := NewTenantService(auth, store, mailer)
	for token, email := range map[string]string{"owner": owner, "invitee": oldEmail, "other": newEmail} {
		if _, err := store.GetOrCreateTenant(email); err != nil {
			t.Fatal(err)
		}
		if err := authStore.SaveSession(token, Session{Email: email}, sessionTTL); err != nil {
			t.Fatal(err)
		}
	}
	// call 使用合成会话运行现有 HTTP 入口并核对状态。
	call := func(handler http.HandlerFunc, method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		handler(res, req)
		if res.Code != status {
			t.Fatalf("%s %s = %d，预期 %d：%s", method, path, res.Code, status, res.Body)
		}
		return res
	}
	me := call(auth.Me, "GET", "/api/auth/me", "invitee", "", 200)
	if !strings.Contains(me.Body.String(), `"short_id":"`+id+`"`) || !strings.Contains(me.Body.String(), `"invite_id":"`+originalID+`"`) {
		t.Fatalf("登录资料缺少短 ID 或奖励邀请 ID 已变更：%s", me.Body)
	}
	if me := call(auth.Me, "GET", "/api/auth/me", "owner", "", 200); strings.Contains(me.Body.String(), `"short_id"`) {
		t.Fatalf("邮箱账号意外展示短 ID：%s", me.Body)
	}
	path := "/api/tenants/invite"
	call(service.Invite, "POST", path, "owner", `{"short_id":"GH-INVALID-ID"}`, 400)
	call(service.Invite, "POST", path, "owner", `{"short_id":"GH-AAAAAAAA"}`, 404)
	call(service.Invite, "POST", path, "owner", `{"email":"`+oldEmail+`"}`, 400)
	invite := call(service.Invite, "POST", path, "owner", `{"short_id":"  `+strings.ToLower(id)+`  ","role":"user"}`, 200)
	var created struct {
		Invitation TenantInvitation `json:"invitation"`
	}
	if err := json.Unmarshal(invite.Body.Bytes(), &created); err != nil || created.Invitation.ID == "" {
		t.Fatalf("站内邀请未入库：%s", invite.Body)
	}
	invitationPath := "/api/tenants/invitations/" + created.Invitation.ID
	call(service.InvitationAction, "POST", invitationPath+"/resend", "owner", "", 200)
	call(service.InvitationAction, "POST", invitationPath+"/accept", "other", "", 404)
	for _, state := range []string{"pending", "active"} {
		members := call(service.Members, "GET", "/api/tenants/members", "owner", "", 200)
		var data struct {
			Members []TenantMember
		}
		if err := json.Unmarshal(members.Body.Bytes(), &data); err != nil || !slices.ContainsFunc(data.Members, func(member TenantMember) bool {
			return member.ShortID == id && member.Status == state && member.Registered
		}) {
			t.Fatalf("团队成员未以短 ID 显示 %s：%s", state, members.Body)
		}
		if state == "pending" {
			pending := call(service.PendingInvitations, "GET", "/api/tenants/invitations/pending", "invitee", "", 200)
			if !strings.Contains(pending.Body.String(), created.Invitation.ID) {
				t.Fatalf("本人未收到站内邀请：%s", pending.Body)
			}
			call(service.InvitationAction, "POST", invitationPath+"/accept", "invitee", "", 200)
		}
	}
	call(service.Invite, "POST", path, "owner", `{"email":"email-only@example.com","role":"user"}`, 200)
	if !slices.Equal(mailer.recipients, []string{"email-only@example.com"}) {
		t.Fatalf("邮箱和 ID 邀请发送渠道错误：%v", mailer.recipients)
	}
}
