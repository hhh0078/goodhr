// Package hliepin 文件作用：验证猎聘猎头端虚拟职位列表从首到尾的唯一匹配和开聊保护。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// greetingJobBrowser 模拟每行 40px、视口 120px 的职位列表，列表项序号随滚动改变。
type greetingJobBrowser struct {
	model.Browser
	titles        []string
	offset        int
	openingFrames []contract.ElementBox
	selectedName  string
	itemClickErr  error
	skipSelection bool
	stallOnce     bool
	jumpOnce      bool
	alwaysJump    bool
	wheelGain     int
	staleTop      bool
	stalled       bool
	modalOpen     bool
	listOpen      bool
	clicks        []contract.ElementClickRequest
	scrolls       []contract.ScrollRequest
}

// greetingJobTestConfig 复用开聊弹框测试并补齐职位相关的选择器。
func greetingJobTestConfig() model.Config {
	cfg := recoveryConfig()
	for _, key := range []string{"candidate.greet_job_open", "candidate.greet_job_item", "candidate.greet_job_name",
		"candidate.greet_job_list", "candidate.greet_job_content", "candidate.greet_job_empty",
		"candidate.greet_job_selected_name", "candidate.greet_job_click_title", "candidate.greet_submit"} {
		cfg.Selectors[key] = selectorForGreetingTest(key)
	}
	cfg.Selectors["candidate.greet_modal_close"] = selectorForGreetingTest("关闭开聊弹框")
	return cfg
}

// Find 返回列表、撑高内容或当前位置的行几何。
func (b *greetingJobBrowser) Find(_ context.Context, req contract.ElementFindRequest) (contract.FindResult, error) {
	box := contract.ElementBox{Width: 350, Height: 120}
	if len(b.titles) == 0 {
		return contract.FindResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
	}
	switch req.Selector.Description {
	case "candidate.greet_job_list":
		if len(b.openingFrames) > 0 {
			box, b.openingFrames = b.openingFrames[0], b.openingFrames[1:]
		}
	case "candidate.greet_job_content":
		box.Y, box.Height = float64(-b.offset), float64(max(120, len(b.titles)*40))
		if b.staleTop {
			box.Y = 0
		}
	case "candidate.greet_job_item":
		box.Y, box.Height = float64((b.offset/40+*req.Selector.Target.Index)*40-b.offset), 40
	case "candidate.greet_job_click_title":
		index := slices.Index(b.titles, req.Selector.Target.Text)
		if index < 0 || index*40+40 <= b.offset || index*40 >= b.offset+120 {
			return contract.FindResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
		}
		box.Y, box.Height = float64(index*40-b.offset+10), 20
	}
	return contract.FindResult{View: contract.ElementView{Box: box, Visible: true}}, nil
}

// FindAll 返回当前渲染的岗位行和打开的弹层。
func (b *greetingJobBrowser) FindAll(_ context.Context, req contract.ElementFindAllRequest) ([]contract.FindAllItem, error) {
	switch req.Selector.Description {
	case "开聊弹框", "candidate.greet_modal":
		if b.modalOpen {
			return []contract.FindAllItem{{}}, nil
		}
	case "candidate.greet_job_empty":
		if len(b.titles) == 0 {
			return []contract.FindAllItem{{}}, nil
		}
	case "candidate.greet_job_item":
		var items []contract.FindAllItem
		start, end := b.offset/40, min(len(b.titles), (b.offset+159)/40)
		for index := start; index < end; index++ {
			items = append(items, contract.FindAllItem{
				Index: index - start, Fields: map[string]string{"position_name": b.titles[index]},
				Text: "WEB前端工程师-四... 某公司 | 1-3年 | 6-8k | 成都",
			})
		}
		return items, nil
	}
	return nil, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
}

// Scroll 模拟真实滚轮移到下一屏，偶尔一轮原地不动。
func (b *greetingJobBrowser) Scroll(_ context.Context, req contract.ScrollRequest) (contract.ScrollResult, error) {
	b.scrolls = append(b.scrolls, req)
	if b.stallOnce && !b.stalled && req.Distance > 0 {
		b.stalled = true
		return contract.ScrollResult{}, nil
	}
	end := max(0, len(b.titles)*40-120)
	b.staleTop = false
	delta := req.Distance * max(1, b.wheelGain)
	if (b.jumpOnce || b.alwaysJump) && delta > 0 {
		delta = 160
		b.jumpOnce = false
	}
	b.offset = min(end, max(0, b.offset+delta))
	edge := (req.Distance < 0 && b.offset == 0) || (req.Distance > 0 && b.offset == end)
	return contract.ScrollResult{ProgressTargetVisible: &edge}, nil
}

