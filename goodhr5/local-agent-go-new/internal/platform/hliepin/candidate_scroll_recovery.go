// 文件作用：仅在猎聘猎头端整行滚动无进展时重新定位原行，复核真实可见范围，记录匿名位置。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// candidateWheelStalled 仅识别真实滚轮连续无进展，不重试查找失败、浏览器超时或点击失败。
func candidateWheelStalled(err error) bool {
	var worker *contract.WorkerError
	return errors.As(err, &worker) && worker != nil && worker.Body.Code == "SCROLL_NO_PROGRESS" && worker.Body.Step == "wheel"
}

// recoverCandidateScroll 在同一简历编号下改用详情入口作为滚轮落点，最多恢复一次，不执行点击。
// Windows 和两种 Mac 均使用现有 Worker 的真实滚轮与可见边界，不使用系统快捷键。
func recoverCandidateScroll(ctx context.Context, browser model.Browser, cfg model.Config, candidate model.Candidate, original error) error {
	row, err := common.CandidateSelector(cfg, candidate)
	if err != nil {
		return err
	}
	entry, err := common.CandidateActionSelector(cfg, "candidate.open_target", candidate)
	if err != nil {
		return err
	}
	table, err := common.RequiredSelector(cfg, "candidate.list")
	if err != nil {
		return err
	}
	ctx, trace := common.StartCandidateListTrace(ctx, cfg.ID, "scroll_to_candidate")
	const limit = 12 * time.Second
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	trace.Budget(ctx, limit)
	trace.Begin("整行滚动无进展，复查推广弹框", "candidate.greet_promotion_modal")
	if err := closePostGreetPromotion(ctx, browser, cfg, 1); err != nil {
		return trace.Wrap(err)
	}
	trace.Done()
	trace.Begin("按原行简历编号重新定位详情入口", "candidate.open_target")
	full := true
	const margin = 48
	result, retryErr := browser.Scroll(ctx, contract.ScrollRequest{
		Target: &entry, Distance: 260, MaxAttempts: 6, WaitMS: 220, RequireFull: &full, ViewportMargin: margin,
	})
	if retryErr != nil && (ctx.Err() != nil || !candidateWheelStalled(retryErr)) {
		return trace.Wrap(retryErr)
	}
	if retryErr == nil {
		trace.Done()
	}
	// 重读列表和原行，不沿用滚动前的序号结果；再次无进展时也留下实际位置，不能当作成功。
	trace.Begin("复查候选人表格可见范围", "candidate.list")
	list, err := browser.Find(ctx, contract.ElementFindRequest{Selector: table})
	if err != nil {
		return trace.Wrap(err)
	}
	trace.Done()
	trace.Begin("复查原行简历编号", "candidate.item")
	card, err := browser.Find(ctx, contract.ElementFindRequest{Selector: row})
	if err != nil {
		return trace.Wrap(err)
	}
	trace.Done()
	box, area, viewport := card.View.Box, list.View.Box, card.View.Viewport
	trace.Begin(fmt.Sprintf("核对窗口 %.0fx%.0f、表格 %.0f/%.0f/%.0f/%.0f、原行 %.0f/%.0f/%.0f/%.0f",
		viewport.Width, viewport.Height, area.X, area.Y, area.Width, area.Height, box.X, box.Y, box.Width, box.Height), "candidate.item")
	if retryErr != nil {
		return trace.Wrap(retryErr)
	}
	safe := contract.ElementBox{X: margin, Y: margin, Width: viewport.Width - 2*margin, Height: viewport.Height - 2*margin}
	if !common.CandidateFullyVisible(card.View, cfg) || !list.View.Visible || list.View.Viewport != viewport ||
		!candidateBoxInside(box, area) || result.After == nil || !result.After.Visible || result.After.Viewport != viewport ||
		!candidateBoxInside(result.After.Box, box) || !candidateBoxInside(result.After.Box, safe) {
		return trace.Wrap(fmt.Errorf("候选人或详情入口没完整显示，请检查遮挡后再试：%w", original))
	}
	return ctx.Err()
}

// candidateBoxInside 核对矩形的四边都在外框内，空框、倒置或超出的区域均不能通过。
func candidateBoxInside(inner, outer contract.ElementBox) bool {
	return inner.Width > 0 && inner.Height > 0 && inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.Width <= outer.X+outer.Width && inner.Y+inner.Height <= outer.Y+outer.Height
}
