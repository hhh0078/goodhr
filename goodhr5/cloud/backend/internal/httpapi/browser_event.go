// 本文件负责接收浏览器异常退出日志，并向超级管理员提供全账号日志查询。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"

	"io"

	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var browserEventIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
var browserPositionIDPattern = regexp.MustCompile(`^[a-fA-F0-9-]{36}$`)

// BrowserEventService 保存异常退出事件，并查询岗位与无岗位日志。
type BrowserEventService struct {
	auth *AuthService
	db   *sql.DB
	logs *RedisPositionLogStore
}

// NewBrowserEventService 创建浏览器异常退出日志服务。
func NewBrowserEventService(auth *AuthService, db *sql.DB, store PositionLogStore) *BrowserEventService {
	logs, _ := store.(*RedisPositionLogStore)
	return &BrowserEventService{auth: auth, db: db, logs: logs}
}

// Upload 接收最多二百条事件，并由登录态确定账号和岗位归属。
func (s *BrowserEventService) Upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if s.logs == nil {
		writeError(w, http.StatusServiceUnavailable, "log storage unavailable")
		return
	}
	var request struct {
		Events []struct {
			EventID    string          `json:"event_id"`
			PositionID string          `json:"position_id"`
			Payload    json.RawMessage `json:"payload"`
			CreatedAt  time.Time       `json:"created_at"`
		} `json:"events"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid events")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid events")
		return
	}
	if len(request.Events) == 0 || len(request.Events) > 200 {
		writeError(w, http.StatusBadRequest, "events count must be 1 to 200")
		return
	}
	headers := make([]runtimeLogHeader, 0, len(request.Events))
	messages := make([]string, 0, len(request.Events))
	for _, item := range request.Events {
		if !browserEventIDPattern.MatchString(item.EventID) || len(item.Payload) == 0 || len(item.Payload) > 16<<10 || !json.Valid(item.Payload) || item.CreatedAt.IsZero() {
			writeError(w, http.StatusBadRequest, "invalid browser event")
			return
		}
		var payload struct {
			Action   string `json:"action"`
			Category string `json:"category"`
			IsError  bool   `json:"is_error"`
		}
		if json.Unmarshal(item.Payload, &payload) != nil || !validRuntimeEvent(payload.Action, payload.Category, payload.IsError) {
			writeError(w, http.StatusBadRequest, "invalid browser exit event")
			return
		}
		positionID := ""
		if browserPositionIDPattern.MatchString(item.PositionID) {
			positionID = item.PositionID
		}
		// 事件单独标记为后台专用，管理员读取时用真实所有者核对岗位，上传不再逐条查库。
		headers = append(headers, runtimeLogHeader{ID: item.EventID, PositionID: positionID, Category: payload.Category, Time: item.CreatedAt.UTC(), Browser: true, Action: payload.Action})
		messages = append(messages, string(item.Payload))
	}
	if err := s.logs.write(r.Context(), session.Email, "", headers, messages); err != nil {
		writeError(w, http.StatusServiceUnavailable, "运行日志暂时没存上")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "accepted": len(request.Events)})
}

// AdminLogs 根据类别、账号、岗位名称和时间范围查询所有账号的日志。
func (s *BrowserEventService) AdminLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "super admin access required")
		return
	}
	if s.db == nil || s.logs == nil {
		writeError(w, http.StatusServiceUnavailable, "log storage unavailable")
		return
	}
	query := r.URL.Query()
	category := strings.TrimSpace(query.Get("category"))
	if category != "" && category != "运行" && category != "错误" && category != "异常退出" {
		writeError(w, http.StatusBadRequest, "invalid category")
		return
	}
	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		page = 10000
	}
	pageSize, _ := strconv.Atoi(query.Get("page_size"))
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	filter := runtimeLogFilter{category: category, account: strings.ToLower(strings.TrimSpace(query.Get("account"))), position: strings.ToLower(strings.TrimSpace(query.Get("position")))}
	for name, target := range map[string]*time.Time{"from": &filter.from, "to": &filter.to} {
		if value := strings.TrimSpace(query.Get(name)); value != "" {
			at, err := time.Parse(time.RFC3339, value)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid time range")
				return
			}
			*target = at
		}
	}
	items, total, err := s.adminPage(ctx, filter, page, pageSize)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "运行日志暂时没读到")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": items, "total": total, "page": page, "page_size": pageSize})
}

// validRuntimeEvent 只接受本地程序和浏览器生命周期的运行或退出事件。
func validRuntimeEvent(action, category string, isError bool) bool {
	switch action {
	case "runtime.log":
		return (category == "运行" && !isError) || ((category == "错误" || category == "异常退出") && isError)
	case "browser.exit", "browser.crash", "worker.crash", "agent.previous_exit":
		return category == "异常退出" && isError
	case "worker.exit", "browser.process_exit", "ocr.exit":
		return (category == "异常退出" && isError) || (category == "运行" && !isError) || (action == "worker.exit" && category == "错误" && isError)
	case "browser.start", "browser.stop", "agent.start", "agent.exit":
		return (category == "运行" && !isError) || (action == "agent.exit" && category == "异常退出" && isError) || ((action == "browser.start" || action == "browser.stop") && category == "错误" && isError)
	default:
		return false
	}
}
