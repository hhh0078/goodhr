// Package boss 本文件用模拟时钟和只读页面检查，验证消息入口只在原页复查一次。
package boss

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

type inboxProbeBrowser struct {
	*restoredInboxBrowser
	visible  string
	readyAt  time.Time
	probeErr error
	switchAt time.Time
}

// ListPages 在指定时间改用相同地址的另一个页面，验证不能仅凭网址判断。
func (b *inboxProbeBrowser) ListPages(ctx context.Context) (contract.PageListResult, error) {
	if !b.switchAt.IsZero() && !time.Now().Before(b.switchAt) {
		b.pages[0].PageID = "new"
		b.visible = "entry"
	}
	return b.restoredInboxBrowser.ListPages(ctx)
}

// FindAll 只接受单个元素的只读探测，可模拟入口晚到和浏览器出错。
func (b *inboxProbeBrowser) FindAll(_ context.Context, request contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	if !request.ProbeOnly || !request.ExpectedMissing || request.MaxItems != 1 || request.Selector.TimeoutMS > 600 {
		panic("查找入口只能做短时只读检查")
	}
	b.requests = append(b.requests, request)
	if request.Selector.Description == b.visible && !time.Now().Before(b.readyAt) {
		return []contract.FindAllItem{{}}, nil
	}
	if request.Selector.Description == "entry" {
		return nil, b.probeErr
	}
	return nil, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
}

// inboxProbeFixture 构造当前沟通页和后台推荐页，同时保留旧版允许切换的配置以防回归。
func inboxProbeFixture() (*Runtime, *inboxProbeBrowser, model.Config) {
	r, base, cfg := bossContactFixture(1)
	cfg.MessagesURL = "https://www.zhipin.com/web/chat/recommend"
	cfg.Behavior.AutoReplyInboxSources = []string{"https://www.zhipin.com/web/chat/index"}
	for _, key := range []string{"drawer", "entry", "entry_unread_count"} {
		cfg.Selectors["message."+key] = bossReplySelector(key)
	}
	b := &inboxProbeBrowser{restoredInboxBrowser: &restoredInboxBrowser{bossReplyTestBrowser: base, pages: []contract.PageInfo{
		{PageID: "0", Current: true, URL: "https://www.zhipin.com/web/chat/index?token=PRIVATE", Title: "PRIVATE"},
		{PageID: "1", URL: cfg.MessagesURL},
	}}}
	return r, b, cfg
}

// TestBossInboxEntryDelay 验证不同入口及时或延迟出现都能留在当前页，未读归零不要求角标。
func TestBossInboxEntryDelay(t *testing.T) {
	for _, key := range []string{"entry", "drawer", "entry_unread_count"} {
		for _, delay := range []time.Duration{0, 3 * time.Second} {
			t.Run(key+delay.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r, b, cfg := inboxProbeFixture()
					start := time.Now()
					b.visible, b.readyAt = key, start.Add(delay)
					err := r.OpenMessagesPage(t.Context(), b, cfg)
					if err != nil || b.selected != 0 || b.clicks != 0 || time.Since(start) != delay || !b.pages[0].Current {
						t.Fatal("没有在原页按预期检查", err, b.selected, b.clicks, time.Since(start))
					}
				})
			})
		}
	}
}

// TestBossInboxFailureRecordsBothAttempts 验证推荐页也检查实际入口，区分元素缺失与检测异常且不暴露内容。
func TestBossInboxFailureRecordsBothAttempts(t *testing.T) {
	for _, mode := range []string{"missing", "timeout", "recommend"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, b, cfg := inboxProbeFixture()
				if mode == "timeout" {
					b.probeErr = &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ACTION_TIMEOUT", Message: "PRIVATE"}}
				}
				if mode == "recommend" {
					b.pages[0].Current = false
					b.pages[1].Current = true
				}
				start := time.Now()
				_, err := r.ScanUnreadConversations(t.Context(), b, cfg)
				if err == nil || time.Since(start) != 3*time.Second || b.selected != 0 || b.clicks != 0 || len(b.requests) != 6 {
					t.Fatal("未按要求原地复查一次", err, len(b.requests))
				}
				text := err.Error()
				for _, word := range []string{"第 1 次检查", "第 2 次检查", "原地等待 3 秒", "消息列表未找到", "未读角标未找到", "消息悬浮按钮", "毫秒", "共 2 个标签页"} {
					if !strings.Contains(text, word) {
						t.Fatalf("缺少 %s：%s", word, text)
					}
				}
				if strings.Contains(text, "PRIVATE") || strings.Contains(text, "https://") || strings.Contains(text, "ACTION_TIMEOUT") != (mode == "timeout") {
					t.Fatal("记录包含隐私或错误分类不准确", text)
				}
			})
		})
	}
}

// TestBossInboxAbort 验证等待时取消、切换标签和核身检查都不会误用新页或重复操作。
func TestBossInboxAbort(t *testing.T) {
	for _, mode := range []string{"cancel", "switch", "identity"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, b, cfg := inboxProbeFixture()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				if mode == "cancel" {
					time.AfterFunc(time.Second, cancel)
				} else if mode == "switch" {
					b.switchAt = start.Add(time.Second)
				}
				_, err := bossInboxPageURL(ctx, b, cfg, mode != "identity")
				if err == nil || b.selected != 0 || len(b.requests) != 3 || b.clicks != 0 {
					t.Fatal("异常后继续操作", err, len(b.requests))
				}
				switch mode {
				case "cancel":
					if !errors.Is(err, context.Canceled) || time.Since(start) != time.Second {
						t.Fatal("停止未立即生效", err)
					}
				case "switch":
					if !strings.Contains(err.Error(), "页面变了") {
						t.Fatal("未识别标签切换", err)
					}
				case "identity":
					if time.Since(start) != 0 {
						t.Fatal("核身步骤不应重试")
					}
				}
			})
		})
	}
}
