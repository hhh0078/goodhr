// Package updater 文件作用：下载本地程序更新包、记录进度并启动系统安装器。
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Request 表示控制台提交的本地程序更新参数。
type Request struct {
	URL           string `json:"url"`
	TargetVersion string `json:"target_version"`
	ReleaseNote   string `json:"release_note"`
	SHA256        string `json:"sha256"`
}

// Progress 表示可供控制台轮询的本地程序更新进度。
type Progress struct {
	Running        bool   `json:"running"`
	Stage          string `json:"stage"`
	Message        string `json:"message"`
	Percent        int    `json:"percent"`
	Received       int64  `json:"received"`
	Total          int64  `json:"total"`
	URL            string `json:"url"`
	TargetVersion  string `json:"target_version"`
	CurrentVersion string `json:"current_version"`
	ReleaseNote    string `json:"release_note"`
	PackagePath    string `json:"package_path"`
	UpdatedAt      string `json:"updated_at"`
}

// Manager 管理当前唯一应用更新任务。
type Manager struct {
	mu                sync.Mutex
	dataDir           string
	currentVersion    string
	requestShutdown   func()
	checkInstallSpace func() error
	progress          Progress
	http              *http.Client
}

// New 创建本地程序更新管理器。
func New(dataDir string, currentVersion string, requestShutdown func()) *Manager {
	return &Manager{
		dataDir:           dataDir,
		currentVersion:    strings.TrimSpace(currentVersion),
		requestShutdown:   requestShutdown,
		checkInstallSpace: checkInstallSpace,
		http:              &http.Client{Timeout: 30 * time.Minute},
		progress: Progress{
			Stage:          "idle",
			Message:        "等待更新",
			CurrentVersion: strings.TrimSpace(currentVersion),
		},
	}
}

// Progress 返回当前更新进度快照。
func (m *Manager) Progress() Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.progress
}