// Click 记录鼠标操作，并模拟点击标题后平台选中对应职位。
func (b *greetingJobBrowser) Click(_ context.Context, req contract.ElementClickRequest) (contract.ClickResult, error) {
	b.clicks = append(b.clicks, req)
	switch req.Selector.Description {
	case "candidate.greet":
		b.modalOpen = true
	case "candidate.greet_job_open":
		b.listOpen = true
	case "关闭开聊弹框", "candidate.greet_submit":
		b.modalOpen, b.listOpen = false, false
	case "candidate.greet_job_click_title":
		if req.Selector.Target.ExactText == nil || !*req.Selector.Target.ExactText || req.WheelAnchor == nil {
			return contract.ClickResult{}, errors.New("岗位点击缺少准确标题或下拉列表作用域")
		}
		if !b.skipSelection && slices.Contains(b.titles[b.offset/40:min(len(b.titles), (b.offset+159)/40)], req.Selector.Target.Text) {
			b.selectedName = req.Selector.Target.Text
			b.listOpen = false
		}
		return contract.ClickResult{Clicked: b.itemClickErr == nil}, b.itemClickErr
	}
	return contract.ClickResult{Clicked: true}, nil
}

// Read 回显当前实际选中的标题。
func (b *greetingJobBrowser) Read(context.Context, contract.ElementReadRequest) (contract.ReadResult, error) {
	return contract.ReadResult{Value: b.selectedName}, nil
}

// returningJobBrowser 在回滚阶段按诊断坐标返回列表位置，模拟首行移出虚拟列表和延迟渲染。
type returningJobBrowser struct {
	greetingJobBrowser
	offsets      []float64
	probes       int
	hiddenProbes int
	clipped      bool
}

// Find 在真实滚轮回执之间复用同一位置，标题未渲染时返回标准未找到错误。
func (b *returningJobBrowser) Find(_ context.Context, req contract.ElementFindRequest) (contract.FindResult, error) {
	offset := b.offsets[min(len(b.scrolls), len(b.offsets)-1)]
	box := contract.ElementBox{Width: 514, Height: 176}
	switch req.Selector.Description {
	case "candidate.greet_job_content":
		box.Y, box.Height = -offset, 726
	case "candidate.greet_job_click_title":
		b.probes++
		if offset > 1 || b.probes < b.hiddenProbes {
			return contract.FindResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
		}
		if b.probes == b.hiddenProbes {
			return contract.FindResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_VISIBLE"}}
		}
		box.Y, box.Height = 5-offset, 20
		if b.clipped {
			box.Y = -15
		}
	}
	return contract.FindResult{View: contract.ElementView{Box: box, Visible: true}}, nil
}

// TestReturnToFirstGreetingJob 回放四次 Windows 选岗故障，距顶部不足四分之一屏也要继续回滚。
func TestReturnToFirstGreetingJob(t *testing.T) {
	cfg := greetingJobTestConfig()
	list, content := cfg.Selectors["candidate.greet_job_list"], cfg.Selectors["candidate.greet_job_content"]
	scroll := contract.ScrollRequest{WheelAnchor: &list, ProgressTarget: &content, StopWhenProgressVisible: true}
	for _, offsets := range [][]float64{
		{550, 185.33, 96.67, 34, 0}, {550, 202.67, 68, 33.33, 0},
		{550, 218.67, 112, 43.33, 0}, {550, 196, 96.67, 40.67, 0},
	} {
		b := &returningJobBrowser{offsets: offsets, hiddenProbes: 1}
		trace := &greetingJobDiagnostic{}
		err := returnToGreetingJob(context.Background(), b, scroll, cfg.Selectors["candidate.greet_job_click_title"], greetingJobMatch{y: 5}, trace)
		if err != nil || len(b.scrolls) != 4 || b.scrolls[3].Distance >= 0 || b.probes < 2 {
			t.Errorf("还差 %.2fpx 时必须继续向上滚并等标题显示，实际滚动 %d 次、核对 %d 次：%v", offsets[3], len(b.scrolls), b.probes, err)
		}
	}
}

