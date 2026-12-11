// 本文件负责兼容旧版会话连接和退出请求。
package api

import (
	"fmt"
	"net/http"
	"strings"
)

type agentBindRequest struct {
	Token string `json:"token"`
}

// handleAgentUnbind 在网页主动退出时清理匹配的内存凭证；延迟到达的旧账号请求不能清掉新账号。
func (s *Server) handleAgentUnbind(w http.ResponseWriter, r *http.Request) {
	if !sessionWriteAllowed(w, r) {
		return
	}
	var request agentBindRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err)
		return
	}
	if strings.TrimSpace(request.Token) == "" {
		writeError(w, http.StatusBadRequest, "TOKEN_REQUIRED", fmt.Errorf("退出凭证缺失，请关闭本地程序停止后台处理"))
		return
	}
	s.extensionMu.Lock()
	cloudToken := s.currentCloudToken()
	pendingMatch := s.sessionPendingToken != "" && extensionSecretsEqual(request.Token, s.sessionPendingToken)
	empty := cloudToken == "" && s.extensionToken == "" && s.sessionPendingToken == ""
	currentMatch := (cloudToken != "" || s.extensionToken != "") && (s.extensionToken == "" || extensionSecretsEqual(request.Token, s.extensionToken)) && (cloudToken == "" || extensionSecretsEqual(request.Token, cloudToken))
	if pendingMatch {
		s.sessionGeneration++
		s.sessionPendingToken = ""
	}
	matched := pendingMatch || currentMatch || empty
	var clearErr error
	if currentMatch || empty {
		if !pendingMatch && s.sessionPendingToken == "" {
			s.sessionGeneration++
		}
		clearErr = s.clearCloudSessionLocked()
	}
	s.extensionMu.Unlock()
	if clearErr != nil {
		writeError(w, http.StatusInternalServerError, "CLOUD_SESSION_CLEAR_FAILED", fmt.Errorf("本地退出没有保存好，请关闭本地程序后重试"))
		return
	}
	writeSuccess(w, http.StatusOK, map[string]bool{"unbound": matched})
}

// handleAgentBind 兼容旧网页的连接入口，复用正常会话校验和保存。
func (s *Server) handleAgentBind(w http.ResponseWriter, r *http.Request) {
	s.handleCloudSessionSet(w, r)
}
