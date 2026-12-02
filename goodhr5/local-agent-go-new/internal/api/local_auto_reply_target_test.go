// Package api 本文件验证自动回复启动前的目标限制、缺页提示和招聘标签识别。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/flow/shared"
)

// TestAutoReplyStartRejectsTargetOverride 验证正常启动接口遇到缺失身份或扩大范围时直接拒绝，不触发浏览器。
func TestAutoReplyStartRejectsTargetOverride(t *testing.T) {
	t.Setenv(shared.AutoReplyTargetEnvironment, `{"candidate_name":"目标候选人","platform_thread_id":"thread","platform_candidate_id":"candidate"}`)
	for _, body := range []string{
		`{"token":"test","auto_reply_target":{"candidate_name":"目标候选人"}}`,
		`{"token":"test","auto_reply_target":{"candidate_name":"目标候选人","platform_thread_id":"other-thread","platform_candidate_id":"candidate"}}`,
	} {
		response := httptest.NewRecorder()
		(&Server{}).handleLocalAutoReplyStart(response, httptest.NewRequest(http.MethodPost, "/api/v1/local/auto-reply/start", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest {
			t.Fatal("启动接口未拒绝限制覆盖", response.Code, response.Body.String())
		}
	}
}

// TestAutoReplyStartPageGuidance 验证缺页时接口直接提示打开招聘页，同时保留真实组件故障和唯一恢复页面的识别。
func TestAutoReplyStartPageGuidance(t *testing.T) {
	const guide = "请先在 GoodHR 招聘浏览器打开招聘平台页面，再开始自动回复。"
	for _, tc := range []struct {
		name, status, pages, want string
	}{
		{"未开浏览器", `{"ok":true,"data":{"running":false}}`, "", guide},
		{"空白页", `{"ok":true,"data":{"running":true,"current_url":"about:blank"}}`, "", guide},
		{"标签已关闭", `{"ok":false,"error":{"code":"PAGE_CLOSED","message":"技术信息"}}`, "", guide},
		{"窗口没有标签", `{"ok":true,"data":{"running":true}}`, `{"ok":true,"data":{"pages":[]}}`, guide},
		{"只剩恢复的BOSS推荐页", `{"ok":true,"data":{"running":true}}`, `{"ok":true,"data":{"pages":[{"page_id":"0","current":false,"url":"https://www.zhipin.com/web/chat/recommend"}]}}`, "boss"},
		{"多个标签", `{"ok":true,"data":{"running":true}}`, `{"ok":true,"data":{"pages":[{"page_id":"0"},{"page_id":"1"}]}}`, "有多个标签页"},
		{"组件超时", `{"ok":false,"error":{"code":"WORKER_UNRESPONSIVE","message":"组件超时"}}`, "", "组件超时"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := tc.status
				if r.URL.Path == "/api/v1/page/list" {
					body = tc.pages
				}
				fmt.Fprint(w, body)
			}))
			defer worker.Close()
			s := &Server{browser: client.New(worker.URL)}
			if tc.want == "boss" {
				id, err := s.currentAutoReplyPlatformID(context.Background())
				if id != tc.want || err != nil {
					t.Fatal(id, err)
				}
				return
			}
			w := httptest.NewRecorder()
			s.handleLocalAutoReplyStart(w, httptest.NewRequest(http.MethodPost, "/api/v1/local/auto-reply/start", strings.NewReader(`{"token":"test","platform_account_id":"test"}`)))
			var result struct {
				Error struct{ Code, Message string }
			}
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || w.Code != http.StatusBadRequest || result.Error.Code != "PLATFORM_NOT_DETECTED" || !strings.Contains(result.Error.Message, tc.want) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
