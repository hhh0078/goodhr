// Package api 文件作用：保留现有 GoodHR 控制台仍在使用的强类型本地接口兼容层。
package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/lifecycle"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	// "goodhr5/local-agent-go-new/internal/profile"
	"goodhr5/local-agent-go-new/internal/storage"
)

// pageOpenRequest 表示现有控制台打开招聘平台页面时使用的参数。
type pageOpenRequest struct {
	Token             string          `json:"token"`
	URL               string          `json:"url"`
	ReuseURLs         []string        `json:"reuse_urls,omitempty"` // 显式提供时复用数组内已打开页面，旧请求继续按 URL 打开。
	UserDataDir       string          `json:"user_data_dir"`
	ProfileID         string          `json:"profile_id"`
	PlatformID        string          `json:"platform_id"`
	PlatformAccountID string          `json:"platform_account_id"`
	DownloadsPath     string          `json:"downloads_path"`
	Headless          bool            `json:"headless"`
	Humanize          *bool           `json:"humanize"`
	MouseSpeed        string          `json:"mouse_speed"`
	GeoIP             *bool           `json:"geoip"` // 旧版控制台兼容字段，geoip 已停用，仅接受不生效
	Persistent        bool            `json:"persistent"`
	WaitUntil         string          `json:"wait_until"`
	TimeoutMS         int             `json:"timeout_ms"`
	NewTab            *bool           `json:"new_tab"`
	NewPage           *bool           `json:"new_page"`
	Locale            string          `json:"locale"`
	Timezone          string          `json:"timezone"`
	UserAgent         string          `json:"user_agent"`
	ViewportWidth     json.RawMessage `json:"viewport_width"`  // 兼容旧客户端，只接受不生效。
	ViewportHeight    json.RawMessage `json:"viewport_height"` // 兼容旧客户端，只接受不生效。
	Proxy             json.RawMessage `json:"proxy"`
	Args              []string        `json:"args"`
}

// localPositionRunRequest 表示现有控制台启动岗位时提交的参数。
type localPositionRunRequest struct {
	Token       string `json:"token"`
	EnableGreet *bool  `json:"enable_greet"`
	Headless    bool   `json:"headless"`
	TaskType    string `json:"task_type"`
}

// startRequest 保留岗位启动的三态打招呼开关，并统一默认任务类型。
func (request localPositionRunRequest) startRequest(positionID string, taskID string) shared.StartRequest {
	taskType := strings.ToLower(strings.TrimSpace(request.TaskType))
	if taskType == "" {
		taskType = "greeting"
	}
	return shared.StartRequest{
		TaskID: taskID, PositionID: positionID, TaskType: taskType,
		Token: request.Token, Headless: request.Headless, EnableGreet: request.EnableGreet,
	}
}

