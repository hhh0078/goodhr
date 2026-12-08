// Package hliepin 文件作用：实现猎聘猎头端打招呼、收藏和不合适动作。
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

// GreetCandidate 仅在唯一岗位已选中时提交猎聘开聊，失败时清理开聊弹框。
func (r *Runtime) GreetCandidate(ctx context.Context, browser model.Browser, cfg model.Config, candidate model.Candidate, _ model.GreetRequest) (resultErr error) {
	defer func() {
		if resultErr == nil {
			return
		}
		if contract.IsSessionUnavailable(resultErr) {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		waitForPromotion := !errors.Is(resultErr, model.ErrGreetingPositionUnresolved)
		if cleanupErr := closeGreetingPanels(cleanupCtx, browser, cfg, waitForPromotion); cleanupErr != nil {
			resultErr = fmt.Errorf("%w；遗留的猎聘弹层也没清理好：%v", resultErr, cleanupErr)
		}
	}()
	if candidate.Fields["greet_state"] == "continue" {
		return model.ErrCandidateAlreadyContacted
	}
	if err := closeGreetingPanels(ctx, browser, cfg, false); err != nil {
		return err
	}
	if err := openGreetingModal(ctx, browser, cfg, candidate); err != nil {
		return err
	}
	if err := selectGreetingJob(ctx, browser, cfg, r.positionName); err != nil {
		return err
	}
	if err := confirmGreeting(ctx, browser, cfg, candidate); err != nil {
		return err
	}
	// 选择职位后平台不会打开聊天框，后续公共流程按需点击“继续沟通”。
	return closePostGreetPromotion(ctx, browser, cfg, postGreetPromotionPollAttempts)
}

// RejectCandidate 将指定猎聘猎头端候选人标记为不合适。
func (r *Runtime) RejectCandidate(ctx context.Context, browser model.Browser, cfg model.Config, candidate model.Candidate) error {
	return common.CandidateAction(ctx, browser, cfg, candidate, "candidate.reject")
}

// confirmGreeting 点击猎聘开聊确认按钮，并先确认职位弹框已经关闭。
func confirmGreeting(ctx context.Context, browser model.Browser, cfg model.Config, candidate model.Candidate) error {
	selector, err := common.RequiredSelector(cfg, "candidate.greet_submit")
	if err != nil {
		return err
	}
	modal, err := common.RequiredSelector(cfg, "candidate.greet_modal")
	if err != nil {
		return err
	}
	modal.TimeoutMS = 200
	if _, err = browser.Click(ctx, contract.ElementClickRequest{
		Selector: selector,
		Verify: &contract.ClickVerification{
			TargetHidden: &modal,
			TimeoutMS:    5000,
		},
	}); err != nil {
		var workerErr *contract.WorkerError
		if errors.As(err, &workerErr) && workerErr.Body.Code == "CLICK_VERIFICATION_FAILED" {
			// 已经松开鼠标，不再重复提交；只复查弹框和当前候选人的沟通状态。
			if verifyErr := verifyGreetingResult(ctx, browser, cfg, candidate); verifyErr == nil {
				return nil
			} else {
				return fmt.Errorf("已点击猎聘“立即开聊”，但开聊结果尚未确认，请查看当前聊天状态：%w", errors.Join(err, verifyErr))
			}
		}
		return fmt.Errorf("点击猎聘“立即开聊”失败：%w", err)
	}
	return nil
}

// verifyGreetingResult 在验证超时后只读等待最多八秒，以弹框关闭或本候选人继续沟通按钮确认结果。
func verifyGreetingResult(ctx context.Context, browser model.Browser, cfg model.Config, candidate model.Candidate) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		opened, err := common.ProbeSelectorExists(ctx, browser, cfg, "candidate.greet_modal")
		if err != nil {
			return err
		}
		if !opened {
			return nil
		}
		contacted, err := common.CandidateActionExists(ctx, browser, cfg, candidate, "candidate.continue")
		if err != nil {
			return err
		}
		if contacted {
			return nil
		}
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// closeGreetModalIfPresent 只关闭遗留的猎聘开聊弹框。
func closeGreetModalIfPresent(ctx context.Context, browser model.Browser, cfg model.Config) error {
	return common.CloseOptionalPanel(ctx, browser, cfg, "candidate.greet_modal", "candidate.greet_modal_close", "猎聘开聊弹框")
}

// closeModalWithEscape 关闭已识别的弹框并短暂等待关闭动画，避免遗留遮罩挡住后续输入。
func closeModalWithEscape(ctx context.Context, browser model.Browser, cfg model.Config, key, label string) error {
	exists, err := common.ProbeSelectorExists(ctx, browser, cfg, key)
	if err != nil || !exists {
		return err
	}
	_, err = browser.PressKey(ctx, contract.KeyboardPressRequest{Key: "Escape", DelayMS: 120})
	if err != nil {
		return fmt.Errorf("关闭%s失败：%w", label, err)
	}
	for attempt := 0; attempt < 4; attempt++ {
		opened, err := common.ProbeSelectorExists(ctx, browser, cfg, key)
		if err != nil || !opened {
			return err
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return fmt.Errorf("%s按 Escape 后仍未关闭", label)
}

// closeCandidatePanels 关闭遗留的猎聘聊天框和联系人抽屉。
func closeCandidatePanels(ctx context.Context, browser model.Browser, cfg model.Config) error {
	if err := common.CloseCandidatePanels(ctx, browser, cfg); err != nil {
		return fmt.Errorf("关闭猎聘遗留弹层失败：%w", err)
	}
	return nil
}
