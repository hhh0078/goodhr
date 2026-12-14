// 本文件验证首次连接补装缺失组件、已有组件复用，以及真实 Mac Vision 在隔离目录的安装。
package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestStartupMissingComponents 验证可选 OCR 失败不影响浏览器，重启后自动补装且不重复下载。
func TestStartupMissingComponents(t *testing.T) {
	browser, requests := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("camoufox", string(startupTestExecutable(false)))))
	browser.Version = "browser"
	manager, _, _ := startupTestManager(t, browser)
	asset, downloads := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("ocr", "ocr-test")))
	t.Setenv("GOODHR_TEST_NODE_VERSION", "v22.19.0")
	t.Setenv("PATH", t.TempDir())
	node, nodeRequests := serveNodeTestArchive(t, makeNodeTestArchive(t, nodeTestExecutable(t)))
	manifest := Manifest{NodeRuntime: map[string]Asset{platformKey(): node}, Camoufox: map[string]Asset{platformKey(): browser}, OCR: map[string]Asset{platformKey(): {URL: "bad"}}}
	for i := 0; i < 3; i++ {
		manager = &Manager{runtimeDir: manager.runtimeDir}
		manager.EnableStartupCamoufoxSync()
		if err := manager.SyncStartupCamoufox(context.Background(), manifest, nil); err != nil {
			t.Fatal(err)
		}
		if manager.CheckNode() != nil || manager.InstallProgress().Running || manager.StartupCamoufoxSyncPending() || manager.OCRInstalled() != (i > 0) {
			t.Fatalf("第 %d 次状态不符：%+v", i, manager.InstallProgress())
		}
		manifest.OCR[platformKey()] = asset
	}
	if nodeRequests.Load() != 1 {
		t.Fatal("缺少的 Node 应且仅应自动安装一次")
	}
	if requests.Load() != 0 || downloads.Load() != 1 {
		t.Fatalf("浏览器下载 %d 次，OCR 下载 %d 次", requests.Load(), downloads.Load())
	}
}

// TestMacVisionInstallation 显式指定全新测试目录时才下载并校验已公布的 Mac 通用组件，不改动真实安装目录。
func TestMacVisionInstallation(t *testing.T) {
	root := os.Getenv("GOODHR_TEST_VISION_INSTALL")
	if root == "" || (platformKey() != "darwin-arm64" && platformKey() != "darwin-x64") {
		t.Skip("仅在 Mac 真机集成验证时启用")
	}
	if !filepath.IsAbs(root) || os.Mkdir(root, 0700) != nil {
		t.Fatal("请选择新的绝对路径")
	}
	manager := &Manager{runtimeDir: root}
	asset := Asset{URL: "https://oss2.58it.cn/goodhr-ocr-vision-v1.0.0-darwin-universal.zip", Version: "1.0.0", SHA256: "6a1afd55ce506659b15dc2c88d601e8947a5a20f153959f1c81c8a2e063099e3"}
	manager.installOptionalOCR(context.Background(), Manifest{OCR: map[string]Asset{"mac": asset, "darwin-x64": asset}})
	if !manager.OCRInstalled() {
		t.Fatal("Mac OCR 文件未就绪")
	}
	t.Log(manager.OCRPath())
}
