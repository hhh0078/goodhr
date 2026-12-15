// 文件作用：回放猎聘猎头端慢速展开职位列表、候选人贴边及滚动失败时的安全保护。
package hliepin

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// slowLayoutBrowser 只延迟展开时的五次位置读取，模拟需要复核两轮的慢窗口。
type slowLayoutBrowser struct {
	greetingJobBrowser
	reads int
}

// Find 按虚拟时钟等待浏览器回执，超出调用方时限直接失败。
func (b *slowLayoutBrowser) Find(ctx context.Context, req contract.ElementFindRequest) (contract.FindResult, error) {
	if len(b.openingFrames) == 0 && b.reads < 5 {
		b.reads++
		select {
		case <-time.After(400 * time.Millisecond):
		case <-ctx.Done():
			return contract.FindResult{}, ctx.Err()
		}
	}
	return b.greetingJobBrowser.Find(ctx, req)
}

// TestGreetingJobSlowLayout 验证展开期超过两秒仍可正确选岗，提前取消则禁止点职位。
func TestGreetingJobSlowLayout(t *testing.T) {
	for _, limit := range []time.Duration{10 * time.Second, 1800 * time.Millisecond} {
		t.Run(limit.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := &slowLayoutBrowser{greetingJobBrowser: greetingJobBrowser{
					titles:        []string{"电气工程师", "电气工程师/高低压配电方向"},
					openingFrames: []contract.ElementBox{{Width: 350, Height: 96}},
				}}
				ctx, cancel := context.WithTimeout(context.Background(), limit)
				defer cancel()
				start := time.Now()
				err := selectGreetingJob(ctx, b, greetingJobTestConfig(), b.titles[1])
				if limit < 2*time.Second {
					if !errors.Is(err, context.DeadlineExceeded) || len(b.clicks) != 1 || b.selectedName != "" {
						t.Fatalf("到达上层时限必须在点击职位前停止：%v", err)
					}
					return
				}
				if err != nil || b.selectedName != b.titles[1] || len(b.clicks) != 2 || time.Since(start) >= 3*time.Second {
					t.Fatalf("慢窗口稳定后应立即准确选择一次，耗时=%v，选中=%q，错误=%v", time.Since(start), b.selectedName, err)
				}
			})
		})
	}
}

// TestGreetingJobNeverSettles 验证持续晃动的列表达到总时限后停止，不能向不确定的职位提交。
func TestGreetingJobNeverSettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &greetingJobBrowser{titles: []string{"电气工程师"}}
		for i := range 80 {
			b.openingFrames = append(b.openingFrames, contract.ElementBox{Width: 350, Height: float64(96 + i%2)})
		}
		start := time.Now()
		err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), b.titles[0])
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 8*time.Second || len(b.clicks) != 1 || len(b.scrolls) != 0 {
			t.Fatalf("列表持续变化时应在八秒停止，耗时=%v，错误=%v", time.Since(start), err)
		}
	})
}

// stalledCandidateBrowser 记录真实配置构造的定位条件，模拟贴边、换人和滚轮持续受阻。
type stalledCandidateBrowser struct {
	promotionBrowser
	calls                 []contract.ScrollRequest
	first, retry, changed error
	row, entry, table     contract.ElementView
}

// Scroll 第一轮返回原始故障，后续只允许重新定位，不能尝试点击。
func (b *stalledCandidateBrowser) Scroll(_ context.Context, req contract.ScrollRequest) (contract.ScrollResult, error) {
	b.calls = append(b.calls, req)
	if len(b.calls) == 1 {
		return contract.ScrollResult{}, b.first
	}
	return contract.ScrollResult{After: &b.entry}, b.retry
}

// Find 复核滚动时的列表裁剪范围与原行位置，换人后模拟原编号不再匹配。
func (b *stalledCandidateBrowser) Find(_ context.Context, req contract.ElementFindRequest) (contract.FindResult, error) {
	if req.Selector.Description == "猎聘猎头端候选人列表" {
		return contract.FindResult{View: b.table}, nil
	}
	if b.changed != nil {
		return contract.FindResult{}, b.changed
	}
	return contract.FindResult{View: b.row}, nil
}

// TestCandidateScrollRecovery 仅在滚轮无进展时恢复一次，原行、裁剪或详情入口不安全均停止。
func TestCandidateScrollRecovery(t *testing.T) {
	cfg := pagingConfig(t)
	candidate := model.Candidate{Index: 4, Fields: map[string]string{"platform_candidate_id": "mock-id"}}
	noProgress := &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "SCROLL_NO_PROGRESS", Step: "wheel", Message: "滚动无进展"}}
	missing := &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
	timeout := &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "WORKER_UNRESPONSIVE", Step: "queue"}}
	entry, err := common.CandidateActionSelector(cfg, "candidate.open_target", candidate)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name                  string
		first, retry, changed error
		clipped, unsafeEntry  bool
		calls                 int
		want                  error
	}{
		{name: "正常定位不补滚", calls: 1},
		{name: "原行失效不补滚", first: missing, calls: 1, want: missing},
		{name: "超时不再请求", first: timeout, calls: 1, want: timeout},
		{name: "贴边完整且入口安全", first: noProgress, calls: 2},
		{name: "换人拒绝继续", first: noProgress, changed: missing, calls: 2, want: missing},
		{name: "持续受阻只恢复一次", first: noProgress, retry: noProgress, calls: 2, want: noProgress},
		{name: "表格裁剪仍拒绝", first: noProgress, clipped: true, calls: 2, want: noProgress},
		{name: "详情入口贴边仍拒绝", first: noProgress, unsafeEntry: true, calls: 2, want: noProgress},
	} {
		t.Run(tt.name, func(t *testing.T) {
			view := contract.ElementView{Visible: true, Viewport: contract.ViewportSize{Width: 1000, Height: 720}, Box: contract.ElementBox{X: 24, Y: 20, Width: 800, Height: 190}}
			b := &stalledCandidateBrowser{first: tt.first, retry: tt.retry, changed: tt.changed, row: view, table: view, entry: view}
			b.entry.Box = contract.ElementBox{X: 80, Y: 75, Width: 150, Height: 30}
			if tt.clipped {
				b.table.Box.Y = 35
			}
			if tt.unsafeEntry {
				b.entry.Box.Y = 25
			}
			err := NewRuntime().ScrollToCandidate(context.Background(), b, cfg, candidate)
			if !errors.Is(err, tt.want) || len(b.calls) != tt.calls {
				t.Fatalf("滚动次数=%d，错误=%v", len(b.calls), err)
			}
			if len(b.calls) == 2 {
				req := b.calls[1]
				if !reflect.DeepEqual(req.Target, &entry) || req.ViewportMargin != 48 || req.RequireFull == nil || !*req.RequireFull || req.WheelAnchor != nil {
					t.Fatal("仅可在原行编号下定位详情入口，保留安全边距并更换滚轮落点")
				}
				if err != nil {
					var evidence interface {
						CandidateListDiagnostic() model.CandidateListDiagnostic
					}
					if !errors.As(err, &evidence) || strings.Contains(strings.Join(evidence.CandidateListDiagnostic().Timeline, " "), "mock-id") {
						t.Fatal("故障应保留匿名定位过程")
					}
				}
			}
		})
	}
}
