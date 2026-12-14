// 本文件在隔离页面与模型响应下验证 BOSS 的本机识别、图片兜底、关键词判定和取消路径。
package greeting

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ai"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/integration/ocr"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/storage"
)

type fixtureOCR struct {
	content string
	err     error
}

// Ready 模拟已安装的本地识别器。
func (o fixtureOCR) Ready() error { return nil }

// Recognize 根据当前分段返回合成正文或预设的失败，第二段模拟空白。
func (o fixtureOCR) Recognize(_ context.Context, path string) (ocr.Result, error) {
	if strings.HasSuffix(path, "blank.png") {
		return ocr.Result{}, nil
	}
	return ocr.Result{Text: o.content}, o.err
}

// TestBossKeywordOCR 验证 OCR 成功不传图片、关键词不评分、识别失败仅转录一次且不使用残缺文本。
func TestBossKeywordOCR(t *testing.T) {
	local := fixtureOCR{content: "半导体工艺工程师 熟悉光刻和刻蚀 SPC"}
	for _, tc := range []struct {
		name                                       string
		reader                                     detailOCR
		aiMode, secondBlank, emptyVision, excluded bool
		calls, greets                              int32
	}{
		{name: "本地关键词零模型调用", reader: local, greets: 1},
		{name: "排除词优先", reader: local, excluded: true},
		{name: "本地识别后只用文字评分", reader: local, aiMode: true, calls: 1},
		{name: "无组件走原图片评分", aiMode: true, calls: 1},
		{name: "OCR启动错误", reader: fixtureOCR{err: errors.New("fixture")}, calls: 1, greets: 1},
		{name: "后半段空白要整份回退", reader: local, secondBlank: true, calls: 1, excluded: true},
		{name: "两次都没有正文", reader: fixtureOCR{content: " -- 2!! "}, emptyVision: true, calls: 1},
		{name: "未命中不调用图片AI", reader: fixtureOCR{content: "只做仓库管理"}},
		{name: "Mac真实Vision", greets: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "image.png")
			if err := os.WriteFile(path, []byte("synthetic-image"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.name == "Mac真实Vision" {
				if os.Getenv("GOODHR_TEST_VISION") == "" {
					t.Skip("手动指定隔离的 Vision 组件与合成简历")
				}
				native := ocr.New(os.Getenv("GOODHR_TEST_VISION"))
				defer native.Close()
				tc.reader = native
				path = os.Getenv("GOODHR_TEST_IMAGE")
			}
			captures, calls := atomic.Int32{}, atomic.Int32{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/v1/element/screenshot-long" {
					captures.Add(1)
					parts := []contract.ScreenshotPart{{Path: path, Filename: "image.png"}}
					if tc.secondBlank {
						blank := filepath.Join(dir, "blank.png")
						if err := os.WriteFile(blank, []byte("blank"), 0600); err != nil {
							t.Error(err)
						}
						parts = append(parts, contract.ScreenshotPart{Path: blank, Filename: "second.png"})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{"parts": parts, "complete": true}})
					return
				}
				calls.Add(1)
				body, _ := io.ReadAll(r.Body)
				if strings.Contains(string(body), "image_url") != (tc.name != "本地识别后只用文字评分") {
					t.Error("图片上传路径错误")
				}
				if tc.name == "本地识别后只用文字评分" && !strings.Contains(string(body), "半导体工艺工程师") {
					t.Error("缺少 OCR 正文")
				}
				content := `{"text":"半导体光刻、刻蚀 SPC 也做过销售"}`
				if tc.emptyVision {
					content = `{"text":""}`
				}
				if tc.aiMode {
					content = `{"score":0,"reason":"合成测试"}`
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
			}))
			defer server.Close()
			store, err := storage.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			position := cloud.PositionSnapshot{ID: "fake", PlatformID: "boss", Keywords: []string{"半导体", "光刻", "刻蚀", "spc"}, IsAndMode: true, CommonConfig: cloud.PositionCommonConfig{ModeDefault: "keyword", DetailMode: "ai"}, AI: cloud.AIConfig{BaseURL: server.URL, APIKey: "fixture", Model: "fixture"}}
			position.KeywordConfig.RulesVersion = "v1"
			if tc.excluded {
				position.ExcludeKeywords = []string{"工艺工程师"}
				if tc.secondBlank {
					position.ExcludeKeywords = []string{"销售"}
				}
			}
			if tc.aiMode {
				position.CommonConfig.ModeDefault = "ai"
				position.RequiresAI = true
				position.Keywords = []string{"旧规则不参与评分"}
			}
			prepared := shared.PreparedTask{Position: position, Platform: model.Config{ID: "boss", Selectors: map[string]contract.SelectorSpec{"candidate.detail": {}}}}
			runtime := &imageDetailRuntime{}
			logger := &screeningTestLogger{}
			f := Flow{Browser: client.New(server.URL), Logger: logger, AI: ai.New(), OCR: tc.reader, Store: store, ScreenshotsDir: dir}
			err = f.processCandidate(context.Background(), prepared, runtime, model.Candidate{Summary: "半导体光刻刻蚀SPC"}, &shared.Stats{})
			if (err != nil) != tc.emptyVision || captures.Load() != 1 || calls.Load() != tc.calls || int32(runtime.greetings) != tc.greets || runtime.closes != 1 {
				t.Fatalf("错误=%v 截图=%d AI=%d 模拟发送=%d 关闭=%d，结果=%+v", err, captures.Load(), calls.Load(), runtime.greetings, runtime.closes, logger.snapshots())
			}
		})
	}
}