// TestGreetingJobReturnRequiresVisibleTitle 标题消失、仍被裁切或滚轮卡住时，不能误报回位成功或发起点击。
func TestGreetingJobReturnRequiresVisibleTitle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		offset  float64
		clipped bool
		hidden  int
	}{
		{name: "已到顶但标题消失", hidden: 100},
		{name: "已到顶但标题被裁切", clipped: true},
		{name: "距离顶部34像素且滚轮无响应", offset: 34},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &returningJobBrowser{offsets: []float64{tc.offset}, hiddenProbes: tc.hidden, clipped: tc.clipped}
			b.titles = []string{"工艺工程师"}
			cfg := greetingJobTestConfig()
			list, content := cfg.Selectors["candidate.greet_job_list"], cfg.Selectors["candidate.greet_job_content"]
			scroll := contract.ScrollRequest{WheelAnchor: &list, ProgressTarget: &content, StopWhenProgressVisible: true}
			trace := &greetingJobDiagnostic{}
			err := returnToGreetingJob(context.Background(), b, scroll, cfg.Selectors["candidate.greet_job_click_title"], greetingJobMatch{y: 5}, trace)
			if err == nil || len(b.scrolls) > 12 || len(b.clicks) != 0 || (tc.offset == 0 && (len(b.scrolls) != 0 || b.probes != 3)) {
				t.Fatalf("应有限复查且不点击：%v，滚动 %d 次，核对 %d 次", err, len(b.scrolls), b.probes)
			}
		})
	}
}

// TestGreetingJobMatches 验证普通标题全文、两种省略号前缀、全半角及编号规则。
func TestGreetingJobMatches(t *testing.T) {
	for _, tc := range []struct {
		title, target string
		want          bool
	}{
		{"WEB前端工程师-四...", "ＷＥＢ 前端工程师-四川", true},
		{"WEB/前端工程师", "web／前端工程师", true},
		{"WEB/前端工程师", "WEB前端工程师", false},
		{"Java + Web...", "Java＋Web开发", true},
		{"Java + Web...", "Java软件开发", false},
		{"PHP 工程师(崇州...", "PHP工程师（崇州）", true},
		{"Java（崇州）软件...", "Java(崇州)软件开发", true},
		{"高级前端开发工程师【...", "高级前端开发工程师【成都】", true},
		{"高级前端开发工程师【...", "高级前端开发工程师", false},
		{"０１ 测…", "01 测试工程师", true},
		{"测...", "测试工程师", true},
		{"01 测…", "02 测试工程师", false},
		{"测试工程师", "高级测试工程师", false},
		{"测试工程师（甲）", "测试工程师（乙）", false},
		{"工程师...", "前端工程师", false},
		{"…", "测试", false},
	} {
		if got := greetingJobMatches(tc.title, normalizeGreetingJob(tc.target)); got != tc.want {
			t.Errorf("%q 匹配 %q 得到 %v，期望 %v", tc.title, tc.target, got, tc.want)
		}
	}
}

// TestSelectGreetingJobScansWholeList 验证跨屏扫描、相邻窗口重叠、预选位置回顶和唯一选中。
func TestSelectGreetingJobScansWholeList(t *testing.T) {
	b := &greetingJobBrowser{
		titles: []string{"高级前端", "后端", "WEB前端工程师-四...", "产品", "运营", "设计", "架构", "数据", "测试"},
		offset: 200, stallOnce: true, itemClickErr: errors.New("鼠标回执延迟"),
	}
	err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), "WEB前端工程师-四川")
	if err != nil || b.selectedName != "WEB前端工程师-四..." || len(b.clicks) != 2 {
		t.Fatalf("应滚完列表后选中唯一的职位：%v %+v", err, b)
	}
	if len(b.scrolls) < 4 || b.scrolls[0].Distance >= 0 || b.scrolls[len(b.scrolls)-1].Distance >= 0 {
		t.Fatalf("应先回顶，读到底后再滚回匹配项：%+v", b.scrolls)
	}
}

