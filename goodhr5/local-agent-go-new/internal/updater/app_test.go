// Package updater 文件作用：验证应用版本比较和更新包路径安全规则。
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// TestWindowsInstallSpace 验证 2 GB 边界、用户提示以及超过 32 位容量的磁盘。
func TestWindowsInstallSpace(t *testing.T) {
	for _, available := range []uint64{2 << 30, 3 << 30, 500 << 30} {
		if err := checkWindowsInstallBytes("D:", available); err != nil {
			t.Fatal(err)
		}
	}
	for _, available := range []uint64{0, 850 << 20, 2<<30 - 1} {
		err := checkWindowsInstallBytes("E:", available)
		if err == nil || !strings.Contains(err.Error(), "E 盘空间不足") || !strings.Contains(err.Error(), "2 GB") {
			t.Fatalf("可用 %d 字节时未正确提示原安装盘：%v", available, err)
		}
	}
}

// TestUpdateLowSpaceBeforeDownloadAndExit 模拟原盘不足或下载后变满，验证不退出程序、第一次检查失败不下载。
func TestUpdateLowSpaceBeforeDownloadAndExit(t *testing.T) {
	content := []byte("mock installer")
	digest := sha256.Sum256(content)
	var downloads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloads.Add(1)
		_, _ = w.Write(content)
	}))
	defer server.Close()
	for _, failOn := range []int{1, 2} {
		manager := New(t.TempDir(), "1", func() { t.Fatal("空间不足时不允许退出") })
		manager.http = server.Client()
		checks := 0
		manager.checkInstallSpace = func() error {
			checks++
			if checks == failOn {
				return checkWindowsInstallBytes("D:", 100<<20)
			}
			return nil
		}
		manager.run(context.Background(), Request{URL: server.URL + "/setup.exe", SHA256: hex.EncodeToString(digest[:]), TargetVersion: "2"})
		progress := manager.Progress()
		if checks != failOn || int(downloads.Load()) != failOn-1 || progress.Running || progress.Stage != "failed" || !strings.Contains(progress.Message, "D 盘空间不足") {
			t.Fatalf("第 %d 次检查失败时行为不符：检查=%d 下载=%d 状态=%+v", failOn, checks, downloads.Load(), progress)
		}
		if failOn == 2 {
			items, err := os.ReadDir(filepath.Join(manager.dataDir, "app-updates"))
			if err != nil || len(items) != 0 {
				t.Fatalf("空间不足时应清理本次下载：%v %v", items, err)
			}
		}
	}
}

// TestSetupDrivePolicy 静态检查 Inno Setup 的盘符、阈值、升级路径和关进程之前的最终复查。
func TestSetupDrivePolicy(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "packaging", "GoodHRLocalAgent.iss"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	for _, required := range []string{
		"MinInstallMB = 2048;", "PreferredInstallMB = 3072;", "DriveOrder = 'DBEAFGHIJKLMNOPQRSTUVWXYZC';",
		"DriveType(Root) <> FixedDrive", "GetSpaceOnDisk64(Existing,", "FreeMB < MinInstallMB",
		"FreeMB >= PreferredInstallMB", "CanWriteInstallDir(Dir)", "UsePreviousAppDir=yes", "WizardForm.PrevAppDir",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("安装器缺少选盘条件：%s", required)
		}
	}
	_, prepare, found := strings.Cut(script, "function PrepareToInstall(")
	beforeStop, _, stops := strings.Cut(prepare, "StopProcessTree(")
	if !found || !stops || !strings.Contains(beforeStop, "CheckInstallDir(ExpandConstant('{app}')") || !strings.Contains(beforeStop, "if Result <> '' then Exit;") {
		t.Fatal("安装器没有在退出旧程序之前检查最终目录")
	}
}

// TestCompareVersion 验证版本比较兼容 v 前缀、补零和预发布后缀。
func TestCompareVersion(t *testing.T) {
	tests := []struct {
		left  string
		right string
		want  int
	}{
		{left: "v1.2.0", right: "1.1.9", want: 1},
		{left: "1.2", right: "1.2.0", want: 0},
		{left: "1.2.0-beta", right: "1.2.1", want: -1},
		{left: "6.2.3.0", right: "6.2.0.4", want: 1},
		{left: "6.2.3.0", right: "6.2.0.99", want: 1},
		{left: "6.2.3.0", right: "6.2", want: 1},
		{left: "6.2.3.0", right: "6.1.99", want: 1},
		{left: "6.2.3.0", right: "6.2.3", want: 0},
	}
	for _, test := range tests {
		if got := compareVersion(test.left, test.right); got != test.want {
			t.Fatalf("compareVersion(%q, %q) = %d, want %d", test.left, test.right, got, test.want)
		}
	}
}

// TestSafeArchivePathRejectsTraversal 验证更新压缩包不能越界写文件。
func TestSafeArchivePathRejectsTraversal(t *testing.T) {
	if _, err := safeArchivePath(t.TempDir(), "../outside.exe"); err == nil {
		t.Fatal("safeArchivePath() accepted traversal path")
	}
}

// TestUpdateDownloadRequiresHTTPSAndSHA256 验证程序更新拒绝明文地址和空校验值。
func TestUpdateDownloadRequiresHTTPSAndSHA256(t *testing.T) {
	if err := validateDownloadURL("https://oss.example.com/goodhr.pkg"); err != nil {
		t.Fatalf("HTTPS 更新地址被拒绝：%v", err)
	}
	if err := validateDownloadURL("http://oss.example.com/goodhr.pkg"); err == nil {
		t.Fatal("HTTP 更新地址不应被接受")
	}
	if err := validateDownloadURL("https://oss.example.com/goodhr.zip"); err == nil && goruntime.GOOS == "darwin" {
		t.Fatal("macOS ZIP 不是安装器，不应关闭 Agent")
	}
	if err := validateSHA256(""); err == nil {
		t.Fatal("空 SHA256 不应被接受")
	}
}

// TestVerifySHA256 验证应用更新包内容必须匹配云端摘要。
func TestVerifySHA256(t *testing.T) {
	content := []byte("goodhr-update")
	path := filepath.Join(t.TempDir(), "goodhr.pkg")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	if err := verifySHA256(path, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("正确更新包校验失败：%v", err)
	}
	if err := verifySHA256(path, strings.Repeat("0", 64)); err == nil {
		t.Fatal("错误更新包摘要不应通过")
	}
}

// TestWindowsInstallerScriptWaitsForAgentExit 验证安装器必须等主程序完整退出后才开始覆盖文件。
func TestWindowsInstallerScriptWaitsForAgentExit(t *testing.T) {
	script := windowsInstallerScript(`D:\GoodHRLocalAgent\update's.exe`, `F:\HR's tools\GoodHR`, 2468)
	if !strings.Contains(script, `'/DIR="F:\HR''s tools\GoodHR"'`) {
		t.Fatalf("静默升级没有正确传递原安装目录：%s", script)
	}
	waitIndex := strings.Index(script, "Get-Process -Id 2468")
	startIndex := strings.Index(script, "Start-Process -FilePath")
	if waitIndex < 0 || startIndex < 0 || waitIndex >= startIndex {
		t.Fatalf("安装脚本没有先等待主程序退出：%s", script)
	}
	if !strings.Contains(script, `D:\GoodHRLocalAgent\update''s.exe`) {
		t.Fatalf("安装包路径没有安全转义：%s", script)
	}
}
