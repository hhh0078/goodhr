// Package boss 本文件从当前可见会话核对稳定身份，并按联系人原生编号恢复原会话。
package boss

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var _ model.AutoReplyIdentityVerifier = (*Runtime)(nil)
var _ model.AutoReplyContactInspector = (*Runtime)(nil)

// bossAutoReplyPageURL 只接受当前唯一活动的BOSS会话入口，不替换或重新打开招聘标签页。
func bossAutoReplyPageURL(ctx context.Context, browser model.Browser, cfg model.Config) (string, error) {
	return bossInboxPageURL(ctx, browser, cfg, false)
}

// bossHasInboxEntry 只核对 BOSS 同源页面上的消息角标、已展开列表或消息按钮，未读归零后仍能等待新消息。
func bossHasInboxEntry(ctx context.Context, browser model.Browser, cfg model.Config, page string) (bool, error) {
	current, err := url.Parse(page)
	expected, parseErr := url.Parse(cfg.MessagesURL)
	if err != nil || parseErr != nil || current.Host == "" || current.User != nil || current.Scheme != expected.Scheme || !strings.EqualFold(current.Host, expected.Host) {
		return false, nil
	}
	if _, configured := cfg.Selectors["message.entry_unread_count"]; !configured {
		return false, nil
	}
	for _, key := range []string{"message.entry_unread_count", "message.drawer", "message.entry"} {
		if _, ok := cfg.Selectors[key]; !ok {
			continue
		}
		if found, probeErr := common.ProbeSelectorExists(ctx, browser, cfg, key); probeErr != nil || found {
			return found, probeErr
		}
	}
	return false, nil
}

// bossInboxPageURL 核对推荐页地址。scanning 只在读取联系人时允许恢复唯一的推荐标签页。
func bossInboxPageURL(ctx context.Context, browser model.Browser, cfg model.Config, scanning bool) (string, error) {
	pages, err := browser.ListPages(ctx)
	if err != nil {
		return "", fmt.Errorf("读取当前标签页失败：%w", err)
	}
	if current, currentErr := common.UniqueCurrentPageURLFromList(pages); currentErr == nil {
		if common.PageURLMatches(current, cfg.MessagesURL) {
			return current, nil
		}
		visible, probeErr := bossHasInboxEntry(ctx, browser, cfg, current)
		if probeErr != nil {
			return "", probeErr
		}
		if visible {
			return current, nil
		}
	}
	if scanning {
		restored, err := restoreBossInboxPage(ctx, browser, cfg, pages.Pages)
		if err != nil {
			return "", err
		}
		if restored {
			pages, err = browser.ListPages(ctx)
			if err != nil {
				return "", fmt.Errorf("重新核对招聘标签页失败：%w", err)
			}
		}
	}
	page, err := common.UniqueCurrentPageURLFromList(pages)
	if err != nil {
		return "", err
	}
	if !common.PageURLMatches(page, cfg.MessagesURL) {
		return "", fmt.Errorf("请先切回 BOSS 直聘的「推荐牛人」页，再查看右侧消息列表。")
	}
	return page, nil
}

// restoreBossInboxPage 只选回已存在的唯一推荐页，缺页时交由用户处理，不新开标签。
func restoreBossInboxPage(ctx context.Context, browser model.Browser, cfg model.Config, pages []contract.PageInfo) (bool, error) {
	var inbox contract.PageInfo
	activeSource := false
	for _, page := range pages {
		if page.Current {
			if activeSource || !slices.ContainsFunc(cfg.Behavior.AutoReplyInboxSources, func(source string) bool { return common.PageURLMatches(page.URL, source) }) {
				return false, nil
			}
			activeSource = true
		}
		if common.PageURLMatches(page.URL, cfg.MessagesURL) {
			if inbox.PageID != "" || page.PageID == "" {
				return false, nil
			}
			inbox = page
		}
	}
	if !activeSource && len(pages) != 1 {
		return false, nil
	}
	if inbox.PageID != "" {
		selected, err := browser.UsePage(ctx, contract.PageUseRequest{PageID: inbox.PageID})
		if err == nil && selected.URL != inbox.URL {
			return false, fmt.Errorf("BOSS 推荐页在切换时发生变化，请重新检查消息。")
		}
		return true, err
	}
	return false, nil
}

