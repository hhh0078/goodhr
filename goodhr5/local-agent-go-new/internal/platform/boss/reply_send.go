// Package boss 本文件通过已核实原页、候选人和末条编号执行回车优先发送，不在未知送达时补点。
package boss

import (
	"context"
	"fmt"

	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// sendBossAutoReplyMessage 复用公共焦点与草稿守卫，发送前不再重新打开可能已经切换的聊天。
func sendBossAutoReplyMessage(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, message string) error {
	if err := ensureBossAutoReplyConversation(ctx, browser, cfg, snapshot); err != nil {
		return err
	}
	page, err := bossAutoReplyPageURL(ctx, browser, cfg)
	if err != nil {
		return err
	}
	if snapshot.DeliveryPageURL != "" && page != snapshot.DeliveryPageURL {
		return fmt.Errorf("准备发送期间招聘页面已变化")
	}
	inspect := func() (model.ConversationMessage, error) {
		if err := verifyBossOpenAction(ctx, browser, cfg, snapshot, page); err != nil {
			return model.ConversationMessage{}, err
		}
		return readBossLatestAutoReplyMessage(ctx, browser, cfg)
	}
	return common.SendAutoReplyEnterFirst(ctx, browser, cfg, page, message, snapshot.ExpectedSendMessageKey, inspect)
}

// verifyBossOpenAction 只核对原标签与当前聊天，不因错人、关窗或切页而偷偷恢复旧会话。
func verifyBossOpenAction(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, page string) error {
	if page == "" || (snapshot.DeliveryPageURL != "" && page != snapshot.DeliveryPageURL) {
		return fmt.Errorf("招聘页面已变化，这一步暂不继续")
	}
	// 同一个实时核验已经覆盖原页、姓名、原生编号和岗位，避免每个动作重复读三轮身份。
	snapshot.DeliveryPageURL = page
	matched, err := bossAutoReplyConversationMatches(ctx, browser, cfg, snapshot, false)
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("当前聊天身份或岗位已变化，这一步暂不继续")
	}
	return nil
}

// ReadAutoReplyReceiptWindow 在同一聊天内围绕原来信读取回执。跨时间组时保留来信和己方气泡，读取前后独立核对身份。
func (r *Runtime) ReadAutoReplyReceiptWindow(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) ([]model.ConversationMessage, bool, error) {
	if snapshot.DeliveryPageURL == "" || snapshot.ExpectedSendMessageKey == "" {
		return nil, false, fmt.Errorf("回读 BOSS 回复需要原页面和触发来信")
	}
	if err := verifyBossReadback(ctx, browser, cfg, snapshot); err != nil {
		return nil, false, err
	}
	// 平台没有公开消息编号；复用历史读取来核准组内重复次序，不能只返回最新一个时间组。
	history, err := readBossHistoryWindow(ctx, browser, cfg, []string{snapshot.ExpectedSendMessageKey}, 64, nil)
	if err != nil {
		return nil, false, err
	}
	if err = verifyBossReadback(ctx, browser, cfg, snapshot); err != nil {
		return nil, false, err
	}
	return history.Messages, history.HistoryComplete, nil
}

// RememberAutoReplyReceipt 仅在执行器确认来信之后出现对应己方气泡时，保存当前只读复查范围。
func (r *Runtime) RememberAutoReplyReceipt(snapshot model.AutoReplyConversationSnapshot) {
	r.receipt = bossReadback{thread: snapshot.PlatformThreadID, account: snapshot.PlatformAccountID, page: snapshot.DeliveryPageURL, anchor: snapshot.ExpectedSendMessageKey, position: snapshot.CommunicationPosition}
}

// bossReadback 仅保存通过双重核验的回读范围，不缓存消息正文或候选人姓名。
type bossReadback struct {
	thread, account, page, anchor, position string
}

// readbackSnapshot 只为原会话补回设备侧的页面和来信锚点。新会话或其他页面不能借用回执。
func (r *Runtime) readbackSnapshot(s model.AutoReplyConversationSnapshot) (model.AutoReplyConversationSnapshot, bool) {
	b := r.receipt
	if b.page == "" || b.anchor == "" || b.position == "" || b.account != s.PlatformAccountID ||
		b.thread != s.PlatformThreadID || b.position != s.CommunicationPosition || bossCandidateIDFromThread(b.thread) != s.PlatformCandidateID ||
		(s.DeliveryPageURL != "" && s.DeliveryPageURL != b.page) {
		return s, false
	}
	s.DeliveryPageURL, s.ExpectedSendMessageKey = b.page, b.anchor
	return s, true
}

// verifyBossReadback 允许虚拟列表卸载当前行，但必须在原页核对姓名、三个原生编号和沟通岗位。
func verifyBossReadback(ctx context.Context, browser model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) error {
	matched, err := bossAutoReplyConversationMatches(ctx, browser, cfg, s, true)
	if err == nil && !matched {
		return model.ErrAutoReplyConversationNotOpen
	}
	return err
}

// readAfterReceipt 发送后确认有无插话，前后核实同一聊天，期间不点击或重新打开联系人。
func (r *Runtime) readAfterReceipt(ctx context.Context, browser model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) (model.ConversationMessage, error) {
	if err := verifyBossReadback(ctx, browser, cfg, s); err != nil {
		return model.ConversationMessage{}, err
	}
	latest, err := readBossLatestAutoReplyMessage(ctx, browser, cfg)
	if err != nil {
		return model.ConversationMessage{}, err
	}
	if err = verifyBossReadback(ctx, browser, cfg, s); err != nil {
		return model.ConversationMessage{}, err
	}
	return latest, nil
}
