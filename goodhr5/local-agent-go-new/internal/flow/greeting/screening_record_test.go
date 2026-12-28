// Package greeting 文件作用：验证实际两轮采集、未消费并发预筛、零分、关键词、错误及提前评分耗时，不操作招聘网站。
package greeting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ai"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/storage"
)

// screeningFlowFixture 创建真实SQLite与已验证身份，明确关闭结构化简历输出也必须保存筛选记录。
func screeningFlowFixture(t *testing.T, url string) (*Flow, shared.PreparedTask) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "screening.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	disabled := false
	prepared := shared.PreparedTask{Request: shared.StartRequest{TaskID: "screening-task", Token: "memory-only-token", EnableGreet: &disabled}, Session: cloud.UserSession{UserID: "owner", Email: "owner@example.test", LoggedIn: true}, Position: cloud.PositionSnapshot{ID: "position", PlatformID: "boss", RequiresAI: true, MatchLimit: 1, CommonConfig: cloud.PositionCommonConfig{ModeDefault: "ai", DetailMode: "dom", OutputStructuredResume: false}, AI: cloud.AIConfig{BaseURL: url, APIKey: "fixture", Model: "fixture"}}}
	return &Flow{Store: store, AI: ai.New()}, prepared
}

// screeningJSONReply 输出合法合成模型结果，保留长原因供截断回归。
func screeningJSONReply(w http.ResponseWriter, score float64, reason string) {
	content, _ := json.Marshal(map[string]any{"score": score, "reason": reason})
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
}

// screeningSSEChunk 发送一个真实流式分片，便于将评分可用与完整响应结束分开控制。
func screeningSSEChunk(w http.ResponseWriter, content string) {
	chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": content}}}})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
	w.(http.Flusher).Flush()
}

// TestScreeningUnconsumedPreviewsPersist 验证五个已实际执行但无人消费的并发预筛全部留存，并明确未执行二轮原因。
func TestScreeningUnconsumedPreviewsPersist(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		screeningJSONReply(w, 90, "卡片满足要求，等待详情")
	}))
	defer server.Close()
	flow, prepared := screeningFlowFixture(t, server.URL)
	candidates := []model.Candidate{}
	for i := 0; i < 5; i++ {
		candidates = append(candidates, model.Candidate{Index: i, Fingerprint: fmt.Sprint("card-", i), Name: fmt.Sprint("人选", i)})
	}
	_, done := flow.candidatePreviewsWithDone(context.Background(), prepared, candidates)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("并发预筛没有及时保存")
	}
	flow.finalizeScreeningTask(context.Background(), prepared, shared.Stats{Succeeded: 1}, nil)
	items, err := flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	if err != nil || len(items) != 5 || calls.Load() != 5 {
		t.Fatalf("未消费预筛丢失: records=%d calls=%d err=%v", len(items), calls.Load(), err)
	}
	ids := map[string]bool{}
	for _, item := range items {
		snapshot := item.Snapshot
		if ids[snapshot.AttemptID] {
			t.Fatal("不同人选复用了尝试编号")
		}
		ids[snapshot.AttemptID] = true
		if !snapshot.Completed || snapshot.First.Status != "passed" || snapshot.First.Score == nil || *snapshot.First.Score != 90 || snapshot.First.DurationMS == nil || snapshot.Second.Status != "not_executed" || snapshot.Second.DurationMS != nil || !strings.Contains(snapshot.Second.Reason, "上限") {
			t.Fatalf("并发结果或结束原因错误: %+v", snapshot)
		}
	}
}

