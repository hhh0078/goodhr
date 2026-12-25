// Package runtime 文件作用：隔离验证组件目录的空间预检、失败保护、解压复查和仅补装缺失组件。
package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallSpaceBeforeStop 验证低空间时不关浏览器、不下载，清理后同一进程可重试。
func TestInstallSpaceBeforeStop(t *testing.T) {
	asset, downloads := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("camoufox", string(startupTestExecutable(false)))))
	manager, _, _ := startupTestManager(t, Asset{Version: "previous"})
	writeComponentTestFiles(t, filepath.Join(manager.runtimeDir, "ocr"), componentTestFiles("ocr", "test"))
	manager.EnableStartupCamoufoxSync()
	manifest := Manifest{Camoufox: map[string]Asset{platformKey(): asset}}
	var stops int
	stop := func(context.Context) error { stops++; return nil }
	available := 850 * runtimeMiB
	manager.availableBytes = func(dir string) (uint64, error) {
		if dir != manager.runtimeDir {
			t.Fatalf("查询了错误的目录：%s", dir)
		}
		return available, nil
	}
	err := manager.SyncStartupCamoufox(context.Background(), manifest, stop)
	if err == nil || !strings.Contains(err.Error(), "850 MB") || !strings.Contains(err.Error(), "2048 MB") || !strings.Contains(err.Error(), "1198 MB") {
		t.Fatalf("缺少空间诊断：%v", err)
	}
	if manager.InstallProgress().Stage != "failed" || !manager.StartupCamoufoxSyncPending() || stops != 0 || downloads.Load() != 0 {
		t.Fatalf("低空间时提前操作了浏览器：%+v", manager.InstallProgress())
	}
	available = 2048 * runtimeMiB
	if err := manager.SyncStartupCamoufox(context.Background(), manifest, stop); err != nil || stops != 1 || downloads.Load() != 1 {
		t.Fatalf("清理后未正常重试：%v stops=%d requests=%d", err, stops, downloads.Load())
	}
}

// TestOCRSpaceAndRetry 验证单独补装 OCR 的预算和解压前再次检查，失败后没有留下下载包。
func TestOCRSpaceAndRetry(t *testing.T) {
	browser, browserRequests := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("camoufox", string(startupTestExecutable(false)))))
	manager, _, _ := startupTestManager(t, browser)
	ocr, downloads := serveNodeTestArchive(t, makeComponentTestArchive(t, componentTestFiles("ocr", "ocr-test")))
	manager.startupOCR = ocr
	manifest := Manifest{Camoufox: map[string]Asset{platformKey(): browser}}
	budget := installBudget("ocr", platformKey())
	manager.availableBytes = func(string) (uint64, error) { return budget - 1, nil }
	if err := manager.install(context.Background(), manifest); err == nil || downloads.Load() != 0 {
		t.Fatal("手动修复在空间不足时启动了下载")
	}
	manager.availableBytes = func(string) (uint64, error) {
		if downloads.Load() != 0 {
			return 0, nil
		}
		return budget, nil
	}
	if err := manager.install(context.Background(), manifest); err == nil || !strings.Contains(err.Error(), "解压前") || manager.OCRInstalled() {
		t.Fatalf("没有复查可用空间：%v", err)
	}
	files, err := os.ReadDir(filepath.Join(manager.runtimeDir, "downloads"))
	if err != nil || len(files) != 0 {
		t.Fatalf("解压检查失败后应移除临时包：%v %v", files, err)
	}
	manager.availableBytes = func(string) (uint64, error) { return budget, nil }
	if err := manager.install(context.Background(), manifest); err != nil || !manager.OCRInstalled() || downloads.Load() != 2 || browserRequests.Load() != 0 {
		t.Fatalf("单独补装 OCR 失败：%v", err)
	}
	manager.availableBytes = func(string) (uint64, error) { return 0, errors.New("不应检查已安装的组件") }
	if err := manager.install(context.Background(), manifest); err != nil || downloads.Load() != 2 {
		t.Fatalf("不应拦截已安装的组件：%v", err)
	}
}

// TestRuntimeDiskProbe 校验系统查询、查询失败保护以及不同系统的预留空间。
func TestRuntimeDiskProbe(t *testing.T) {
	root := t.TempDir()
	if _, err := runtimeAvailableBytes(root); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimeAvailableBytes(filepath.Join(root, "missing")); err == nil {
		t.Fatal("目标目录不可用时不能回退到系统盘")
	}
	manager := &Manager{runtimeDir: root, availableBytes: func(string) (uint64, error) { return 0, os.ErrPermission }}
	if err := manager.checkRuntimeSpace(1); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("查询失败后不应放行：%v", err)
	}
	for _, platform := range []string{"darwin-arm64", "darwin-x64"} {
		if installBudget("ocr", platform) >= installBudget("ocr", "win-x64") {
			t.Fatal("Mac Vision 不应按 Windows OCR 预留空间")
		}
	}
}
