// 本文件负责猎聘猎头端开聊后的一次性招呼语，输入中断后只核对现场，不补发。
package hliepin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

type greetingChat struct {
	pageID, url, name string
}

// readGreetingChat 确认当前唯一活动页与聊天对象，保存原始姓名供发送前后严格比对。
func readGreetingChat(ctx context.Context, b model.Browser, cfg model.Config, candidate model.Candidate) (greetingChat, error) {
	pages, err := b.ListPages(ctx)
	if err != nil {
		return greetingChat{}, err
	}
	url, err := currentPageURL(pages)
	if err != nil {
		return greetingChat{}, err
	}
	name, found, err := common.ReadOptional(ctx, b, cfg, "candidate.chat_name")
	if err != nil {
		return greetingChat{}, err
	}
	for _, page := range pages.Pages {
		if page.Current && page.PageID != "" && found && common.CandidateNamesMatch(candidate.Name, name) {
			return greetingChat{page.PageID, url, name}, nil
		}
	}
	return greetingChat{}, fmt.Errorf("无法核对猎聘聊天对象：%w", model.ErrGreetingUnconfirmed)
}

// verify 确认仍在原标签页、原会话中，避免在切换聊天后继续操作。
func (chat greetingChat) verify(ctx context.Context, b model.Browser, cfg model.Config, candidate model.Candidate) error {
	current, err := readGreetingChat(ctx, b, cfg, candidate)
	if err != nil {
		return errors.Join(model.ErrGreetingUnconfirmed, err)
	}
	if current != chat {
		return fmt.Errorf("聊天窗口已变化：%w", model.ErrGreetingUnconfirmed)
	}
	return nil
}

// draftEmpty 只接受输入框实际值，不能把读取失败或其他属性当作空草稿。
func draftEmpty(ctx context.Context, b model.Browser, input contract.SelectorSpec) (bool, error) {
	draft, err := b.Read(ctx, contract.ElementReadRequest{Selector: input, Property: "value"})
	return err == nil && draft.Property == "value" && draft.Value == "", err
}

// SendCandidateMessage 原生录入整段文字，核对焦点、页面和内容后仅按一次发送键。
func (r *Runtime) SendCandidateMessage(ctx context.Context, b model.Browser, cfg model.Config, candidate model.Candidate, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("候选人消息不能为空")
	}
	input, err := common.RequiredSelector(cfg, "candidate.followup_input")
	if err != nil {
		return err
	}
	chat, err := readGreetingChat(ctx, b, cfg, candidate)
	if err != nil {
		return err
	}
	if empty, err := draftEmpty(ctx, b, input); !empty {
		return fmt.Errorf("输入框里可能已有草稿，请先查看：%w", errors.Join(model.ErrGreetingUnconfirmed, err))
	}
	clear := false
	result, err := b.Input(ctx, contract.ElementInputRequest{Selector: input, Text: message, InsertText: true, Clear: &clear})
	if err != nil {
		return chat.checkDraftTimeout(ctx, b, cfg, candidate, input, err)
	}
	if !result.Typed || !result.Verified {
		return fmt.Errorf("招呼语草稿未核实：%w", model.ErrGreetingUnconfirmed)
	}
	if err = chat.verify(ctx, b, cfg, candidate); err != nil {
		return err
	}
	pressed, err := b.PressKey(ctx, contract.KeyboardPressRequest{Key: "Enter", DelayMS: 80, ExpectedValue: &message, ExpectedPageURL: chat.url, Target: &input, RequireFocus: true, Diagnostic: true, Description: "发送猎聘招呼语"})
	if err != nil || !pressed.Pressed {
		return errors.Join(model.ErrGreetingUnconfirmed, err)
	}
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		empty, err := draftEmpty(ctx, b, input)
		if err != nil {
			return errors.Join(model.ErrGreetingUnconfirmed, err)
		}
		if empty {
			return chat.verify(ctx, b, cfg, candidate)
		}
	}
	return fmt.Errorf("发送后草稿仍在，请查看聊天记录：%w", model.ErrGreetingUnconfirmed)
}

// checkDraftTimeout 只在本次输入超时且旧动作彻底退出后检查会话，不重试输入或回车。
func (chat greetingChat) checkDraftTimeout(ctx context.Context, b model.Browser, cfg model.Config, candidate model.Candidate, input contract.SelectorSpec, cause error) error {
	var worker *contract.WorkerError
	var detail struct {
		Diagnostic contract.RequestDiagnostic `json:"request_diagnostic"`
		Reason     string                     `json:"reason"`
		RequestID  string                     `json:"request_id"`
	}
	recovery, ok := b.(interface {
		ResumeTimedOutDraft(context.Context, string) error
	})
	if !ok || ctx.Err() != nil || !errors.As(cause, &worker) || worker.Body.Code != "WORKER_UNRESPONSIVE" || worker.Body.Action != "element.input" || worker.Body.Step != "queue" {
		return cause
	}
	// 队列隔离时其他请求也可能收到原错误。必须和本地独立生成的请求号核对。
	if json.Unmarshal(worker.Body.Details, &detail) != nil || detail.Diagnostic.RequestID != detail.RequestID || detail.Reason != "deadline_exceeded" || detail.RequestID == "" {
		return cause
	}
	if err := recovery.ResumeTimedOutDraft(ctx, detail.RequestID); err != nil {
		return errors.Join(cause, err)
	}
	if err := chat.verify(ctx, b, cfg, candidate); err != nil {
		return errors.Join(cause, err)
	}
	items, err := common.ReadConfiguredConversationMessageTail(ctx, b, cfg, 10)
	if err != nil {
		return errors.Join(cause, err)
	}
	history, err := parseHLiepinAutoReplyMessages(items, time.Now())
	if err != nil || len(history) == 0 {
		return fmt.Errorf("无法确认聊天记录，未重发：%w", errors.Join(cause, err))
	}
	if empty, err := draftEmpty(ctx, b, input); !empty {
		return fmt.Errorf("可能留有未发送的草稿，已保留现场：%w", errors.Join(cause, err))
	}
	if err := chat.verify(ctx, b, cfg, candidate); err != nil {
		return errors.Join(cause, err)
	}
	return model.ErrGreetingDraftSkipped
}