// ensureBossConversationDrawer 复用全部联系人列表，收起时一次打开并验证；仅扫描允许恢复原推荐页。
func ensureBossConversationDrawer(ctx context.Context, browser model.Browser, cfg model.Config, scanning bool) error {
	if _, err := bossInboxPageURL(ctx, browser, cfg, scanning); err != nil {
		return err
	}
	opened, err := common.ProbeSelectorExists(ctx, browser, cfg, "message.drawer")
	if err != nil || opened {
		return err
	}
	entry, err := common.RequiredSelector(cfg, "message.entry")
	if err != nil {
		return err
	}
	drawer, err := common.RequiredSelector(cfg, "message.drawer")
	if err != nil {
		return err
	}
	open := contract.ElementClickRequest{Selector: entry, Verify: &contract.ClickVerification{TargetVisible: &drawer, TimeoutMS: 5000}}
	expanded, err := common.ProbeSelectorExists(ctx, browser, cfg, "message.drawer_collapse")
	if err != nil {
		return err
	}
	if !expanded {
		_, err = browser.Click(ctx, open)
		var worker *contract.WorkerError
		if !errors.As(err, &worker) || worker == nil || worker.Body.Code != "CLICK_VERIFICATION_FAILED" {
			return err
		}
	}
	// 待加载状态与已收起不同。仅在巡查阶段、原页仍在且没有聊天时允许恢复一次。
	if ready, err := common.SelectorExists(ctx, browser, cfg, "message.drawer"); err != nil || ready {
		return err
	}
	if !scanning {
		return fmt.Errorf("BOSS 消息列表还在加载，暂不打开会话")
	}
	loading, err := common.ProbeSelectorExists(ctx, browser, cfg, "message.drawer_loading")
	if err != nil {
		return err
	}
	if !loading {
		return fmt.Errorf("BOSS 消息栏尚未就绪，请检查右侧消息列表")
	}
	if chat, err := common.ProbeSelectorExists(ctx, browser, cfg, "candidate.chat_modal"); err != nil {
		return err
	} else if chat {
		return fmt.Errorf("BOSS 列表仍在加载，保留当前聊天")
	}
	collapse, err := common.RequiredSelector(cfg, "message.drawer_collapse")
	if err != nil {
		return err
	}
	if _, err = bossInboxPageURL(ctx, browser, cfg, false); err != nil {
		return err
	}
	if ready, err := common.ProbeSelectorExists(ctx, browser, cfg, "message.drawer"); err != nil || ready {
		return err
	}
	if _, err = browser.Click(ctx, contract.ElementClickRequest{Selector: collapse, Verify: &contract.ClickVerification{TargetHidden: &collapse, TimeoutMS: 2000}}); err != nil {
		return err
	}
	if _, err = bossInboxPageURL(ctx, browser, cfg, false); err != nil {
		return err
	}
	_, err = browser.Click(ctx, open)
	return err
}

// VerifyAutoReplyConversationIdentity 逐次读取当前候选人编号和姓名；同名、缺编号及换页均阻止动作。
func (r *Runtime) VerifyAutoReplyConversationIdentity(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	if _, err := common.RequiredSelector(cfg, "message.current_name"); err != nil {
		return err
	}
	name, found, err := common.ReadOptional(ctx, browser, cfg, "message.current_name")
	if err != nil {
		return err
	}
	if !found {
		return model.ErrAutoReplyConversationNotOpen
	}
	return verifyBossIdentityFields(ctx, browser, cfg, snapshot, name, false)
}

