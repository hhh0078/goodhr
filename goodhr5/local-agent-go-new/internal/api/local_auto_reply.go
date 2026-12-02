// Package api 文件作用：提供自动回复全局启动、停止和状态接口。
package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/lifecycle"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	cloudintegration "goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform"
)

type localAutoReplyStartRequest struct {
	Token             string                  `json:"token"`
	Headless          bool                    `json:"headless"`
	PlatformAccountID string                  `json:"platform_account_id"`
	AutoReplyTarget   *shared.AutoReplyTarget `json:"auto_reply_target,omitempty"`
}

// handleLocalAutoReply 分发自动回复全局启动、停止和状态接口。
func (s *Server) handleLocalAutoReply(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("action") {
	case "start":
		s.handleLocalAutoReplyStart(w, r)
	case "stop":
		s.stopCloudReply(w, r)
	case "status":
		s.cloudReplyStatus(w, r)
	case "retry-reports":
		s.retryCloudReplyReports(w, r)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", fmt.Errorf("这个自动回复接口不存在"))
	}
}

// handleLocalAutoReplyStart 根据当前浏览器页面平台启动全局自动回复任务。
func (s *Server) handleLocalAutoReplyStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 POST"))
		return
	}
	if !s.beginIdleBrowserOperation(w) {
		return
	}
	defer s.browserOperationMu.Unlock()
	var request localAutoReplyStartRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	target, err := shared.ResolveAutoReplyTarget("auto_reply", request.AutoReplyTarget)
	if err != nil {
		writeError(w, http.StatusBadRequest, "AUTO_REPLY_TARGET_REQUIRED", err)
		return
	}
	request.AutoReplyTarget = target
	request.PlatformAccountID = strings.TrimSpace(request.PlatformAccountID)
	if request.PlatformAccountID == "" || len([]rune(request.PlatformAccountID)) > 200 {
		writeError(w, http.StatusBadRequest, "PLATFORM_ACCOUNT_REQUIRED", fmt.Errorf("开始前请确认并填写当前招聘账号，切换账号前请先停止自动回复"))
		return
	}
	request.Token = strings.TrimSpace(request.Token)
	if request.Token == "" {
		writeError(w, http.StatusBadRequest, "TOKEN_REQUIRED", fmt.Errorf("登录凭证不能为空，请重新登录"))
		return
	}
	platformID, err := s.currentAutoReplyPlatformID(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, "PLATFORM_NOT_DETECTED", err)
		return
	}
	machineID, err := s.currentMachineID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DEVICE_ID_UNAVAILABLE", err)
		return
	}
	positions, err := s.cloud.AutoReplySnapshots(r.Context(), cloudintegration.AgentCredentials{
		Token: request.Token, MachineID: machineID,
	}, platformID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "AUTO_REPLY_POSITIONS_FAILED", err)
		return
	}
	if len(positions) == 0 {
		writeError(w, http.StatusConflict, "AUTO_REPLY_NO_ENABLED_POSITIONS", fmt.Errorf("当前平台没有开启自动回复的岗位，我先不乱接消息"))
		return
	}
	taskID := "auto-reply-" + platformID + "-" + strconvNano36()
	s.startCloudReply(w, r, request, platformID, taskID, positions[0].Position.ID)
}

// handleLocalAutoReplyStop 请求自动回复任务在安全点停止。
func (s *Server) handleLocalAutoReplyStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 POST"))
		return
	}
	task, err := s.runner.StopTaskType(r.Context(), "auto_reply")
	if errors.Is(err, sql.ErrNoRows) {
		writeSuccess(w, http.StatusOK, struct {
			Status string `json:"status"`
		}{Status: "stopped"})
		return
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "TASK_NOT_FOUND", err)
		return
	}
	writeSuccess(w, http.StatusOK, task)
}

