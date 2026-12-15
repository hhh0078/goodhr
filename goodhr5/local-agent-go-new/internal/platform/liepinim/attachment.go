// Package liepinim 复用两种猎聘沟通端的原生附件下载回执与预览收尾，各平台自行提供身份复核。
package liepinim

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
	"goodhr5/local-agent-go-new/internal/system/failurediag"
)

type liepinDownloadBrowser interface {
	WatchDownload(page, file string, ignoredQuery ...string) (<-chan contract.DownloadReceipt, func(), error)
}

// CollectAttachment 打开附件预览，读取 iframe 正文并通过下载监听取得本地文件。
func CollectAttachment(ctx context.Context, browser model.Browser, cfg model.Config, verify func(context.Context) error) (text string, paths []string, returnErr error) {
	if verify == nil {
		return "", nil, errors.New("附件缺少候选人核验步骤")
	}
	if err := verify(ctx); err != nil {
		return "", nil, err
	}
	downloader, ok := browser.(liepinDownloadBrowser)
	if !ok {
		return "", nil, fmt.Errorf("%s简历下载监听没有准备好", cfg.Name)
	}
	pagesBefore, err := browser.ListPages(ctx)
	if err != nil {
		return "", nil, err
	}
	returnURL, err := common.UniqueCurrentPageURLFromList(pagesBefore)
	if err != nil {
		return "", nil, err
	}
	var receiptRecord contract.DownloadRecord
	previewAt := time.Now()
	if err := OpenAttachmentPreview(ctx, browser, cfg); err != nil {
		return "", nil, failurediag.AttachmentFailure(err, "打开附件预览", previewAt, 0, 0, "")
	}
	defer func() {
		if ctx.Err() != nil && !errors.Is(returnErr, ctx.Err()) {
			returnErr = errors.Join(returnErr, ctx.Err())
		}
		cleanupCtx := context.WithoutCancel(ctx)
		// 下载可能打开 PDF 并改变 Worker 当前页；必须先回原页核对身份，不能在 PDF 上误判预览已关闭。
		if restoreErr := restoreLiepinAttachmentPage(cleanupCtx, browser, cfg, verify, returnURL, pagesBefore, receiptRecord); restoreErr != nil {
			returnErr = errors.Join(returnErr, restoreErr)
			return
		}
		if closeErr := common.ClosePanelEscapeFirst(cleanupCtx, browser, cfg, "message.attachment_preview", "message.attachment_preview_close", returnURL, verify); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("关闭%s附件预览失败：%w", cfg.Name, closeErr))
		}
	}()
	attachmentText := ""
	if body, selectorErr := common.RequiredSelector(cfg, "message.attachment_body"); selectorErr == nil {
		body.TimeoutMS = 250 // 预览正文是辅助信息；文件正文由本机解析。
		if read, readErr := browser.Read(ctx, contract.ElementReadRequest{Selector: body, Property: "text"}); readErr == nil {
			attachmentText = strings.TrimSpace(read.Value)
		}
	}
	download, err := common.RequiredSelector(cfg, "message.attachment_download")
	if err != nil {
		return "", nil, err
	}
	prepareAt := time.Now()
	link, err := browser.Read(ctx, contract.ElementReadRequest{Selector: download, Attribute: "href"})
	if err != nil {
		return "", nil, failurediag.AttachmentFailure(fmt.Errorf("读取附件下载链接失败：%w", err), "准备下载监听", prepareAt, 0, 0, "")
	}
	file, ignored, err := AttachmentDownloadSource(ctx, browser, cfg, returnURL, link.Value)
	if err != nil {
		return "", nil, failurediag.AttachmentFailure(err, "准备下载监听", prepareAt, 0, 0, "")
	}
	receipt, stop, err := downloader.WatchDownload(returnURL, file, ignored...)
	if err != nil {
		return "", nil, failurediag.AttachmentFailure(err, "准备下载监听", prepareAt, 0, 0, "")
	}
	defer stop()
	clickAt := time.Now()
	if _, err = browser.Click(ctx, contract.ElementClickRequest{Selector: download, WatchDownloadViewer: true}); err != nil {
		return "", nil, failurediag.AttachmentFailure(fmt.Errorf("下载%s附件简历失败：%w", cfg.Name, err), "触发附件下载", clickAt, 0, 0, "")
	}
	// 没有起下载才报短超时；原生下载已经开始时等它完成，避免大文件被重复点击。
	downloadAt := time.Now()
	startTimer := time.NewTimer(12 * time.Second)
	defer startTimer.Stop()
	startDeadline := startTimer.C
	receiptDeadline := errors.New("附件下载回执等待时限已到")
	waitCtx, cancel := context.WithTimeoutCause(ctx, 90*time.Second, receiptDeadline)
	defer cancel()
	for {
		select {
		case <-startDeadline:
			return "", nil, failurediag.AttachmentFailure(fmt.Errorf("还没看到这份附件开始下载"), "等待下载开始", downloadAt, 12*time.Second, 0, "尚未观察到下载开始")
		case <-waitCtx.Done():
			reason := ""
			if errors.Is(context.Cause(waitCtx), receiptDeadline) {
				reason = "下载回执等待时限已到"
			} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				reason = "上层请求时限已到"
			}
			return "", nil, failurediag.AttachmentFailure(fmt.Errorf("还没收到这份附件的下载回执：%w", waitCtx.Err()), "等待下载回执", downloadAt, 90*time.Second, 0, reason)
		case result, ok := <-receipt:
			if !ok {
				return "", nil, failurediag.AttachmentFailure(fmt.Errorf("附件下载监听已结束"), "等待下载回执", downloadAt, 90*time.Second, 0, "")
			}
			if result.Err != nil {
				return "", nil, failurediag.AttachmentFailure(result.Err, "等待下载回执", downloadAt, 90*time.Second, 0, "")
			}
			if result.Record.Status == "pending" {
				startDeadline = nil
				continue
			}
			info, err := os.Stat(result.Record.FilePath)
			if result.Record.Status != "saved" || err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				return "", nil, failurediag.AttachmentFailure(fmt.Errorf("下载记录已收到，但本地附件还不可用"), "核对下载文件", downloadAt, 0, 0, "")
			}
			receiptRecord = result.Record
			return attachmentText, []string{result.Record.FilePath}, nil
		}
	}
}

