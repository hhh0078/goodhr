// Package hliepin 文件作用：把猎聘猎头端完整自动回复能力接入公共配置驱动流程。
package hliepin

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/liepinim"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var _ model.AutoReplyRuntime = (*Runtime)(nil)

var hliepinAutoReplyMessageRules = common.AutoReplyMessageRules{
	CandidateTokens: []string{"message-item-receive"},
	SelfTokens:      []string{"message-item-send"},
}

var hliepinAutoReplyAdapter = common.ConfiguredAutoReplyAdapter{
	PlatformID:         "hliepin",
	MessageRules:       hliepinAutoReplyMessageRules,
	ParseConversations: parseHLiepinAutoReplyConversations,
	ParseMessages:      parseHLiepinAutoReplyMessages,
	ParseCandidateID:   parseHLiepinAutoReplyCandidateID,
	CleanPosition:      cleanHLiepinAutoReplyPosition,
	CheckOpenBlock:     acknowledgeClosedAccount,
}

// InitializeAutoReplyPage 清理猎聘猎头端遗留弹层。
func (r *Runtime) InitializeAutoReplyPage(ctx context.Context, browser model.Browser, cfg model.Config, _ *model.AutoReplyConversationSnapshot) error {
	return common.InitializeConfiguredAutoReplyPage(ctx, browser, cfg)
}

// ScanUnreadConversations 返回猎聘猎头端真实带未读数字的会话。
func (r *Runtime) ScanUnreadConversations(ctx context.Context, browser model.Browser, cfg model.Config) ([]model.Conversation, error) {
	return r.scanHLiepinUnread(ctx, browser, cfg)
}

// OpenAutoReplyConversation 打开猎聘猎头端会话并读取身份、岗位和差量历史。
func (r *Runtime) OpenAutoReplyConversation(ctx context.Context, browser model.Browser, cfg model.Config, conversation model.Conversation, knownMessageKeys []string, maxHistory int) (model.AutoReplyConversationSnapshot, error) {
	scoped, err := threadConfig(cfg, conversation.PlatformThreadID)
	if err != nil {
		return model.AutoReplyConversationSnapshot{}, err
	}
	if err = prepareHunterThread(ctx, browser, scoped, conversation.Unread); err != nil {
		return model.AutoReplyConversationSnapshot{}, err
	}
	snapshot, err := common.OpenConfiguredAutoReplyConversation(ctx, browser, scoped, hliepinAutoReplyAdapter, conversation, knownMessageKeys, maxHistory)
	if err != nil {
		return model.AutoReplyConversationSnapshot{}, err
	}
	if err = r.checkOpenedConversation(ctx, browser, cfg, snapshot); err != nil {
		return model.AutoReplyConversationSnapshot{}, err
	}
	return snapshot, nil
}

// checkOpenedConversation 对无沟通职位的来信只允许采集并交给主流程转人工，发送及下载始终要求真实岗位。
func (r *Runtime) checkOpenedConversation(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) error {
	if s.CommunicationPosition != "" || s.Conversation.CommunicationPosition != "" {
		return r.checkDelivery(ctx, b, cfg, s)
	}
	if err := r.VerifyAutoReplyConversationIdentity(ctx, b, cfg, s); err != nil {
		return err
	}
	// 首次读头部及读完历史后都未显示岗位时才允许转人工，中途出现岗位不能归入原快照。
	position, _, err := common.ReadOptional(ctx, b, cfg, "message.current_position")
	if err != nil {
		return err
	}
	if cleanHLiepinAutoReplyPosition(position) != "" {
		return fmt.Errorf("读取来信时沟通岗位出现了变化，先不回复")
	}
	return nil
}

