// 本文件验证真实设备岗位日志仅保留固定的自动回复步骤、时间与所属岗位。
package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/storage"
)

// TestCloudProgressScopedToPosition 用本地测试库检查跨岗位隔离、未知事件丢弃与实际耗时。
func TestCloudProgressScopedToPosition(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(filepath.Join(t.TempDir(), "qa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{store: db}
	for _, step := range []string{"online_profile", "tool:查看简历", "tool:PRIVATE", "sent", "resume_ai", "resume_review_deferred"} {
		if err = s.saveCloudProgress(ctx, "task", cloud.AutoReplyProgressNotice{PositionID: "job", Step: step, At: time.Now(), DurationMS: 3210}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.ListPositionLogs(ctx, "job", 100)
	if err != nil || len(got) != 5 || got[0].DurationMS != 3210 || got[0].Flow != "auto_reply" || got[2].Step != "sent" || got[3].Step != "resume_ai" || got[4].Status != "warning" {
		t.Fatalf("岗位日志不正确 %v %#v", err, got)
	}
	other, err := db.ListPositionLogs(ctx, "another", 100)
	if err != nil || len(other) != 0 {
		t.Fatal("日志写入其他岗位")
	}
}
