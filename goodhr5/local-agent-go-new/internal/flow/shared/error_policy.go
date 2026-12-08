// Package shared 文件作用：统一判断岗位级致命错误，并记录连续同类操作错误。
package shared

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/integration/ai"
	"goodhr5/local-agent-go-new/internal/integration/ocr"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

const consecutiveOperationErrorLimit = 3

var operationErrorNumberPattern = regexp.MustCompile(`\d+`)

// ConsecutiveErrorPolicy 记录当前连续出现的同类操作错误。
type ConsecutiveErrorPolicy struct {
	fingerprint string
	count       int
	scopes      map[string]int // 自动回复按稳定对象分别计错，检查窗口和恢复会话交替失败也能及时停止。
}

// RecordFor 按固定操作对象累计失败，其他候选人成功或另一类错误不能冲掉该对象的重试上限。
func (p *ConsecutiveErrorPolicy) RecordFor(scope string, err error) error {
	if err == nil {
		p.ResetFor(scope)
		return nil
	}
	if ShouldStopTaskImmediately(err) {
		return err
	}
	if p.scopes == nil {
		p.scopes = make(map[string]int)
	}
	p.scopes[scope]++
	if p.scopes[scope] >= consecutiveOperationErrorLimit || len(p.scopes) > 100 {
		return fmt.Errorf("同一操作对象连续 3 次处理失败，已停止反复尝试：%w", err)
	}
	return nil
}

// ResetFor 只在当前对象已真正处理成功后清除它的失败次数。
func (p *ConsecutiveErrorPolicy) ResetFor(scope string) {
	if p != nil {
		delete(p.scopes, scope)
	}
}

// Record 记录一次操作错误；致命错误立即返回，同类错误连续三次时返回停止原因。
// err 为已经包含操作环节的错误，返回 nil 表示允许跳过当前处理对象继续运行。
func (p *ConsecutiveErrorPolicy) Record(err error) error {
	if err == nil {
		p.Reset()
		return nil
	}
	if ShouldStopTaskImmediately(err) {
		return err
	}
	fingerprint := normalizeOperationError(err)
	if fingerprint == p.fingerprint {
		p.count++
	} else {
		p.fingerprint = fingerprint
		p.count = 1
	}
	if p.count >= consecutiveOperationErrorLimit {
		return fmt.Errorf("同一操作连续 3 次出现相同错误：%w", err)
	}
	return nil
}

// Reset 在一次候选人或会话处理成功后清空连续错误次数。
func (p *ConsecutiveErrorPolicy) Reset() {
	if p == nil {
		return
	}
	p.fingerprint = ""
	p.count = 0
	p.scopes = nil
}

// HasErrors 返回本轮是否仍有连续操作错误，避免空闲提示覆盖尚未恢复的故障。
func (p *ConsecutiveErrorPolicy) HasErrors() bool {
	return p != nil && (p.count > 0 || len(p.scopes) > 0)
}

// ShouldStopTaskImmediately 判断错误是否属于继续运行也不会恢复的岗位级故障。
func ShouldStopTaskImmediately(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, model.ErrGreetingUnconfirmed) || errors.Is(err, model.ErrGreetingPositionUnresolved) ||
		errors.Is(err, model.ErrCandidateDetailCleanupFailed) || ai.IsPositionStoppingError(err) || ocr.IsUnavailable(err) {
		return true
	}
	return contract.IsSessionUnavailable(err)
}

// normalizeOperationError 优先使用 Worker 稳定错误字段生成指纹，避免候选人姓名变化打断连续计数。
func normalizeOperationError(err error) string {
	if err == nil {
		return ""
	}
	var workerErr *contract.WorkerError
	if errors.As(err, &workerErr) && workerErr != nil {
		code := strings.ToLower(strings.TrimSpace(workerErr.Body.Code))
		action := strings.ToLower(strings.TrimSpace(workerErr.Body.Action))
		step := strings.ToLower(strings.TrimSpace(workerErr.Body.Step))
		if code != "" || action != "" || step != "" {
			return strings.Join([]string{"worker", code, action, step}, "|")
		}
	}
	text := operationErrorNumberPattern.ReplaceAllString(strings.ToLower(err.Error()), "#")
	return strings.Join(strings.Fields(text), " ")
}
