// Package hliepin 文件作用：扫描猎聘开聊下拉列表、确认唯一岗位并复核实际选中的职位。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"golang.org/x/text/width"
	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

const greetingJobScanMaxRounds = 100

// greetingJobMatch 记录职位显示标题和相对于列表内容顶部的位置，跨虚拟列表批次识别同一行。
type greetingJobMatch struct {
	title      string
	y          float64
	wheelScale float64
}

// selectGreetingJob 从列表顶部找唯一职位并确认已选，任何选岗故障都停止本次任务。
func selectGreetingJob(ctx context.Context, browser model.Browser, cfg model.Config, positionName string) (resultErr error) {
	trace := &greetingJobDiagnostic{Stage: "open_dropdown", Target: titlePreview(positionName)}
	defer func() {
		if resultErr != nil {
			resultErr = &greetingJobFailure{cause: fmt.Errorf("%w：%w", model.ErrGreetingPositionUnresolved, resultErr), trace: trace}
		}
	}()
	target := normalizeGreetingJob(positionName)
	if target == "" {
		return fmt.Errorf("GoodHR 岗位名称为空，请填好岗位名称再试")
	}
	if err := common.ClickRequired(ctx, browser, cfg, "candidate.greet_job_open"); err != nil {
		return fmt.Errorf("打开猎聘开聊岗位列表失败：%w", err)
	}
	list, err := common.RequiredSelector(cfg, "candidate.greet_job_list")
	if err != nil {
		return err
	}
	content, err := common.RequiredSelector(cfg, "candidate.greet_job_content")
	if err != nil {
		return err
	}
	frame, err := browser.Find(ctx, contract.ElementFindRequest{Selector: list})
	if err != nil {
		if common.IsElementMissing(err) {
			empty, probeErr := common.ProbeSelectorExists(ctx, browser, cfg, "candidate.greet_job_empty")
			if probeErr != nil {
				return probeErr
			}
			if empty {
				return fmt.Errorf("猎聘开聊列表里没有可选岗位，找不到“%s”，请先在猎聘发布或启用对应岗位", positionName)
			}
		}
		return fmt.Errorf("读取猎聘开聊岗位列表失败：%w", err)
	}
	scroll := contract.ScrollRequest{WheelAnchor: &list, ProgressTarget: &content, StopWhenProgressVisible: true, WaitMS: 180}
	trace.Stage = "wait_for_layout"
	listBox, contentBox, err := waitForGreetingJobLayout(ctx, browser, scroll, frame.View.Box, trace)
	if err != nil {
		return err
	}
	trace.Stage = "scan"
	match, err := scanGreetingJobs(ctx, browser, cfg, scroll, listBox, contentBox, target, positionName, trace)
	if err != nil {
		return err
	}
	trace.Stage = "return_to_matched_row"
	clickSelector, err := common.RequiredSelector(cfg, "candidate.greet_job_click_title")
	if err != nil {
		return err
	}
	clickSelector = clickSelector.MapVariants(func(variant contract.SelectorSpec) contract.SelectorSpec {
		exact := true
		variant.Target.Text = match.title
		variant.Target.ExactText = &exact
		return variant
	})
	if err := returnToGreetingJob(ctx, browser, scroll, clickSelector, match, trace); err != nil {
		return fmt.Errorf("返回猎聘开聊岗位“%s”失败：%w", positionName, err)
	}
	trace.Stage = "click_and_verify"
	started := time.Now()
	clicked, clickErr := browser.Click(ctx, contract.ElementClickRequest{
		Selector: clickSelector, WheelAnchor: &list, ViewportMargin: 24, Diagnostic: true,
	})
	selectedName, found, verifyErr := common.ReadOptional(ctx, browser, cfg, "candidate.greet_job_selected_name")
	if found && greetingJobMatches(selectedName, target) {
		return nil
	}
	trace.Click = &greetingJobClick{
		ReturnedSelectedLabel: titlePreview(selectedName), ClickReported: clicked.Clicked,
		ReadReported: found, DurationMS: time.Since(started).Milliseconds(),
		Error: greetingJobWorkerError(clickErr), ReadError: greetingJobWorkerError(verifyErr),
	}
	probeGreetingJobClick(ctx, browser, cfg, match.title, target, trace.Click)
	if clickErr != nil {
		return fmt.Errorf("选择猎聘开聊岗位“%s”失败：%w", positionName, clickErr)
	}
	if verifyErr != nil {
		return fmt.Errorf("确认猎聘已选开聊岗位失败：%w", verifyErr)
	}
	return fmt.Errorf("猎聘开聊弹框没有回显目标岗位“%s”，请检查当前选中的岗位", positionName)
}