// TestSelectGreetingJobWaitsForDropdownLayout 复现实际页面的展开动画缩小首个列表视口，短列表应等稳定后再匹配。
func TestSelectGreetingJobWaitsForDropdownLayout(t *testing.T) {
	for _, target := range []string{"测试工程师", "测试工程"} {
		t.Run(target, func(t *testing.T) {
			b := &greetingJobBrowser{
				titles:        []string{"测试工程师", "小程序产品经理"},
				openingFrames: []contract.ElementBox{{Width: 350, Y: -1, Height: 96}},
			}
			err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), target)
			if target == "测试工程师" {
				if err != nil || b.selectedName != target {
					t.Fatalf("列表展开后应按完整名称选中岗位，实际选中 %q，错误 %v", b.selectedName, err)
				}
			} else if !errors.Is(err, model.ErrGreetingPositionUnresolved) || !strings.Contains(err.Error(), "没有匹配到岗位") || b.selectedName != "" {
				t.Fatalf("列表展开后应拒绝部分名称，实际选中 %q，错误 %v", b.selectedName, err)
			}
			if len(b.scrolls) != 0 {
				t.Fatalf("两行岗位已全部可见，实际滚动 %d 次", len(b.scrolls))
			}
		})
	}
}

// TestGreetCandidateStopsBeforeSubmitting 验证同名、未匹配、空列表和未选中时都收尾并返回能立即停止任务的错误。
func TestGreetCandidateStopsBeforeSubmitting(t *testing.T) {
	for _, tc := range []struct {
		name, want    string
		titles        []string
		skipSelection bool
	}{
		{name: "跨屏同名", want: "当前匹配到多个岗位，请在岗位前加上数字进行区分", titles: []string{"测试工程师", "产品", "运营", "设计", "前端", "数据", "测试工程师"}},
		{name: "完整与省略都命中", want: "当前匹配到多个岗位", titles: []string{"测试工程师", "测试…"}},
		{name: "多个不同长度的省略前缀", want: "当前匹配到多个岗位", titles: []string{"测试…", "测试工程…"}},
		{name: "没有匹配", want: "没有匹配到岗位“测试工程师”", titles: []string{"高级测试工程师", "前端"}},
		{name: "明确空列表", want: "没有可选岗位"},
		{name: "标题缺失", want: "有岗位标题没读到", titles: []string{"测试工程师", ""}},
		{name: "选择无回显", want: "没有回显目标岗位", titles: []string{"测试工程师"}, skipSelection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &greetingJobBrowser{titles: tc.titles, skipSelection: tc.skipSelection}
			r := NewRuntime()
			r.positionName = "测试工程师"
			err := r.GreetCandidate(context.Background(), b, greetingJobTestConfig(), model.Candidate{Index: 0}, model.GreetRequest{})
			if !errors.Is(err, model.ErrGreetingPositionUnresolved) || !strings.Contains(err.Error(), tc.want) || b.modalOpen || b.listOpen {
				t.Fatalf("应关闭弹框并立即停止：%v %+v", err, b)
			}
			for _, click := range b.clicks {
				switch click.Selector.Description {
				case "candidate.greet", "candidate.greet_job_open", "candidate.greet_job_click_title", "关闭开聊弹框":
				default:
					t.Fatalf("无法确认岗位时不应提交开聊：%+v", click)
				}
			}
		})
	}
}

// TestGreetingJobAmplifiedWheel 验证同一套选岗规则适配普通滚轮和被虚拟列表放大的滚轮，跨屏仍须确认唯一。
func TestGreetingJobAmplifiedWheel(t *testing.T) {
	for _, gain := range []int{1, 3, 10} {
		for _, index := range []int{0, 2, 3, 12, 23} {
			titles := make([]string, 24)
			for i := range titles {
				titles[i] = fmt.Sprintf("岗位%d", i+1)
			}
			b := &greetingJobBrowser{titles: titles, offset: 200, wheelGain: gain}
			err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), titles[index])
			if err != nil || b.selectedName != titles[index] || len(b.clicks) != 2 {
				t.Fatalf("倍率 %d 目标 %d 选中 %q 错误 %v", gain, index, b.selectedName, err)
			}
		}
	}
}

