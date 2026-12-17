// 文件作用：为统一浏览器冷启动注册本地准备步骤，不让 Worker 负责联网或插件业务。
package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
)

// BeforeBrowserStart 在确认没有运行中浏览器后准备本地资源，并返回本次启动使用的完整请求。
type BeforeBrowserStart func(context.Context, contract.BrowserStartRequest) (contract.BrowserStartRequest, error)

// SetBeforeStart 在依赖组装时注册冷启动准备器，启动锁同时保护状态检查、准备步骤与实际启动。
func (c *Client) SetBeforeStart(prepare BeforeBrowserStart) {
	unlock, _ := c.lockStart(context.Background())
	defer unlock()
	c.beforeStart = prepare
}

// lockStart 可取消地串行启动和停止，避免准备插件期间并发关闭导致状态检查失效。
func (c *Client) lockStart(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.startOnce.Do(func() { c.startMu = make(chan struct{}, 1) })
	select {
	case c.startMu <- struct{}{}:
		return func() { <-c.startMu }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ResumeBrowserActions 在用户明确重新开始任务后，等上次输入结束，再复用当前窗口解锁。只恢复队列，不重放被取消的动作。
func (c *Client) ResumeBrowserActions(ctx context.Context) error {
	return c.resumeBrowserActions(ctx, "")
}

// ResumeTimedOutDraft 只恢复同一条已超时且完整退出的草稿请求，不重试输入或发送。
func (c *Client) ResumeTimedOutDraft(ctx context.Context, id string) error {
	if !requestIDPattern.MatchString(id) {
		return fmt.Errorf("无法确认超时的输入请求")
	}
	return c.resumeBrowserActions(ctx, id)
}

// resumeBrowserActions 等待旧操作退出，核对被隔离的请求以及原浏览器窗口，避免恢复其他操作。
func (c *Client) resumeBrowserActions(ctx context.Context, expectedID string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var health struct {
		Queue struct {
			Blocked       bool   `json:"blocked"`
			Recoverable   bool   `json:"recoverable"`
			TimedOutDraft string `json:"timed_out_draft"`
		} `json:"queue"`
	}
	for {
		if err := call(ctx, c, http.MethodGet, "/health", nil, &health); err != nil {
			return fmt.Errorf("检查上次浏览器操作失败：%w", err)
		}
		if expectedID != "" && (!health.Queue.Blocked || health.Queue.TimedOutDraft != expectedID) {
			return fmt.Errorf("输入状态已变化，请先核对聊天记录")
		}
		if !health.Queue.Blocked {
			return nil
		}
		if health.Queue.Recoverable {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("上次浏览器操作还没结束，请稍后再开始：%w", ctx.Err())
		case <-time.After(150 * time.Millisecond):
		}
	}
	unlock, err := c.lockStart(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := c.BrowserStatus(ctx)
	if err != nil {
		return fmt.Errorf("核对招聘浏览器失败：%w", err)
	}
	if !current.Running {
		return fmt.Errorf("请先打开已登录的招聘平台页面，再开始自动回复。")
	}
	// Worker 的启动入口会再次检查未完成的原生输入。空请求沿用原窗口配置及标签页。
	resumed, err := callValue[contract.BrowserStatus](ctx, c, "/api/v1/browser/start", contract.BrowserStartRequest{})
	if err != nil {
		return fmt.Errorf("恢复浏览器操作失败：%w", err)
	}
	if !resumed.Running || !resumed.Reused || resumed.CurrentURL != current.CurrentURL || resumed.UserDataDir != current.UserDataDir {
		return fmt.Errorf("招聘窗口已变化，请核对当前账号和页面后再开始。")
	}
	return nil
}