// handleLocalAutoReplyStatus 返回自动回复全局状态。
func (s *Server) handleLocalAutoReplyStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 GET"))
		return
	}
	blocked, resumes, err := s.currentBlockedAutoReplyReports(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTO_REPLY_REPORT_STATUS_FAILED", err)
		return
	}
	snapshot, err := s.runner.TaskTypeStatus(r.Context(), "auto_reply")
	if errors.Is(err, sql.ErrNoRows) {
		writeSuccess(w, http.StatusOK, struct {
			Status             string `json:"status"`
			BlockedReportCount int    `json:"blocked_report_count"`
			BlockedResumeCount int    `json:"blocked_resume_count"`
		}{Status: "stopped", BlockedReportCount: blocked, BlockedResumeCount: resumes})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTO_REPLY_STATUS_FAILED", err)
		return
	}
	writeSuccess(w, http.StatusOK, struct {
		lifecycle.TaskSnapshot
		BlockedReportCount int `json:"blocked_report_count"`
		BlockedResumeCount int `json:"blocked_resume_count"`
	}{TaskSnapshot: snapshot, BlockedReportCount: blocked, BlockedResumeCount: resumes})
}

// currentBlockedAutoReplyReports 只读取当前已绑定账号的失败报告数量，退出后返回零且不沿用历史凭证。
func (s *Server) currentBlockedAutoReplyReports(ctx context.Context) (int, int, error) {
	if s.cloud == nil || !s.cloud.LocalAutoReplyEnabled() {
		return 0, 0, nil
	}
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	if s.extensionToken == "" || s.extensionUserID == "" {
		return 0, 0, nil
	}
	machineID, err := s.currentMachineID()
	if err != nil {
		return 0, 0, err
	}
	credentials := cloudintegration.AgentCredentials{Token: s.extensionToken, MachineID: machineID}
	reports, err := s.cloud.CountBlockedAutoReplyRecommendations(ctx, credentials)
	if err != nil {
		return 0, 0, err
	}
	resumes, err := s.cloud.CountBlockedAutoReplyResumeRetries(ctx, credentials)
	return reports, resumes, err
}