// AttachmentDownloadSource 优先使用下载链接；按钮没有链接时，用已核实预览内展示的文件 URL 认领原生下载。
func AttachmentDownloadSource(ctx context.Context, browser model.Browser, cfg model.Config, pageURL, href string) (string, []string, error) {
	page, err := url.Parse(pageURL)
	if err != nil {
		return "", nil, fmt.Errorf("附件原页面地址无效")
	}
	if value := strings.TrimSpace(href); value != "" && !strings.HasPrefix(value, "#") {
		if target, parseErr := page.Parse(value); parseErr == nil && (target.Scheme == "http" || target.Scheme == "https") && target.Host != "" && target.Path != "" && target.String() != pageURL {
			return target.String(), nil, nil
		}
	}
	body, err := common.RequiredSelector(cfg, "message.attachment_body")
	if err != nil || len(body.Frames) == 0 {
		return "", nil, fmt.Errorf("未找到可核实的附件预览文件")
	}
	last := len(body.Frames) - 1
	frame := contract.SelectorSpec{Frames: body.Frames[:last], Target: body.Frames[last], State: "visible", TimeoutMS: 1200, Description: cfg.Name + "附件预览文档"}
	src, err := browser.Read(ctx, contract.ElementReadRequest{Selector: frame, Attribute: "src"})
	if err != nil {
		return "", nil, fmt.Errorf("读取预览文件地址失败：%w", err)
	}
	viewer, err := url.Parse(src.Value)
	if err != nil || viewer.Scheme != "https" || viewer.Host == "" {
		return "", nil, fmt.Errorf("附件预览没有提供可核实的文件地址")
	}
	files := viewer.Query()["file"]
	if len(files) != 1 {
		return "", nil, fmt.Errorf("附件预览没有展示唯一的文件")
	}
	file, err := url.Parse(files[0])
	if err != nil || file.Scheme != "https" || file.Host == "" || file.User != nil || file.Path == "" || file.Path == "/" ||
		file.Query().Get("download") != "0" || file.Query().Get("dlFileName") == "" || file.Query().Get("signParams") == "" {
		return "", nil, fmt.Errorf("附件预览没有提供可验证的文件标识")
	}
	// 签名和预览/下载标记随点击改变；文件路径、文件名、其余参数及招聘标签页保持精确核对。
	return file.String(), []string{"tk", "download"}, nil
}

