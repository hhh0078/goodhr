// Package boss 本文件验证右侧虚拟联系人列表滚动、延迟加载、总数归零和发送后列表重排的身份约束。
package boss

import (
	"context"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// TestBossInboxFindsUnreadInSameSizeWindow 验证角标仍有未读时等待底部加载，同样的行数也能发现新联系人。
func TestBossInboxFindsUnreadInSameSizeWindow(t *testing.T) {
	r, b, cfg := bossContactFixture(2)
	cfg.Selectors["message.entry_unread_count"] = bossReplySelector("badge")
	cfg.Selectors["message.drawer_scroll"] = bossReplySelector("drawer")
	b.values = map[string]string{"badge": "3"}
	b.contacts[0].Fields["unread_count"] = "1"
	rows, err := r.scanBossInbox(context.Background(), b, cfg)
	if err != nil || !rows[0].Unread || b.scrolls != 0 {
		t.Fatal("启动前已有的未读没有优先返回", err)
	}
	b.contacts[0].Fields["unread_count"] = ""
	b.onScroll = func(b *bossReplyTestBrowser) {
		if b.scrolls == 2 {
			b.contacts[1] = contract.FindAllItem{Text: "新窗口里的未读", Fields: map[string]string{"name": "另一位", "thread_id": "9001-0", "unread_count": "2"}}
		}
	}
	rows, err = r.scanBossInbox(context.Background(), b, cfg)
	if err != nil || b.scrolls != 2 || len(rows) != 1 || rows[0].PlatformThreadID != "9001-0" || !rows[0].Unread || b.clicks != 0 {
		t.Fatal("没有在延迟加载后识别新未读，或把已读历史也交给服务器", err)
	}
	delete(b.values, "badge")
	b.contacts[1].Fields["unread_count"] = ""
	if _, err = r.scanBossInbox(context.Background(), b, cfg); err != nil || r.inboxScan.direction != 0 {
		t.Fatal("未读清零后没有返回列表开头", err)
	}
	idle := b.scrolls
	if _, err = r.scanBossInbox(context.Background(), b, cfg); err != nil || b.scrolls != idle {
		t.Fatal("未读已清零仍反复滚轮", err)
	}
}

// TestBossInboxStaleBadgeUsesBoundedScroll 验证红点数字暂未同步时，一次检查可退出并能反向巡查新来信。
func TestBossInboxStaleBadgeUsesBoundedScroll(t *testing.T) {
	r, b, cfg := bossContactFixture(1)
	cfg.Selectors["message.entry_unread_count"] = bossReplySelector("badge")
	cfg.Selectors["message.drawer_scroll"] = bossReplySelector("drawer")
	b.values = map[string]string{"badge": "99+"}
	if _, err := r.scanBossInbox(context.Background(), b, cfg); err != nil || b.scrolls != 3 || r.inboxScan.direction != -1 || b.clicks != 0 {
		t.Fatal("过期红点导致死循环或打开无关会话", err)
	}
	b.values["badge"] = "读数错误"
	if _, err := r.scanBossInbox(context.Background(), b, cfg); err == nil || b.scrolls != 3 {
		t.Fatal("不可读的角标被当成清零")
	}
}

// TestBossReceiptOnlyAllowsUnmountedMatchingActiveRow 验证真实送达后行暂时卸载只可读，串行、错岗、错人、换页均不确认。
func TestBossReceiptOnlyAllowsUnmountedMatchingActiveRow(t *testing.T) {
	for _, tc := range []string{"row_missing", "different_row", "different_job", "different_native_id", "different_page", "unbound_thread", "missing_anchor"} {
		t.Run(tc, func(t *testing.T) {
			b, cfg, sn := bossIdentityFixture()
			sn.DeliveryPageURL = cfg.MessagesURL
			sn.ExpectedSendMessageKey = "入站原消息"
			delete(b.values, "thread")
			switch tc {
			case "different_row":
				b.values["thread"] = "888888-0"
			case "different_job":
				b.values["position"] = "其他岗位"
			case "different_native_id":
				b.values["phone"] = "get_phone_888888"
			case "different_page":
				sn.DeliveryPageURL += "/other"
			case "unbound_thread":
				sn.PlatformThreadID = "other"
			case "missing_anchor":
				sn.ExpectedSendMessageKey = ""
			}
			ok, err := bossAutoReplyConversationMatches(context.Background(), b, cfg, sn, true)
			if (ok && err == nil) != (tc == "row_missing") {
				t.Fatal("只读回执核验结果不符", err)
			}
			if err = ensureBossAutoReplyConversation(context.Background(), b, cfg, sn); err == nil || b.clicks != 0 {
				t.Fatal("缺少活动行时放行了可发送动作")
			}
		})
	}
}

// TestBossInboxReusesVisibleEntry 非推荐路径存在同源消息角标时复用原标签，其他站点的相似入口不能通过核验。
func TestBossInboxReusesVisibleEntry(t *testing.T) {
	r, base, cfg := bossContactFixture(1)
	cfg.MessagesURL = "https://example.test/chat"
	cfg.Selectors["message.entry_unread_count"] = bossReplySelector("badge")
	base.messages = []contract.FindAllItem{{Text: "3"}}
	b := &restoredInboxBrowser{bossReplyTestBrowser: base, pages: []contract.PageInfo{{PageID: "current", Current: true, URL: "https://example.test/search"}}}
	ctx := context.Background()
	if err := r.OpenMessagesPage(ctx, b, cfg); err != nil {
		t.Fatal(err)
	}
	page, err := bossInboxPageURL(ctx, b, cfg, true)
	if err != nil || page != "https://example.test/search" || b.selected != 0 || len(b.pages) != 1 {
		t.Fatal(page, err)
	}
	b.pages[0].URL = "https://other.example.test/search"
	if _, err = bossInboxPageURL(ctx, b, cfg, false); err == nil {
		t.Fatal("误接收别站入口")
	}
}

// TestBossLatestAfterReorderOnlyReadsBoundChat 验证发送回执后活动行卸载仍能读插话，不能借该回执写消息、错岗或跨账号。
func TestBossLatestAfterReorderOnlyReadsBoundChat(t *testing.T) {
	b, cfg, sn := bossIdentityFixture()
	b.messages = []contract.FindAllItem{bossTestMessage("昨天 20:01", "item-friend", "之前"), bossTestMessage("00:10", "item-myself", "已答复")}
	sn.PlatformAccountID = "account"
	ctx := context.Background()
	r := NewRuntime()
	delete(b.values, "thread")
	if _, err := r.ReadLatestAutoReplyMessage(ctx, b, cfg, sn); err == nil {
		t.Fatal("无回执也放行")
	}
	proof := sn
	proof.ExpectedSendMessageKey, proof.DeliveryPageURL = "anchor", cfg.MessagesURL
	r.RememberAutoReplyReceipt(proof)
	latest, err := r.ReadLatestAutoReplyMessage(ctx, b, cfg, sn)
	if err != nil || latest.Direction != "self" {
		t.Fatal("发送后误报换人", err)
	}
	b.messages = append(b.messages, bossTestMessage("00:11", "item-friend", "还有一个问题"))
	latest, opened, err := r.ReadOpenAutoReplyLatestMessage(ctx, b, cfg, sn)
	if err != nil || !opened || latest.Direction != "candidate" {
		t.Fatal("没有读到插话", err)
	}
	if err := verifyBossOpenAction(ctx, b, cfg, sn, cfg.MessagesURL); err == nil {
		t.Fatal("回执绕过发送核验")
	}
	for field, wrong := range map[string]string{"thread": "9999-0", "candidate": "get_resume_8888", "name": "其他人", "position": "其他岗位"} {
		old, ok := b.values[field]
		b.values[field] = wrong
		if _, err := r.ReadLatestAutoReplyMessage(ctx, b, cfg, sn); err == nil {
			t.Fatal("复查漏核", field)
		}
		if ok {
			b.values[field] = old
		} else {
			delete(b.values, field)
		}
	}
	sn.PlatformAccountID = "other"
	if _, err := r.ReadLatestAutoReplyMessage(ctx, b, cfg, sn); err == nil || b.clicks != 0 {
		t.Fatal("跨账号回读或点击了联系人")
	}
}

// TestBossFollowupNeedsRestoredNativeRow 验证第二次操作前必须通过滚轮找回原会话，错号或持续缺行时禁止继续。
func TestBossFollowupNeedsRestoredNativeRow(t *testing.T) {
	for _, id := range []string{"754299372-0", "8888-0", ""} {
		b, cfg, s := bossIdentityFixture()
		delete(b.values, "thread")
		cfg.Selectors["message.drawer_scroll"] = bossReplySelector("drawer")
		cfg.Selectors["message.contact_item"] = bossReplySelector("contacts")
		r := NewRuntime()
		proof := s
		proof.ExpectedSendMessageKey, proof.DeliveryPageURL = "anchor", cfg.MessagesURL
		r.RememberAutoReplyReceipt(proof)
		b.onScroll = func(b *bossReplyTestBrowser) {
			if id != "" {
				b.values["thread"] = id
				b.messages = []contract.FindAllItem{{Text: "当前行"}}
			}
		}
		err := r.restoreFollowupRow(context.Background(), b, cfg, s)
		if (err == nil) != (id == s.PlatformThreadID) || b.clicks != 0 || b.scrolls < 1 || b.scrolls > 2 {
			t.Fatal("跟进恢复没有按真实编号核实", id, b.scrolls, err)
		}
	}
}

// reorderingBossBrowser 模拟活动行在定位与读取属性之间被虚拟列表回收，记录滚动方向。
type reorderingBossBrowser struct {
	*bossReplyTestBrowser
	reads      int
	directions []int
}

// Read 首次获取活动行属性返回真实设备上观察到的读取超时。
func (b *reorderingBossBrowser) Read(ctx context.Context, req contract.ElementReadRequest) (contract.ReadResult, error) {
	if req.Selector.Description == "thread" {
		b.reads++
		if b.reads == 1 {
			return contract.ReadResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "INTERNAL_ERROR"}}
		}
	}
	return b.bossReplyTestBrowser.Read(ctx, req)
}

