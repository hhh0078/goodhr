// 本文件为所有平台的主动打招呼统一核对额度，避免切换岗位、重启或重试时重复使用。
package greeting

import (
	"context"
	"errors"
	"fmt"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var errQuotaCheck = errors.New("今天的打招呼额度暂时没核对清楚，已暂停，请稍后重试")

// reserveGreeting 按筛选编号预占一次名额，未拿到明确许可时不执行平台动作。
func (f *Flow) reserveGreeting(ctx context.Context, p shared.PreparedTask, id string, stats *shared.Stats) error {
	q, err := f.Cloud.GreetingQuota(ctx, p.Request.Token, p.Position.ID, id, "reserve")
	if err != nil {
		return fmt.Errorf("%w：%v", errQuotaCheck, err)
	}
	if !q.Allowed {
		if q.Message == "" {
			return errQuotaCheck
		}
		stats.GreetingLimitMessage = q.Message
	}
	return nil
}

// settleGreeting 在任务停止时也完成回执；发送结果未确认时保留占用，不自动重发。
func (f *Flow) settleGreeting(ctx context.Context, p shared.PreparedTask, id string, greetErr error, stats *shared.Stats) error {
	if errors.Is(greetErr, model.ErrGreetingUnconfirmed) {
		return nil
	}
	action := "sent"
	if greetErr != nil {
		action = "cancel"
	}
	for retry := 0; retry < 2; retry++ {
		reportCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		q, err := f.Cloud.GreetingQuota(reportCtx, p.Request.Token, p.Position.ID, id, action)
		cancel()
		if err == nil {
			if action == "sent" && !q.Unlimited && q.Remaining == 0 {
				stats.GreetingLimitMessage = q.Message
			}
			return nil
		}
	}
	return errQuotaCheck
}