// restoreLiepinAttachmentPage 用实时标签列表恢复唯一原页，核对返回地址与候选人编号后才允许关闭预览。
func restoreLiepinAttachmentPage(ctx context.Context, browser model.Browser, cfg model.Config, verify func(context.Context) error, returnURL string, before contract.PageListResult, record contract.DownloadRecord) error {
	pages, err := browser.ListPages(ctx)
	if err != nil {
		return fmt.Errorf("下载后读取招聘标签页失败：%w", err)
	}
	var target contract.PageInfo
	matches := 0
	for _, page := range pages.Pages {
		if strings.TrimSpace(page.URL) == returnURL {
			target = page
			matches++
		}
	}
	if matches != 1 || target.PageID == "" {
		return fmt.Errorf("下载后无法唯一找到原招聘标签页，暂不关闭任何页面或预览")
	}
	restore, err := newLiepinDownloadViewer(before, pages, record)
	isSavedPDF := record.Status == "saved" && record.ID != "" && strings.EqualFold(filepath.Ext(record.FilePath), ".pdf")
	log.Printf("event=attachment_viewer_restore pages_before=%d pages_after=%d has_receipt=%t saved_pdf=%t matched_first_list=%t", len(before.Pages), len(pages.Pages), record.ID != "", isSavedPDF, restore != nil)
	if err != nil {
		return err
	}
	if isSavedPDF {
		if restore == nil {
			restore = &contract.DownloadViewerRestore{DownloadID: record.ID}
		}
		restore.AwaitViewer = true
	}
	if restore != nil {
		restore.OriginalURL = returnURL
		target, err = browser.UsePage(ctx, contract.PageUseRequest{PageID: target.PageID, DismissDownload: restore})
		if err != nil {
			return fmt.Errorf("收起本次下载的文件页失败：%w", err)
		}
		if (!target.DownloadViewerClosed && !target.DownloadViewerPreserved && !target.DownloadViewerAbsent) || target.URL != returnURL || !target.Current {
			return fmt.Errorf("未确认原招聘页已恢复，暂不关闭预览")
		}
	} else if !target.Current {
		return fmt.Errorf("当前标签与本次下载文件无法对应，暂不切换或关闭页面")
	}
	if err = verify(ctx); err != nil {
		return fmt.Errorf("下载后原聊天身份核对失败：%w", err)
	}
	return nil
}

// OpenAttachmentPreview 点击附件入口并验证弹框，第一次没打开时最多重试两次。
func OpenAttachmentPreview(ctx context.Context, browser model.Browser, cfg model.Config) error {
	entry, err := common.RequiredSelector(cfg, "message.resume_attachment_entry")
	if err != nil {
		return err
	}
	preview, err := common.RequiredSelector(cfg, "message.attachment_preview")
	if err != nil {
		return err
	}
	historyScroll, err := common.RequiredSelector(cfg, "message.history_scroll")
	if err != nil {
		return err
	}
	// 附件可能位于数十条旧消息之前；先用真实滚轮抵达已识别的卡片，避免点击内部的小步滚动反复耗尽。
	// Worker 会按目标位置决定方向、进入可操作区域即停止，停滞和取消仍直接返回错误。
	// 入口只有一行文字，必须完整露出聊天滚动区，避免半行被顶部栏裁剪后误点。
	requireFull := true
	if _, err = browser.Scroll(ctx, contract.ScrollRequest{
		Target: &entry, WheelAnchor: &historyScroll, Distance: 1600,
		MaxAttempts: 40, WaitMS: 150, RequireFull: &requireFull,
	}); err != nil {
		return fmt.Errorf("定位%s附件简历失败：%w", cfg.Name, err)
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		_, lastErr = browser.Click(ctx, contract.ElementClickRequest{
			Selector: entry, WheelAnchor: &historyScroll, ViewportMargin: 0,
			Diagnostic: true, DiagnosticAttempt: attempt,
			Verify: &contract.ClickVerification{TargetVisible: &preview, TimeoutMS: 2500},
		})
		if lastErr == nil {
			return nil
		}
		opened, probeErr := common.ProbeSelectorExists(ctx, browser, cfg, "message.attachment_preview")
		if probeErr != nil {
			return probeErr
		}
		if opened {
			return nil
		}
		if attempt < 3 {
			if err = waitPreview(ctx); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("打开%s附件简历连续尝试3次仍然失败：%w", cfg.Name, lastErr)
}

// waitPreview 预览重试之间保留原有短暂等待，任务停止时立即取消。
func waitPreview(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}
