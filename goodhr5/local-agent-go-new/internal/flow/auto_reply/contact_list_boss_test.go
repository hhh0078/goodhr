// Package auto_reply 本文件使用真实BOSS平台解析器和服务器列表水位核验51行含11个置顶联系人的接口合同及失败审计阶段。
package auto_reply

import (
	"context"
	"fmt"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/platform/boss"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// bossContractListBrowser 只返回合成可见联系人，复用真实BOSS扫描，不连接Worker或招聘网站。
type bossContractListBrowser struct {
	autoReplyBrowserStub
	rows []contract.FindAllItem
}

// FindAll 按正式Worker合同返回每行位置、总数和明确请求的字段，抽屉探测不产生任何点击。
func (b *bossContractListBrowser) FindAll(_ context.Context, req contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	if req.ProbeOnly {
		return []contract.FindAllItem{{}}, nil
	}
	var rows []contract.FindAllItem
	for i := req.StartIndex; i < min(len(b.rows), req.StartIndex+req.MaxItems); i++ {
		row := contract.FindAllItem{Index: i, TotalMatches: len(b.rows), Text: b.rows[i].Text, Fields: map[string]string{}}
		for key := range req.Fields {
			row.Fields[key] = b.rows[i].Fields[key]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// bossContractFixture 创建51行11个无key置顶人的快照，全部字段均来自合成数据。
func bossContractFixture() (*bossContractListBrowser, model.Config) {
	selector := contract.SelectorSpec{Target: contract.SelectorGroup{Selectors: []contract.SelectorCandidate{{Type: "css", Value: "synthetic"}}}}
	cfg := model.Config{ID: "boss", MessagesURL: "https://example.test/chat", MaxItems: 100, Selectors: map[string]contract.SelectorSpec{"message.drawer": selector, "message.contact_item": selector}, ConversationFields: map[string]contract.SelectorSpec{}}
	cfg.Behavior.AutoReplyAllContactInbox = true
	for _, key := range []string{"thread_id", "name", "avatar_url", "last_message", "unread_count"} {
		cfg.ConversationFields[key] = selector
	}
	b := &bossContractListBrowser{autoReplyBrowserStub: autoReplyBrowserStub{pages: []contract.PageInfo{{URL: cfg.MessagesURL, Current: true}}}}
	for i := 0; i < 51; i++ {
		fields := map[string]string{"name": fmt.Sprintf("合成人选%d", i), "avatar_url": fmt.Sprintf("https://image.test/%d.png", i), "last_message": "原消息"}
		if i >= 11 {
			fields["thread_id"] = fmt.Sprintf("%d-0", 1000+i)
		}
		b.rows = append(b.rows, contract.FindAllItem{Text: fields["name"] + " 原消息 昨天", Fields: fields})
	}
	return b, cfg
}

// TestBossStartupUnreadIncludesExistingBaseline 验证初次启动和旧版本已有基线的未读均可处理，确认后相同未读不再排队。
func TestBossStartupUnreadIncludesExistingBaseline(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			f, prepared := newReliabilityFlow(t, "")
			b, cfg := bossContractFixture()
			f.Browser, prepared.Platform = b, cfg
			b.rows[20].Fields["unread_count"] = "1"
			runtime := boss.NewRuntime()
			rows, err := runtime.ScanUnreadConversations(context.Background(), b, cfg)
			if err != nil || !rows[20].Unread || len(rows[20].Fields["contact_list_signature"]) != 64 {
				t.Fatal("平台没有传出可见未读", err)
			}
			if legacy {
				oldRows := append([]model.Conversation(nil), rows...)
				oldRows[20].Unread = false
				oldRows[20].Fields = map[string]string{"contact_list_signature": common.AutoReplyContactListSignature(rows[20].Name, rows[20].Summary, b.rows[20].Text, "")}
				if pending, _, err := f.reviewAllContacts(context.Background(), prepared, oldRows, nil); err != nil || len(pending) != 0 {
					t.Fatal("旧版本基线准备失败", err)
				}
			}
			pending, reviews, err := f.reviewAllContacts(context.Background(), prepared, rows, nil)
			if err != nil || len(pending) != 1 || pending[0].PlatformThreadID != "1020-0" || !reviews["1020-0"].After.IsZero() {
				t.Fatalf("启动前未读没有解除监听时间限制：pending=%d reviews=%d err=%v", len(pending), len(reviews), err)
			}
			if err = f.Cloud.AckAutoReplyList(context.Background(), credentials(prepared), "boss", prepared.Request.PlatformAccountID, "", reviews["1020-0"]); err != nil {
				t.Fatal(err)
			}
			pending, _, err = f.reviewAllContacts(context.Background(), prepared, rows, nil)
			if err != nil || len(pending) != 0 {
				t.Fatal("相同未读确认后重复进入列表队列", pending, err)
			}
		})
	}
}

// TestBossAllContactsScanToFlowContract 验证真实BOSS扫描产生完整持久摘要，换位不误判、新来信在Flow中能被准确发现。
func TestBossAllContactsScanToFlowContract(t *testing.T) {
	f, prepared := newReliabilityFlow(t, "")
	b, cfg := bossContractFixture()
	f.Browser, prepared.Platform = b, cfg
	runtime := boss.NewRuntime()
	for _, phase := range []string{"baseline", "reorder", "message"} {
		if phase == "reorder" {
			b.rows[0], b.rows[50] = b.rows[50], b.rows[0]
		}
		if phase == "message" {
			b.rows[20].Text = "合成人选20 新来信 今天"
			b.rows[20].Fields["last_message"] = "新来信"
		}
		rows, err := runtime.ScanUnreadConversations(context.Background(), b, cfg)
		if err != nil || len(rows) != 51 {
			t.Fatalf("BOSS扫描不完整：%d %v", len(rows), err)
		}
		for _, row := range rows {
			if len(row.Fields["contact_list_signature"]) != 64 {
				t.Fatalf("BOSS扫描违反全部列表合同：%s", row.Key)
			}
		}
		pending, _, err := f.reviewAllContacts(context.Background(), prepared, rows, nil)
		if err != nil {
			t.Fatalf("成功扫描后在Flow列表核对阶段失败：%v", err)
		}
		if phase != "message" && len(pending) != 0 {
			t.Fatalf("基线或换位被当成新消息：%+v", pending)
		}
		if phase == "message" && (len(pending) != 1 || pending[0].PlatformThreadID != "1020-0") {
			t.Fatalf("新来信未准确进入Flow待办：%+v", pending)
		}
	}
}

// contactReviewTestLogger 记录失败步骤及可信诊断，不通过错误文案反推阶段。
type contactReviewTestLogger struct {
	step string
	err  error
}

// Step 保存本次流程实际报告的步骤与错误。
func (l *contactReviewTestLogger) Step(_, _, step, _ string, _ time.Time, err error) {
	l.step, l.err = step, err
}

// TestAllContactBusinessFailureLogsItsOwnStage 验证扫描成功后的列表合同失败会准确记为核对列表，并有不含招聘原文的安全原因。
func TestAllContactBusinessFailureLogsItsOwnStage(t *testing.T) {
	f, prepared := newReliabilityFlow(t, "")
	b, cfg := bossContractFixture()
	f.Browser, prepared.Platform = b, cfg
	logger := &contactReviewTestLogger{}
	f.Logger = logger
	// 扫描成功返回了行，但缺少必须的变化摘要，复现旧BOSS与Flow的接口断点。
	scanner := captureUnreadScanner{items: []model.Conversation{{Key: "synthetic-thread", PlatformThreadID: "synthetic-thread", Name: "合成人选"}}}
	_, _, err := f.processCheckpoint(context.Background(), prepared, scanner, &autoReplyRuntimeStub{}, nil, 1, &shared.Stats{}, &shared.ConsecutiveErrorPolicy{}, nil)
	if err == nil || logger.step != "review_contact_list" || len(failurediag.Details(logger.err)) != 1 {
		t.Fatalf("扫描业务失败错报页面初始化：step=%s error=%v", logger.step, err)
	}
}

// bossCountedScanner 模拟同一设备回传的本轮消息角标，nil 代表旧设备没有此能力。
type bossCountedScanner struct {
	captureUnreadScanner
	total *int
}

// AutoReplyInboxUnread 返回测试指定的本轮总未读数。
func (s bossCountedScanner) AutoReplyInboxUnread() *int { return s.total }

// TestBossCountedInboxOnlyOpensUnread 核对旧轮查、翻页、角标延迟、相同来信重新变未读及旧设备兼容。
func TestBossCountedInboxOnlyOpensUnread(t *testing.T) {
	f, prepared := newReliabilityFlow(t, "")
	b, cfg := bossContractFixture()
	f.Browser, prepared.Platform = b, cfg
	ctx := context.Background()
	runtime := boss.NewRuntime()
	total := 0
	scanner := bossCountedScanner{total: &total}
	// check 用真实的联系人解析和列表事务核对本轮入队结果。
	check := func(s bossCountedScanner, n, want int) {
		t.Helper()
		rows, err := runtime.ScanUnreadConversations(ctx, b, cfg)
		if err != nil {
			t.Fatal(err)
		}
		pending, reviews, err := f.reviewAllContacts(ctx, prepared, rows[:n], s)
		if err != nil || len(pending) != want || (want == 1 && pending[0].PlatformThreadID != "1020-0") {
			t.Fatalf("入队错误：总角标=%v 期望=%d 实际=%d err=%v", s.total, want, len(pending), err)
		}
		if want == 1 && s.total != nil {
			v := reviews["1020-0"]
			if !v.After.IsZero() {
				t.Fatal("未读被旧的列表时间限制")
			}
			if err := f.Cloud.AckAutoReplyList(ctx, credentials(prepared), "boss", prepared.Request.PlatformAccountID, "", v); err != nil {
				t.Fatal(err)
			}
		}
	}
	check(bossCountedScanner{}, 21, 0)
	b.rows[20].Fields["last_message"] = "内容变化"
	b.rows[20].Text = "合成人选20 内容变化 今天"
	check(bossCountedScanner{}, 21, 1)
	check(scanner, 51, 0)
	b.rows[20].Fields["unread_count"] = "1"
	check(scanner, 51, 1)
	check(scanner, 51, 0)
	b.rows[20].Fields["unread_count"] = ""
	check(scanner, 51, 0)
	total = 2
	b.rows[22].Fields["last_message"] = "已读回执"
	b.rows[22].Text = "合成人选22 已读回执 今天"
	b.rows[20].Fields["unread_count"] = "1"
	check(scanner, 51, 1)
}