// handleLocalAutoReplyRetryReports 校验当前登录会话后恢复报告和简历待办，不启动浏览器任务或修改聊天发送记录；保留旧路由兼容。
func (s *Server) handleLocalAutoReplyRetryReports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 POST"))
		return
	}
	var request agentBindRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	request.Token = strings.TrimSpace(request.Token)
	if request.Token == "" {
		writeError(w, http.StatusBadRequest, "TOKEN_REQUIRED", fmt.Errorf("登录凭证不能为空，请重新登录"))
		return
	}
	if s.cloud == nil || !s.cloud.LocalAutoReplyEnabled() {
		writeError(w, http.StatusServiceUnavailable, "AUTO_REPLY_STORAGE_UNAVAILABLE", fmt.Errorf("本机待办还没准备好，请稍后再试"))
		return
	}
	s.extensionMu.Lock()
	generation, owner := s.extensionGeneration, s.extensionUserID
	current := owner != "" && extensionSecretsEqual(request.Token, s.extensionToken)
	s.extensionMu.Unlock()
	if !current {
		writeError(w, http.StatusConflict, "SESSION_CHANGED", fmt.Errorf("当前登录账号变了，请刷新页面后再重试待办"))
		return
	}
	session, err := s.cloud.ValidateSession(r.Context(), request.Token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "SESSION_INVALID", err)
		return
	}
	if session.SessionKind == "browser_extension" || session.UserID != owner {
		writeError(w, http.StatusForbidden, "SESSION_NOT_ALLOWED", fmt.Errorf("请在当前登录的管理页面重试待办"))
		return
	}
	machineID, err := s.currentMachineID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DEVICE_ID_UNAVAILABLE", err)
		return
	}
	// 网络校验完成后再次核对绑定；短本地事务期间禁止切号，避免旧页面恢复错误账号的任务。
	s.extensionMu.Lock()
	current = generation == s.extensionGeneration && owner == s.extensionUserID && extensionSecretsEqual(request.Token, s.extensionToken)
	count, resumeCount := 0, 0
	if current {
		credentials := cloudintegration.AgentCredentials{Token: request.Token, MachineID: machineID}
		count, err = s.cloud.RetryBlockedAutoReplyRecommendations(r.Context(), credentials)
		if err == nil {
			resumeCount, err = s.cloud.ResetAutoReplyResumeRetries(r.Context(), credentials)
		}
	}
	s.extensionMu.Unlock()
	if !current {
		writeError(w, http.StatusConflict, "SESSION_CHANGED", fmt.Errorf("当前登录账号变了，请刷新页面后再重试待办"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTO_REPLY_REPORT_RETRY_FAILED", err)
		return
	}
	writeSuccess(w, http.StatusOK, struct {
		RetriedCount int `json:"retried_count"`
		ReportCount  int `json:"report_count"`
		ResumeCount  int `json:"resume_count"`
	}{RetriedCount: count + resumeCount, ReportCount: count, ResumeCount: resumeCount})
}

// currentAutoReplyPlatformID 根据当前浏览器页面地址识别自动回复平台。
func (s *Server) currentAutoReplyPlatformID(ctx context.Context) (string, error) {
	openPage := errors.New("请先在 GoodHR 招聘浏览器打开招聘平台页面，再开始自动回复。")
	status, err := s.browser.BrowserStatus(ctx)
	if err != nil {
		var workerErr *contract.WorkerError
		var connection *net.OpError
		// 未打开过招聘浏览器时，本机 Worker 端口还未监听。识别拨号阶段，兼容 Windows 与 macOS。
		if (errors.As(err, &connection) && connection.Op == "dial" && !connection.Timeout() && ctx.Err() == nil) || (errors.As(err, &workerErr) &&
			(workerErr.Body.Code == "BROWSER_NOT_RUNNING" || workerErr.Body.Code == "PAGE_CLOSED" || workerErr.Body.Code == "PAGE_NOT_AVAILABLE")) {
			return "", openPage
		}
		return "", fmt.Errorf("读取当前浏览器页面失败：%w", err)
	}
	currentURL := strings.TrimSpace(status.CurrentURL)
	if status.Running && currentURL == "" {
		pages, err := s.browser.ListPages(ctx)
		if err != nil {
			return "", fmt.Errorf("读取招聘标签页失败：%w", err)
		}
		if len(pages.Pages) > 1 {
			return "", fmt.Errorf("有多个标签页，请先切到要接收消息的招聘平台，再开始自动回复。")
		}
		if len(pages.Pages) == 1 {
			currentURL = strings.TrimSpace(pages.Pages[0].URL)
		}
	}
	if currentURL == "" || strings.HasPrefix(currentURL, "about:") {
		return "", openPage
	}
	matched := make([]string, 0, 1)
	for _, platformID := range []string{"liepin", "zhaopin", "boss", "hliepin"} {
		cfg, err := platform.LoadConfig(platformID)
		if err != nil {
			continue
		}
		if urlHostMatches(currentURL, cfg.EntryURL) || urlHostMatches(currentURL, cfg.MessagesURL) || urlHostMatches(currentURL, cfg.LoginURL) {
			matched = append(matched, platformID)
		}
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		return "", fmt.Errorf("当前页面同时像多个招聘平台，我有点拿不准，请只保留一个平台页面后再开始")
	}
	return "", fmt.Errorf("当前页面不是已支持的招聘平台，请先切到招聘平台页面")
}

// currentMachineID 返回本机稳定设备编号。
func (s *Server) currentMachineID() (string, error) {
	if s.deviceID == nil {
		return "", fmt.Errorf("设备绑定能力还没准备好，请重启本地程序后再试")
	}
	machineID, err := s.deviceID()
	if err != nil {
		return "", fmt.Errorf("这台电脑的设备编号暂时没读出来：%w", err)
	}
	machineID = strings.TrimSpace(machineID)
	if machineID == "" {
		return "", fmt.Errorf("这台电脑的设备编号是空的，请重启本地程序后再试")
	}
	return machineID, nil
}

// urlHostMatches 判断当前地址是否属于指定平台配置地址的主机。
func urlHostMatches(currentRawURL string, configuredRawURL string) bool {
	configuredRawURL = strings.TrimSpace(configuredRawURL)
	if configuredRawURL == "" {
		return false
	}
	current, err := url.Parse(currentRawURL)
	if err != nil {
		return false
	}
	configured, err := url.Parse(configuredRawURL)
	if err != nil {
		return false
	}
	currentHost := strings.TrimPrefix(strings.ToLower(current.Hostname()), "www.")
	configuredHost := strings.TrimPrefix(strings.ToLower(configured.Hostname()), "www.")
	return currentHost != "" && configuredHost != "" && currentHost == configuredHost
}

// strconvNano36 返回适合任务编号使用的 36 进制时间戳。
func strconvNano36() string {
	return strconv.FormatInt(time.Now().UTC().UnixNano(), 36)
}
