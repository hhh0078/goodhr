// 本文件验证公众号关注与登录文案的管理员保存、即时生效、默认兼容及明文和加密回复。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// saveWechatReplyForTest 通过真实超管接口更新文案，检查HTTP响应状态并保留公众号密钥。
// fields 为待更新字段，want 为预期状态码；所有操作仅使用测试内存存储。
func saveWechatReplyForTest(t *testing.T, server *Server, fields map[string]any, want int) {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(updateAdminSystemConfigRequest{ConfigValue: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	response := wechatTestRequest(server.Routes(), http.MethodPut, "/api/admin/system/configs/"+wechatOfficialConfigKey, wechatTestSession(t, server, "wechat-admin@example.com"), string(body))
	if response.Code != want {
		t.Fatalf("文案保存状态=%d，预期=%d，正文=%s", response.Code, want, response.Body.String())
	}
}

// TestWechatOfficialReplyConfig 验证两种文案独立保存、即时读取，换行和XML特殊字符在全部消息模式下保持原样。
func TestWechatOfficialReplyConfig(t *testing.T) {
	for _, transport := range wechatAuthorReplyTransports {
		t.Run(transport.name, func(t *testing.T) {
			server, config := newWechatOfficialTestServer(t, transport.mode)
			wechatCompactReviewSaveReward(t, server, `{"wechat_follow_reward_days":7}`)
			const welcome = "欢迎关注 <GoodHR> & 搬砖人\n赠送 {reward_days} 天会员🙂"
			const login = "登录成功\n开发咨询 <小程序> & AI 系统🙂"
			saveWechatReplyForTest(t, server, map[string]any{"follow_reply": welcome, "login_success_reply": login, "encoding_aes_key": ""}, http.StatusOK)
			loaded, err := loadWechatOfficialConfig(server.systemConfigs)
			if err != nil || loaded.FollowReply != welcome || loaded.LoginSuccessReply != login || loaded.EncodingAESKey != config.EncodingAESKey {
				t.Fatalf("文案或保留的密钥不符：err=%v", err)
			}
			message := wechatTestMessage(config, server.wechatOfficial.now(), "reply-config-openid", "event", "subscribe")
			response := wechatTestCallback(t, server, config, message, transport.encrypted)
			if reply := wechatTestReply(t, response, config, transport.encrypted, message.FromUserName); reply != strings.ReplaceAll(welcome, "{reward_days}", "7") {
				t.Fatalf("关注回复=%q", reply)
			}
			for index, expected := range []string{login, "新的登录回复\n保存后马上生效"} {
				if index > 0 {
					saveWechatReplyForTest(t, server, map[string]any{"login_success_reply": expected}, http.StatusOK)
				}
				_, code := createWechatLoginForTest(t, server)
				message = wechatTestMessage(config, server.wechatOfficial.now(), "reply-login-"+strconv.Itoa(index), "text", "验证码 "+code)
				response = wechatTestCallback(t, server, config, message, transport.encrypted)
				if reply := wechatTestReply(t, response, config, transport.encrypted, message.FromUserName); reply != expected {
					t.Fatalf("登录回复=%q，预期=%q", reply, expected)
				}
			}
			loaded, err = loadWechatOfficialConfig(server.systemConfigs)
			if err != nil || loaded.FollowReply != welcome {
				t.Fatal("单独修改登录回复覆盖了关注回复", err)
			}
		})
	}
}

// TestWechatOfficialReplyDefaultsAndValidation 验证旧配置和空白文案回退默认，超长、非文本及重复字段被拒绝。
func TestWechatOfficialReplyDefaultsAndValidation(t *testing.T) {
	server, config := newWechatOfficialTestServer(t, "safe")
	for _, blank := range []string{"", " \n\t"} {
		saveWechatReplyForTest(t, server, map[string]any{"follow_reply": blank, "login_success_reply": blank}, http.StatusOK)
		response := wechatTestCallback(t, server, config, wechatTestMessage(config, server.wechatOfficial.now(), "default-reply", "event", "subscribe"), true)
		if reply := wechatTestReply(t, response, config, true, "default-reply"); reply != strings.ReplaceAll(defaultWechatFollowReply, "{reward_days}", "2") {
			t.Fatalf("空文案未恢复默认关注回复=%q", reply)
		}
		_, code := createWechatLoginForTest(t, server)
		response = wechatTestCallback(t, server, config, wechatTestMessage(config, server.wechatOfficial.now(), "default-login", "text", code), true)
		if reply := wechatTestReply(t, response, config, true, "default-login"); reply != defaultWechatLoginSuccessReply {
			t.Fatalf("空文案未恢复默认登录回复=%q", reply)
		}
		admin := wechatTestRequest(server.Routes(), http.MethodGet, "/api/admin/system/configs/", wechatTestSession(t, server, "wechat-admin@example.com"), "")
		var listed struct {
			Configs []SystemConfig `json:"configs"`
		}
		if err := json.Unmarshal(admin.Body.Bytes(), &listed); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, record := range listed.Configs {
			if record.ConfigKey == wechatOfficialConfigKey {
				var exposed WechatOfficialConfig
				if err := json.Unmarshal([]byte(record.ConfigValue), &exposed); err != nil {
					t.Fatal(err)
				}
				found = exposed.FollowReply == defaultWechatFollowReply && exposed.LoginSuccessReply == defaultWechatLoginSuccessReply
			}
		}
		if !found {
			t.Fatal("管理员未看到实际默认文案")
		}
	}
	for _, field := range []string{"follow_reply", "login_success_reply"} {
		saveWechatReplyForTest(t, server, map[string]any{field: strings.Repeat("🙂", 500)}, http.StatusOK)
		before, err := server.systemConfigs.Get(wechatOfficialConfigKey)
		if err != nil {
			t.Fatal(err)
		}
		for _, invalid := range []any{strings.Repeat("字", 501), 123, []string{"错误格式"}} {
			saveWechatReplyForTest(t, server, map[string]any{field: invalid}, http.StatusBadRequest)
			after, err := server.systemConfigs.Get(wechatOfficialConfigKey)
			if err != nil || after.ConfigValue != before.ConfigValue {
				t.Fatal("错误文案覆盖了已有配置", err)
			}
		}
		if _, err := mergeWechatOfficialConfig(`{}`, `{"`+field+`":"一","`+strings.ToUpper(field)+`":"二"}`); err == nil {
			t.Fatal("重复文案字段未拒绝")
		}
	}
}
