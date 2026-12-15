// 本文件用合成猎聘猎头端会话验证未读切换、同名核验、来信变更和单次按键发送。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// replyBrowser 只模拟猎聘页面已经呈现的联系人、聊天头、输入框和气泡。
type replyBrowser struct {
	model.Browser
	cfg                            model.Config
	page, id, cid, position, draft string
	unread, interrupt, closed      bool
	drawerClosed                   bool
	incoming, sent                 []contract.FindAllItem
	presses                        int
}

// newReplyBrowser 准备同名候选人测试数据，每次使用独立会话与原平台选择器。
func newReplyBrowser(t *testing.T, i int) (*replyBrowser, model.AutoReplyConversationSnapshot) {
	t.Helper()
	id := fmt.Sprintf("%032x", i+1)
	b := &replyBrowser{cfg: pagingConfig(t), page: "https://h.liepin.com/", id: id, cid: fmt.Sprintf("cid%d", i), position: "开发工程师"}
	b.incoming = []contract.FindAllItem{{Fields: map[string]string{"body_class": "message-item-receive", "message_text": "可以聊聊吗", "message_meta": url.QueryEscape(`{"message_id":"in"}`)}}}
	return b, model.AutoReplyConversationSnapshot{PlatformThreadID: id, PlatformCandidateID: b.cid, CommunicationPosition: b.position, CandidateName: "同名", ExpectedSendMessageKey: "in"}
}

// ListPages 返回唯一本轮活动标签页。
func (b *replyBrowser) ListPages(context.Context) (contract.PageListResult, error) {
	return contract.PageListResult{Pages: []contract.PageInfo{{Current: true, URL: b.page}}}, nil
}

// Read 按配置字段返回当前候选人、选中行、岗位和草稿。
func (b *replyBrowser) Read(_ context.Context, q contract.ElementReadRequest) (contract.ReadResult, error) {
	v := map[string]string{
		"message.current_name":        "同名",
		"message.current_position":    "沟通职位：" + b.position,
		"message.candidate_id_source": "cid=" + b.cid,
		"message.active_thread":       url.QueryEscape(fmt.Sprintf(`{"to_imid":"%s"}`, b.id)),
		"message.input":               b.draft,
	}
	for k, text := range v {
		if q.Selector.Description == b.cfg.Selectors[k].Description {
			return contract.ReadResult{Value: text, Property: q.Property}, nil
		}
	}
	return contract.ReadResult{}, fmt.Errorf("未预期的读取 %s", q.Selector.Description)
}

// FindAll 模拟已打开联系人抽屉、重复未读行和聊天末尾。未切到未读时不提供列表。
func (b *replyBrowser) FindAll(_ context.Context, q contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	switch q.Selector.Description {
	case b.cfg.Selectors["message.closed_account_ack"].Description:
		if b.closed {
			return []contract.FindAllItem{{Text: "知道了"}}, nil
		}
		return nil, nil
	case b.cfg.Selectors["message.drawer"].Description:
		if b.drawerClosed {
			return nil, nil
		}
		return []contract.FindAllItem{{}}, nil
	case b.cfg.Selectors["message.entry_unread_count"].Description:
		return nil, nil
	case b.cfg.Selectors["message.unread_tab_selected"].Description:
		if b.unread {
			return []contract.FindAllItem{{}}, nil
		}
		return nil, nil
	case b.cfg.Selectors["message.unread_item"].Description:
		if !b.unread || q.Fields["thread_meta"].ReadAttribute == "" {
			return nil, errors.New("没有切换到未读或缺少会话编号")
		}
		row := contract.FindAllItem{Fields: map[string]string{"name": "同名", "thread_meta": url.QueryEscape(fmt.Sprintf(`{"to_imid":"%s"}`, b.id)), "unread_count": "2"}}
		notice := contract.FindAllItem{Fields: map[string]string{
			"name": "同名", "unread_count": "1", "last_message": "对方向您发起沟通",
			"thread_meta": url.QueryEscape(fmt.Sprintf(`{"to_imid":"%s"}`, strings.Repeat("f", 32))),
		}}
		return []contract.FindAllItem{notice, row, row, {Fields: map[string]string{"name": "系统提示", "unread_count": "1"}}}, nil
	case b.cfg.Selectors["message.item"].Description:
		return append(b.incoming, b.sent...), nil
	}
	return nil, fmt.Errorf("未预期的列表 %s", q.Selector.Description)
}

