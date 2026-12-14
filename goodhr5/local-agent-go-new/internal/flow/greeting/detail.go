// Package greeting 文件作用：处理候选人详情分段截图、OCR 和多模态图片读取。
package greeting

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/ocr"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

// detailOCR 复用本地常驻 OCR 进程，支持按截图设置超时。
type detailOCR interface {
	Ready() error
	Recognize(context.Context, string) (ocr.Result, error)
}

// readableDetail 检查清洗后是否仍有可用的中英文正文，避免标点、页码或空片段被当作成功。
func readableDetail(text string) bool {
	letters := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
		}
		if letters >= 4 {
			return true
		}
	}
	return false
}

// recognizeParts 严格逐段读取，任一段失败即放弃所有局部结果，不能拿半份简历判断排除词。
func (f *Flow) recognizeParts(ctx context.Context, parts []contract.ScreenshotPart, clean func(string) string) (string, string) {
	if f.OCR == nil || f.OCR.Ready() != nil {
		return "", "本地 OCR 组件不可用"
	}
	var texts []string
	for index, part := range parts {
		partCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		result, err := f.OCR.Recognize(partCtx, part.Path)
		timedOut := errors.Is(err, context.DeadlineExceeded) || partCtx.Err() != nil
		cancel()
		text := strings.TrimSpace(clean(result.Text))
		switch {
		case timedOut:
			return "", fmt.Sprintf("本地 OCR 第 %d 段超时", index+1)
		case err != nil && !ocr.IsNoText(err):
			return "", fmt.Sprintf("本地 OCR 第 %d 段识别出错", index+1)
		case err != nil || !readableDetail(text):
			return "", fmt.Sprintf("本地 OCR 第 %d 段没读到有效文字", index+1)
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n"), ""
}

// readBossDetail 只截取当前候选人一次，优先识别原始分段，回退时复用同批画面。
func (f *Flow) readBossDetail(ctx context.Context, prepared shared.PreparedTask, candidate model.Candidate, clean func(string) string) (string, [][]byte, error) {
	prepared.Position.RequiresOCR = true
	parts, err := f.captureDetailScreenshots(ctx, prepared, candidate)
	if err != nil {
		return "", nil, err
	}
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	started := time.Now()
	text, reason := f.recognizeParts(ctx, parts, clean)
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	if text != "" {
		shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), fmt.Sprintf("本地 OCR 已读完 %d 段，共 %d 字，用时 %d 毫秒", len(parts), len([]rune(text)), time.Since(started).Milliseconds()), "success", nil)
		return text, nil, nil
	}
	shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), reason+"，改用 AI 图片识别", "running", nil)
	if prepared.Platform.Behavior.StitchDetailScreenshots && len(parts) > 1 {
		path := filepath.Join(f.currentTaskScreenshotsDir(), f.nextCandidateScreenshotFilename()+".stitched.png")
		if stitched, err := stitchScreenshotParts(parts, path); err == nil {
			parts = []contract.ScreenshotPart{stitched}
		}
	}
	images, err := readDetailImages(parts)
	return "", images, err
}

// transcribeKeywordDetail 仅在关键词模式的 OCR 失败后读取图片文字，按当前会话取配置，不调用评分。
func (f *Flow) transcribeKeywordDetail(ctx context.Context, prepared shared.PreparedTask, candidate model.Candidate, images [][]byte, clean func(string) string) (string, error) {
	cfg := prepared.Position.AI
	if f.AI == nil {
		return "", fmt.Errorf("图片识别还没准备好，本次先跳过")
	}
	if cfg.BaseURL == "" && f.Cloud != nil {
		var err error
		cfg, err = f.Cloud.EffectiveAI(ctx, prepared.Request.Token)
		if err != nil {
			return "", fmt.Errorf("读取图片识别配置失败：%w", err)
		}
	}
	ctx = shared.WithAIBilling(ctx, f.Logger, prepared.Request.TaskID, prepared.Position.ID, candidateDisplayName(candidate), "AI 简历图片转录")
	text, err := f.AI.ReadDetailTextVision(ctx, cfg, images)
	if err != nil {
		return "", fmt.Errorf("读取 AI 详情关键词文字失败：%w", err)
	}
	text = strings.TrimSpace(clean(text))
	if !readableDetail(text) {
		return "", fmt.Errorf("AI 图片识别也没读到有效正文，本次不打招呼")
	}
	shared.ReportCandidateActivity(f.Logger, prepared.Request.TaskID, candidateDisplayName(candidate), fmt.Sprintf("AI 图片识别已读到 %d 字，开始核对关键词", len([]rune(text))), "success", nil)
	return text, nil
}

// readDetailImages 读取已确认完整的截图供本次图片识别使用，任何空文件都不能静默忽略。
func readDetailImages(parts []contract.ScreenshotPart) ([][]byte, error) {
	images := make([][]byte, 0, len(parts))
	for _, part := range parts {
		content, readErr := os.ReadFile(part.Path)
		if readErr != nil {
			return nil, fmt.Errorf("读取候选人详情截图失败：%w", readErr)
		}
		if len(content) == 0 {
			return nil, fmt.Errorf("候选人详情截图分段为空")
		}
		images = append(images, content)
	}
	if len(images) == 0 {
		return nil, fmt.Errorf("候选人详情截图为空")
	}
	return images, nil
}

