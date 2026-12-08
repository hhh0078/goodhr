// Package greeting 文件作用：验证候选人超时和不可继续错误会按旧版规则停止任务。
package greeting

import (
	"context"
	"errors"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ocr"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// TestCandidateTimeout 验证单个候选人处理上限为五分钟。
func TestCandidateTimeout(t *testing.T) {
	if candidateTimeout != 5*time.Minute {
		t.Fatalf("候选人处理上限应为五分钟，实际为 %s", candidateTimeout)
	}
}

// TestShouldStopImmediately 验证任务取消、浏览器关闭和 OCR 故障立即停止。
func TestShouldStopImmediately(t *testing.T) {
	cases := []error{
		context.Canceled,
		model.ErrCandidateDetailCleanupFailed,
		errors.Join(errors.New("岗位名称有多个匹配项"), model.ErrGreetingPositionUnresolved),
		&ocr.Error{Code: ocr.ErrorUnavailable, Message: "组件不可用"},
		&contract.WorkerError{Body: contract.WorkerErrorBody{Code: "BROWSER_NOT_RUNNING"}},
		&contract.WorkerError{Body: contract.WorkerErrorBody{Code: "BROWSER_WINDOW_NOT_READY"}},
		&contract.WorkerError{Body: contract.WorkerErrorBody{Code: "PAGE_CLOSED"}},
	}
	for _, err := range cases {
		if !shared.ShouldStopTaskImmediately(err) {
			t.Fatalf("错误应立即停止任务：%v", err)
		}
	}
	if shared.ShouldStopTaskImmediately(errors.New("单个候选人选择器没找到")) {
		t.Fatal("普通候选人错误应继续使用连续错误策略")
	}
}
