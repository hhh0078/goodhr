// 本文件用合成猎聘猎头端会话验证未读切换、同名核验、来信变更和单次按键发送。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// replyBrowser 只模拟猎聘页面已经呈现的联系人、聊天头、输入框和气泡。
type replyBrowser struct {
	model.Browser
	cfg                            model.Config
	page, id, cid, position, draft string
	unread, interrupt, closed      bool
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
		return []contract.FindAllItem{{}}, nil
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

// Click 只允许切换未读标签和关闭已确认的注销提示。
func (b *replyBrowser) Click(_ context.Context, q contract.ElementClickRequest) (contract.ClickResult, error) {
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
