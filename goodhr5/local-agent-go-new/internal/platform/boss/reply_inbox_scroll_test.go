// Package boss 本文件验证右侧虚拟联系人列表滚动、延迟加载、总数归零和发送后列表重排的身份约束。
package boss

import (
	"context"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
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