// captureDetailScreenshots 使用真实鼠标滚轮生成详情分段截图。
func (f *Flow) captureDetailScreenshots(ctx context.Context, prepared shared.PreparedTask, candidate model.Candidate) ([]contract.ScreenshotPart, error) {
	filename := f.nextCandidateScreenshotFilename()
	directory := f.currentTaskScreenshotsDir()
	target, ok := prepared.Platform.Selectors["candidate.detail_screenshot"]
	if !ok {
		target, ok = prepared.Platform.Selectors["candidate.detail"]
	}
	if ok {
		var anchor *contract.SelectorSpec
		if configuredAnchor, exists := prepared.Platform.Selectors["candidate.detail_scroll"]; exists {
			anchor = &configuredAnchor
		}
		began := time.Now()
		maxParts := prepared.Platform.Behavior.DetailScreenshotMaxParts
		if maxParts <= 0 {
			maxParts = 20
		}
		result, err := f.Browser.LongScreenshot(ctx, contract.LongScreenshotRequest{
			Target: target, WheelAnchor: anchor, Directory: directory,
			Filename: filename, Distance: 520, MaxParts: maxParts, WaitMS: 300,
			ViewportOnly: prepared.Platform.Behavior.DetailScreenshotViewportOnly,
		})
		if err != nil {
			return nil, failurediag.Wrap(err, failurediag.Detail{Source: "截图", Operation: "候选人详情长截图", Phase: "获取分段画面", Reason: "未取得完整的长截图", ElapsedMS: time.Since(began).Milliseconds()})
		}
		if !result.Complete {
			return nil, fmt.Errorf("详情长截图还没确认到底，本次不采用不完整画面")
		}
		if len(result.Parts) == 0 {
			return nil, fmt.Errorf("候选人详情长截图没有生成分段")
		}
		shared.ReportProgress(f.Logger, prepared.Request.TaskID, fmt.Sprintf("详情截图已完成：%d 段，已确认滚动到底", len(result.Parts)))
		// OCR 按原始分段识别，避免长图缩放丢字和模型处理大图时内存突增。
		if prepared.Platform.Behavior.StitchDetailScreenshots && !prepared.Position.RequiresOCR {
			outputPath := filepath.Join(
				directory,
				strings.TrimSuffix(filename, filepath.Ext(filename))+".stitched.png",
			)
			part, stitchErr := stitchScreenshotParts(result.Parts, outputPath)
			if stitchErr != nil {
				return nil, failurediag.Wrap(fmt.Errorf("拼接候选人详情长图失败：%w", stitchErr), failurediag.Detail{Source: "截图", Operation: "候选人详情长截图", Phase: "拼接分段画面", Reason: "未能拼成完整图片"})
			}
			return []contract.ScreenshotPart{part}, nil
		}
		return result.Parts, nil
	}
	began := time.Now()
	screenshot, err := f.Browser.Screenshot(ctx, contract.ScreenshotRequest{
		Directory: directory, Filename: filename,
	})
	if err != nil {
		return nil, failurediag.Wrap(err, failurediag.Detail{Source: "截图", Operation: "候选人详情截图", Phase: "获取当前画面", Reason: "未取得当前画面", ElapsedMS: time.Since(began).Milliseconds()})
	}
	return []contract.ScreenshotPart{{
		Path: screenshot.Path, Filename: screenshot.Filename, Size: screenshot.Size,
		Index: 0, ScrollPosition: 0,
	}}, nil
}

// prepareScreenshotWorkspace 清空上一任务截图并创建只保留当前任务的固定目录。
func (f *Flow) prepareScreenshotWorkspace() error {
	root, err := filepath.Abs(f.ScreenshotsDir)
	if err != nil {
		return fmt.Errorf("读取截图目录失败：%w", err)
	}
	current := filepath.Join(root, "current-task")
	relative, err := filepath.Rel(root, current)
	if err != nil || relative != "current-task" {
		return fmt.Errorf("当前任务截图目录不安全，已经停止清理")
	}
	if err = os.RemoveAll(current); err != nil {
		return fmt.Errorf("清理上一任务截图失败：%w", err)
	}
	if err = os.MkdirAll(current, 0o755); err != nil {
		return fmt.Errorf("创建当前任务截图目录失败：%w", err)
	}
	f.screenshotMu.Lock()
	f.screenshotSeq = 0
	f.screenshotMu.Unlock()
	return nil
}

// currentTaskScreenshotsDir 返回只保留当前任务图片的固定目录。
func (f *Flow) currentTaskScreenshotsDir() string {
	return filepath.Join(f.ScreenshotsDir, "current-task")
}

// nextCandidateScreenshotFilename 返回当前任务内按处理顺序递增的候选人截图文件名。
func (f *Flow) nextCandidateScreenshotFilename() string {
	f.screenshotMu.Lock()
	defer f.screenshotMu.Unlock()
	f.screenshotSeq++
	return fmt.Sprintf("candidate-%03d.png", f.screenshotSeq)
}
