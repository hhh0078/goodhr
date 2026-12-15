// 本文件为猎聘猎头端定位未读联系人、核对当前会话和候选人，并按触发来信验证回复回执。
package hliepin

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"regexp"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var threadPattern = regexp.MustCompile("^[a-fA-F0-9]{32}$")
var _ model.AutoReplyIdentityVerifier = (*Runtime)(nil)
var _ model.AutoReplyReceiptReader = (*Runtime)(nil)

// acknowledgeClosedAccount 只确认可见的“对方已注销账号”提示，关闭失败时保留真实页面错误。
func acknowledgeClosedAccount(ctx context.Context, b model.Browser, cfg model.Config) error {
	const key = "message.closed_account_ack"
	found, err := common.ProbeSelectorExists(ctx, b, cfg, key)
	if err != nil || !found {
		return err
	}
	if err = common.ClickRequired(ctx, b, cfg, key); err != nil {
		return err
	}
	return model.ErrAutoReplyAccountClosed
}

// threadConfig 按真实会话编号收窄本轮查找和点击范围，避免新消息换序后点到同名候选人。
func threadConfig(cfg model.Config, id string) (model.Config, error) {
	if !threadPattern.MatchString(id) {
		return cfg, errors.New("猎聘猎头端会话编号缺失或格式不正确")
	}
	row, err := common.RequiredSelector(cfg, "message.thread_row")
	if err != nil {
		return cfg, err
	}
	if len(row.Target.Selectors) != 1 || !strings.Contains(row.Target.Selectors[0].Value, "{{thread}}") {
		return cfg, errors.New("猎聘联系人定位配置不完整")
	}
	target := row.Target.Selectors[0]
	target.Value = strings.ReplaceAll(target.Value, "{{thread}}", id)
	row.Target.Selectors = []contract.SelectorCandidate{target}
	cfg.Selectors = maps.Clone(cfg.Selectors)
	cfg.Selectors["message.contact_item"] = row
	// 公共流程还会轮询聊天头，单次短等即可，避免注销提示使每次读取都等待数秒。
	name := cfg.Selectors["message.current_name"]
	name.TimeoutMS = 350
	cfg.Selectors["message.current_name"] = name
	return cfg, nil
}

// selectHunterUnread 在已展开的联系人抽屉中切回未读，恢复已读待办后不能沿用全部分组。
func selectHunterUnread(ctx context.Context, browser model.Browser, cfg model.Config) error {
	selected, err := common.ProbeSelectorExists(ctx, browser, cfg, "message.unread_tab_selected")
	if err != nil {
		return err
	}
	if !selected {
		if err = common.ClickRequired(ctx, browser, cfg, "message.unread_tab"); err != nil {
			return err
		}
		if selected, err = common.SelectorExists(ctx, browser, cfg, "message.unread_tab_selected"); err != nil || !selected {
			return errors.Join(err, errors.New("未能确认已切换到猎聘未读列表"))
		}
	}
	return nil
}

// prepareHunterThread 通过稳定会话编号寻找已读待办。未读分组中已消失的行须从全部联系人恢复。
func prepareHunterThread(ctx context.Context, browser model.Browser, scoped model.Config, unread bool) error {
	if !unread {
		found, err := common.ProbeSelectorExists(ctx, browser, scoped, "message.contact_item")
		if err != nil || found {
			return err
		}
		if err = common.EnsureConfiguredConversationDrawer(ctx, browser, scoped); err != nil {
			return err
		}
		return locatePendingHunterThread(ctx, browser, scoped)
	}
	ready, _, err := common.EnsureUnreadConversationDrawer(ctx, browser, scoped)
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("未读列表尚未打开，暂不切换会话")
	}
	return selectHunterUnread(ctx, browser, scoped)
}

// locatePendingHunterThread 在全部联系人按需加载时仅滚动抽屉，每次滚动后重新按平台会话编号定位。
func locatePendingHunterThread(ctx context.Context, browser model.Browser, scoped model.Config) error {
	anchor, err := common.RequiredSelector(scoped, "message.drawer_scroll")
	if err != nil {
		return err
	}
	row, err := common.RequiredSelector(scoped, "message.contact_item")
	if err != nil {
		return err
	}
	row.TimeoutMS = 260
	for attempt := 0; attempt <= 14; attempt++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		items, readErr := browser.FindAll(ctx, contract.ElementFindAllRequest{Selector: row, MaxItems: 1, ExpectedMissing: true, ProbeOnly: true})
		if readErr != nil && !common.IsElementMissing(readErr) {
			return readErr
		}
		if len(items) > 0 {
			return nil
		}
		if attempt == 14 {
			break
		}
		if ok, e := common.ProbeSelectorExists(ctx, browser, scoped, "message.all_tab_selected"); e != nil || !ok {
			return errors.Join(e, errors.New("联系人已离开全部分组，暂不滚动"))
		}
		if _, err = browser.Scroll(ctx, contract.ScrollRequest{WheelAnchor: &anchor, Distance: scoped.Behavior.AutoReplyContactWheelDistance, MaxAttempts: 1, WaitMS: 350}); err != nil {
			return err
		}
	}
	return errors.New("已翻找全部联系人，仍未定位到原聊天，本轮不代发")
}

