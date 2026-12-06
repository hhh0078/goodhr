// Package boss 本文件仅在显式采集附件时避开聊天固定头，逐次真实滚轮后重新核身和定位同一文件；不修改公共点击保护。
package boss

import (
	"context"
	"fmt"
	"math"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// bossResumeGeometryBrowser 复用设备已有的标准Find能力，不扩大其它平台的浏览器最小接口。
type bossResumeGeometryBrowser interface {
	Find(context.Context, contract.ElementFindRequest) (contract.FindResult, error)
}

// prepareBossResumeSourceVisibility 只纠正中心被裁剪的既有附件，正常位置零滚动，滚后不复用旧行或旧身份。
func prepareBossResumeSourceVisibility(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot, page string) (model.Config, error) {
	entry, err := common.RequiredSelector(cfg, "message.resume_attachment_entry")
	if err != nil {
		return cfg, err
	}
	viewport, err := common.RequiredSelector(cfg, "message.history_viewport")
	if err != nil {
		return cfg, err
	}
	started := time.Now()
	distance, offset, err := bossResumeVisibilityDistance(ctx, browser, entry, viewport)
	if err != nil || distance == 0 {
		return cfg, err
	}
	snapshot.DeliveryPageURL = page
	for attempt := int64(1); ; attempt++ {
		if err = verifyBossOpenAction(ctx, browser, cfg, snapshot, page); err != nil {
			return cfg, err
		}
		if _, err = browser.Scroll(ctx, contract.ScrollRequest{WheelAnchor: &viewport, Distance: distance, MaxAttempts: 1, WaitMS: 250}); err != nil {
			return cfg, failurediag.AttachmentFailure(err, "定位附件入口", started, 0, attempt, "聊天区域滚动未完成")
		}
		if cfg, err = pinBossResumeSourceWindow(ctx, browser, cfg, snapshot, false); err != nil {
			return cfg, failurediag.AttachmentFailure(err, "定位附件入口", started, 0, attempt, "滚动后未能核对原会话和附件")
		}
		entry = cfg.Selectors["message.resume_attachment_entry"]
		next, remaining, err := bossResumeVisibilityDistance(ctx, browser, entry, viewport)
		if err != nil {
			return cfg, err
		}
		if next == 0 {
			return cfg, verifyBossOpenAction(ctx, browser, cfg, snapshot, page)
		}
		// 每次只在中心向同一方向接近时继续。用真实偏移量比较，不能比较两次被截成 240 的滚动距离。
		if next*distance <= 0 || math.Abs(remaining) >= math.Abs(offset)-1 || attempt == 6 {
			return cfg, failurediag.AttachmentFailure(fmt.Errorf("附件仍未进入聊天可操作区域，暂不点击"), "定位附件入口", started, 0, attempt, "附件未进入聊天可操作区域，未点击")
		}
		distance, offset = next, remaining
	}
}

// bossResumeVisibilityDistance 读取当前按钮与真实裁剪容器交集，只返回单次不超过240像素的纵向纠正距离。
func bossResumeVisibilityDistance(ctx context.Context, browser model.Browser, entry, viewport contract.SelectorSpec) (int, float64, error) {
	finder, ok := browser.(bossResumeGeometryBrowser)
	if !ok {
		return 0, 0, fmt.Errorf("附件位置核对能力尚未准备好，暂不点击")
	}
	target, err := finder.Find(ctx, contract.ElementFindRequest{Selector: entry})
	if err != nil {
		return 0, 0, err
	}
	container, err := finder.Find(ctx, contract.ElementFindRequest{Selector: viewport})
	if err != nil {
		return 0, 0, err
	}
	distance, err := bossResumeClippedDistance(target.View, container.View)
	box := container.View.Box
	center := (math.Max(0, box.Y) + math.Min(container.View.Viewport.Height, box.Y+box.Height)) / 2
	return distance, target.View.Box.Y + target.View.Box.Height/2 - center, err
}

// bossResumeClippedDistance 对有限、同一窗口的可见几何求交；横向越界和无效容器直接拒绝，不尝试操作其它区域。
func bossResumeClippedDistance(target, viewport contract.ElementView) (int, error) {
	for _, view := range []contract.ElementView{target, viewport} {
		for _, value := range []float64{view.Box.X, view.Box.Y, view.Box.Width, view.Box.Height, view.Viewport.Width, view.Viewport.Height} {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return 0, fmt.Errorf("附件或聊天视口位置无法核实，暂不点击")
			}
		}
		if !view.Visible || view.Box.Width <= 0 || view.Box.Height <= 0 || view.Viewport.Width <= 0 || view.Viewport.Height <= 0 {
			return 0, fmt.Errorf("附件或聊天视口不可操作，暂不点击")
		}
	}
	if !target.Enabled || target.Viewport != viewport.Viewport {
		return 0, fmt.Errorf("附件不可用或窗口尺寸已变化，暂不点击")
	}
	box := viewport.Box
	left, right := math.Max(0, box.X)+1, math.Min(viewport.Viewport.Width, box.X+box.Width)-1
	top, bottom := math.Max(0, box.Y)+1, math.Min(viewport.Viewport.Height, box.Y+box.Height)-1
	x, y := target.Box.X+target.Box.Width/2, target.Box.Y+target.Box.Height/2
	if left >= right || top >= bottom || x < left || x > right {
		return 0, fmt.Errorf("附件不在可核实的聊天视口内，暂不点击")
	}
	if y >= top && y <= bottom {
		return 0, nil
	}
	return int(math.Round(math.Max(-240, math.Min(240, y-(top+bottom)/2)))), nil
}