// ReadAutoReplyMessages 读取猎聘猎头端当前聊天框的差量消息。
func (r *Runtime) ReadAutoReplyMessages(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, knownMessageKeys []string, maxHistory int) ([]model.ConversationMessage, bool, error) {
	if err := r.ensureChat(ctx, browser, cfg, snapshot); err != nil {
		return nil, false, err
	}
	rows, complete, err := common.ReadConfiguredAutoReplyHistory(ctx, browser, cfg, hliepinAutoReplyAdapter, knownMessageKeys, maxHistory)
	if err != nil {
		return nil, false, err
	}
	if err = r.checkDelivery(ctx, browser, cfg, snapshot); err != nil {
		return nil, false, err
	}
	return rows, complete, nil
}

// RequestAutoReplyResume 在猎聘猎头端当前聊天框索要简历。
func (r *Runtime) RequestAutoReplyResume(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	if err := r.checkDelivery(ctx, browser, cfg, snapshot); err != nil {
		return err
	}
	return common.RequestCandidateInfo(ctx, browser, cfg, model.CandidateInfoRequest{RequestResume: true})
}

// checkHunterAttachmentSource 对照最新卡片与本轮任务的来源，防止重试旧任务时认领后来收到的新附件。
func checkHunterAttachmentSource(ctx context.Context, browser model.Browser, cfg model.Config, source string) error {
	// 直接复用入口的最后一张卡片定位，只读取该行，长会话不必再通读两次。
	entry, err := common.RequiredSelector(cfg, "message.resume_attachment_entry")
	if err != nil || len(entry.Parents) != 2 {
		return fmt.Errorf("没有找到用于核对附件来源的消息定位")
	}
	row := cfg.Selectors["message.item"]
	row.Parents, row.Target = entry.Parents[:1], entry.Parents[1]
	cfg.Selectors = maps.Clone(cfg.Selectors)
	cfg.Selectors["message.item"] = row
	items, err := common.ReadConfiguredConversationMessageTail(ctx, browser, cfg, 2)
	if err != nil {
		return err
	}
	messages, err := parseHLiepinAutoReplyMessages(items, time.Now())
	if err != nil {
		return err
	}
	if ok, id := common.ConfiguredAutoReplyResumeCard(messages); len(messages) == 1 && ok && id != "" && id == source {
		return nil
	}
	return fmt.Errorf("最新附件和待办来源没有核对上，先保留原任务")
}

// CollectAutoReplyResume 下载猎聘猎头端真实附件，不用整页正文冒充在线简历。
func (r *Runtime) CollectAutoReplyResume(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) (model.AutoReplyResumeBundle, error) {
	if err := r.ensureChat(ctx, browser, cfg, snapshot); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if !snapshot.ResumeCardAvailable || snapshot.ResumeSourceMessageID == "" {
		return model.AutoReplyResumeBundle{}, fmt.Errorf("还没有可核对来源的附件简历")
	}
	if err := checkHunterAttachmentSource(ctx, browser, cfg, snapshot.ResumeSourceMessageID); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	text, files, err := liepinim.CollectAttachment(ctx, browser, cfg, func(check context.Context) error { return r.checkDelivery(check, browser, cfg, snapshot) })
	if err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if err = checkHunterAttachmentSource(ctx, browser, cfg, snapshot.ResumeSourceMessageID); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if err = r.checkDelivery(ctx, browser, cfg, snapshot); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	phone, email, wechat := common.ParseConfiguredResumeContacts(text)
	birth, precision := common.ParseConfiguredResumeBirthYM(text, time.Now())
	return model.AutoReplyResumeBundle{CandidateName: snapshot.CandidateName, Gender: snapshot.Gender, Phone: phone, Email: email, Wechat: wechat, BirthYM: birth, BirthYMPrecision: precision, OnlineResumeText: text, AttachmentPaths: files, ResumeSourceMessageID: snapshot.ResumeSourceMessageID}, nil
}

// SendAutoReplyMessage 核对猎聘猎头端候选人和岗位后发送消息。
func (r *Runtime) SendAutoReplyMessage(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, message string) error {
	return r.sendChecked(ctx, browser, cfg, snapshot, message)
}

