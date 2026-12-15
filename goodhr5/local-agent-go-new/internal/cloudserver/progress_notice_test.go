// 本文件验证岗位进度只下发已持久化的安全摘要，避免旧客户端重复显示或跨岗位混写。
package cloudserver

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
)

// TestReplyProgressNotices 验证按事件真实岗位记录、拒绝额外内容、老设备兼容和按序补领。
func TestReplyProgressNotices(t *testing.T) {
	r, _, _, _, _, _ := serverGoalFixture(t)
	logger := &runLogger{run: r}
	logger.BindAutoReplyConversation("thread", "second")
	logger.Step("task", "auto_reply", "online_profile", "success", time.Now().Add(-time.Second), nil)
	logger.ReportAnalysis("task", shared.AnalysisStatus{Stage: "tool", Phase: "loading", Reason: "AI 工具完成：查看简历，结果 PRIVATE-RESULT"})
	logger.ReportAnalysis("task", shared.AnalysisStatus{Stage: "tool", Phase: "loading", Reason: "AI 工具完成：PRIVATE-TOOL，结果 PRIVATE-RESULT"})
	logger.ReportAnalysis("task", shared.AnalysisStatus{Stage: "sent", Phase: "result", Reason: "PRIVATE-REPLY"})
	var cursor int64
	if _, sent := r.nextPayload(nil, true, &cursor)["progress"]; sent {
		t.Fatal("不应给旧设备发送进度")
	}
	pending := r.nextPayload(nil, false, &cursor, &cursor)["progress"]
	batch, ok := pending.([]cloud.AutoReplyProgressNotice)
	if !ok || len(batch) != 3 || batch[0].DurationMS < 1000 || batch[1].Step != "tool:查看简历" || batch[2].Step != "sent" {
		t.Fatalf("进度数量或阶段错误 %#v", pending)
	}
	raw, _ := json.Marshal(pending)
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("进度中出现私人信息")
	}
	for i, n := range batch {
		if n.Sequence != int64(i+1) || n.PositionID != "second" {
			t.Fatal("错误顺序或岗位")
		}
	}
	cursor = batch[2].Sequence
	if _, sent := r.nextPayload(nil, true, &cursor, &cursor)["progress"]; sent {
		t.Fatal("已确认的摘要被重复下发")
	}
}

// TestReviewProgressAfterCommit 验证模型建议和落库结果分开处理，追问与工具失败有独立摘要。
func TestReviewProgressAfterCommit(t *testing.T) {
	r, _, _, _, _, _ := serverGoalFixture(t)
	logger := &runLogger{run: r}
	logger.BindAutoReplyConversation("thread", "second")
	duration := int64(127)
	for _, action := range [][2]string{{"resume_ai", "loading"}, {"resume_ai", "result"}, {"review_proposal", "loading"}, {"tool", "error"}, {"resume_review_deferred", "result"}, {"resume_review", "result"}, {"goal_followup", "result"}} {
		logger.ReportAnalysis("task", shared.AnalysisStatus{Stage: action[0], Phase: action[1], DurationMS: &duration, Reason: "PRIVATE"})
	}
	want := []string{"resume_ai_started", "resume_ai", "tool_failed", "resume_review_deferred", "resume_review", "goal_followup"}
	if len(r.progressNotices) != len(want) {
		t.Fatalf("补审事件不完整或提前报告完成 %#v", r.progressNotices)
	}
	for i, step := range want {
		n := r.progressNotices[i]
		if n.Step != step || n.DurationMS != duration || strings.Contains(cloud.ProgressLabel(step), "PRIVATE") {
			t.Fatalf("补审事件或耗时不符 %#v", n)
		}
	}
}
