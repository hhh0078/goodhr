// Package greeting 文件作用：验证发送开关及平台主动招呼索要限制，正常招呼与追加消息保留，自动回复不在此处修改。
package greeting

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ai"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/storage"
)

// greetingSettingRuntime 记录详情和外发动作，错误用于验证只检查仍保留原失败路径。
type greetingSettingRuntime struct {
	imageDetailRuntime
	opens, conversations, requests, messages int
	readErr, closeErr                        error
	keepConversationOpen                     bool
	infoRequest                              model.CandidateInfoRequest
	conversationErr, requestErr, messageErr  error
	followupOrder                            []string
}

// OpenCandidateDetail 记录正常详情打开。
func (r *greetingSettingRuntime) OpenCandidateDetail(context.Context, model.Browser, model.Config, model.Candidate) error {
	r.opens++
	return nil
}

// ExtractCandidateDetail 提供能够通过关键词过滤的详情，或指定的读取失败。
func (r *greetingSettingRuntime) ExtractCandidateDetail(context.Context, model.Browser, model.Config, model.Candidate) (model.CandidateDetail, error) {
	r.domReads++
	return model.CandidateDetail{Text: "符合测试岗位要求"}, r.readErr
}

// CloseCandidateDetail 记录详情清理，并按测试要求返回失败。
func (r *greetingSettingRuntime) CloseCandidateDetail(context.Context, model.Browser, model.Config, model.Candidate) error {
	r.closes++
	return r.closeErr
}

// GreetCandidate 记录招呼调用并验证发送前已经关闭详情。
func (r *greetingSettingRuntime) GreetCandidate(_ context.Context, _ model.Browser, _ model.Config, _ model.Candidate, request model.GreetRequest) error {
	r.keepConversationOpen = request.KeepConversationOpen
	r.greetings++
	if r.closes != 1 {
		return errors.New("打招呼前必须已经关闭详情")
	}
	return nil
}

// EnsureCandidateConversation 记录聊天入口调用。
func (r *greetingSettingRuntime) EnsureCandidateConversation(context.Context, model.Browser, model.Config, model.Candidate) error {
	r.conversations++
	r.followupOrder = append(r.followupOrder, "conversation")
	return r.conversationErr
}

// RequestCandidateInfo 记录资料索要调用。
func (r *greetingSettingRuntime) RequestCandidateInfo(_ context.Context, _ model.Browser, _ model.Config, _ model.Candidate, request model.CandidateInfoRequest) error {
	r.infoRequest = request
	r.requests++
	r.followupOrder = append(r.followupOrder, "request")
	return r.requestErr
}

// SendCandidateMessage 记录消息发送调用。
func (r *greetingSettingRuntime) SendCandidateMessage(context.Context, model.Browser, model.Config, model.Candidate, string) error {
	r.messages++
	r.followupOrder = append(r.followupOrder, "message")
	return r.messageErr
}

// TestGreetingMessagePrecedesInfoRequests 验证先核对聊天并只发一次招呼语，邀投递失败不会吞掉招呼语，聊天或发送失败时不继续外发。
func TestGreetingMessagePrecedesInfoRequests(t *testing.T) {
	for _, test := range []struct {
		name                                    string
		conversationErr, requestErr, messageErr error
		noMessage, noRequest                    bool
		wantOrder                               []string
	}{
		{name: "正常先发招呼语", wantOrder: []string{"conversation", "message", "request"}},
		{name: "邀投递未确认不吞招呼语", requestErr: errors.New("邀投递结果未确认"), wantOrder: []string{"conversation", "message", "request"}},
		{name: "聊天对象未确认不发送", conversationErr: errors.New("聊天对象不一致"), wantOrder: []string{"conversation"}},
		{name: "消息未确认不追加动作", messageErr: errors.New("消息发送结果未确认"), wantOrder: []string{"conversation", "message"}},
		{name: "空招呼语仍可索要资料", noMessage: true, wantOrder: []string{"conversation", "request"}},
		{name: "未勾索要仍发送招呼语", noRequest: true, wantOrder: []string{"conversation", "message"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			flow, prepared := newFavoriteTestFlow(t, 99)
			prepared.Platform.ID = "51job"
			prepared.Position.AIOptions.FavoriteScoreThreshold = 0
			prepared.Position.RequestResume = !test.noRequest
			if !test.noMessage {
				prepared.Position.GreetMessage = "合成招呼语"
			}
			runtime := &greetingSettingRuntime{conversationErr: test.conversationErr, requestErr: test.requestErr, messageErr: test.messageErr}
			stats := shared.Stats{}
			if err := flow.processCandidate(context.Background(), prepared, runtime, model.Candidate{Fingerprint: "followup-order"}, &stats); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(runtime.followupOrder, test.wantOrder) || stats.Succeeded != 1 || stats.Failed != 0 {
				t.Fatalf("招呼语与索要资料顺序错误，且后续失败不能回滚已确认招呼：order=%v stats=%+v", runtime.followupOrder, stats)
			}
		})
	}
}