// Scroll 仅记录方向，模拟到顶后另一个屏幕加载旧联系人。
func (b *reorderingBossBrowser) Scroll(ctx context.Context, req contract.ScrollRequest) (contract.ScrollResult, error) {
	b.directions = append(b.directions, req.Distance)
	return b.bossReplyTestBrowser.Scroll(ctx, req)
}

// TestReceiptRemountRechecksOnlyRead 只有只读回执能复查，实际发送和不符的会话编号始终拒绝。
func TestReceiptRemountRechecksOnlyRead(t *testing.T) {
	for _, mode := range []string{"missing", "other", "write"} {
		base, cfg, s := bossIdentityFixture()
		b := &reorderingBossBrowser{bossReplyTestBrowser: base}
		s.DeliveryPageURL, s.ExpectedSendMessageKey = cfg.MessagesURL, "anchor"
		delete(b.values, "thread")
		if mode == "other" {
			b.values["thread"] = "9988-0"
		}
		ok, err := bossAutoReplyConversationMatches(context.Background(), b, cfg, s, mode != "write")
		if (err == nil && ok) != (mode == "missing") || b.clicks != 0 || (b.reads == 1) != (mode == "write") {
			t.Fatal(mode, b.reads, err)
		}
	}
}

// TestSeekReorderedContactFromTop 从当前位置先回查上方，确认到顶才反向，不点击列表。
func TestSeekReorderedContactFromTop(t *testing.T) {
	for _, turns := range []int{1, 3} {
		base, cfg, _ := bossIdentityFixture()
		b := &reorderingBossBrowser{bossReplyTestBrowser: base}
		cfg.Selectors["message.drawer_scroll"] = bossReplySelector("drawer")
		cfg.Selectors["message.contact_item"] = bossReplySelector("contacts")
		b.onScroll = func(x *bossReplyTestBrowser) {
			if x.scrolls == turns {
				x.messages = []contract.FindAllItem{{Text: "目标"}}
			}
		}
		rows, err := seekBossContact(context.Background(), b, cfg, contract.ElementFindAllRequest{Selector: bossReplySelector("specific"), MaxItems: 2}, true)
		if err != nil || len(rows) != 1 || len(b.directions) != turns || b.directions[0] >= 0 || turns == 3 && b.directions[2] <= 0 || b.clicks != 0 {
			t.Fatal(turns, b.directions, err)
		}
	}
}