// TestGreetingJobStaleTop 复现切换岗位后列表坐标在顶部、实际显示的却是前一次选中位置的情况。
func TestGreetingJobStaleTop(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		b := &greetingJobBrowser{titles: strings.Fields("开发 乙 丙 丁 戊 己 庚 辛 壬 癸"), offset: 80, staleTop: true}
		if duplicate {
			b.titles[7] = "开发"
		}
		err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), "开发")
		if duplicate {
			if !errors.Is(err, model.ErrGreetingPositionUnresolved) || !strings.Contains(err.Error(), "多个岗位") || len(b.clicks) != 1 {
				t.Fatalf("首屏重名不能漏检：%v", err)
			}
		} else if err != nil || b.selectedName != "开发" || len(b.scrolls) > 15 {
			t.Errorf("未找回第一行或步长一直过小：%v，滚动 %d 次", err, len(b.scrolls))
		}
	}
}

// TestGreetingJobRescansGap 验证一次跨屏后从头复核，漏过区间内的唯一项可选，同名项则必须拦截。
func TestGreetingJobRescansGap(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		b := &greetingJobBrowser{titles: strings.Fields("甲 乙 丙 目标 戊 己 庚 辛 壬 癸"), jumpOnce: true, wheelGain: 10}
		if duplicate {
			b.titles[0] = "目标"
		}
		err := selectGreetingJob(context.Background(), b, greetingJobTestConfig(), "目标")
		if len(b.scrolls) < 3 || b.scrolls[1].Distance >= 0 || b.scrolls[2].Distance >= b.scrolls[0].Distance {
			t.Fatal("跳过整屏后没有回顶并缩小步长")
		}
		if duplicate {
			if !errors.Is(err, model.ErrGreetingPositionUnresolved) || !strings.Contains(err.Error(), "多个岗位") || len(b.clicks) != 1 {
				t.Fatalf("重扫后不能点击同名选项：%v", err)
			}
		} else if err != nil || b.selectedName != "目标" {
			t.Fatalf("漏扫区间没有补齐：%v", err)
		}
	}
}

// TestGreetingJobCapturesFailureEvidence 验证持续跳变有限重试并保留边界，点击失败后核对原显示标题与下拉列表。
func TestGreetingJobCapturesFailureEvidence(t *testing.T) {
	cfg := greetingJobTestConfig()
	jump := &greetingJobBrowser{titles: strings.Fields("甲 乙 丙 丁 戊 己 庚 辛 壬 癸"), alwaysJump: true}
	err := selectGreetingJob(context.Background(), jump, cfg, "测试工程师")
	var fault *greetingJobFailure
	if !errors.As(err, &fault) || fault.trace.Stage != "scan" || fault.trace.Moves != 5 || len(jump.clicks) != 1 {
		t.Fatalf("缺少滚动异常证据：%v", err)
	}
	motion := fault.trace.Scrolls[len(fault.trace.Scrolls)-1]
	if motion.Delta == nil || *motion.Delta != 160 || motion.RecheckedViewport == nil || motion.RecheckedViewport.Height != 120 {
		t.Fatalf("滚动异常未保留实际坐标：%+v", motion)
	}

	click := &greetingJobBrowser{
		titles: []string{"测试工程师"}, skipSelection: true,
		itemClickErr: &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND", TraceID: "fixture-click", Details: []byte(`{"poll_attempts":8}`)}},
	}
	err = selectGreetingJob(context.Background(), click, cfg, "测试工程师")
	if !errors.As(err, &fault) || fault.trace.Stage != "click_and_verify" || fault.trace.Click == nil {
		t.Fatalf("缺少点击定位证据：%v", err)
	}
	evidence := fault.trace.Click
	if evidence.ExactNameCount != 1 || evidence.Error == nil || evidence.Error.TraceID != "fixture-click" || evidence.Error.PollAttempts != 8 {
		t.Fatalf("点击失败仍应记下标题是否存在及定位追踪：%+v", evidence)
	}
}