// ReadLatestAutoReplyMessage 返回猎聘猎头端当前聊天框的最新双方消息。
func (r *Runtime) ReadLatestAutoReplyMessage(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) (model.ConversationMessage, error) {
	if err := r.ensureChat(ctx, browser, cfg, snapshot); err != nil {
		return model.ConversationMessage{}, err
	}
	latest, opened, err := r.ReadOpenAutoReplyLatestMessage(ctx, browser, cfg, snapshot)
	if err == nil && !opened {
		err = model.ErrAutoReplyConversationNotOpen
	}
	return latest, err
}

// ReadOpenAutoReplyLatestMessage 仅在猎聘猎头端目标聊天框仍打开时读取最新消息。
func (r *Runtime) ReadOpenAutoReplyLatestMessage(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) (model.ConversationMessage, bool, error) {
	// 无岗位来信已走人工处理，下一轮从新未读重新进入，不把它当作可复用的发送窗口。
	if strings.TrimSpace(snapshot.CommunicationPosition) == "" {
		return model.ConversationMessage{}, false, nil
	}
	latest, opened, err := common.ReadOpenLatestConfiguredAutoReplyMessage(ctx, browser, cfg, hliepinAutoReplyAdapter, snapshot)
	if err != nil || !opened {
		return model.ConversationMessage{}, false, err
	}
	if err = r.checkDelivery(ctx, browser, cfg, snapshot); err != nil {
		return model.ConversationMessage{}, false, err
	}
	return latest, true, nil
}

// CloseAutoReplyConversation 只关闭本轮候选人的附件和聊天框，保留未读抽屉供下次扫描。
func (r *Runtime) CloseAutoReplyConversation(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	page, err := checkedChatPage(ctx, browser, cfg, snapshot)
	if err != nil {
		return err
	}
	verify := func(ctx context.Context) error {
		return r.VerifyAutoReplyConversationIdentity(ctx, browser, cfg, snapshot)
	}
	for _, pair := range [][2]string{{"message.attachment_preview", "message.attachment_preview_close"}, {"candidate.chat_modal", "candidate.chat_close"}} {
		if err = common.ClosePanelEscapeFirst(ctx, browser, cfg, pair[0], pair[1], page, verify); err != nil {
			return err
		}
	}
	return nil
}