// waitForGreetingJobLayout 复核下拉视口和内容连续两次尺寸与位置一致，再用同一轮边界判断首尾。
func waitForGreetingJobLayout(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest, previousFrame contract.ElementBox, trace *greetingJobDiagnostic) (contract.ElementBox, contract.ElementBox, error) {
	// 展开动画可能需要复核多轮，每轮都包含两次自然窗口测量。八秒是总上限，稳定后立即返回。
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	previousBounds, err := greetingJobContentBox(ctx, browser, scroll)
	if err != nil {
		return contract.ElementBox{}, contract.ElementBox{}, err
	}
	started := time.Now()
	for round := 1; ; round++ {
		timer := time.NewTimer(120 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return contract.ElementBox{}, contract.ElementBox{}, fmt.Errorf("猎聘开聊岗位列表还没稳定，请重新打开开聊弹框再试：%w", ctx.Err())
		case <-timer.C:
		}
		frame, err := browser.Find(ctx, contract.ElementFindRequest{Selector: *scroll.WheelAnchor})
		if err != nil {
			return contract.ElementBox{}, contract.ElementBox{}, fmt.Errorf("复核猎聘开聊岗位列表失败：%w", err)
		}
		bounds, err := greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return contract.ElementBox{}, contract.ElementBox{}, err
		}
		if len(trace.Layout) < 10 {
			trace.Layout = append(trace.Layout, greetingJobMotion{Phase: "layout", Round: round, Viewport: frame.View.Box, Before: previousBounds, After: &bounds, DurationMS: time.Since(started).Milliseconds()})
		}
		if box := frame.View.Box; box == previousFrame && bounds == previousBounds &&
			box.Width > 0 && box.Height > 0 && bounds.Width > 0 && bounds.Height > 0 {
			return box, bounds, nil
		}
		previousFrame, previousBounds = frame.View.Box, bounds
	}
}

// rewindGreetingJobs 预选岗位或跨屏漏扫时回到真实列表顶部，重新核对滚轮回执和内容坐标。
func rewindGreetingJobs(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest, frame, bounds contract.ElementBox, trace *greetingJobDiagnostic) (contract.ElementBox, error) {
	if frame.Y-bounds.Y > 1 {
		scroll.Distance, scroll.MaxAttempts = -1200, 16
		started := time.Now()
		top, err := browser.Scroll(ctx, scroll)
		trace.addMotion(greetingJobMotion{Phase: "return_to_top", Viewport: frame, Before: bounds, Distance: scroll.Distance, WheelCount: top.Attempts, AtEdge: top.ProgressTargetVisible, Moved: top.ProgressTargetMoved, DurationMS: time.Since(started).Milliseconds(), Error: greetingJobWorkerError(err)})
		if err != nil {
			return bounds, fmt.Errorf("回到猎聘开聊岗位列表顶部失败：%w", err)
		}
		if top.ProgressTargetVisible == nil || !*top.ProgressTargetVisible {
			return bounds, fmt.Errorf("猎聘岗位列表还没回到顶部，请重新打开开聊弹框再试")
		}
		bounds, err = greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return bounds, err
		}
	}
	if math.Abs(frame.Y-bounds.Y) > 1 {
		return bounds, fmt.Errorf("猎聘岗位列表顶部位置尚未稳定，请重新打开开聊弹框再试")
	}
	return bounds, nil
}

