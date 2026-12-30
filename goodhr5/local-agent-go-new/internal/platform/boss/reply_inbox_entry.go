// Package boss 本文件只读检查当前标签页的消息入口，复查失败时保留不含候选人信息的诊断。
package boss

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

const inboxRetryDelay = 3 * time.Second

// bossInboxPageURL 返回已核实的当前页面，启动和扫描允许原地复查，核身与发送不重试。
func bossInboxPageURL(ctx context.Context, browser model.Browser, cfg model.Config, scanning bool) (string, error) {
	page, _, err := checkBossInbox(ctx, browser, cfg, scanning)
	return page, err
}

// currentBossInboxTab 核对唯一活动页与配置同源，仅把页面类别和标签数用于日志。
func currentBossInboxTab(ctx context.Context, browser model.Browser, cfg model.Config) (contract.PageInfo, string, error) {
	pages, err := browser.ListPages(ctx)
	if err != nil {
		return contract.PageInfo{}, "", fmt.Errorf("无法读取 BOSS 直聘当前标签页。%s", inboxProbeError(err))
	}
	count := fmt.Sprintf("共 %d 个标签页", len(pages.Pages))
	page, err := common.UniqueCurrentPageURLFromList(pages)
	if err != nil {
		return contract.PageInfo{}, "", fmt.Errorf("无法确认 BOSS 直聘当前标签页。%s，%w", count, err)
	}
	current, err := url.Parse(page)
	expected, parseErr := url.Parse(cfg.MessagesURL)
	if err != nil || parseErr != nil || current.Host == "" || current.User != nil || current.Scheme != expected.Scheme || !strings.EqualFold(current.Host, expected.Host) {
		return contract.PageInfo{}, "", fmt.Errorf("当前标签页不是 BOSS 直聘。%s，未检查其他标签页。", count)
	}
	kind := "BOSS 其他页面"
	switch current.Path {
	case "/":
		kind = "BOSS 首页"
	case "/web/chat/recommend":
		kind = "BOSS 推荐页"
	case "/web/chat/index":
		kind = "BOSS 沟通页"
	}
	for _, tab := range pages.Pages {
		if tab.Current {
			return tab, kind + "，" + count, nil
		}
	}
	return contract.PageInfo{}, "", errors.New("无法确认 BOSS 直聘当前标签页。")
}

// inboxProbeError 只记录已知错误类别，排除浏览器原始报错中的地址、页面标题与用户数据。
func inboxProbeError(err error) string {
	var worker *contract.WorkerError
	if errors.Is(err, context.DeadlineExceeded) {
		return "检测超时"
	}
	if errors.As(err, &worker) && worker != nil {
		switch worker.Body.Code {
		case "ACTION_TIMEOUT", "PAGE_NOT_FOUND", "BROWSER_NOT_READY", "BROWSER_CLOSED", "SELECTOR_INVALID", "ELEMENT_NOT_UNIQUE":
			return "检测出错（" + worker.Body.Code + "）"
		}
		return fmt.Sprintf("浏览器检测出错（状态码 %d）", worker.Status)
	}
	return "本地程序检测出错"
}

// probeBossInbox 优先复用已展开的列表，未读数为零时仍可通过悬浮按钮识别入口。
func probeBossInbox(ctx context.Context, browser model.Browser, cfg model.Config) (found, drawer, failed bool, detail string) {
	var checks []string
	for _, target := range []struct{ key, name string }{
		{"message.drawer", "消息列表"},
		{"message.entry", "消息悬浮按钮"},
		{"message.entry_unread_count", "未读角标"},
		{"message.drawer_collapse", "消息栏收起按钮"}, // 展开期间悬浮按钮隐藏，列表可能还在加载。
	} {
		if ctx.Err() != nil {
			break
		}
		if len(cfg.Selectors[target.key].Target.Selectors) == 0 {
			checks = append(checks, target.name+"未配置")
			continue
		}
		start := time.Now()
		ok, err := common.ProbeSelectorExists(ctx, browser, cfg, target.key)
		if ok {
			return true, target.key == "message.drawer", false, ""
		}
		result := "未找到"
		if err != nil {
			failed = true
			result = inboxProbeError(err)
		}
		checks = append(checks, fmt.Sprintf("%s%s（%d 毫秒）", target.name, result, time.Since(start).Milliseconds()))
	}
	return false, false, failed, strings.Join(checks, "，")
}

// recheckBossInboxTab 在检查后及等待结束时核实仍是原页，避免把另一个标签的消息算在本次检查中。
func recheckBossInboxTab(ctx context.Context, browser model.Browser, cfg model.Config, original contract.PageInfo) (string, error) {
	current, info, err := currentBossInboxTab(ctx, browser, cfg)
	if err != nil {
		return "", err
	}
	if current.PageID != original.PageID || current.URL != original.URL {
		return "", fmt.Errorf("检查消息时 BOSS 直聘页面变了。%s，标签变动=%t，地址变动=%t。", info, current.PageID != original.PageID, current.URL != original.URL)
	}
	return info, nil
}

// checkBossInbox 只在原标签页等待一次；页面切换、任务停止或来源不明时立即退出，不替用户选页。
func checkBossInbox(ctx context.Context, browser model.Browser, cfg model.Config, scanning bool) (string, bool, error) {
	original, info, err := currentBossInboxTab(ctx, browser, cfg)
	if err != nil {
		return "", false, err
	}
	if !scanning && common.PageURLMatches(original.URL, cfg.MessagesURL) {
		// 继续沿用原有会话核身规则，附件遮挡入口时依然可以核对候选人。
		return original.URL, false, nil
	}
	var history []string
	var failed bool
	for attempt := 1; ; attempt++ {
		found, opened, probeFailed, detail := probeBossInbox(ctx, browser, cfg)
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		if !found {
			history = append(history, fmt.Sprintf("第 %d 次检查 · %s\n%s", attempt, info, detail))
			failed = failed || probeFailed
		}
		if scanning {
			if _, err := recheckBossInboxTab(ctx, browser, cfg, original); err != nil {
				return "", false, fmt.Errorf("%w\n%s", err, strings.Join(history, "\n"))
			}
		}
		if found {
			return original.URL, opened, nil
		}
		if !scanning || attempt == 2 {
			reason := "没找到 BOSS 直聘的消息悬浮按钮。"
			if failed {
				reason = "检查 BOSS 直聘的消息入口时出错了。"
			}
			return "", false, fmt.Errorf("%s\n%s", reason, strings.Join(history, "\n"))
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(inboxRetryDelay):
		}
		history = append(history, fmt.Sprintf("原地等待 %d 秒后复查。", int(inboxRetryDelay/time.Second)))
		info, err = recheckBossInboxTab(ctx, browser, cfg, original)
		if err != nil {
			return "", false, fmt.Errorf("%w\n%s", err, strings.Join(history, "\n"))
		}
	}
}