// scanHLiepinUnread 切到未读分组，跳过全部标签仅渲染首屏的限制；入口数字并非可见未读会话数。
func (r *Runtime) scanHLiepinUnread(ctx context.Context, browser model.Browser, cfg model.Config) ([]model.Conversation, error) {
	// 猎头端收起抽屉后即使仍有未读，入口数字也会消失。以抽屉中真实未读行为准。
	if err := common.OpenConversationDrawer(ctx, browser, cfg); err != nil {
		return nil, err
	}
	if err := selectHunterUnread(ctx, browser, cfg); err != nil {
		return nil, err
	}
	selector, err := common.RequiredSelector(cfg, "message.unread_item")
	if err != nil {
		return nil, err
	}
	fields := map[string]contract.SelectorSpec{}
	for _, key := range []string{"name", "avatar_url", "last_message", "thread_meta", "unread_count"} {
		fields[key] = cfg.ConversationFields[key]
	}
	// 每轮最多处理三个会话，先读取前十二行。有效行不足或短扫三次后扩大范围，旧消息、指定会话仍能被发现。
	request := contract.ElementFindAllRequest{Selector: selector, Fields: fields, MaxItems: cfg.MaxItems, ReadConcurrency: 10, ExpectedMissing: true}
	const firstBatch = 12
	if cfg.MaxItems > firstBatch && r.shortUnreadScans < 3 {
		request.MaxItems = firstBatch
		items, err := browser.FindAll(ctx, request)
		if common.IsElementMissing(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rows, err := hunterUnreadRows(items)
		if err != nil {
			return nil, err
		}
		if len(items) < firstBatch || len(rows) >= 3 {
			r.shortUnreadScans++
			return rows, nil
		}
		request.MaxItems = cfg.MaxItems
	}
	r.shortUnreadScans = 0
	items, err := browser.FindAll(ctx, request)
	if common.IsElementMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return hunterUnreadRows(items)
}

// hunterUnreadRows 对短扫描和完整扫描统一执行真实未读、稳定会话编号和去重检查。
func hunterUnreadRows(items []contract.FindAllItem) ([]model.Conversation, error) {
	rows, err := parseHLiepinAutoReplyConversations(items, true)
	if err != nil {
		return nil, err
	}
	// 列表刷新时可能出现重复行。缺少稳定编号的通知、折叠组不作为候选人会话。
	seen := make(map[string]bool, len(rows))
	unread := rows[:0]
	for _, row := range rows {
		// 仅有系统发起提示时没有候选人来信。后续出现正文或简历仍按新未读处理。
		if row.Fields["unread_count"] == "1" && row.Summary == "对方向您发起沟通" {
			continue
		}
		if !threadPattern.MatchString(row.PlatformThreadID) || seen[row.PlatformThreadID] {
			continue
		}
		row.Unread = true
		seen[row.PlatformThreadID] = true
		unread = append(unread, row)
	}
	return unread, nil
}

// checkedChatPage 仅允许当前猎聘猎头端的 HTTPS 消息页，准备发送期间不切换标签页。
func checkedChatPage(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) (string, error) {
	page, err := common.UniqueCurrentPageURL(ctx, b)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.Host != "h.liepin.com" || u.User != nil || (u.Path != "/" && !common.PageURLMatches(page, cfg.MessagesURL)) || (s.DeliveryPageURL != "" && page != s.DeliveryPageURL) {
		return "", errors.New("当前页面已离开猎聘猎头端会话")
	}
	return page, nil
}

// VerifyAutoReplyConversationIdentity 同时检查当前选中会话、聊天姓名和聊天操作区的候选人编号；不从历史卡片推断身份。
func (r *Runtime) VerifyAutoReplyConversationIdentity(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) error {
	if !threadPattern.MatchString(s.PlatformThreadID) || strings.TrimSpace(s.CandidateName) == "" || strings.TrimSpace(s.PlatformCandidateID) == "" {
		return errors.New("猎聘聊天缺少会话或候选人标识")
	}
	c := s.Conversation
	if (c.PlatformThreadID != "" && c.PlatformThreadID != s.PlatformThreadID) ||
		(c.PlatformCandidateID != "" && c.PlatformCandidateID != s.PlatformCandidateID) ||
		(c.PlatformAccountID != "" && c.PlatformAccountID != s.PlatformAccountID) {
		return errors.New("猎聘会话与原先核对的候选人或招聘账号不一致")
	}
	if _, err := checkedChatPage(ctx, b, cfg, s); err != nil {
		return err
	}
	name, found, err := common.ReadOptional(ctx, b, cfg, "message.current_name")
	if err != nil {
		return err
	}
	if !found {
		return model.ErrAutoReplyConversationNotOpen
	}
	if name != s.CandidateName {
		return errors.New("猎聘当前聊天姓名已变化")
	}
	active, found, err := common.ReadOptional(ctx, b, cfg, "message.active_thread")
	if err != nil {
		return err
	}
	if !found {
		return errors.New("未找到猎聘当前选中会话")
	}
	thread, err := parseHLiepinThreadID(active)
	if err != nil || thread != s.PlatformThreadID {
		return errors.New("猎聘当前选中会话已变化")
	}
	raw, found, err := common.ReadOptional(ctx, b, cfg, "message.candidate_id_source")
	if err != nil {
		return err
	}
	if !found || parseHLiepinAutoReplyCandidateID(raw) != s.PlatformCandidateID {
		return errors.New("猎聘当前候选人编号不一致")
	}
	return nil
}

// ensureChat 仅在读取消息或恢复资料时允许按原会话编号找回聊天，发送期间始终留在原页面。
func (r *Runtime) ensureChat(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) error {
	if s.DeliveryPageURL != "" {
		return r.checkDelivery(ctx, b, cfg, s)
	}
	if _, err := checkedChatPage(ctx, b, cfg, s); err != nil {
		return err
	}
	scoped, err := threadConfig(cfg, s.PlatformThreadID)
	if err != nil {
		return err
	}
	if err = common.EnsureConfiguredAutoReplyConversation(ctx, b, scoped, hliepinAutoReplyAdapter, s); err != nil {
		return err
	}
	return r.checkDelivery(ctx, b, cfg, s)
}

// checkDelivery 核对原页面、选中会话和沟通岗位，不在发送期间重开聊天。
func (r *Runtime) checkDelivery(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) error {
	if err := r.VerifyAutoReplyConversationIdentity(ctx, b, cfg, s); err != nil {
		return err
	}
	position, found, err := common.ReadOptional(ctx, b, cfg, "message.current_position")
	if err != nil {
		return err
	}
	if !found || s.CommunicationPosition == "" || cleanHLiepinAutoReplyPosition(position) != cleanHLiepinAutoReplyPosition(s.CommunicationPosition) {
		return errors.New("猎聘当前沟通岗位无法核对")
	}
	return nil
}

// ReadAutoReplyReceiptWindow 仅核对当前聊天尾部，不回滚历史或重新打开会话。发送结果由通用回执逻辑比对。
func (r *Runtime) ReadAutoReplyReceiptWindow(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) ([]model.ConversationMessage, bool, error) {
	if err := r.checkDelivery(ctx, b, cfg, s); err != nil {
		return nil, false, err
	}
	items, err := common.ReadConfiguredConversationMessageTail(ctx, b, cfg, 32)
	if err != nil {
		return nil, false, err
	}
	rows, err := parseHLiepinAutoReplyMessages(items, time.Now())
	if err != nil {
		return nil, false, err
	}
	if err = r.checkDelivery(ctx, b, cfg, s); err != nil {
		return nil, false, err
	}
	return rows, false, nil
}

// sendChecked 对照服务器下发的末条编号，输入前后检查草稿和会话，发送一次后只读核验。
func (r *Runtime) sendChecked(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot, message string) error {
	page, err := checkedChatPage(ctx, b, cfg, s)
	if err != nil {
		return err
	}
	s.DeliveryPageURL = page
	inspect := func() (model.ConversationMessage, error) {
		latest, open, err := r.ReadOpenAutoReplyLatestMessage(ctx, b, cfg, s)
		if err != nil {
			return model.ConversationMessage{}, err
		}
		if !open {
			return model.ConversationMessage{}, model.ErrAutoReplyConversationNotOpen
		}
		return latest, nil
	}
	latest, err := inspect()
	if err != nil {
		return err
	}
	key := latest.PlatformMessageID
	if key == "" {
		key = latest.Key
	}
	if key == "" || s.ExpectedSendMessageKey == "" {
		return errors.New("缺少猎聘发送前的来信编号")
	}
	if key != s.ExpectedSendMessageKey {
		if latest.Direction == "candidate" {
			return model.ErrAutoReplySupersededBeforeSend
		}
		return errors.New("猎聘聊天已有新消息，已取消本次发送")
	}
	input, err := common.RequiredSelector(cfg, "message.input")
	if err != nil {
		return err
	}
	draft, err := b.Read(ctx, contract.ElementReadRequest{Selector: input, Property: "value"})
	if err != nil {
		return err
	}
	if draft.Property != "value" || draft.Value != "" {
		return errors.New("未确认猎聘输入框为空，保留当前草稿")
	}
	return common.SendAutoReplyEnterFirst(ctx, b, cfg, page, message, key, inspect)
}