// distantContactBrowser 模拟远处已有挂载的联系人在真实滚动后被列表替换。
type distantContactBrowser struct {
	*bossReplyTestBrowser
	scroll contract.ScrollRequest
}

// Scroll 记录定位目标和鼠标区域，模拟多次滚轮后到达。
func (b *distantContactBrowser) Scroll(_ context.Context, req contract.ScrollRequest) (contract.ScrollResult, error) {
	b.scroll = req
	return contract.ScrollResult{Scrolled: true, Attempts: 5}, nil
}

// TestPositionBossContact 验证远处已挂载行先定位再重读，同名换人、重复行或消失都拒绝点击。
func TestPositionBossContact(t *testing.T) {
	for _, mode := range []string{"same", "replaced", "duplicate", "missing"} {
		_, base, cfg := bossContactFixture(1)
		b := &distantContactBrowser{bossReplyTestBrowser: base}
		initial := b.contacts[:1]
		item := model.Conversation{PlatformThreadID: "1000-0", Name: "候选人0"}
		request := contract.ElementFindAllRequest{Selector: cfg.Selectors["message.contact_item"], Fields: cfg.ConversationFields, MaxItems: 2}
		b.contacts = initial
		switch mode {
		case "replaced":
			b.contacts = []contract.FindAllItem{{Fields: map[string]string{"name": item.Name, "thread_id": "9999-0"}}}
		case "duplicate":
			b.contacts = []contract.FindAllItem{initial[0], initial[0]}
		case "missing":
			b.contacts = nil
		}
		err := positionBossContact(context.Background(), b, request, initial, item, bossReplySelector("target").WithinSelector(request.Selector), bossReplySelector("drawer"))
		if (err == nil) != (mode == "same") || len(b.requests) != 1 || b.scroll.Target == nil || b.scroll.Target.Description != "target" || b.scroll.WheelAnchor == nil || b.scroll.WheelAnchor.Description != "drawer" || b.scroll.Distance <= 160 || b.clicks != 0 {
			t.Fatal(mode, err, b.scroll)
		}
	}
}