// Start 校验版本和下载地址，并异步启动更新。
func (m *Manager) Start(request Request) (Progress, error) {
	request.URL = strings.TrimSpace(request.URL)
	request.TargetVersion = strings.TrimSpace(request.TargetVersion)
	request.ReleaseNote = strings.TrimSpace(request.ReleaseNote)
	request.SHA256 = strings.ToLower(strings.TrimSpace(request.SHA256))
	if err := validateDownloadURL(request.URL); err != nil {
		return m.Progress(), err
	}
	if err := validateSHA256(request.SHA256); err != nil {
		return m.Progress(), err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.progress.Running {
		return m.progress, nil
	}
	if request.TargetVersion != "" && compareVersion(request.TargetVersion, m.currentVersion) <= 0 {
		m.progress = Progress{
			Stage: "idle", Message: "当前版本不低于最新版，先不折腾你更新了",
			URL: request.URL, TargetVersion: request.TargetVersion,
			CurrentVersion: m.currentVersion, ReleaseNote: request.ReleaseNote,
			UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		}
		return m.progress, nil
	}
	m.progress = Progress{
		Running: true, Stage: "queued", Message: "准备下载本地程序更新包", Percent: 1,
		URL: request.URL, TargetVersion: request.TargetVersion,
		CurrentVersion: m.currentVersion, ReleaseNote: request.ReleaseNote,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	go m.run(context.Background(), request)
	return m.progress, nil
}

// run 下载更新包并启动系统安装器。
func (m *Manager) run(ctx context.Context, request Request) {
	if err := m.checkInstallSpace(); err != nil {
		m.fail(err)
		return
	}
	packagePath, err := m.download(ctx, request)
	if err != nil {
		m.fail(err)
		return
	}
	if err = verifySHA256(packagePath, request.SHA256); err != nil {
		m.fail(fmt.Errorf("更新包校验失败：%w", err))
		return
	}
	installerPath, err := prepareInstaller(packagePath)
	if err != nil {
		m.fail(err)
		return
	}
	// 下载和解压也会占用安装盘空间；此处失败不能先关闭正在使用的小助手。
	if err = m.checkInstallSpace(); err != nil {
		// 只清理本次更新新生成的文件，不触碰程序目录和用户数据。
		if goruntime.GOOS == "windows" && strings.EqualFold(filepath.Ext(packagePath), ".zip") {
			_ = os.RemoveAll(strings.TrimSuffix(packagePath, filepath.Ext(packagePath)))
		}
		_ = os.Remove(packagePath)
		m.fail(err)
		return
	}
	m.update(func(progress *Progress) {
		progress.Running = true
		progress.Stage = "install"
		progress.Message = "下载完成，正在安全关闭小助手并安装更新"
		progress.Percent = 100
		progress.PackagePath = installerPath
	})
	if m.requestShutdown == nil {
		m.fail(fmt.Errorf("更新安装器已经准备好，但主程序缺少安全退出入口"))
		return
	}
	if err = startInstaller(installerPath); err != nil {
		m.fail(err)
		return
	}
	m.requestShutdown()
}

// checkWindowsInstallBytes 以整 MB 向下取整，空间差一个字节也要提醒清理后再更新。
func checkWindowsInstallBytes(volume string, available uint64) error {
	const minimumMB = 2048
	freeMB := available >> 20
	if freeMB < minimumMB {
		return fmt.Errorf("%s 盘空间不足。当前可用 %d MB，更新至少需要 2 GB，请再清理 %d MB 后重试。", strings.TrimSuffix(volume, ":"), freeMB, minimumMB-freeMB)
	}
	return nil
}

// download 把更新包保存到本地数据目录，并持续更新下载进度。
func (m *Manager) download(ctx context.Context, request Request) (string, error) {
	updatesDir := filepath.Join(m.dataDir, "app-updates")
	if err := os.MkdirAll(updatesDir, 0o755); err != nil {
		return "", fmt.Errorf("创建更新下载目录失败：%w", err)
	}
	packagePath := filepath.Join(updatesDir, packageName(request.URL, request.TargetVersion))
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, request.URL, nil)
	if err != nil {
		return "", fmt.Errorf("创建更新下载请求失败：%w", err)
	}
	response, err := m.http.Do(httpRequest)
	if err != nil {
		return "", fmt.Errorf("下载本地程序更新包失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("下载本地程序更新包失败，状态码：%d", response.StatusCode)
	}
	tempPath := packagePath + ".tmp"
	file, err := os.Create(tempPath)
	if err != nil {
		return "", fmt.Errorf("创建更新包文件失败：%w", err)
	}
	reader := &progressReader{
		reader: response.Body, total: response.ContentLength,
		onProgress: func(received int64, total int64) {
			m.update(func(progress *Progress) {
				progress.Stage = "download"
				progress.Message = "正在下载本地程序更新包"
				progress.Received = received
				progress.Total = total
				progress.PackagePath = packagePath
				progress.Percent = downloadPercent(received, total)
			})
		},
	}
	_, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tempPath)
		if copyErr != nil {
			return "", fmt.Errorf("保存更新包失败：%w", copyErr)
		}
		return "", fmt.Errorf("关闭更新包失败：%w", closeErr)
	}
	_ = os.Remove(packagePath)
	if err = os.Rename(tempPath, packagePath); err != nil {
		_ = os.Remove(tempPath)
		return "", fmt.Errorf("完成更新包下载失败：%w", err)
	}
	return packagePath, nil
}

// fail 保存更新失败进度，供控制台展示和再次重试。
func (m *Manager) fail(err error) {
	m.update(func(progress *Progress) {
		progress.Running = false
		progress.Stage = "failed"
		progress.Message = err.Error()
	})
}

// update 在锁内修改更新进度并刷新更新时间。
func (m *Manager) update(change func(*Progress)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.progress)
	m.progress.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
}

// progressReader 在下载过程中累计字节数并回调进度。
type progressReader struct {
	reader     io.Reader
	received   int64
	total      int64
	onProgress func(int64, int64)
}

// Read 读取网络响应并报告累计进度。
func (r *progressReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	if count > 0 {
		r.received += int64(count)
		if r.onProgress != nil {
			r.onProgress(r.received, r.total)
		}
	}
	return count, err
}

// validateDownloadURL 只允许从 HTTPS 地址下载更新包。
func validateDownloadURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.Scheme != "https" || parsed.User != nil {
		return fmt.Errorf("本地程序更新包下载地址不正确")
	}
	if goruntime.GOOS == "darwin" && !strings.EqualFold(filepath.Ext(parsed.Path), ".pkg") {
		return fmt.Errorf("macOS 更新包必须是 .pkg 安装器")
	}
	return nil
}