// TestGreetingSettingControlsAllOutboundActions 验证默认和开启保留原发送流程，关闭时在发送等待前结束且详情仍正常关闭。
func TestGreetingSettingControlsAllOutboundActions(t *testing.T) {
	enabled, disabled := true, false
	for _, test := range []struct {
		name       string
		setting    *bool
		send       int
		platformID string
		skipInfo   bool
		noMessage  bool
		phoneOnly  bool
	}{
		{name: "default", send: 1},
		{name: "enabled", setting: &enabled, send: 1},
		{name: "disabled", setting: &disabled},
		{name: "BOSS全部勾选且无追加消息", platformID: "boss", skipInfo: true, noMessage: true, send: 1},
		{name: "BOSS保留追加消息", platformID: "boss", skipInfo: true, send: 1},
		{name: "智联索要不变", platformID: "zhaopin", send: 1},
		{name: "无忧仅保留微信简历", platformID: "51job", send: 1},
		{name: "无忧仅勾电话不打开聊天", platformID: "51job", send: 1, phoneOnly: true, skipInfo: true, noMessage: true},
		{name: "无忧忽略电话且保留追加消息", platformID: "51job", send: 1, phoneOnly: true, skipInfo: true},
		{name: "猎聘企业索要不变", platformID: "liepin", send: 1},
		{name: "猎聘猎头索要不变", platformID: "hliepin", send: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\":99,\"reason\":\"符合测试要求\"}"}}]}`))
			}))
			defer server.Close()
			store, err := storage.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			prepared := shared.PreparedTask{
				Request: shared.StartRequest{TaskID: "task-1", TaskType: "greeting", EnableGreet: test.setting},
				Position: cloud.PositionSnapshot{
					RequiresAI: true, Keywords: []string{"符合"}, GreetMessage: "测试消息",
					RequestPhone: true, RequestWechat: true, RequestResume: true,
					CommonConfig: cloud.PositionCommonConfig{ModeDefault: "keyword", DetailMode: "dom"},
					AI:           cloud.AIConfig{BaseURL: server.URL, APIKey: "fixture", Model: "fixture", ScoreThreshold: 1},
					AIOptions:    cloud.PositionAIOptions{RequestScoreThreshold: 1},
				},
			}
			if test.platformID != "" {
				cfg, err := platform.LoadConfig(test.platformID)
				if err != nil {
					t.Fatal(err)
				}
				prepared.Platform.Behavior.SkipGreetingInfoRequests = cfg.Behavior.SkipGreetingInfoRequests
				prepared.Platform.Behavior.SkipGreetingPhoneRequest = cfg.Behavior.SkipGreetingPhoneRequest
			}
			if test.phoneOnly {
				prepared.Position.RequestWechat, prepared.Position.RequestResume = false, false
			}
			if test.noMessage {
				prepared.Position.GreetMessage = ""
			}
			if test.send == 0 {
				prepared.Preferences.GreetBeforeDelayMin = 1
				prepared.Preferences.GreetBeforeDelayMax = 1
			}
			flow := Flow{Browser: client.New(server.URL), AI: ai.New(), Store: store}
			runtime := &greetingSettingRuntime{}
			stats := shared.Stats{}
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			if err := flow.processCandidate(ctx, prepared, runtime, model.Candidate{Fingerprint: "fixture"}, &stats); err != nil {
				t.Fatal(err)
			}
			if runtime.opens != 1 || runtime.domReads != 1 || runtime.closes != 1 {
				t.Fatalf("详情读取和关闭应照常执行：%+v", runtime)
			}
			wantRequests, wantMessages := test.send, test.send
			if test.skipInfo {
				wantRequests = 0
			}
			if test.noMessage {
				wantMessages = 0
			}
			if runtime.requests > 0 && runtime.infoRequest.RequestPhone != !prepared.Platform.Behavior.SkipGreetingPhoneRequest {
				t.Fatalf("电话勾选没有按平台能力过滤：%+v", runtime.infoRequest)
			}
			wantConversations := max(wantRequests, wantMessages)
			if runtime.greetings != test.send || runtime.conversations != wantConversations || runtime.requests != wantRequests || runtime.messages != wantMessages || runtime.keepConversationOpen != (wantConversations > 0) {
				t.Fatalf("发送开关未覆盖全部外发入口：招呼=%d 聊天=%d 索要=%d 消息=%d", runtime.greetings, runtime.conversations, runtime.requests, runtime.messages)
			}
			if stats.Processed != 1 || stats.Succeeded != test.send || stats.Skipped != 1-test.send || stats.Failed != 0 {
				t.Fatalf("只检查不能计为招呼成功或失败：%+v", stats)
			}
		})
	}
}

// TestDisabledGreetingKeepsDetailAndAIFailures 验证禁止发送不会把详情读取、关闭或 AI 判断失败伪装成成功。
func TestDisabledGreetingKeepsDetailAndAIFailures(t *testing.T) {
	for _, stage := range []string{"read", "close", "ai"} {
		t.Run(stage, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(request.URL.Path, "/page/") {
					_, _ = w.Write([]byte(`{"ok":true,"data":{"pages":[]}}`))
					return
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"invalid-fixture"}}]}`))
			}))
			defer server.Close()
			store, err := storage.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			disabled := false
			prepared := shared.PreparedTask{
				Request: shared.StartRequest{TaskID: "task-1", TaskType: "greeting", EnableGreet: &disabled},
				Position: cloud.PositionSnapshot{
					Keywords: []string{"符合"}, GreetMessage: "测试消息", RequiresAI: stage == "ai",
					CommonConfig: cloud.PositionCommonConfig{ModeDefault: "keyword", DetailMode: "dom"},
					AI:           cloud.AIConfig{BaseURL: server.URL, APIKey: "fixture", Model: "fixture"},
				},
			}
			runtime := &greetingSettingRuntime{}
			if stage == "read" {
				runtime.readErr = errors.New("fixture read failed")
			}
			if stage == "close" {
				runtime.closeErr = errors.New("fixture close failed")
			}
			flow := Flow{Browser: client.New(server.URL), AI: ai.New(), Store: store}
			stats := shared.Stats{}
			if err := flow.processCandidate(context.Background(), prepared, runtime, model.Candidate{Fingerprint: "fixture"}, &stats); err == nil {
				t.Fatal("只检查仍必须返回原阶段错误")
			}
			if runtime.closes == 0 || runtime.greetings+runtime.conversations+runtime.requests+runtime.messages != 0 || stats.Succeeded != 0 || stats.Failed != 1 {
				t.Fatalf("失败路径必须关闭详情且不外发：运行=%+v 统计=%+v", runtime, stats)
			}
		})
	}
}

