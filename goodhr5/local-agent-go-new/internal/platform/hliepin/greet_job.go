// Package hliepin 文件作用：扫描猎聘开聊下拉列表、确认唯一岗位并复核实际选中的职位。
package hliepin

import (
	"context"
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
	title string
	y     float64
}

// selectGreetingJob 从列表顶部找唯一职位并确认已选，任何选岗故障都停止本次任务。
func selectGreetingJob(ctx context.Context, browser model.Browser, cfg model.Config, positionName string) (resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = fmt.Errorf("%w：%w", model.ErrGreetingPositionUnresolved, resultErr)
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
	listBox, contentBox, err := waitForGreetingJobLayout(ctx, browser, scroll, frame.View.Box)
	if err != nil {
		return err
	}
	match, err := scanGreetingJobs(ctx, browser, cfg, scroll, listBox, contentBox, target, positionName)
	if err != nil {
		return err
	}
	if err := returnToGreetingJob(ctx, browser, scroll, listBox, match.y); err != nil {
		return fmt.Errorf("返回猎聘开聊岗位“%s”失败：%w", positionName, err)
	}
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
	_, clickErr := browser.Click(ctx, contract.ElementClickRequest{
		Selector: clickSelector, WheelAnchor: &list, ViewportMargin: 24,
	})
	selectedName, found, verifyErr := common.ReadOptional(ctx, browser, cfg, "candidate.greet_job_selected_name")
	if found && greetingJobMatches(selectedName, target) {
		return nil
	}
	if clickErr != nil {
		return fmt.Errorf("选择猎聘开聊岗位“%s”失败：%w", positionName, clickErr)
	}
	if verifyErr != nil {
		return fmt.Errorf("确认猎聘已选开聊岗位失败：%w", verifyErr)
	}
	return fmt.Errorf("猎聘开聊弹框没有回显目标岗位“%s”，请检查当前选中的岗位", positionName)
}

// waitForGreetingJobLayout 复核下拉视口和内容连续两次尺寸与位置一致，再用同一轮边界判断首尾。
func waitForGreetingJobLayout(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest, previousFrame contract.ElementBox) (contract.ElementBox, contract.ElementBox, error) {
	// 展开动画可能需要复核多轮，每轮都包含两次自然窗口测量。八秒是总上限，稳定后立即返回。
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	previousBounds, err := greetingJobContentBox(ctx, browser, scroll)
	if err != nil {
		return contract.ElementBox{}, contract.ElementBox{}, err
	}
	for {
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
		if box := frame.View.Box; box == previousFrame && bounds == previousBounds &&
			box.Width > 0 && box.Height > 0 && bounds.Width > 0 && bounds.Height > 0 {
			return box, bounds, nil
		}
		previousFrame, previousBounds = frame.View.Box, bounds
	}
}

// scanGreetingJobs 从顶部逐屏读取职位，按列表坐标区分同名的不同选项，用内容底边确认扫描完成。
func scanGreetingJobs(ctx context.Context, browser model.Browser, cfg model.Config, scroll contract.ScrollRequest, frame, bounds contract.ElementBox, target, positionName string) (greetingJobMatch, error) {
	row, err := common.RequiredSelector(cfg, "candidate.greet_job_item")
	if err != nil {
		return greetingJobMatch{}, err
	}
	title, err := common.RequiredSelector(cfg, "candidate.greet_job_name")
	if err != nil {
		return greetingJobMatch{}, err
	}
	if frame.Y-bounds.Y > 1 {
		scroll.Distance, scroll.MaxAttempts = -1200, 16
		top, err := browser.Scroll(ctx, scroll)
		if err != nil {
			return greetingJobMatch{}, fmt.Errorf("回到猎聘开聊岗位列表顶部失败：%w", err)
		}
		if top.ProgressTargetVisible == nil || !*top.ProgressTargetVisible {
			return greetingJobMatch{}, fmt.Errorf("猎聘岗位列表还没回到顶部，请重新打开开聊弹框再试")
		}
		bounds, err = greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return greetingJobMatch{}, err
		}
	}

	var match greetingJobMatch
	stalled := 0
	scroll.Distance, scroll.MaxAttempts = max(1, int(frame.Height/2)), 1
	for round := 0; round < greetingJobScanMaxRounds; round++ {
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
		}
		if bounds.Y+bounds.Height <= frame.Y+frame.Height+1 {
			if match.title == "" {
				return greetingJobMatch{}, fmt.Errorf("猎聘开聊列表没有匹配到岗位“%s”，请核对 GoodHR 和猎聘的岗位名称", positionName)
			}
			return match, nil
		}
		if _, err := browser.Scroll(ctx, scroll); err != nil {
			return greetingJobMatch{}, fmt.Errorf("滚动查找猎聘开聊岗位失败：%w", err)
		}
		next, err := greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return greetingJobMatch{}, err
		}
		moved := bounds.Y - next.Y
		if moved >= frame.Height || moved < -1 {
			return greetingJobMatch{}, fmt.Errorf("猎聘岗位列表滚动位置发生跳变，请重新打开开聊弹框再试")
		}
		if moved <= 1 {
			stalled++
			if stalled >= 3 {
				return greetingJobMatch{}, fmt.Errorf("猎聘岗位列表还没到底，但已连续三次没有滚动，请检查页面遮挡后再试")
			}
		} else {
			stalled = 0
		}
		bounds = next
	}
	return greetingJobMatch{}, fmt.Errorf("猎聘开聊岗位列表滚动查找已达 %d 次，仍未确认到底", greetingJobScanMaxRounds)
}

// returnToGreetingJob 用真实滚轮把唯一匹配岗位带回视口，再由点击动作按准确标题重新定位。
func returnToGreetingJob(ctx context.Context, browser model.Browser, scroll contract.ScrollRequest, frame contract.ElementBox, jobY float64) error {
	scroll.MaxAttempts = 1
	for range 12 {
		bounds, err := greetingJobContentBox(ctx, browser, scroll)
		if err != nil {
			return err
		}
		offset := frame.Y - bounds.Y
		desired := math.Min(math.Max(0, jobY-frame.Height/2), math.Max(0, bounds.Height-frame.Height))
		if math.Abs(desired-offset) <= max(1, frame.Height/4) {
			return nil
		}
		scroll.Distance = int(math.Round(desired - offset))
		if _, err := browser.Scroll(ctx, scroll); err != nil {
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