// validateSHA256 检查更新包必须提供完整 SHA256。
func validateSHA256(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) != sha256.Size*2 {
		return fmt.Errorf("本地程序更新包缺少完整 SHA256")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("本地程序更新包 SHA256 格式不正确")
	}
	return nil
}

// verifySHA256 校验更新包内容与云端下发的摘要一致。
func verifySHA256(path string, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		return err
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != strings.ToLower(strings.TrimSpace(expected)) {
		return fmt.Errorf("SHA256 不一致")
	}
	return nil
}

// packageName 生成不含路径字符的更新包文件名。
func packageName(downloadURL string, targetVersion string) string {
	parsed, _ := url.Parse(downloadURL)
	extension := strings.ToLower(filepath.Ext(parsed.Path))
	if extension == "" {
		if goruntime.GOOS == "windows" {
			extension = ".exe"
		} else {
			extension = ".pkg"
		}
	}
	versionText := strings.TrimSpace(targetVersion)
	if versionText == "" {
		versionText = strconv.FormatInt(time.Now().Unix(), 10)
	}
	versionText = strings.NewReplacer("/", "-", "\\", "-", ":", "-", " ", "-").Replace(versionText)
	return "goodhr-local-agent-update-" + versionText + extension
}

// downloadPercent 把下载字节数转换为 5 到 95 的进度。
func downloadPercent(received int64, total int64) int {
	if total <= 0 {
		return 10
	}
	return min(95, 5+int(received*90/total))
}

// compareVersion 比较点分版本，左侧更高返回 1，右侧更高返回 -1。
func compareVersion(left string, right string) int {
	leftParts := versionParts(left)
	rightParts := versionParts(right)
	for index := 0; index < max(len(leftParts), len(rightParts)); index++ {
		leftValue := partAt(leftParts, index)
		rightValue := partAt(rightParts, index)
		if leftValue > rightValue {
			return 1
		}
		if leftValue < rightValue {
			return -1
		}
	}
	return 0
}

// versionParts 把版本号解析为可比较的数字片段。
func versionParts(value string) []int {
	rawParts := strings.Split(strings.TrimPrefix(strings.TrimSpace(value), "v"), ".")
	result := make([]int, 0, len(rawParts))
	for _, raw := range rawParts {
		end := 0
		for end < len(raw) && raw[end] >= '0' && raw[end] <= '9' {
			end++
		}
		number, _ := strconv.Atoi(raw[:end])
		result = append(result, number)
	}
	return result
}

// partAt 安全返回版本片段，不存在时返回零。
func partAt(parts []int, index int) int {
	if index < 0 || index >= len(parts) {
		return 0
	}
	return parts[index]
}

// startInstaller 使用当前系统默认安装方式打开更新包。
func startInstaller(packagePath string) error {
	switch goruntime.GOOS {
	case "darwin":
		// 等安装器收到打开请求后再退出 Agent，避免 ZIP 仅被解压或启动请求尚未送达。
		return exec.Command("/usr/bin/open", packagePath).Run()
	case "windows":
		executable, err := os.Executable()
		if err != nil {
			return fmt.Errorf("没能确认原安装目录，请重试更新：%w", err)
		}
		script := windowsInstallerScript(packagePath, filepath.Dir(executable), os.Getpid())
		return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script).Start()
	default:
		return fmt.Errorf("当前系统暂不支持自动启动本地程序安装器")
	}
}

// windowsInstallerScript 等待主程序完整退出后再原位升级，注册表缺少旧记录时也不能自动改盘。
func windowsInstallerScript(packagePath, installDir string, parentPID int) string {
	escapedPath := strings.ReplaceAll(packagePath, "'", "''")
	escapedDir := strings.ReplaceAll(installDir, "'", "''")
	return fmt.Sprintf(
		"$deadline=(Get-Date).AddSeconds(180); "+
			"while (Get-Process -Id %d -ErrorAction SilentlyContinue) { "+
			"if ((Get-Date) -ge $deadline) { exit 1 }; Start-Sleep -Milliseconds 200 }; "+
			"Start-Process -FilePath '%s' -ArgumentList '/SILENT','/NORESTART','/DIR=\"%s\"'",
		parentPID, escapedPath, escapedDir,
	)
}