// verifyBossIdentityFields 复用本轮已读取的姓名，避免同一个身份核验再次读取相同节点。
func verifyBossIdentityFields(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, name string, receiptOnly bool) error {
	if snapshot.CandidateName == "" || snapshot.PlatformCandidateID == "" || snapshot.PlatformThreadID == "" {
		return fmt.Errorf("指定BOSS会话的姓名或稳定编号不完整，暂不操作")
	}
	page, err := bossAutoReplyPageURL(ctx, browser, cfg)
	if err != nil {
		return err
	}
	if snapshot.DeliveryPageURL != "" && page != snapshot.DeliveryPageURL {
		return fmt.Errorf("消息发送期间BOSS页面已变化，暂不操作")
	}
	if strings.TrimSpace(name) != strings.TrimSpace(snapshot.CandidateName) {
		return fmt.Errorf("当前BOSS聊天不是指定候选人，暂不操作")
	}
	candidateID, err := readBossCurrentCandidateID(ctx, browser, cfg)
	if err != nil {
		return err
	}
	if candidateID == "" || candidateID != snapshot.PlatformCandidateID {
		return fmt.Errorf("当前BOSS候选人编号无法核实，暂不操作")
	}
	if _, configured := cfg.Selectors["message.current_thread_id"]; configured {
		threadID, found, err := common.ReadOptional(ctx, browser, cfg, "message.current_thread_id")
		// 发送时列表可能在定位与读取 key 之间卸载活动行。仅回执允许重新读一次，仍按原编号核验。
		var worker *contract.WorkerError
		if receiptOnly && errors.As(err, &worker) && worker.Body.Code == "INTERNAL_ERROR" && ctx.Err() == nil {
			threadID, found, err = common.ReadOptional(ctx, browser, cfg, "message.current_thread_id")
		}
		if err != nil {
			return err
		}
		if (!found || threadID == "") && strings.HasPrefix(snapshot.PlatformThreadID, "local:") {
			return nil // 无key置顶行已由唯一可见联系人与三个原生按钮编号核实，路由键明确标为本地键。
		}
		// 发送后列表会重排。只读回执允许活动行暂时卸载，页面、岗位和三个聊天按钮仍必须对应发送前的原生编号。
		if !found && receiptOnly && snapshot.DeliveryPageURL != "" && snapshot.ExpectedSendMessageKey != "" && snapshot.CommunicationPosition != "" && bossCandidateIDFromThread(snapshot.PlatformThreadID) == candidateID {
			return nil
		}
		if !found || threadID == "" || threadID != snapshot.PlatformThreadID {
			return fmt.Errorf("当前BOSS会话编号与指定会话不符，暂不操作")
		}
	}
	return nil
}

// bossAutoReplyConversationMatches 只核对当前聊天，不会为发送后的回执恢复或切换会话。
func bossAutoReplyConversationMatches(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, receiptOnly bool) (bool, error) {
	if _, err := common.RequiredSelector(cfg, "message.current_name"); err != nil {
		return false, err
	}
	name, found, err := common.ReadOptional(ctx, browser, cfg, "message.current_name")
	if err != nil || !found {
		return false, err
	}
	if strings.TrimSpace(name) != strings.TrimSpace(snapshot.CandidateName) {
		return false, fmt.Errorf("BOSS聊天已切换到其他候选人，暂不继续")
	}
	if err = verifyBossIdentityFields(ctx, browser, cfg, snapshot, name, receiptOnly); err != nil {
		return false, err
	}
	if snapshot.CommunicationPosition != "" {
		position, found, err := common.ReadOptional(ctx, browser, cfg, "message.current_position")
		if err != nil {
			return false, err
		}
		if !found || cleanBossAutoReplyPosition(position) != cleanBossAutoReplyPosition(snapshot.CommunicationPosition) {
			return false, fmt.Errorf("BOSS聊天沟通岗位已变化，暂不继续")
		}
	}
	return true, nil
}

// ensureBossAutoReplyConversation 仅在原聊天明确关闭时恢复；发送后的页面与回执检查始终留在原页。
func ensureBossAutoReplyConversation(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	matched, err := bossAutoReplyConversationMatches(ctx, browser, cfg, snapshot, false)
	if err != nil || matched {
		return err
	}
	if snapshot.DeliveryPageURL != "" {
		return model.ErrAutoReplyConversationNotOpen
	}
	item := snapshot.Conversation
	item.Name = snapshot.CandidateName
	item.PlatformThreadID = snapshot.PlatformThreadID
	item.PlatformCandidateID = snapshot.PlatformCandidateID
	item.CommunicationPosition = snapshot.CommunicationPosition
	_, err = openBossAutoReplyContact(ctx, browser, cfg, item)
	return err
}

// InspectAutoReplyContact 只读会话头，不读取历史或旧附件，供删除后的新沟通核身使用。
func (r *Runtime) InspectAutoReplyContact(ctx context.Context, browser model.Browser, cfg model.Config, item model.Conversation) (model.AutoReplyConversationSnapshot, error) {
	return openBossAutoReplyContact(ctx, browser, cfg, item)
}