// Click 只允许打开联系人、切换未读标签和关闭已确认的注销提示。
func (b *replyBrowser) Click(_ context.Context, q contract.ElementClickRequest) (contract.ClickResult, error) {
	if b.drawerClosed && q.Selector.Description == b.cfg.Selectors["message.entry"].Description {
		b.drawerClosed = false
		return contract.ClickResult{Clicked: true}, nil
	}
	if b.closed && q.Selector.Description == b.cfg.Selectors["message.closed_account_ack"].Description {
		b.closed = false
		return contract.ClickResult{Clicked: true}, nil
	}
	if q.Selector.Description != b.cfg.Selectors["message.unread_tab"].Description {
		return contract.ClickResult{}, errors.New("非预期的点击")
	}
	b.unread = true
	return contract.ClickResult{Clicked: true}, nil
}

// Input 模拟写入草稿，以及此刻候选人追加了一条新消息的场景。
func (b *replyBrowser) Input(_ context.Context, q contract.ElementInputRequest) (contract.InputResult, error) {
	b.draft = q.Text
	if b.interrupt {
		b.incoming = append(b.incoming, contract.FindAllItem{Fields: map[string]string{"body_class": "message-item-receive", "message_text": "还有个问题"}})
	}
	return contract.InputResult{}, nil
}

// PressKey 强制核对发送前页面、焦点、草稿和输入框，按一次键只出现一条己方消息。
func (b *replyBrowser) PressKey(_ context.Context, q contract.KeyboardPressRequest) (contract.KeyboardPressResult, error) {
	b.presses++
	if q.Key != "Enter" || q.ExpectedPageURL != b.page || !q.RequireFocus || q.Target == nil || q.ExpectedValue == nil || *q.ExpectedValue != b.draft {
		return contract.KeyboardPressResult{}, errors.New("发送保护缺失")
	}
	b.sent = append(b.sent, contract.FindAllItem{Fields: map[string]string{"body_class": "message-item-send", "message_text": b.draft}})
	b.draft = ""
	return contract.KeyboardPressResult{Pressed: true}, nil
}

// TestHunterUnreadThreads 验证切换、去重和定位新会话不会污染共享配置。
func TestHunterUnreadThreads(t *testing.T) {
	b, s := newReplyBrowser(t, 1)
	rows, err := NewRuntime().ScanUnreadConversations(context.Background(), b, b.cfg)
	if err != nil || len(rows) != 1 || rows[0].PlatformThreadID != s.PlatformThreadID || !rows[0].Unread {
		t.Fatalf("未读列表异常 %+v %v", rows, err)
	}
	scoped, err := threadConfig(b.cfg, s.PlatformThreadID)
	if err != nil || !strings.Contains(scoped.Selectors["message.contact_item"].Target.Selectors[0].Value, b.id) || !strings.Contains(b.cfg.Selectors["message.thread_row"].Target.Selectors[0].Value, "{{thread}}") {
		t.Fatal("按会话编号定位失败", err)
	}
	if _, err = threadConfig(b.cfg, "不合规的会话编号"); err == nil {
		t.Fatal("编号异常应停止")
	}
}