// serveGreetingJobs 提供本机无脚本的滚动列表，使用原生标签点击选择合成岗位。
func serveGreetingJobs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>选岗验证</title>
<style>body{margin:80px;font:16px sans-serif}.ant-select-selector{display:block;width:340px;padding:12px;border:1px solid}.ant-select-selection-item,.ant-select-dropdown,input{display:none}
body:has(#open:checked) .ant-select-dropdown{display:block}
.rc-virtual-list-holder{width:350px;max-height:120px;overflow:auto;border:0}.hpublic-job-select-option{display:flex;gap:8px;align-items:center;height:40px}</style>
<div class="ant-modal"><div class="ant-form-item"><input id="jobId"><input id="open" type="checkbox"><label class="ant-select-selector" for="open">职位</label><div class="fixture-selected">`)
	titles := []string{"职位甲", "WEB前端工程师-四...", "职位乙", "职位丙", "职位丁", "职位戊", "职位己", "职位庚"}
	for i, title := range titles {
		fmt.Fprintf(w, `<style>body:has(#job-%d:checked) [data-selected="%d"]{display:block} body:has(#job-%d:checked) .rc-virtual-list-holder{visibility:hidden}</style><span class="ant-select-selection-item" data-selected="%d"><strong>%s</strong><span>合成公司</span></span>`, i, i, i, i, html.EscapeString(title))
	}
	fmt.Fprint(w, `</div></div></div><div class="ant-select-dropdown"><div class="rc-virtual-list-holder"><div>`)
	for i, title := range titles {
		fmt.Fprintf(w, `<div class="ant-select-item-option"><label class="hpublic-job-select-option"><input type="radio" name="job" id="job-%d"><strong>%s</strong><span>合成公司</span></label></div>`, i, html.EscapeString(title))
	}
	fmt.Fprint(w, `</div></div></div></html>`)
}

// TestGreetingJobIsolatedBrowser 使用正式选择器和独立 Camoufox 验证真实滚轮、选择和回显。
func TestGreetingJobIsolatedBrowser(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("GOODHR_HLIEPIN_JOB_TEST_WORKER_URL"))
	if base == "" {
		t.Skip("只在指定本机独立 Worker 时运行")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Port() == "39881" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		t.Fatal("只能连接本机独立 Worker")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	browser := client.New(base)
	status, err := browser.BrowserStatus(ctx)
	if err != nil || status.Running {
		t.Fatalf("测试 Worker 必须无现存会话：running=%t err=%v", status.Running, err)
	}
	server := httptest.NewServer(http.HandlerFunc(serveGreetingJobs))
	defer server.Close()
	headless := true
	profile, downloads := t.TempDir(), t.TempDir()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := browser.StopBrowser(ctx); err != nil {
			t.Errorf("关闭独立测试浏览器失败：%v", err)
		}
	})
	if _, err := browser.StartBrowser(ctx, contract.BrowserStartRequest{
		Headless: &headless, UserDataDir: profile, DownloadsPath: downloads,
		URL: server.URL + "/truncated", WaitUntil: "domcontentloaded",
	}); err != nil {
		t.Fatal(err)
	}
	if err := selectGreetingJob(ctx, browser, pagingConfig(t), "WEB前端工程师-四川"); err != nil {
		t.Fatalf("真实滚轮扫描和选岗失败：%v", err)
	}
	// 使用不同路径重新加载无脚本页面，避免浏览器复用刚选完的单选框状态。
	if _, err := browser.OpenPage(ctx, contract.PageOpenRequest{URL: server.URL + "/", WaitUntil: "domcontentloaded"}); err != nil {
		t.Fatal(err)
	}
	if err := selectGreetingJob(ctx, browser, pagingConfig(t), "职位甲"); err != nil {
		t.Fatalf("真实滚轮回到第一行并选岗失败：%v", err)
	}
	// 与真实 Gecko 标签管理器一起验证页号重排和关闭最后一个重复页后的重新打开。
	newTab := true
	for range 2 {
		if _, err := browser.OpenPage(ctx, contract.PageOpenRequest{URL: server.URL, NewTab: &newTab, WaitUntil: "domcontentloaded"}); err != nil {
			t.Fatal(err)
		}
	}
	// 开始时两个临时副本与原页地址完全相同。
	exactURL := server.URL + "/"
	if err := closeCurrentPageToURL(ctx, browser, exactURL); err != nil {
		t.Fatal(err)
	}
	pages, err := browser.ListPages(ctx)
	if err != nil || len(pages.Pages) != 1 || pages.Pages[0].URL != exactURL || !pages.Pages[0].Current {
		t.Fatalf("重复页关闭后应能继续使用唯一工作页：%+v %v", pages, err)
	}

}