// openBossAutoReplyContact 先用原生会话属性定位唯一联系人，再核对姓名、候选编号和岗位。
func openBossAutoReplyContact(ctx context.Context, browser model.Browser, cfg model.Config, item model.Conversation) (model.AutoReplyConversationSnapshot, error) {
	var snapshot model.AutoReplyConversationSnapshot
	if item.PlatformThreadID == "" || item.Name == "" {
		return snapshot, fmt.Errorf("BOSS联系人缺少稳定会话编号或姓名，暂不打开")
	}
	if err := ensureBossConversationDrawer(ctx, browser, cfg, false); err != nil {
		return snapshot, err
	}
	row, err := common.RequiredSelector(cfg, "message.contact_item")
	if err != nil {
		return snapshot, err
	}
	thread, ok := cfg.ConversationFields["thread_id"]
	if !ok || thread.ReadAttribute == "" {
		return snapshot, fmt.Errorf("BOSS联系人原生编号属性未配置，暂不打开")
	}
	localKey := strings.HasPrefix(item.PlatformThreadID, "local:")
	row = row.MapVariants(func(spec contract.SelectorSpec) contract.SelectorSpec {
		if localKey {
			spec.Target.Texts = append(append([]string(nil), spec.Target.Texts...), item.Name)
		} else {
			attributes := make(map[string]string, len(spec.Target.Attributes)+1)
			for key, value := range spec.Target.Attributes {
				attributes[key] = value
			}
			attributes[thread.ReadAttribute] = item.PlatformThreadID
			spec.Target.Attributes = attributes
		}
		spec.Target.Index = nil
		return spec
	})
	fields := map[string]contract.SelectorSpec{}
	for _, key := range []string{"thread_id", "candidate_id", "name", "avatar_url"} {
		if field, found := cfg.ConversationFields[key]; found {
			fields[key] = field
		}
	}
	request := contract.ElementFindAllRequest{Selector: row, MaxItems: 2, Fields: fields, ExpectedMissing: true}
	rows, err := browser.FindAll(ctx, request)
	if err == nil && len(rows) == 0 && !localKey && bossCandidateIDFromThread(item.PlatformThreadID) != "" {
		// 发送或接收附件后会话会移到顶部。先上翻，确实到顶仍未找到才向下加载旧会话。
		rows, err = seekBossContact(ctx, browser, cfg, request, true)
	}
	if err != nil {
		return snapshot, err
	}
	action, err := common.RequiredSelector(cfg, "message.contact_click_target")
	if err != nil {
		return snapshot, err
	}
	action = action.WithinSelector(row)
	anchor, err := common.RequiredSelector(cfg, "message.drawer_scroll")
	if err != nil {
		return snapshot, err
	}
	if err = positionBossContact(ctx, browser, request, rows, item, action, anchor); err != nil {
		return snapshot, err
	}
	if _, err = browser.Click(ctx, contract.ElementClickRequest{Selector: action, WheelAnchor: &anchor}); err != nil {
		return snapshot, err
	}
	snapshot = model.AutoReplyConversationSnapshot{Conversation: item, CandidateName: item.Name, PlatformThreadID: item.PlatformThreadID, PlatformCandidateID: item.PlatformCandidateID, PlatformAccountID: item.PlatformAccountID, AvatarURL: item.AvatarURL}
	for attempt := 0; attempt < 8; attempt++ {
		name, found, readErr := common.ReadOptional(ctx, browser, cfg, "message.current_name")
		if readErr != nil {
			return snapshot, readErr
		}
		if found && name == item.Name {
			id, readErr := readBossCurrentCandidateID(ctx, browser, cfg)
			if readErr != nil {
				return snapshot, readErr
			}
			if id != "" {
				if item.PlatformCandidateID != "" && id != item.PlatformCandidateID {
					return snapshot, fmt.Errorf("打开后的BOSS候选人编号与列表不符，暂不继续")
				}
				snapshot.PlatformCandidateID = id
				position, _, readErr := common.ReadOptional(ctx, browser, cfg, "message.current_position")
				if readErr != nil {
					return snapshot, readErr
				}
				snapshot.CommunicationPosition = cleanBossAutoReplyPosition(position)
				if item.CommunicationPosition != "" && cleanBossAutoReplyPosition(item.CommunicationPosition) != snapshot.CommunicationPosition {
					return snapshot, fmt.Errorf("打开后的BOSS沟通岗位与列表不符，暂不继续")
				}
				return snapshot, (&Runtime{}).VerifyAutoReplyConversationIdentity(ctx, browser, cfg, snapshot)
			}
		}
		if err = waitBossReplyPoll(ctx); err != nil {
			return snapshot, err
		}
	}
	return snapshot, errors.New("BOSS聊天头尚未核实，稍后再试")
}