// TestHunterSendGuard 验证错误账号、同名不同人、跨平台、岗位切换、旧草稿和发送中来信全部停止。
func TestHunterSendGuard(t *testing.T) {
	for _, kind := range []string{"account", "thread", "cid", "page", "position", "draft", "late", "missing", "old"} {
		t.Run(kind, func(t *testing.T) {
			b, s := newReplyBrowser(t, 1)
			switch kind {
			case "account":
				s.Conversation.PlatformAccountID = "other"
			case "thread":
				b.id = strings.Repeat("d", 32)
			case "cid":
				b.cid = "another"
			case "page":
				b.page = "https://liepin.com/"
			case "position":
				b.position = "产品经理"
			case "draft":
				b.draft = "用户草稿"
			case "late":
				b.interrupt = true
			case "missing":
				s.ExpectedSendMessageKey = ""
			case "old":
				s.ExpectedSendMessageKey = "old"
			}
			err := NewRuntime().SendAutoReplyMessage(context.Background(), b, b.cfg, s, "已收到")
			if err == nil || b.presses != 0 || (kind == "draft" && b.draft != "用户草稿") {
				t.Fatalf("不应发出或覆盖草稿 %v", err)
			}
			if (kind == "late" || kind == "old") && !errors.Is(err, model.ErrAutoReplySupersededBeforeSend) {
				t.Fatalf("新消息应触发重新判断 %v", err)
			}
		})
	}
}

// TestHunterMissingPositionOnlyAllowsCapture 验证没有沟通岗位时只能采集消息，不能跳过身份或发送检查。
func TestHunterMissingPositionOnlyAllowsCapture(t *testing.T) {
	b, s := newReplyBrowser(t, 0)
	r := NewRuntime()
	ctx := context.Background()
	b.position, s.CommunicationPosition = "", ""
	if err := r.checkOpenedConversation(ctx, b, b.cfg, s); err != nil {
		t.Fatal(err)
	}
	if r.checkDelivery(ctx, b, b.cfg, s) == nil {
		t.Fatal("没有岗位不能发送或采集简历")
	}
	if _, open, err := r.ReadOpenAutoReplyLatestMessage(ctx, b, b.cfg, s); open || err != nil {
		t.Fatalf("无岗位会话不应当作待回复窗口复用 open=%v err=%v", open, err)
	}
	s.Conversation.CommunicationPosition = "原岗位"
	if r.checkOpenedConversation(ctx, b, b.cfg, s) == nil {
		t.Fatal("原岗位丢失不能作为从未显示岗位处理")
	}
	s.Conversation.CommunicationPosition = ""
	b.position = "新岗位"
	if r.checkOpenedConversation(ctx, b, b.cfg, s) == nil {
		t.Fatal("不能忽略读取途中发生的岗位变化")
	}
	b.position, b.cid = "", "other"
	if r.checkOpenedConversation(ctx, b, b.cfg, s) == nil {
		t.Fatal("不能采集另一人的消息")
	}
}

// TestHunterAttachmentSource 验证下载只认本次候选人发来的单张目标卡片，重试时不接收其他来源。
func TestHunterAttachmentSource(t *testing.T) {
	b, _ := newReplyBrowser(t, 1)
	check := func(id string) error { return checkHunterAttachmentSource(context.Background(), b, b.cfg, id) }
	if check("in") == nil {
		t.Fatal("普通来信不能作附件依据")
	}
	b.incoming[0].Fields["resume_card"] = "在线简历"
	if check("in") == nil {
		t.Fatal("只有在线入口不能认领附件")
	}
	b.incoming[0].Fields["resume_card"] = "在线简历\n附件简历"
	if err := check("in"); err != nil {
		t.Fatal(err)
	}
	if check("old") == nil {
		t.Fatal("新卡片不可冒充旧附件")
	}
	b.incoming[0].Fields["body_class"] = "message-item-send"
	if check("in") == nil {
		t.Fatal("不应采集自己发送的简历")
	}
}