// screenshotCompatibilityRequest 表示旧控制台提交的本地截图元数据。
type screenshotCompatibilityRequest struct {
	FilePath   string `json:"file_path"`
	Path       string `json:"path"`
	PositionID string `json:"position_id"`
	Label      string `json:"label"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

// handlePageOpen 启动或复用指定 Profile，并通过 Camoufox 打开平台页面。
func (s *Server) handlePageOpen(w http.ResponseWriter, r *http.Request) {
	if !s.beginIdleBrowserOperation(w) {
		return
	}
	defer s.browserOperationMu.Unlock()
	var request pageOpenRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	if strings.TrimSpace(request.URL) == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", fmt.Errorf("页面地址不能为空"))
		return
	}
	mouseSpeed, err := s.pageOpenMouseSpeed(r.Context(), request, r.Header.Get("Authorization"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "MOUSE_SPEED_NOT_READY", err)
		return
	}
	profileValue := firstNonEmpty(request.UserDataDir, request.ProfileID, request.PlatformAccountID, "default")
	profilePath, err := s.profiles.Resolve(profileValue)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PROFILE", err)
		return
	}
	if err = s.runtime.EnsureWorker(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", err)
		return
	}
	humanize := true
	if request.Humanize != nil {
		humanize = *request.Humanize
	}
	proxy, err := decodeProxy(request.Proxy)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PROXY", err)
		return
	}
	// 用户与招聘平台均在中国大陆，语言与时区统一默认 zh-CN / Asia/Shanghai；
	// 请求里的 geoip 字段为旧版控制台兼容保留，本地已停用按 IP 匹配地理位置。
	locale := firstNonEmpty(strings.TrimSpace(request.Locale), "zh-CN")
	timezone := firstNonEmpty(strings.TrimSpace(request.Timezone), "Asia/Shanghai")
	newTab := requestedNewTab(request)
	downloadsPath := firstNonEmpty(request.DownloadsPath, s.cfg.DownloadsDir)
	downloadsPath, err = normalizeDownloadRoot(downloadsPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	result, err := s.browser.StartBrowserWithSupportedPage(r.Context(), contract.BrowserStartRequest{
		UserDataDir: profilePath, DownloadsPath: downloadsPath,
		Headless: &request.Headless, Humanize: &humanize,
		MouseSpeed: mouseSpeed,
		URL:        request.URL, WaitUntil: request.WaitUntil, TimeoutMS: request.TimeoutMS, NewTab: newTab,
		Locale: locale, Timezone: timezone,
		UserAgent: request.UserAgent, Proxy: proxy, Args: request.Args,
		// 暂停加载自定义扩展及书签助手，保留原有入口。
		// ExtensionPaths: profile.WithBookmarkExtension(profilePath, s.cfg.ExtensionPaths()),
	}, request.ReuseURLs)
	if err != nil {
		writeError(w, http.StatusBadGateway, "PAGE_OPEN_FAILED", err)
		return
	}
	s.rememberDownloadRoot(downloadsPath)
	writeSuccess(w, http.StatusOK, result)
}

// requestedNewTab 优先读取新版字段，并兼容旧版 new_page 字段。
func requestedNewTab(request pageOpenRequest) *bool {
	if request.NewTab != nil {
		return request.NewTab
	}
	return request.NewPage
}

// handlePageURL 返回当前 Camoufox 页面地址。
func (s *Server) handlePageURL(w http.ResponseWriter, r *http.Request) {
	result, err := s.browser.BrowserStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "PAGE_URL_FAILED", err)
		return
	}
	writeSuccess(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{URL: result.CurrentURL})
}

// handleLocalPosition 分发旧控制台使用的岗位运行、停止、状态和日志接口。
func (s *Server) handleLocalPosition(w http.ResponseWriter, r *http.Request) {
	positionID := strings.TrimSpace(r.PathValue("position_id"))
	if positionID == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", fmt.Errorf("岗位编号不能为空"))
		return
	}
	switch r.PathValue("action") {
	case "run":
		s.handleLocalPositionRun(w, r, positionID)
	case "stop":
		s.handleLocalPositionStop(w, r, positionID)
	case "status":
		s.handleLocalPositionStatus(w, r, positionID)
	case "logs":
		s.handleLocalPositionLogs(w, r, positionID)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", fmt.Errorf("这个岗位接口不存在"))
	}
}

// handleLocalPositionRun 把旧岗位启动入口转换成新版统一任务请求。
func (s *Server) handleLocalPositionRun(w http.ResponseWriter, r *http.Request, positionID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 POST"))
		return
	}
	if !s.beginIdleBrowserOperation(w) {
		return
	}
	defer s.browserOperationMu.Unlock()
	var request localPositionRunRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(request.TaskType), "auto_reply") {
		writeError(w, http.StatusConflict, "CLOUD_AUTO_REPLY_REQUIRED", fmt.Errorf("请使用岗位页的服务器自动回复入口"))
		return
	}
	taskID := positionID + "-" + strconv.FormatInt(time.Now().UTC().UnixNano(), 36)
	result, err := s.runner.StartTask(r.Context(), request.startRequest(positionID, taskID))
	if err != nil {
		writeJSON(w, http.StatusConflict, struct {
			OK        bool                 `json:"ok"`
			Error     errorBody            `json:"error"`
			Preflight []preflightStepAlias `json:"preflight"`
		}{
			OK: false, Error: errorBody{Code: "TASK_START_FAILED", Message: err.Error()},
			Preflight: convertPreflightSteps(result.Preflight),
		})
		return
	}
	writeSuccess(w, http.StatusAccepted, result)
}

// handleLocalPositionStop 安全停止指定岗位当前正在运行的任务。
func (s *Server) handleLocalPositionStop(w http.ResponseWriter, r *http.Request, positionID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 POST"))
		return
	}
	var request struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	task, err := s.runner.StopPosition(r.Context(), positionID, request.Token)
	if err != nil {
		status, code := http.StatusInternalServerError, "POSITION_STOP_FAILED"
		var apiErr *cloud.APIError
		if errors.As(err, &apiErr) {
			status = apiErr.StatusCode
			if strings.TrimSpace(apiErr.Code) != "" {
				code = apiErr.Code
			}
		}
		writeError(w, status, code, err)
		return
	}
	writeSuccess(w, http.StatusOK, task)
}

// handleLocalPositionStatus 返回指定岗位最近一次本地任务状态。
func (s *Server) handleLocalPositionStatus(w http.ResponseWriter, r *http.Request, positionID string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个接口只支持 GET"))
		return
	}
	task, err := s.runner.PositionStatus(r.Context(), positionID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		}
		writeError(w, status, "TASK_NOT_FOUND", err)
		return
	}
	writeSuccess(w, http.StatusOK, task)
}

// handleLocalPositionLogs 读取、追加或清空指定岗位的本地步骤日志。
func (s *Server) handleLocalPositionLogs(w http.ResponseWriter, r *http.Request, positionID string) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
		logs, err := s.store.ListPositionLogs(r.Context(), positionID, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "LOG_LIST_FAILED", err)
			return
		}
		var latestTask *lifecycle.TaskSnapshot
		task, taskErr := s.store.LatestTaskForPosition(r.Context(), positionID)
		if taskErr == nil {
			snapshot := lifecycle.TaskSnapshot{TaskRun: task}
			if s.runner != nil {
				snapshot = s.runner.TaskSnapshot(task)
			}
			latestTask = &snapshot
		} else if !errors.Is(taskErr, sql.ErrNoRows) {
			writeError(w, http.StatusInternalServerError, "TASK_STATUS_READ_FAILED", taskErr)
			return
		}
		writeSuccess(w, http.StatusOK, struct {
			Logs []storage.TaskLog       `json:"logs"`
			Task *lifecycle.TaskSnapshot `json:"task"`
		}{Logs: logs, Task: latestTask})
	case http.MethodPost:
		var request struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		}
		if err := decodeJSON(w, r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
			return
		}
		item, err := s.store.SaveTaskLog(r.Context(), storage.TaskLog{
			PositionID: positionID, Level: request.Level, Message: request.Message,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, "LOG_SAVE_FAILED", err)
			return
		}
		writeSuccess(w, http.StatusOK, struct {
			Log storage.TaskLog `json:"log"`
		}{Log: item})
	case http.MethodDelete:
		if err := s.store.ClearPositionLogs(r.Context(), positionID); err != nil {
			writeError(w, http.StatusBadRequest, "LOG_CLEAR_FAILED", err)
			return
		}
		writeSuccess(w, http.StatusOK, struct {
			Cleared bool `json:"cleared"`
		}{Cleared: true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个日志接口不支持当前请求方式"))
	}
}

// handleWorkerStart 启动并健康检查 TypeScript Browser Worker。
func (s *Server) handleWorkerStart(w http.ResponseWriter, r *http.Request) {
	if err := s.runtime.EnsureWorker(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "WORKER_START_FAILED", err)
		return
	}
	writeSuccess(w, http.StatusOK, struct {
		Running bool `json:"running"`
	}{Running: true})
}

// handleWorkerStop 停止本地程序管理的 TypeScript Browser Worker。
func (s *Server) handleWorkerStop(w http.ResponseWriter, _ *http.Request) {
	if !s.beginIdleBrowserOperation(w) {
		return
	}
	defer s.browserOperationMu.Unlock()
	if err := s.runtime.StopWorker(); err != nil {
		writeError(w, http.StatusInternalServerError, "WORKER_STOP_FAILED", err)
		return
	}
	writeSuccess(w, http.StatusOK, struct {
		Running bool `json:"running"`
	}{Running: false})
}

// handleWorkerStatus 返回 Worker 编译和健康状态。
func (s *Server) handleWorkerStatus(w http.ResponseWriter, r *http.Request) {
	buildErr := s.runtime.CheckWorkerBuild()
	healthErr := s.browser.Health(r.Context())
	writeSuccess(w, http.StatusOK, struct {
		Installed bool `json:"installed"`
		Running   bool `json:"running"`
	}{Installed: buildErr == nil, Running: healthErr == nil})
}

// handleOCRStatus 仅检查组件文件；旧的独立识别接口仍关闭，不启动进程。
func (s *Server) handleOCRStatus(w http.ResponseWriter, _ *http.Request) {
	installed := s.runtime != nil && s.runtime.OCRInstalled()
	message := "本地文字识别（OCR）还没装好，请在组件信息中重试安装。"
	if installed {
		message = "本地文字识别（OCR）已安装，由岗位按需调用。"
	}
	writeSuccess(w, http.StatusOK, struct {
		Installed bool   `json:"installed"`
		Enabled   bool   `json:"enabled"`
		Message   string `json:"message"`
	}{Installed: installed, Enabled: false, Message: message})
}

// handleOCRRecognize 保留旧识别入口的停用响应，网页不能直接提交本机路径执行识别。
func (s *Server) handleOCRRecognize(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusGone, "OCR_DISABLED", fmt.Errorf("单独识别图片的接口已停用，本地 OCR 由岗位按需调用"))
	// 历史OCR识别实现保留，当前入口不再调用本机识别进程。
	/*
		var request struct {
			FilePath       string `json:"file_path"`
			Path           string `json:"path"`
			ScreenshotPath string `json:"screenshot_path"`
		}
		if err := decodeJSON(w, r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
			return
		}
		imagePath := firstNonEmpty(request.FilePath, request.Path, request.ScreenshotPath)
		if !pathWithin(imagePath, s.cfg.DataDir) && !pathWithin(imagePath, s.cfg.ScreenshotsDir) {
			writeError(w, http.StatusBadRequest, "INVALID_IMAGE_PATH", fmt.Errorf("只能识别 GoodHR 本地数据目录内的图片"))
			return
		}
		result, err := s.ocr.Recognize(r.Context(), imagePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, "OCR_FAILED", err)
			return
		}
		writeSuccess(w, http.StatusOK, result)
	*/
}

// handleRulesStatus 返回平台规则随本地程序发布的兼容状态。
func (s *Server) handleRulesStatus(w http.ResponseWriter, _ *http.Request) {
	writeSuccess(w, http.StatusOK, struct {
		Status  string   `json:"status"`
		Message string   `json:"message"`
		Rules   []string `json:"rules"`
	}{
		Status: "builtin", Message: "平台规则跟着本地程序走，不用单独下载", Rules: []string{},
	})
}

// handleRulesUpdate 保留旧控制台更新入口，明确告知无需下载独立规则包。
func (s *Server) handleRulesUpdate(w http.ResponseWriter, _ *http.Request) {
	writeSuccess(w, http.StatusOK, struct {
		Updated []string `json:"updated"`
		Message string   `json:"message"`
	}{Updated: []string{}, Message: "平台规则跟着本地程序更新，这里不用单独操作"})
}

// handleScreenshots 兼容旧控制台截图记录接口，但不把候选人截图信息写入数据库。
func (s *Server) handleScreenshots(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeSuccess(w, http.StatusOK, struct {
			Screenshots []string `json:"screenshots"`
		}{Screenshots: []string{}})
	case http.MethodPost:
		var request screenshotCompatibilityRequest
		if err := decodeJSON(w, r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
			return
		}
		writeSuccess(w, http.StatusOK, struct {
			Screenshot screenshotCompatibilityRequest `json:"screenshot"`
		}{Screenshot: request})
	default:
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", fmt.Errorf("这个截图接口不支持当前请求方式"))
	}
}

// decodeProxy 解析兼容字符串或对象形式的浏览器代理参数。
func decodeProxy(raw json.RawMessage) (*contract.ProxyConfig, error) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var server string
	if json.Unmarshal(raw, &server) == nil {
		if strings.TrimSpace(server) == "" {
			return nil, nil
		}
		return &contract.ProxyConfig{Server: strings.TrimSpace(server)}, nil
	}
	var proxy contract.ProxyConfig
	if err := json.Unmarshal(raw, &proxy); err != nil {
		return nil, fmt.Errorf("代理配置格式不正确")
	}
	if strings.TrimSpace(proxy.Server) == "" {
		return nil, fmt.Errorf("代理地址不能为空")
	}
	return &proxy, nil
}

// pathWithin 判断文件是否位于指定根目录内。
func pathWithin(value string, root string) bool {
	value = strings.TrimSpace(value)
	root = strings.TrimSpace(root)
	if value == "" || root == "" || !filepath.IsAbs(value) {
		return false
	}
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(value))
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator))
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