// positionBossContact 让真实滚轮按目标与抽屉的距离双向定位，虚拟列表重排后必须再次核身才能点击。
func positionBossContact(ctx context.Context, browser model.Browser, request contract.ElementFindAllRequest, rows []contract.FindAllItem, item model.Conversation, action, anchor contract.SelectorSpec) error {
	if err := verifyBossContactRow(rows, item); err != nil {
		return err
	}
	// Worker 每次按剩余距离缩短滚动，目标已在抽屉内时不会发出滚轮事件。
	result, err := browser.Scroll(ctx, contract.ScrollRequest{Target: &action, WheelAnchor: &anchor, Distance: 1600, MaxAttempts: 20, WaitMS: 300})
	if err != nil {
		return fmt.Errorf("BOSS 联系人未滚动到可点击区域：%w", err)
	}
	if result.Attempts == 0 && !result.Scrolled {
		return nil
	}
	rows, err = browser.FindAll(ctx, request)
	if err != nil {
		return err
	}
	return verifyBossContactRow(rows, item)
}

// verifyBossContactRow 同时核对行数、会话、姓名和候选人编号，无原生编号的置顶行另验头像。
func verifyBossContactRow(rows []contract.FindAllItem, item model.Conversation) error {
	localKey := strings.HasPrefix(item.PlatformThreadID, "local:")
	if len(rows) != 1 || rows[0].TotalMatches > 1 || (!localKey && rows[0].Fields["thread_id"] != item.PlatformThreadID) || strings.TrimSpace(rows[0].Fields["name"]) != item.Name || (item.PlatformCandidateID != "" && rows[0].Fields["candidate_id"] != "" && rows[0].Fields["candidate_id"] != item.PlatformCandidateID) {
		return fmt.Errorf("BOSS联系人身份没有唯一匹配，暂不打开")
	}
	if localKey {
		key, keyErr := common.LocalConversationKey("boss", rows[0].Fields["name"], rows[0].Fields["avatar_url"])
		if keyErr != nil || key != item.PlatformThreadID {
			return fmt.Errorf("BOSS置顶联系人的姓名或头像已变化，暂不打开")
		}
	}
	return nil
}

// readBossCurrentCandidateID 交叉核对三个可见原生按钮的ka编号，绝不读取Vue或隐藏状态。
func readBossCurrentCandidateID(ctx context.Context, browser model.Browser, cfg model.Config) (string, error) {
	var result string
	for _, item := range []struct{ key, prefix string }{
		{"message.current_candidate_id", "get_resume_"},
		{"message.current_phone_candidate_id", "get_phone_"},
		{"message.current_wechat_candidate_id", "get_wechat_"},
	} {
		if _, err := common.RequiredSelector(cfg, item.key); err != nil {
			return "", err
		}
		value, found, err := common.ReadOptional(ctx, browser, cfg, item.key)
		if err != nil {
			return "", err
		}
		if !found || !strings.HasPrefix(value, item.prefix) {
			return "", fmt.Errorf("BOSS当前会话的候选人编号还没核实")
		}
		id := strings.TrimPrefix(value, item.prefix)
		if !bossNumericID(id) || (result != "" && result != id) {
			return "", fmt.Errorf("BOSS当前会话的资料按钮编号不一致，暂不操作")
		}
		result = id
	}
	return result, nil
}

// bossCandidateIDFromThread 只解析真实联系人key已验证的数字编号与类型后缀，不把本地路由当平台编号。
func bossCandidateIDFromThread(thread string) string {
	parts := strings.Split(thread, "-")
	if len(parts) != 2 || !bossNumericID(parts[0]) || !bossNumericID(parts[1]) {
		return ""
	}
	return parts[0]
}

// bossNumericID 核对页面原生编号仅由十进制数字组成。
func bossNumericID(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}
