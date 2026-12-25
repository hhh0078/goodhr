// 本文件验证首次连接补装缺失组件、已有组件复用，以及真实 Mac Vision 在隔离目录的安装。
package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestStartupMissingComponents 验证 OCR 失败时不放行，同进程重试及重启均复用已装好的组件。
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
		if i != 1 {
			manager = &Manager{runtimeDir: manager.runtimeDir}
		}
		manager.EnableStartupCamoufoxSync()
		err := manager.SyncStartupCamoufox(context.Background(), manifest, nil)
		if i == 0 {
			if status := manager.Status(); !status.CamoufoxVerified || status.CamoufoxInstalled {
				t.Fatal("OCR 失败时应保留浏览器单项已校验状态，但不能提前放行")
			}
			if err == nil || manager.InstallProgress().Stage != "failed" || manager.InstallProgress().Component != "ocr" {
				t.Fatalf("OCR 失败未正确提示：%+v", manager.InstallProgress())
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if manager.CheckNode() != nil || manager.InstallProgress().Running || manager.StartupCamoufoxSyncPending() != (i == 0) || manager.OCRInstalled() != (i > 0) {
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
	if err := manager.installAsset(context.Background(), "ocr", "本地文字识别（OCR）", "ocr", asset); err != nil {
		t.Fatal(err)
	}
	if !manager.OCRInstalled() {
		t.Fatal("Mac OCR 文件未就绪")
	}
	t.Log(manager.OCRPath())
}
