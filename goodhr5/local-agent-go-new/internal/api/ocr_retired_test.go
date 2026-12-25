// Package api 本文件验证旧 OCR 状态接口只读组件状态，单独识别接口保持关闭。
package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goodhr5/local-agent-go-new/internal/runtime"
)

// TestRetiredOCREndpoints 不注入任何OCR客户端，确保兼容接口不会再访问本机识别器。
func TestRetiredOCREndpoints(t *testing.T) {
	server := &Server{}
	status := httptest.NewRecorder()
	server.handleOCRStatus(status, httptest.NewRequest(http.MethodGet, "/api/v1/local/ocr/status", nil))
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"enabled":false`) || !strings.Contains(status.Body.String(), `"installed":false`) {
		t.Fatalf("旧状态接口没有明确停用：%d %s", status.Code, status.Body.String())
	}
	root := t.TempDir()
	binary := filepath.Join(root, "test-ocr")
	model := filepath.Join(root, "models", "ch_PP-OCRv3_det_infer.onnx")
	if err := os.MkdirAll(filepath.Dir(model), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{binary, model} {
		if err := os.WriteFile(file, []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	server.runtime = runtime.New("", "", root, binary, nil)
	status = httptest.NewRecorder()
	server.handleOCRStatus(status, httptest.NewRequest(http.MethodGet, "/api/v1/local/ocr/status", nil))
	if !strings.Contains(status.Body.String(), `"installed":true`) || !strings.Contains(status.Body.String(), `"enabled":false`) {
		t.Fatalf("应报告已安装，但不能打开旧识别接口：%s", status.Body.String())
	}
	result := httptest.NewRecorder()
	server.handleOCRRecognize(result, httptest.NewRequest(http.MethodPost, "/api/v1/local/ocr/recognize", strings.NewReader(`{"path":"not-a-real-file"}`)))
	if result.Code != http.StatusGone || !strings.Contains(result.Body.String(), "OCR_DISABLED") {
		t.Fatalf("旧识别接口仍能执行：%d %s", result.Code, result.Body.String())
	}
}
