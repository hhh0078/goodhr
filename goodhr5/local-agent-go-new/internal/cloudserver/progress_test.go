// Package cloudserver 本文件验证云端初始化、扫描和等待的中文状态，不丢失内部故障阶段。
package cloudserver

import (
	"encoding/json"
	"goodhr5/local-agent-go-new/internal/replybridge"
	"strings"
	"testing"
	"time"
)

// TestBrowserFailureKeepsSafeRootReason 验证设备实际错误可供工作台展开，同时复用凭据脱敏，禁止回写发送或采集数据。
func TestBrowserFailureKeepsSafeRootReason(t *testing.T) {
	run, fixture, _, _, _, _ := serverGoalFixture(t)
	logger := &runLogger{run: run}
	logger.Step("task", "auto_reply", "process_conversation", "failed", time.Now(), &replybridge.RemoteError{Code: "ACTION_FAILED", Message: "BOSS当前会话的候选人编号还没核实 token=PRIVATE_TOKEN"})
	found := false
	for key, row := range fixture.data {
		if !strings.HasPrefix(key, "runtime_events|") {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal(row.Payload, &event); err != nil {
			t.Fatal(err)
		}
		if text, ok := event["error_detail"].(string); ok && strings.Contains(text, "候选人编号还没核实") {
			found = true
		}
		if strings.Contains(string(row.Payload), "PRIVATE_TOKEN") {
			t.Fatal("设备错误泄露凭据")
		}
	}
	if !found {
		t.Fatal("设备实际错误原因仍被笼统文案覆盖")
	}
}

// TestInboxFailureAdvice 验证新旧设备的提示均可直接照做，详细检查只进展开记录，其他平台不使用 BOSS 文案。
func TestInboxFailureAdvice(t *testing.T) {
	const step = "initialize_auto_reply_page"
	const old = "请先切回 BOSS 直聘的「推荐牛人」页，再查看右侧消息列表。"
	const detail = "没找到 BOSS 直聘的消息悬浮按钮。\n第 1 次检查 · 消息列表未找到\n原地等待 3 秒后复查。\n第 2 次检查 · 消息悬浮按钮未找到"
	run, fixture, _, _, _, _ := serverGoalFixture(t)
	run.platform = "boss"
	logger := &runLogger{run: run}
	err := &replybridge.RemoteError{Code: "ACTION_FAILED", Message: detail}
	logger.Step("task", "auto_reply", step, "failed", time.Now(), err)
	want := safeStepFailure("boss", step, err)
	if !strings.Contains(want, "消息悬浮按钮") || strings.Contains(want, "第 1 次") || strings.Contains(want, "推荐牛人") || strings.Contains(want, "准备消息页") {
		t.Fatal("摘要没说清问题或包含详细日志", want)
	}
	if safeStepFailure("boss", step, &replybridge.RemoteError{Code: "ACTION_FAILED", Message: old}) != want || safeStepFailure("liepin", step, err) != safeRunFailure(step) || safeStepFailure("boss", "process_conversation", err) != safeRunFailure("process_conversation") {
		t.Fatal("旧设备或其他平台阶段的提示有误")
	}
	if got := safeStepFailure("boss", step, &replybridge.RemoteError{Code: "ACTION_FAILED", Message: "检查消息时 BOSS 直聘页面变了。PRIVATE"}); !strings.Contains(got, "页面变了") || strings.Contains(got, "PRIVATE") {
		t.Fatal("页面变动提示没有安全区分", got)
	}
	for key, row := range fixture.data {
		if strings.HasPrefix(key, "runtime_events|") {
			var event map[string]any
			if err := json.Unmarshal(row.Payload, &event); err != nil {
				t.Fatal(err)
			}
			if event["description"] != want || event["error_detail"] != detail {
				t.Fatal("摘要与两次详细检查没有分别保留", event)
			}
			return
		}
	}
	t.Fatal("没有收到消息入口错误记录")
}

// TestRuntimeProgressKeepsInternalFailureStage 验证实时中文进度能替换初始化字样，失败时仍保留准确的内部排障阶段。
func TestRuntimeProgressKeepsInternalFailureStage(t *testing.T) {
	r := &activeRun{status: "running", currentStep: "initialize_auto_reply_page"}
	l := &runLogger{run: r}
	if r.state()["current_step"] != "正在检查能否看到候选人的消息" {
		t.Fatal("初始化仍显示英文内部步骤")
	}
	for _, message := range []string{"正在检查候选人消息", "暂时没有新消息，我继续盯着"} {
		l.Progress("task", message)
		if r.state()["current_step"] != message || r.currentStep != "initialize_auto_reply_page" {
			t.Fatal("进度没更新或覆盖了内部故障阶段", r.state())
		}
	}
	r.status = "failed"
	if r.state()["current_step"] != "initialize_auto_reply_page" {
		t.Fatal("等待文案覆盖了真正的失败阶段")
	}
}
