// 本文件验证猎聘首次招呼语不会重复录入、重按发送键或在切换聊天后继续。
package hliepin

import (
	"context"
	"errors"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

type draftBrowser struct {
	model.Browser
	inputError, pressError, errorRecovery error
	draft, name                           string
	changeName, noHistory                 bool
	inputs, presses, resumes              int
}

// ListPages 模拟唯一的当前猎聘标签页。
func (b *draftBrowser) ListPages(context.Context) (contract.PageListResult, error) {
	return contract.PageListResult{Pages: []contract.PageInfo{{PageID: "page", Current: true, URL: "https://example.test/chat"}}}, nil
}

// Read 区分标题和输入框实际值。
func (b *draftBrowser) Read(_ context.Context, req contract.ElementReadRequest) (contract.ReadResult, error) {
	if req.Property == "value" {
		return contract.ReadResult{Value: b.draft, Property: "value"}, nil
	}
	return contract.ReadResult{Value: b.name, Property: "text"}, nil
}

// Input 确认整段草稿一次输入且不清除历史草稿。
func (b *draftBrowser) Input(_ context.Context, req contract.ElementInputRequest) (contract.InputResult, error) {
	b.inputs++
	if !req.InsertText || req.Clear == nil || *req.Clear {
		return contract.InputResult{}, errors.New("输入方式不正确")
	}
	if b.changeName {
		b.name = "李女士"
	}
	if b.inputError == nil {
		b.draft = req.Text
	}
	return contract.InputResult{Typed: true, Verified: true}, b.inputError
}

// PressKey 确认发送前核对页面、焦点与草稿，模拟发送完成后输入框清空。
func (b *draftBrowser) PressKey(_ context.Context, req contract.KeyboardPressRequest) (contract.KeyboardPressResult, error) {
	b.presses++
	if req.Key != "Enter" || req.ExpectedPageURL != "https://example.test/chat" || req.Target == nil || !req.RequireFocus || req.ExpectedValue == nil || *req.ExpectedValue != b.draft {
		return contract.KeyboardPressResult{}, errors.New("未安全核对")
	}
	b.draft = ""
	return contract.KeyboardPressResult{Pressed: true}, b.pressError
}

// ResumeTimedOutDraft 记录检查超时请求的次数。
func (b *draftBrowser) ResumeTimedOutDraft(_ context.Context, id string) error {
	b.resumes++
	if id != "ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		return errors.New("请求不一致")
	}
	return b.errorRecovery
}

// FindAll 返回可解析的最近消息，模拟恢复后记录可见或缺失。
func (b *draftBrowser) FindAll(context.Context, contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	if b.noHistory {
		return nil, nil
	}
	return []contract.FindAllItem{{Fields: map[string]string{"body_class": "im-ui-message-item-body im-ui-message-item-receive", "message_text": "你好", "message_meta": `{"message_id":"m01"}`}}}, nil
}

// TestGreetingDraftRecovery 验证只有输入超时且原会话可核对时才允许跳过，不补发也不误报成功。
func TestGreetingDraftRecovery(t *testing.T) {
	timeout := &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "WORKER_UNRESPONSIVE", Action: "element.input", Step: "queue", Details: []byte(`{"request_diagnostic":{"request_id":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"},"reason":"deadline_exceeded","request_id":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"}`)}}
	for _, tc := range []struct {
		name                     string
		b                        draftBrowser
		inputs, presses, resumes int
		want                     error
	}{
		{"成功", draftBrowser{}, 1, 1, 0, nil},
		{"已有草稿", draftBrowser{draft: "保留"}, 0, 0, 0, model.ErrGreetingUnconfirmed},
		{"切换聊天", draftBrowser{changeName: true}, 1, 0, 0, model.ErrGreetingUnconfirmed},
		{"超时已退出", draftBrowser{inputError: timeout}, 1, 0, 1, model.ErrGreetingDraftSkipped},
		{"仍在输入", draftBrowser{inputError: timeout, errorRecovery: errors.New("排空失败")}, 1, 0, 1, timeout},
		{"超时切换聊天", draftBrowser{inputError: timeout, changeName: true}, 1, 0, 1, timeout},
		{"无记录", draftBrowser{inputError: timeout, noHistory: true}, 1, 0, 1, timeout},
		{"回车超时", draftBrowser{pressError: timeout}, 1, 1, 0, timeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &tc.b
			b.name = "张先生"
			err := new(Runtime).SendCandidateMessage(context.Background(), b, pagingConfig(t), model.Candidate{Name: b.name}, "你好\n请查看岗位")
			if !errors.Is(err, tc.want) || b.inputs != tc.inputs || b.presses != tc.presses || b.resumes != tc.resumes {
				t.Fatalf("输入 %d 发送 %d 恢复 %d 错误 %v", b.inputs, b.presses, b.resumes, err)
			}
		})
	}
}