// TestHunterOnlineOnlyCard 验证仅在线卡片不重复触发旧消息，混合历史仍可定位真实附件。
func TestHunterOnlineOnlyCard(t *testing.T) {
	items := []contract.FindAllItem{
		{Fields: map[string]string{"direction": "candidate", "message_text": "文件", "resume_card": "在线简历\n附件简历"}},
		{Fields: map[string]string{"direction": "candidate", "message_text": "简历", "resume_card": "在 线简历"}},
	}
	now := time.Now()
	old, err := common.ParseConfiguredAutoReplyMessages(items, hliepinAutoReplyMessageRules, now)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := parseHLiepinAutoReplyMessages(items, now)
	if err != nil || len(messages) != 2 || messages[1].MessageType != "card" || old[1].Key != messages[1].Key || string(messages[1].CardContent) != string(old[1].CardContent) {
		t.Fatalf("在线卡片的身份或摘要丢失：%v %v", messages, err)
	}
	if ok, id := common.ConfiguredAutoReplyResumeCard(messages); !ok || id != old[0].Key {
		t.Fatal("新在线卡片不能顶替旧附件")
	}
	if ok, _ := common.ConfiguredAutoReplyResumeCard(messages[1:]); ok || OnlineOnlyResumeCard(nil) || OnlineOnlyResumeCard([]byte(`{"summary":"简历"}`)) {
		t.Fatal("仅在线卡片应跳过下载，摘要缺失或不完整则不猜测")
	}
}

// TestHunterHundredReplies 验证一百个同名会话各自回读成功，重复使用原来信不能再按发送键。
func TestHunterHundredReplies(t *testing.T) {
	ctx := context.Background()
	r := NewRuntime()
	for i := 0; i < 100; i++ {
		b, s := newReplyBrowser(t, i)
		reply := fmt.Sprintf("你好，收到了第%d份测试资料", i+1)
		if err := r.SendAutoReplyMessage(ctx, b, b.cfg, s, reply); err != nil {
			t.Fatal(err)
		}
		rows, _, err := r.ReadAutoReplyReceiptWindow(ctx, b, b.cfg, s)
		if err != nil || len(rows) != 2 || rows[0].Direction != "candidate" || rows[1].Direction != "self" || rows[1].TextContent != reply {
			t.Fatalf("第%d次回读失败 %v %+v", i+1, err, rows)
		}
		if err = r.SendAutoReplyMessage(ctx, b, b.cfg, s, reply); err == nil || b.presses != 1 {
			t.Fatalf("不能重复发送 %v", err)
		}
	}
}

// TestHunterClosedAccount 验证只有明确出现注销提示才关闭并返回可跳过的结果。
func TestHunterClosedAccount(t *testing.T) {
	b, _ := newReplyBrowser(t, 1)
	b.closed = true
	if err := acknowledgeClosedAccount(context.Background(), b, b.cfg); !errors.Is(err, model.ErrAutoReplyAccountClosed) || b.closed || b.presses != 0 {
		t.Fatal("未识别注销弹窗", err)
	}
	if err := acknowledgeClosedAccount(context.Background(), b, b.cfg); err != nil {
		t.Fatal("普通页面被误判为注销", err)
	}
}

// pendingHunterBrowser 模拟未读消失、全部分组分批加载后才出现目标行的情况。
type pendingHunterBrowser struct {
	*replyBrowser
	all    bool
	wheels int
}

// FindAll 仅在两次真实滚动之后允许按原编号找到行，拒绝以名称代替。
func (b *pendingHunterBrowser) FindAll(ctx context.Context, q contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	switch q.Selector.Description {
	case b.cfg.Selectors["message.all_tab_selected"].Description:
		if b.all {
			return []contract.FindAllItem{{}}, nil
		}
		return nil, nil
	case b.cfg.Selectors["message.thread_row"].Description:
		if !strings.Contains(q.Selector.Target.Selectors[0].Value, b.id) {
			return nil, errors.New("未使用会话编号")
		}
		if b.all && b.wheels == 2 {
			return []contract.FindAllItem{{}}, nil
		}
		return nil, nil
	}
	return b.replyBrowser.FindAll(ctx, q)
}

// Click 验证恢复过程中只切分组，不能点击任何候选人。
func (b *pendingHunterBrowser) Click(ctx context.Context, q contract.ElementClickRequest) (contract.ClickResult, error) {
	if q.Selector.Description == b.cfg.Selectors["message.all_tab"].Description {
		b.all = true
		b.unread = false
		return contract.ClickResult{Clicked: true}, nil
	}
	b.all = false
	return b.replyBrowser.Click(ctx, q)
}