// ReadConversation 兼容平台公共接口并返回可读聊天正文。
func (r *Runtime) ReadConversation(ctx context.Context, browser model.Browser, cfg model.Config, conversation model.Conversation) (string, error) {
	snapshot, err := r.OpenAutoReplyConversation(ctx, browser, cfg, conversation, nil, 5000)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(snapshot.Messages))
	for _, message := range snapshot.Messages {
		if text := strings.TrimSpace(message.TextContent); text != "" {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// ReplyConversation 兼容平台公共接口并在发送前继续核对候选人。
func (r *Runtime) ReplyConversation(ctx context.Context, browser model.Browser, cfg model.Config, conversation model.Conversation, reply string) error {
	s := model.AutoReplyConversationSnapshot{
		Conversation: conversation, CandidateName: conversation.Name,
		PlatformThreadID: conversation.PlatformThreadID, PlatformCandidateID: conversation.PlatformCandidateID,
		PlatformAccountID:     conversation.PlatformAccountID,
		CommunicationPosition: conversation.CommunicationPosition,
	}
	last, opened, err := r.ReadOpenAutoReplyLatestMessage(ctx, browser, cfg, s)
	if err != nil {
		return err
	}
	if !opened || last.Direction != "candidate" || conversation.Summary == "" || conversation.Summary != last.TextContent {
		return fmt.Errorf("猎聘来信和原列表摘要不一致，本次没有发送")
	}
	s.ExpectedSendMessageKey = last.Key
	return r.SendAutoReplyMessage(ctx, browser, cfg, s, reply)
}

// cleanHLiepinAutoReplyPosition 清理猎聘聊天头部的沟通职位前缀和空白。
func cleanHLiepinAutoReplyPosition(value string) string {
	value = strings.TrimPrefix(strings.TrimSpace(value), "沟通职位：")
	return strings.Join(strings.Fields(value), " ")
}

// parseHLiepinThreadID 解析联系人行的埋点属性，列表和当前选中行共用相同的会话编号。
func parseHLiepinThreadID(encoded string) (string, error) {
	decoded, err := url.QueryUnescape(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	var meta struct {
		ThreadID string `json:"to_imid"`
	}
	if err = json.Unmarshal([]byte(decoded), &meta); err != nil {
		return "", err
	}
	return strings.TrimSpace(meta.ThreadID), nil
}

// parseHLiepinAutoReplyConversations 从猎聘埋点 JSON 中提取稳定 to_imid，再交给公共字段整理。
func parseHLiepinAutoReplyConversations(items []contract.FindAllItem, unreadOnly bool) ([]model.Conversation, error) {
	prepared := make([]contract.FindAllItem, 0, len(items))
	for _, item := range items {
		fields := make(map[string]string, len(item.Fields)+1)
		for key, value := range item.Fields {
			fields[key] = value
		}
		encoded := strings.TrimSpace(fields["thread_meta"])
		if encoded != "" {
			id, err := parseHLiepinThreadID(encoded)
			if err != nil {
				return nil, fmt.Errorf("解析猎聘猎头端联系人会话编号失败：%w", err)
			}
			fields["thread_id"] = id
			delete(fields, "thread_meta")
		}
		item.Fields = fields
		prepared = append(prepared, item)
	}
	return common.ConfiguredConversations(prepared, "hliepin", unreadOnly)
}

// parseHLiepinAutoReplyMessages 解码猎聘消息属性中的稳定 message_id 和候选人 cid。
func parseHLiepinAutoReplyMessages(items []contract.FindAllItem, now time.Time) ([]model.ConversationMessage, error) {
	prepared := make([]contract.FindAllItem, 0, len(items))
	for _, item := range items {
		fields := make(map[string]string, len(item.Fields)+2)
		for key, value := range item.Fields {
			fields[key] = value
		}
		messageID, err := parseHLiepinAutoReplyMessageID(fields["message_meta"])
		if err != nil {
			return nil, fmt.Errorf("解析猎聘猎头端消息编号失败：%w", err)
		}
		fields["message_id"] = messageID
		fields["candidate_id"] = parseHLiepinAutoReplyCandidateID(fields["candidate_meta"])
		item.Fields = fields
		prepared = append(prepared, item)
	}
	messages, err := common.ParseConfiguredAutoReplyMessages(prepared, hliepinAutoReplyMessageRules, now)
	for i, m := range messages {
		if m.Direction == "candidate" && m.MessageType == "resume" && OnlineOnlyResumeCard(m.CardContent) {
			// 先沿用原规则生成消息键，避免升级后把已读卡片当作新来信。
			messages[i].MessageType = "card"
		}
	}
	return messages, err
}

// OnlineOnlyResumeCard 只认卡片自身的可见入口；缺少摘要或包含附件提示时保留原采集逻辑。
func OnlineOnlyResumeCard(card json.RawMessage) bool {
	var fields struct {
		Summary string `json:"summary"`
	}
	if json.Unmarshal(card, &fields) != nil {
		return false
	}
	summary := strings.Join(strings.Fields(fields.Summary), "")
	return strings.Contains(summary, "在线简历") && !strings.Contains(summary, "附件")
}

// parseHLiepinAutoReplyMessageID 解码 data-tlg-ext 中的平台消息编号。
func parseHLiepinAutoReplyMessageID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	decoded, err := url.QueryUnescape(value)
	if err != nil {
		return "", err
	}
	var meta struct {
		MessageID string `json:"message_id"`
	}
	if err = json.Unmarshal([]byte(decoded), &meta); err != nil {
		return "", err
	}
	return strings.TrimSpace(meta.MessageID), nil
}

// parseHLiepinAutoReplyCandidateID 从 data-tlg-scm 查询串中读取候选人 cid。
func parseHLiepinAutoReplyCandidateID(value string) string {
	values, err := url.ParseQuery(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(values.Get("cid"))
}