type budgetRuntime struct {
	greetingSettingRuntime
	remaining time.Duration
}

// SendCandidateMessage 读取已成功开聊时实际分到的追加消息预算，模拟已排空的超时输入。
func (r *budgetRuntime) SendCandidateMessage(ctx context.Context, _ model.Browser, _ model.Config, _ model.Candidate, _ string) error {
	deadline, _ := ctx.Deadline()
	r.remaining = time.Until(deadline)
	return model.ErrGreetingDraftSkipped
}

// TestGreetingBudget 验证追加消息使用独立短时限，同时遵守岗位自身截止并跳过不安全的二次动作。
func TestGreetingBudget(t *testing.T) {
	for _, limit := range []time.Duration{time.Hour, 5 * time.Second} {
		flow, prepared := newFavoriteTestFlow(t, 99)
		prepared.Platform.ID = "51job"
		prepared.Position.AIOptions.FavoriteScoreThreshold = 0
		prepared.Position.RequestResume = true
		prepared.Position.GreetMessage = "合成招呼语"
		runtime := &budgetRuntime{}
		stats := shared.Stats{}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		err := flow.processCandidate(ctx, prepared, runtime, model.Candidate{Fingerprint: "budget"}, &stats)
		cancel()
		want := min(limit, time.Minute)
		if err != nil || runtime.remaining < want-time.Second || runtime.remaining > want || stats.Succeeded != 1 || runtime.greetings != 1 || !reflect.DeepEqual(runtime.followupOrder, []string{"conversation"}) {
			t.Fatalf("任务时限 %s 追加时限 %s 动作 %v 成功 %d 错误 %v", limit, runtime.remaining, runtime.followupOrder, stats.Succeeded, err)
		}
	}
}