// greetingJobWheelDistance 依据实际位移换算滚轮输入。虚拟列表在 Firefox 上可能放大滚轮量，部分高分屏则只能移动输入量的一半。
func greetingJobWheelDistance(pixels, scale float64) int {
	if scale <= 0 {
		scale = 1
	}
	distance := max(1, int(math.Round(math.Abs(pixels)/max(0.5, scale))))
	if pixels < 0 {
		return -distance
	}
	return distance
}

// scanGreetingJobs 用小步测量滚轮响应，再按半屏扫描。跨过整屏时丢弃本轮匹配，从顶部重扫，避免漏掉同名岗位。
func scanGreetingJobs(ctx context.Context, browser model.Browser, cfg model.Config, scroll contract.ScrollRequest, frame, bounds contract.ElementBox, target, positionName string, trace *greetingJobDiagnostic) (greetingJobMatch, error) {
	row, err := common.RequiredSelector(cfg, "candidate.greet_job_item")
	if err != nil {
		return greetingJobMatch{}, err
	}
	title, err := common.RequiredSelector(cfg, "candidate.greet_job_name")
	if err != nil {
		return greetingJobMatch{}, err
	}
	// 重新打开时虚拟列表可能还停在上次选中的行，撑高层却暂时显示在顶部。
	// 长列表先走一小步再回顶，首次位移混有恢复旧选项的偏移，不能用来计算滚轮倍率。
	verifyTop := bounds.Height > frame.Height+1 && math.Abs(frame.Y-bounds.Y) <= 1
	bounds, err = rewindGreetingJobs(ctx, browser, scroll, frame, bounds, trace)
	if err != nil {
		return greetingJobMatch{}, err
	}
	var match greetingJobMatch
	stalled, restarts := 0, 0
	scale := 0.5
	probe := max(1, int(frame.Height/20))
	scroll.Distance, scroll.MaxAttempts = probe, 1
	for round := 0; round < greetingJobScanMaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return greetingJobMatch{}, err
		}
		optionCount := 0
		if !verifyTop {
			items, err := browser.FindAll(ctx, contract.ElementFindAllRequest{
				Selector: row, MaxItems: 100, Fields: map[string]contract.SelectorSpec{"position_name": title},
			})
			if err != nil {
				return greetingJobMatch{}, fmt.Errorf("读取猎聘开聊岗位选项失败：%w", err)
			}
			if len(items) == 0 {
				return greetingJobMatch{}, fmt.Errorf("猎聘开聊岗位列表暂时没有读到选项，请确认页面加载完成再试")
			}
			if items[0].TotalMatches > len(items) {
				return greetingJobMatch{}, fmt.Errorf("猎聘开聊岗位列表没有完整读到，请检查列表后再试")
			}
			for _, item := range items {
				name := strings.TrimSpace(item.Fields["position_name"])
				if name == "" {
					return greetingJobMatch{}, fmt.Errorf("猎聘开聊列表有岗位标题没读到，暂时无法确认“%s”，请检查下拉列表后再试", positionName)
				}
				if !greetingJobMatches(name, target) {
					continue
				}
				rowAtIndex, err := common.IndexedSelector(cfg, "candidate.greet_job_item", item.Index)
				if err != nil {
					return greetingJobMatch{}, err
				}
				option, err := browser.Find(ctx, contract.ElementFindRequest{Selector: rowAtIndex})
				if err != nil {
					return greetingJobMatch{}, fmt.Errorf("核对猎聘开聊岗位位置失败：%w", err)
				}
				y := option.View.Box.Y - bounds.Y
				if match.title != "" && (math.Abs(match.y-y) > 1 || match.title != name) {
					return greetingJobMatch{}, fmt.Errorf("“%s”当前匹配到多个岗位，请在岗位前加上数字进行区分", positionName)
				}
				match = greetingJobMatch{title: name, y: y}
				trace.Match = greetingJobEvidence{Index: item.Index, Top: y, Title: titlePreview(name)}
			}
			if bounds.Y+bounds.Height <= frame.Y+frame.Height+1 {
				if match.title == "" {
					return greetingJobMatch{}, fmt.Errorf("猎聘开聊列表没有匹配到岗位“%s”，请核对 GoodHR 和猎聘的岗位名称", positionName)
				}
				match.wheelScale = scale
				return match, nil
			}
			optionCount = len(items)
		}
		started := time.Now()
		result, err := browser.Scroll(ctx, scroll)
		motion := greetingJobMotion{Phase: "scan_down", Round: round + 1, Viewport: frame, Before: bounds,
			Distance: scroll.Distance, WheelCount: result.Attempts, AtEdge: result.ProgressTargetVisible,
			Moved: result.ProgressTargetMoved, OptionCount: optionCount, DurationMS: time.Since(started).Milliseconds()}
		if verifyTop {
			motion.Phase = "confirm_top"
		}
		if err != nil {
			motion.Error = greetingJobWorkerError(err)
			trace.addMotion(motion)
			return greetingJobMatch{}, fmt.Errorf("滚动查找猎聘开聊岗位失败：%w", err)
		}
		next, err := greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			motion.Error = greetingJobWorkerError(err)
			trace.addMotion(motion)
			return greetingJobMatch{}, err
		}
		moved := bounds.Y - next.Y
		motion.After, motion.Delta = &next, &moved
		jumped := moved >= frame.Height || moved < -1
		if jumped || (verifyTop && moved > 1) {
			if jumped {
				recheckGreetingJobViewport(ctx, browser, *scroll.WheelAnchor, &motion)
				if restarts >= 2 || motion.RecheckedViewport == nil || *motion.RecheckedViewport != frame {
					trace.addMotion(motion)
					return greetingJobMatch{}, fmt.Errorf("猎聘岗位列表滚动位置发生跳变，没能完整核对岗位，请重新打开开聊弹框再试")
				}
				restarts++
				probe = max(1, probe/2)
			}
			trace.addMotion(motion)
			bounds, err = rewindGreetingJobs(ctx, browser, scroll, frame, next, trace)
			if err != nil {
				return greetingJobMatch{}, err
			}
			verifyTop = false
			match, trace.Match = greetingJobMatch{}, greetingJobEvidence{}
			stalled, scale = 0, 0.5
			scroll.Distance = probe
			continue
		}
		if moved <= 1 {
			stalled++
			if stalled >= 3 {
				recheckGreetingJobViewport(ctx, browser, *scroll.WheelAnchor, &motion)
				trace.addMotion(motion)
				return greetingJobMatch{}, fmt.Errorf("猎聘岗位列表还没到底，但已连续三次没有滚动，请检查页面遮挡后再试")
			}
		} else {
			stalled = 0
			// 最后一轮可能被底边截短，取已观测到的最大倍率，不用截短后的值放大下一步。
			scale = max(scale, moved/float64(scroll.Distance))
			scroll.Distance = greetingJobWheelDistance(frame.Height/2, scale)
		}
		trace.addMotion(motion)
		bounds = next
	}
	return greetingJobMatch{}, fmt.Errorf("猎聘开聊岗位列表滚动查找已达 %d 次，仍未确认到底", greetingJobScanMaxRounds)
}