// Scroll 只允许在全部联系人抽屉上向下滚动。
func (b *pendingHunterBrowser) Scroll(_ context.Context, q contract.ScrollRequest) (contract.ScrollResult, error) {
	if !b.all || q.WheelAnchor == nil || q.WheelAnchor.Description != b.cfg.Selectors["message.drawer_scroll"].Description || q.Distance <= 0 {
		return contract.ScrollResult{}, errors.New("错误的滚动区域")
	}
	b.wheels++
	return contract.ScrollResult{Scrolled: true}, nil
}

// TestHunterPendingThreadReload 验证补回已读待办后会返回未读列表，不会反复扫描同一人。
func TestHunterPendingThreadReload(t *testing.T) {
	base, s := newReplyBrowser(t, 5)
	b := &pendingHunterBrowser{replyBrowser: base}
	b.unread = true
	cfg, err := threadConfig(b.cfg, s.PlatformThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if err = prepareHunterThread(context.Background(), b, cfg, false); err != nil || !b.all || b.wheels != 2 {
		t.Fatal("未找回已读待办", err, b.wheels)
	}
	if err = selectHunterUnread(context.Background(), b, b.cfg); err != nil || !b.unread || b.all {
		t.Fatal("未回到未读分组", err)
	}
}

// hunterBatchBrowser 模拟含系统提示的长列表，记录每轮实际请求条数。
type hunterBatchBrowser struct {
	*replyBrowser
	sparse bool
	limits []int
}

// FindAll 返回指定数量的真实编号，稀疏模式下前十二行都是通知。
func (b *hunterBatchBrowser) FindAll(ctx context.Context, q contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	if q.Selector.Description != b.cfg.Selectors["message.unread_item"].Description {
		return b.replyBrowser.FindAll(ctx, q)
	}
	b.limits = append(b.limits, q.MaxItems)
	items := make([]contract.FindAllItem, q.MaxItems)
	for i := range items {
		summary := "沟通消息"
		if b.sparse && i < 12 {
			summary = "对方向您发起沟通"
		}
		items[i].Fields = map[string]string{"name": "同名", "unread_count": "1", "last_message": summary, "thread_meta": url.QueryEscape(fmt.Sprintf(`{"to_imid":"%032x"}`, i+1))}
	}
	return items, nil
}

// TestHunterUnreadWithoutBadge 验证已收起的入口没有红点时，仍可处理启动前的历史未读。
func TestHunterUnreadWithoutBadge(t *testing.T) {
	b, _ := newReplyBrowser(t, 0)
	b.drawerClosed = true
	rows, err := NewRuntime().ScanUnreadConversations(context.Background(), b, b.cfg)
	if err != nil || b.drawerClosed || !b.unread || len(rows) != 1 || rows[0].PlatformThreadID != b.id {
		t.Fatalf("没有取到历史未读 rows=%d err=%v", len(rows), err)
	}
}

// TestHunterUnreadWindow 验证连续短扫后定期深入列表，开头全是通知时本轮立即扩大读取。
func TestHunterUnreadWindow(t *testing.T) {
	base, _ := newReplyBrowser(t, 0)
	b := &hunterBatchBrowser{replyBrowser: base}
	r := NewRuntime()
	for _, num := range []int{12, 12, 12, 100} {
		rows, err := r.ScanUnreadConversations(context.Background(), b, b.cfg)
		if err != nil || len(rows) != num {
			t.Fatal("连续扫描未保留完整列表", err, len(rows))
		}
	}
	b.sparse = true
	rows, err := r.ScanUnreadConversations(context.Background(), b, b.cfg)
	if err != nil || len(rows) != 88 || len(b.limits) != 6 || b.limits[5] != 100 {
		t.Fatal("未读被系统提示挡住", err, len(rows), b.limits)
	}
}