// TestScreeningPreviewFailureAndZero 验证第一轮错误不再漏档，真实零分和完整原因都不会被缺省值吞掉。
func TestScreeningPreviewFailureAndZero(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			reason := strings.Repeat("完整不匹配原因", 30)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failure {
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"invalid-json"}}]}`))
					return
				}
				screeningJSONReply(w, 0, reason)
			}))
			defer server.Close()
			flow, prepared := screeningFlowFixture(t, server.URL)
			results, done := flow.candidatePreviewsWithDone(context.Background(), prepared, []model.Candidate{{Fingerprint: "card", Name: "人选"}})
			item := <-results
			<-done
			record, err := flow.Store.ScreeningRecord(context.Background(), item.AttemptID)
			if err != nil {
				t.Fatal(err)
			}
			if !record.Snapshot.Completed || record.Snapshot.Second.StartedAt != nil {
				t.Fatal("第一轮未通过仍伪造了二轮")
			}
			first := record.Snapshot.First
			if failure {
				if item.Err == nil || first.Status != "failed" || first.Score != nil || first.Threshold != nil || first.Accepted != nil {
					t.Fatalf("错误伪造成评分: %+v", first)
				}
			} else if first.Status != "rejected" || first.Score == nil || *first.Score != 0 || first.Reason != reason || first.Accepted == nil || *first.Accepted {
				t.Fatalf("零分或完整原因丢失: %+v", first)
			}
		})
	}
}

// TestScreeningSecondRoundReusesAttemptAndEarlyTime 验证第二轮复用首轮编号，零分真实保留且耗时不等待完整结构化尾部。
func TestScreeningSecondRoundReusesAttemptAndEarlyTime(t *testing.T) {
	gate := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(gate) })
	var requests atomic.Int32
	fullEnded := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			screeningJSONReply(w, 90, "基础信息通过")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		screeningSSEChunk(w, `{"analysis":{"score":0,"reason":"详情明确不符合，保留真实零分"},"resume":`)
		<-gate
		screeningSSEChunk(w, `null}`)
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		close(fullEnded)
	}))
	defer server.Close()
	defer release.Do(func() { close(gate) })
	flow, prepared := screeningFlowFixture(t, server.URL)
	candidate := model.Candidate{Fingerprint: "card", Name: "测试人选"}
	results, done := flow.candidatePreviewsWithDone(context.Background(), prepared, []model.Candidate{candidate})
	preview := <-results
	<-done
	if preview.Err != nil || preview.AttemptID == "" {
		t.Fatal(preview.Err)
	}
	finished := make(chan error, 1)
	go func() {
		finished <- flow.processCandidateAttempt(context.Background(), prepared, &greetingSettingRuntime{}, preview, &shared.Stats{})
	}()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第二轮等待了完整尾部响应")
	}
	record, err := flow.Store.ScreeningRecord(context.Background(), preview.AttemptID)
	if err != nil || record.Snapshot.First.Status != "passed" || record.Snapshot.Second.Status != "rejected" || record.Snapshot.Second.Score == nil || *record.Snapshot.Second.Score != 0 || record.Snapshot.Second.DurationMS == nil || !record.Snapshot.Completed {
		t.Fatalf("两轮记录未正确关联: %+v err=%v", record, err)
	}
	items, _ := flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	if len(items) != 1 {
		t.Fatal("第二轮创建了另一份尝试")
	}
	select {
	case <-fullEnded:
		t.Fatal("测试尾部未真正阻塞")
	default:
	}
	release.Do(func() { close(gate) })
	<-fullEnded
}

// TestScreeningKeywordAndUnexecutedDetail 验证关键词没有伪造AI分数，详情错误不能伪造已调用第二轮。
func TestScreeningKeywordAndUnexecutedDetail(t *testing.T) {
	flow, prepared := screeningFlowFixture(t, "")
	prepared.Position.RequiresAI = false
	prepared.Position.CommonConfig.ModeDefault = "keyword"
	prepared.Position.Keywords = []string{"不存在的关键词"}
	if err := flow.processCandidate(context.Background(), prepared, &greetingSettingRuntime{}, model.Candidate{Fingerprint: "keyword", Name: "关键词人选"}, &shared.Stats{}); err != nil {
		t.Fatal(err)
	}
	items, err := flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	if err != nil || len(items) != 1 {
		t.Fatal(err)
	}
	first := items[0].Snapshot.First
	if first.Kind != "keyword" || first.Status != "rejected" || first.Score != nil || first.Threshold != nil || first.DurationMS == nil || items[0].Snapshot.Second.StartedAt != nil {
		t.Fatal("关键词结果混入AI评分或假时间")
	}
	prepared.Position.RequiresAI = true
	prepared.Position.CommonConfig.ModeDefault = "ai"
	prepared.Position.Keywords = nil
	if err = flow.processCandidate(context.Background(), prepared, &greetingSettingRuntime{readErr: errors.New("合成详情无法读取")}, model.Candidate{Fingerprint: "detail", Name: "详情人选"}, &shared.Stats{}); err == nil {
		t.Fatal("预期详情失败")
	}
	items, _ = flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	for _, item := range items {
		if item.Snapshot.CandidateKey == "detail" && (item.Snapshot.Second.Status != "not_executed" || item.Snapshot.Second.StartedAt != nil || !strings.Contains(item.Snapshot.Second.Reason, "详情")) {
			t.Fatal("详情读取失败被记作已执行AI二轮")
		}
	}
}

// screeningBatchRuntime 提供固定候选人批次，用于真正经过招呼上限分支而不操作浏览器。
type screeningBatchRuntime struct {
	greetingSettingRuntime
	candidates []model.Candidate
}

// FindCandidates 返回合成卡片，后续详情、关闭和招呼复用既有内存平台桩。
func (r *screeningBatchRuntime) FindCandidates(context.Context, model.Browser, model.Config, model.CandidateListOptions) ([]model.Candidate, error) {
	return r.candidates, nil
}

// cardGreetingRuntime 仅记录列表打招呼的候选人，详情相关调用由原有计数器核对。
type cardGreetingRuntime struct {
	screeningBatchRuntime
	greeted []string
}

// GreetCandidate 记录实际触发招呼的卡片，测试不操作招聘网站。
func (r *cardGreetingRuntime) GreetCandidate(_ context.Context, _ model.Browser, _ model.Config, c model.Candidate, _ model.GreetRequest) error {
	r.greeted = append(r.greeted, c.Name)
	return nil
}

// TestCardScoreOnly 通过真实预筛队列和模拟平台验证临界分、跳过、回执和旧岗位兼容性。
func TestCardScoreOnly(t *testing.T) {
	for _, tc := range []struct {
		name, options, want   string
		checkOnly, blocked    bool
		calls, details, quota int
	}{
		{name: "首轮低于等于高于", options: `{"detail_score_threshold":82,"greet_score_threshold":0,"greet_from_card":true,"favorite_score_threshold":1}`, want: "等于,高于", calls: 3, quota: 4},
		{name: "只检查", options: `{"detail_score_threshold":82,"greet_score_threshold":0,"greet_from_card":true}`, checkOnly: true, calls: 3},
		{name: "名额不足", options: `{"detail_score_threshold":82,"greet_score_threshold":0,"greet_from_card":true}`, blocked: true, calls: 2, quota: 1},
		{name: "未主动开启的历史零值", options: `{"detail_score_threshold":82,"greet_score_threshold":0}`, want: "等于,高于", calls: 5, details: 2, quota: 4},
		{name: "已改回非零", options: `{"detail_score_threshold":82,"greet_score_threshold":83,"greet_from_card":true}`, want: "高于", calls: 5, details: 2, quota: 2},
		{name: "旧岗位", options: `{"detail_score_threshold":82}`, want: "等于,高于", calls: 5, details: 2, quota: 4},
		{name: "空值", options: `{"detail_score_threshold":82,"greet_score_threshold":null}`, want: "等于,高于", calls: 5, details: 2, quota: 4},
		{name: "正常双轮", options: `{"detail_score_threshold":82,"greet_score_threshold":83}`, want: "高于", calls: 5, details: 2, quota: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, quota atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/auth/me":
					_, _ = w.Write([]byte(`{"user":{"id":"owner"}}`))
				case r.URL.Path == "/api/positions/greeting-quota":
					quota.Add(1)
					_, _ = fmt.Fprintf(w, `{"ok":true,"allowed":%t,"message":"达到上限","remaining":10}`, !tc.blocked)
				case strings.Contains(r.URL.Path, "chat/completions"):
					calls.Add(1)
					body, _ := io.ReadAll(r.Body)
					score := 82.0
					if strings.Contains(string(body), "低于") {
						score = 81
					}
					if strings.Contains(string(body), "高于") {
						score = 83
					}
					screeningJSONReply(w, score, "本地合成评分")
				default:
					_, _ = w.Write([]byte(`{"ok":true}`))
				}
			}))
			defer server.Close()
			flow, p := screeningFlowFixture(t, server.URL)
			flow.Cloud = cloud.New(server.URL)
			if err := json.Unmarshal([]byte(tc.options), &p.Position.AIOptions); err != nil {
				t.Fatal(err)
			}
			p.Position.MaxBatches, p.Position.MatchLimit = 1, 3
			p.Platform.Behavior.NeedsDetail = true
			if tc.details == 0 {
				p.Platform.ID = "boss"
				p.Position.CommonConfig.OutputStructuredResume = true
			}
			if !tc.checkOnly {
				p.Request.EnableGreet = nil
			}
			r := &cardGreetingRuntime{}
			names := []string{"低于", "等于", "高于"}
			if tc.blocked {
				// 名额耗尽会取消后续并发预筛，只核对停止前已消费的卡片。
				names = names[:2]
			}
			for i, name := range names {
				r.candidates = append(r.candidates, model.Candidate{Index: i, Name: name, Fingerprint: fmt.Sprint("card-", i)})
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var stats shared.Stats
			err := flow.processBatches(ctx, p, r, nil, &stats)
			flow.finalizeScreeningTask(ctx, p, stats, err)
			if err != nil || stats.Failed != 0 || stats.Succeeded != len(r.greeted) || strings.Join(r.greeted, ",") != tc.want || int(calls.Load()) != tc.calls || int(quota.Load()) != tc.quota || r.opens != tc.details || r.domReads != tc.details || r.closes != tc.details {
				t.Fatalf("err=%v stats=%+v 招呼=%v AI=%d 名额=%d 详情打开/读取/关闭=%d/%d/%d", err, stats, r.greeted, calls.Load(), quota.Load(), r.opens, r.domReads, r.closes)
			}
			items, err := flow.Store.PendingScreeningRecords(ctx, "owner", 10)
			if err != nil || len(items) != len(names) {
				t.Fatalf("记录数=%d 错误=%v", len(items), err)
			}
			for _, row := range items {
				s := row.Snapshot
				if !s.Completed || s.First.Threshold == nil || *s.First.Threshold != 82 || (tc.details == 0 && (s.Second.Status != "not_executed" || s.Second.Score != nil || s.Second.StartedAt != nil)) {
					t.Fatalf("首轮阈值或第二轮状态错误：%+v", s)
				}
			}
		})
	}
}

// TestCardScoreOnlyRequiresPreview 验证明确的零分、缺失首轮结果、关键词模式不会误发。
func TestCardScoreOnlyRequiresPreview(t *testing.T) {
	flow, p := screeningFlowFixture(t, "")
	if err := json.Unmarshal([]byte(`{"detail_score_threshold":0,"greet_score_threshold":0,"greet_from_card":true}`), &p.Position.AIOptions); err != nil {
		t.Fatal(err)
	}
	if !usesCardScoreOnly(p) || p.Position.AIOptions.PreviewThreshold() != 60 {
		t.Fatal("仅主动开启单轮时跳过详情，首轮 0 分仍使用原来的 60 分")
	}
	for _, raw := range []string{`{"detail_score_threshold":0,"greet_score_threshold":0}`, `{"greet_from_card":true}`, `{"greet_from_card":true,"greet_score_threshold":null}`} {
		var old cloud.PositionAIOptions
		if err := json.Unmarshal([]byte(raw), &old); err != nil || old.CardOnly() || old.PreviewThreshold() != 60 || old.GreetThresholdOr(70) != 70 {
			t.Fatalf("旧岗位或不完整的单轮配置应保留原有双轮默认值：%s", raw)
		}
	}
	p.Request.EnableGreet = nil
	r := &cardGreetingRuntime{}
	var stats shared.Stats
	if err := flow.processCandidate(context.Background(), p, r, model.Candidate{Fingerprint: "missing"}, &stats); err != nil || stats.Skipped != 1 || len(r.greeted) != 0 || r.opens != 0 {
		t.Fatalf("没有首轮结果应安全跳过，err=%v stats=%+v", err, stats)
	}
	p.Position.CommonConfig.ModeDefault = "keyword"
	if usesCardScoreOnly(p) || !needsCandidateDetail(p) {
		t.Fatal("关键词模式必须继续读取简历")
	}
}

// TestScreeningGreetingLimitKeepsInFlightResults 验证真正达到招呼上限时，预先并发调用的五份第一轮仍全部保存。
func TestScreeningGreetingLimitKeepsInFlightResults(t *testing.T) {
	ready := make(chan struct{})
	var readyOnce sync.Once
	defer readyOnce.Do(func() { close(ready) })
	var aiCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/positions/greeting-quota" {
			_, _ = w.Write([]byte(`{"ok":true,"allowed":true,"remaining":12}`))
			return
		}
		if r.URL.Path == "/api/auth/me" {
			_, _ = w.Write([]byte(`{"user":{"id":"owner"}}`))
			return
		}
		if strings.Contains(r.URL.Path, "chat/completions") {
			count := aiCalls.Add(1)
			if count == 5 {
				readyOnce.Do(func() { close(ready) })
			}
			if count <= 5 {
				<-ready
			}
			screeningJSONReply(w, 99, "本轮条件通过")
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	defer readyOnce.Do(func() { close(ready) })
	flow, prepared := screeningFlowFixture(t, server.URL)
	flow.Cloud = cloud.New(server.URL)
	prepared.Request.EnableGreet = nil
	runtime := &screeningBatchRuntime{}
	for i := 0; i < 5; i++ {
		runtime.candidates = append(runtime.candidates, model.Candidate{Index: i, Fingerprint: fmt.Sprint("batch-", i), Name: fmt.Sprint("人选", i)})
	}
	stats := shared.Stats{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := flow.processBatches(ctx, prepared, runtime, nil, &stats)
	flow.finalizeScreeningTask(ctx, prepared, stats, err)
	if err != nil || stats.Succeeded != 1 || aiCalls.Load() != 6 {
		t.Fatalf("招呼上限路径错误: err=%v stats=%+v calls=%d", err, stats, aiCalls.Load())
	}
	items, err := flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	if err != nil || len(items) != 5 {
		t.Fatal("上限返回丢失已调用预筛")
	}
	secondCount := 0
	for _, item := range items {
		if !item.Snapshot.Completed || item.Snapshot.First.Status != "passed" {
			t.Fatal("第一轮结果没有持久保存")
		}
		if item.Snapshot.Second.Status == "passed" {
			secondCount++
		} else if item.Snapshot.Second.Status != "not_executed" || !strings.Contains(item.Snapshot.Second.Reason, "上限") {
			t.Fatal("未进入第二轮的原因错误")
		}
	}
	if secondCount != 1 {
		t.Fatal("二轮记录没有复用对应的首轮尝试")
	}
}

// TestScreeningCancelledPreviewKeepsActualStart 验证已发出请求后取消，仍持久保存本轮取消和真实起止，不伪造分数。
func TestScreeningCancelledPreviewKeepsActualStart(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-release }))
	defer server.Close()
	defer once.Do(func() { close(release) })
	flow, prepared := screeningFlowFixture(t, server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	_, done := flow.candidatePreviewsWithDone(ctx, prepared, []model.Candidate{{Fingerprint: "cancelled", Name: "取消人选"}})
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("取消后没有保存第一轮状态")
	}
	items, err := flow.Store.PendingScreeningRecords(context.Background(), "owner", 30)
	if err != nil || len(items) != 1 {
		t.Fatal("取消记录没有落盘")
	}
	round := items[0].Snapshot.First
	if round.Status != "cancelled" || round.StartedAt == nil || round.FinishedAt == nil || round.DurationMS == nil || round.Score != nil || round.Accepted != nil || !items[0].Snapshot.Completed {
		t.Fatalf("取消状态错误: %+v", round)
	}
	once.Do(func() { close(release) })
}

// TestGreetingQuotaStopsBeforeClick 验证无名额和断网时不会误点，最后一个名额的回执丢失时仅重试回执。
func TestGreetingQuotaStopsBeforeClick(t *testing.T) {
	for _, mode := range []string{"full", "offline", "last"} {
		t.Run(mode, func(t *testing.T) {
			var reports, requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/positions/greeting-quota" {
					requests.Add(1)
					var c struct {
						Action  string `json:"action"`
						Attempt string `json:"attempt_id"`
					}
					if json.NewDecoder(r.Body).Decode(&c) != nil || len(c.Attempt) != 36 {
						t.Error("筛选编号不正确")
					}
					if mode == "offline" || (c.Action == "sent" && reports.Add(1) == 1) {
						http.Error(w, "offline", 503)
						return
					}
					fmt.Fprintf(w, `{"ok":true,"allowed":%t,"remaining":0,"message":"明天零点恢复"}`, mode == "last")
					return
				}
				if strings.Contains(r.URL.Path, "chat/completions") {
					screeningJSONReply(w, 99, "条件通过")
					return
				}
				_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"owner"}}`))
			}))
			defer server.Close()
			flow, p := screeningFlowFixture(t, server.URL)
			flow.Cloud = cloud.New(server.URL)
			p.Request.EnableGreet = nil
			rt := &screeningBatchRuntime{}
			stats := shared.Stats{}
			err := flow.processCandidate(context.Background(), p, rt, model.Candidate{Fingerprint: "quota-candidate", Name: "合成候选人"}, &stats)
			if (err != nil) != (mode == "offline") || requests.Load() == 0 || (mode == "last" && (stats.Succeeded != 1 || reports.Load() != 2)) || (mode != "last" && stats.Succeeded != 0) || (mode != "offline" && stats.GreetingLimitMessage == "") {
				t.Fatalf("额度执行结果不符：%v %+v 请求%d 回执%d", err, stats, requests.Load(), reports.Load())
			}
		})
	}
}