// returnToGreetingJob 按扫描坐标回滚，用实时列表边界与准确标题确认目标已经重新显示。
func returnToGreetingJob(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest, title contract.SelectorSpec, match greetingJobMatch, trace *greetingJobDiagnostic) error {
	if scroll.WheelAnchor == nil || scroll.ProgressTarget == nil {
		return fmt.Errorf("缺少猎聘开聊岗位列表定位信息")
	}
	scroll.MaxAttempts = 1
	title.TimeoutMS = 500
	waiting := 0
	for round := 1; round <= 12; round++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := browser.Find(ctx, contract.ElementFindRequest{Selector: *scroll.WheelAnchor})
		if err != nil {
			return fmt.Errorf("复核猎聘开聊岗位列表失败：%w", err)
		}
		frame := list.View.Box
		bounds, err := greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return err
		}
		if frame.Width <= 0 || frame.Height <= 0 || bounds.Height <= 0 {
			return fmt.Errorf("猎聘岗位列表已收起，请重新打开开聊弹框再试")
		}
		offset := frame.Y - bounds.Y
		desired := math.Min(math.Max(0, match.y-frame.Height/2), math.Max(0, bounds.Height-frame.Height))
		motion := greetingJobMotion{Phase: "return_to_match", Round: round, Viewport: frame, Before: bounds}
		// 首屏的第一行可能已被虚拟列表移除。需要回顶时沿用 Worker 的 1px 边界容差。
		toTop := desired == 0 && offset > 1
		if !toTop && math.Abs(desired-offset) <= max(1, frame.Height/2) {
			found, probeErr := browser.Find(ctx, contract.ElementFindRequest{Selector: title})
			var workerErr *contract.WorkerError
			if probeErr != nil && !common.IsElementMissing(probeErr) &&
				!(errors.As(probeErr, &workerErr) && workerErr.Body.Code == "ELEMENT_NOT_VISIBLE") {
				motion.Phase, motion.Error = "wait_for_matched_title", greetingJobWorkerError(probeErr)
				trace.addMotion(motion)
				return fmt.Errorf("复核猎聘开聊职位标题失败：%w", probeErr)
			}
			box := found.View.Box
			if probeErr == nil && found.View.Visible && box.Width > 0 && box.Height > 0 &&
				box.X < frame.X+frame.Width && box.X+box.Width > frame.X &&
				box.Y >= frame.Y-1 && box.Y+box.Height <= frame.Y+frame.Height+1 {
				motion.Phase = "match_scroll_position_reached"
				trace.addMotion(motion)
				return nil
			}
			if math.Abs(desired-offset) <= 1 {
				// 已到目标位置但标题还没渲染，原地复查，不滚出列表也不盲点邻行。
				motion.Phase, motion.Error = "wait_for_matched_title", greetingJobWorkerError(probeErr)
				trace.addMotion(motion)
				waiting++
				if waiting >= 3 {
					return fmt.Errorf("已回到目标位置，但职位标题还没显示，请重新打开开聊弹框再试")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(120 * time.Millisecond):
				}
				continue
			}
		}
		waiting = 0
		scroll.Distance = greetingJobWheelDistance(desired-offset, match.wheelScale)
		if toTop {
			scroll.Distance = -max(int(math.Ceil(frame.Height)), int(math.Round(offset)))
		}
		started := time.Now()
		result, err := browser.Scroll(ctx, scroll)
		motion.Distance, motion.WheelCount, motion.AtEdge, motion.Moved = scroll.Distance, result.Attempts, result.ProgressTargetVisible, result.ProgressTargetMoved
		motion.DurationMS, motion.Error = time.Since(started).Milliseconds(), greetingJobWorkerError(err)
		trace.addMotion(motion)
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("滚动后没有回到目标岗位附近")
}

// greetingJobContentBox 通过已有 Locator 查找能力读取下拉列表内容的可见几何信息。
func greetingJobContentBox(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest) (contract.ElementBox, error) {
	found, err := browser.Find(ctx, contract.ElementFindRequest{Selector: *scroll.ProgressTarget})
	if err != nil {
		return contract.ElementBox{}, fmt.Errorf("读取猎聘开聊岗位列表边界失败：%w", err)
	}
	return found.View.Box, nil
}

// greetingJobMatches 对完整标题用全名比较，只对带末尾省略号的标题用从头开始的前缀比较。
func greetingJobMatches(title, target string) bool {
	name := normalizeGreetingJob(title)
	if strings.HasSuffix(name, "...") || strings.HasSuffix(name, "…") {
		prefix := strings.TrimRight(name, ".…")
		return prefix != "" && strings.HasPrefix(target, prefix)
	}
	return name != "" && name == target
}

// normalizeGreetingJob 统一全半角、大小写和空白，保留标题里的编号和其他字符。
func normalizeGreetingJob(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(width.Fold.String(value)), ""))
}
