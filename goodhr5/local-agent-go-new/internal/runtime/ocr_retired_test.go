// Package runtime 本文件验证手动补装只信任经过账号验证的 OCR 清单，保留用户已有文件。
package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestManualInstallTrustedOCR 验证页面不能指定 OCR 可执行文件，可信来源缺失时不能假成功。
func TestManualInstallTrustedOCR(t *testing.T) {
	t.Setenv("GOODHR_TEST_NODE_VERSION", "v22.19.0")
	node := writeLegacyTestNode(t, t.TempDir(), nodeTestExecutable(t))
	root := t.TempDir()
	legacy := filepath.Join(root, "ocr", "preserve-existing.txt")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("existing-ocr-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	asset, downloads := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("camoufox", "synthetic-browser")))
	manager := &Manager{runtimeDir: root, nodePath: node}
	manifest := Manifest{Camoufox: map[string]Asset{platformKey(): asset}, OCR: map[string]Asset{platformKey(): {URL: "invalid-retired-ocr-url", SHA256: "invalid"}}}
	if err := manager.install(context.Background(), manifest); err == nil || downloads.Load() != 0 {
		t.Fatal("可信 OCR 配置缺失时不应下载或放行")
	}
	ocr, ocrDownloads := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("ocr", "test")))
	manager.startupOCR = ocr
	if err := manager.install(context.Background(), manifest); err != nil {
		t.Fatal(err)
	}
	if !manager.OCRInstalled() || ocrDownloads.Load() != 1 {
		t.Fatal("未正确安装可信的 OCR 组件")
	}
	if downloads.Load() != 1 {
		t.Fatalf("浏览器应只下载一次，实际%d次", downloads.Load())
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != "existing-ocr-data" {
		t.Fatal("旧OCR文件被改动", err)
	}
	if manifestHasAssets(Manifest{OCR: manifest.OCR}) {
		t.Fatal("只含OCR的旧清单不能触发安装")
	}
}
