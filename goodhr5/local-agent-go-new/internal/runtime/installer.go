// Package runtime 文件作用：预检磁盘并下载、校验、安装 Camoufox、Node 和本地 OCR。
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// StartInstall 校验清单并在后台安装当前平台的运行组件。
func (m *Manager) StartInstall(manifest Manifest) (Status, error) {
	if !m.installMu.TryLock() {
		return m.Status(), fmt.Errorf("运行组件正在更新中，请等它忙完这一轮")
	}
	if !manifestHasAssets(manifest) {
		m.installMu.Unlock()
		return m.Status(), fmt.Errorf("运行组件下载配置为空")
	}
	if err := m.validateStartupManualManifest(manifest); err != nil {
		m.installMu.Unlock()
		return m.Status(), err
	}
	m.setInstallProgress(InstallProgress{
		Running: true, Stage: "queued", Message: "运行组件更新已开始", Percent: 1,
	})
	go func() {
		defer m.installMu.Unlock()
		if err := m.install(context.Background(), manifest); err != nil {
			progress := m.InstallProgress()
			log.Printf("[运行组件] 安装失败 platform=%s component=%s stage=%s percent=%d runtime_dir=%s err=%v", platformKey(), progress.Component, progress.Stage, progress.Percent, m.runtimeDir, err)
			progress.Running, progress.Stage, progress.Message = false, "failed", err.Error()
			m.setInstallProgress(progress)
			return
		}
		m.ensureCamoufoxInterface()
		m.configureWorkerEnvironment()
		m.InvalidateSystemRuntimeStatus()
		if err := m.completeStartupCamoufoxSync(); err != nil {
			m.failStartupCamoufoxSync(err)
			return
		}
		m.setInstallProgress(InstallProgress{
			Running: false, Stage: "installed", Message: "运行组件安装完成", Percent: 100,
		})
	}()
	return m.Status(), nil
}

// install 手动修复沿用本次账号连接取得的 OCR 配置，不接受网页指定的 OCR 下载地址。
func (m *Manager) install(ctx context.Context, manifest Manifest) error {
	return m.installRequired(ctx, manifest.Camoufox[platformKey()], manifest.NodeRuntime[platformKey()], false, nil)
}

type installStep struct {
	component, label, target string
	asset                    Asset
}

// installRequired 汇总本轮真正缺少的组件。启动更新和手动修复都先查空间，再关闭旧浏览器或下载。
func (m *Manager) installRequired(ctx context.Context, browser, node Asset, startup bool, beforeInstall func(context.Context) error) error {
	browserVerified := m.startupCamoufoxMatches(browser)
	m.startupMu.Lock()
	ocr := m.startupOCR
	m.startupBrowserVerified = browserVerified
	m.startupMu.Unlock()
	var steps []installStep
	if !browserVerified {
		steps = append(steps, installStep{"camoufox", "Camoufox 浏览器", "camoufox", browser})
	}
	if m.CheckNode() != nil {
		steps = append(steps, installStep{"node_runtime", "Node 运行环境", "node", node})
	}
	if !m.OCRInstalled() {
		steps = append(steps, installStep{"ocr", "本地文字识别（OCR）", "ocr", ocr})
	}
	if len(steps) == 0 {
		return nil
	}
	var required uint64
	for _, step := range steps {
		if strings.TrimSpace(step.asset.URL) == "" {
			m.setInstallProgress(InstallProgress{Running: true, Component: step.component, Stage: "check"})
			return fmt.Errorf("%s缺少当前系统 %s 的下载配置，请检查云端组件设置后重试", step.label, platformKey())
		}
		required += installBudget(step.component, platformKey())
	}
	m.setInstallProgress(InstallProgress{Running: true, Stage: "space", Message: "正在检查安装目录的可用空间"})
	if err := m.checkRuntimeSpace(required); err != nil {
		return err
	}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.setInstallProgress(InstallProgress{Running: true, Component: step.component, Stage: "check", Message: "正在检查" + step.label})
		if startup && step.component == "camoufox" {
			if beforeInstall == nil {
				return fmt.Errorf("还缺少安全关闭旧浏览器的步骤，请重新连接本地程序")
			}
			if err := beforeInstall(ctx); err != nil {
				return err
			}
		}
		if err := m.installAsset(ctx, step.component, step.label, step.target, step.asset); err != nil {
			return err
		}
		if step.component == "camoufox" {
			m.startupMu.Lock()
			m.startupBrowserVerified = true
			m.startupMu.Unlock()
		}
	}
	return nil
}

// installAsset 下载并原地安装全部组件，验证成功后记录相对路径，不移动或覆盖旧组件目录。
func (m *Manager) installAsset(ctx context.Context, component string, label string, targetName string, asset Asset) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if component == "camoufox" && m.StartupCamoufoxSyncPending() && strings.TrimSpace(os.Getenv("CAMOUFOX_BINARY_PATH")) != "" && !m.startupCamoufoxMatches(asset) {
		return fmt.Errorf("启动参数固定了旧浏览器路径，请重新启动本地程序后再更新")
	}
	// 同版本的 Apple/Intel 包内容不同；旧记录缺少摘要时也必须重新安装。
	if current, ok := m.loadVersions()[component]; ok &&
		strings.TrimSpace(current.Version) == strings.TrimSpace(asset.Version) &&
		validateSHA256(asset.SHA256) == nil &&
		strings.EqualFold(strings.TrimSpace(current.SHA256), strings.TrimSpace(asset.SHA256)) &&
		m.reusableInstalledComponent(component) {
		m.setInstallProgress(InstallProgress{
			Running: true, Component: component, Stage: "skipped",
			Message: label + "已经是当前版本", Percent: 95,
		})
		return nil
	}
	if err := validateAssetURL(asset.URL); err != nil {
		return fmt.Errorf("%s下载地址不正确：%w", label, err)
	}
	if err := validateSHA256(asset.SHA256); err != nil {
		return fmt.Errorf("%s校验值不正确：%w", label, err)
	}
	if err := m.checkRuntimeSpace(installBudget(component, platformKey())); err != nil {
		return err
	}
	downloadsDir := filepath.Join(m.runtimeDir, "downloads")
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		return fmt.Errorf("创建运行组件下载目录失败：%w", err)
	}
	archivePath := filepath.Join(downloadsDir, archiveName(asset.URL, targetName))
	m.setInstallProgress(InstallProgress{
		Running: true, Component: component, Stage: "download",
		Message: "正在下载" + label, Percent: 5,
	})
	if err := m.downloadAsset(ctx, component, label, asset.URL, archivePath); err != nil {
		return err
	}
	defer os.Remove(archivePath)
	m.setInstallProgress(InstallProgress{
		Running: true, Component: component, Stage: "verify",
		Message: "正在校验" + label, Percent: 65,
	})
	if err := verifySHA256(archivePath, asset.SHA256); err != nil {
		return fmt.Errorf("%s校验失败：%w", label, err)
	}
	if err := m.checkExtractionSpace(archivePath, component); err != nil {
		return fmt.Errorf("%s解压前检查失败：%w", label, err)
	}
	m.setInstallProgress(InstallProgress{
		Running: true, Component: component, Stage: "extract",
		Message: "正在解压" + label, Percent: 75,
	})
	directoryPattern := targetName + "-runtime-*"
	stagingDir, err := os.MkdirTemp(m.runtimeDir, directoryPattern)
	if err != nil {
		return fmt.Errorf("创建%s临时目录失败：%w", label, err)
	}
	keepDirectory := false
	defer func() {
		if !keepDirectory {
			_ = os.RemoveAll(stagingDir)
		}
	}()
	if err = extractArchive(archivePath, stagingDir, func(written int64, total int64) {
		progress := InstallProgress{
			Running: true, Component: component, Stage: "extract",
			Message: fmt.Sprintf("正在解压%s（已写入 %d MB）", label, written/1024/1024),
			Percent: 75,
		}
		if total > 0 {
			progress.Percent = min(95, 75+int(written*20/total))
		}
		m.setInstallProgress(progress)
	}); err != nil {
		return fmt.Errorf("解压%s失败：%w", label, err)
	}
	sourceDir := installRoot(stagingDir, component)
	m.setInstallProgress(InstallProgress{Running: true, Component: component, Stage: "check", Message: "正在检查刚安装的" + label, Percent: 95})
	binaryPath, err := checkExtractedComponent(ctx, component, sourceDir)
	if err != nil {
		return fmt.Errorf("检查刚安装的%s失败（目录：%s）：%w", label, sourceDir, err)
	}
	if component == "camoufox" && m.StartupCamoufoxSyncPending() {
		if err := checkStartupCamoufoxArchitecture(binaryPath, platformKey()); err != nil {
			return fmt.Errorf("刚下载的浏览器架构不匹配：%w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	executablePath, err := filepath.Rel(m.runtimeDir, binaryPath)
	if err != nil {
		return fmt.Errorf("记录%s可执行路径失败：%w", label, err)
	}
	directoryPath, err := filepath.Rel(m.runtimeDir, sourceDir)
	if err != nil {
		return fmt.Errorf("记录%s安装目录失败：%w", label, err)
	}
	if component == "camoufox" {
		if err := m.writeCamoufoxVersionFile(sourceDir, asset.Version); err != nil {
			return fmt.Errorf("保存浏览器版本信息失败：%w", err)
		}
	}
	m.setInstallProgress(InstallProgress{Running: true, Component: component, Stage: "register", Message: "正在记录" + label + "安装结果", Percent: 95})
	if err := ctx.Err(); err != nil {
		return err
	}
	if err = m.saveVersion(component, asset, filepath.ToSlash(executablePath), filepath.ToSlash(directoryPath)); err != nil {
		return fmt.Errorf("保存%s版本记录失败：%w", label, err)
	}
	keepDirectory = true
	m.setInstallProgress(InstallProgress{
		Running: true, Component: component, Stage: "installed",
		Message: label + "安装完成", Percent: 95,
	})
	return nil
}

// downloadAsset 下载单个运行组件并保存到临时文件后原子替换。
func (m *Manager) downloadAsset(ctx context.Context, component string, label string, sourceURL string, targetPath string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return fmt.Errorf("创建%s下载请求失败：%w", label, err)
	}
	client := &http.Client{Timeout: 30 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("下载%s失败：%w", label, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("下载%s失败，状态码：%d", label, response.StatusCode)
	}
	tempPath := targetPath + ".tmp"
	file, err := os.Create(tempPath)
	if err != nil {
		return fmt.Errorf("创建%s下载文件失败：%w", label, err)
	}
	reader := &installProgressReader{
		reader: response.Body, total: response.ContentLength,
		onProgress: func(received int64, total int64) {
			percent := 10
			if total > 0 {
				percent = min(60, 10+int(received*50/total))
			}
			m.setInstallProgress(InstallProgress{
				Running: true, Component: component, Stage: "download",
				Message: "正在下载" + label, Percent: percent, Received: received, Total: total,
			})
		},
	}
	_, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tempPath)
		if copyErr != nil {
			return fmt.Errorf("保存%s失败：%w", label, copyErr)
		}
		return fmt.Errorf("关闭%s下载文件失败：%w", label, closeErr)
	}
	_ = os.Remove(targetPath)
	if err = os.Rename(tempPath, targetPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("完成%s下载失败：%w", label, err)
	}
	return nil
}

// componentInstalled 判断一个组件的关键文件是否已经存在。
func (m *Manager) componentInstalled(component string) bool {
	switch component {
	case "node_runtime":
		return m.CheckNode() == nil
	case "camoufox":
		return fileExists(m.CamoufoxPath())
	case "ocr":
		return m.OCRInstalled()
	default:
		return false
	}
}

// manifestHasAssets 判断清单是否至少配置了一个下载资源。
func manifestHasAssets(manifest Manifest) bool {
	for _, group := range []map[string]Asset{manifest.NodeRuntime, manifest.Camoufox} {
		for _, asset := range group {
			if strings.TrimSpace(asset.URL) != "" {
				return true
			}
		}
	}
	return false
}

// platformKey 返回运行组件清单使用的平台编号。
func platformKey() string {
	switch {
	case goruntime.GOOS == "windows" && goruntime.GOARCH == "amd64":
		return "win-x64"
	case goruntime.GOOS == "darwin" && goruntime.GOARCH == "arm64":
		return "darwin-arm64"
	case goruntime.GOOS == "darwin" && goruntime.GOARCH == "amd64":
		return "darwin-x64"
	default:
		return goruntime.GOOS + "-" + goruntime.GOARCH
	}
}

// validateAssetURL 校验组件下载地址必须使用 HTTPS。
func validateAssetURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.Scheme != "https" || parsed.User != nil {
		return fmt.Errorf("只支持 HTTPS 地址")
	}
	return nil
}

// archiveName 根据下载地址保留支持的压缩包后缀。
func archiveName(sourceURL string, fallback string) string {
	parsed, _ := url.Parse(sourceURL)
	name := filepath.Base(parsed.Path)
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz", ".tgz", ".zip"} {
		if strings.HasSuffix(lower, suffix) {
			return fallback + suffix
		}
	}
	return fallback + ".zip"
}

// verifySHA256 强制校验下载文件的 SHA256。
func verifySHA256(path string, expected string) error {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if err := validateSHA256(expected); err != nil {
		return err
	}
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
	if actual != expected {
		return fmt.Errorf("SHA256 不一致，期望 %s，实际 %s", expected, actual)
	}
	return nil
}

// validateSHA256 检查 SHA256 是否为完整的 64 位十六进制字符串。
func validateSHA256(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) != sha256.Size*2 {
		return fmt.Errorf("必须提供完整 SHA256")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("SHA256 必须是十六进制字符串")
	}
	return nil
}

// installProgressReader 在读取下载内容时回调累计进度。
type installProgressReader struct {
	reader     io.Reader
	received   int64
	total      int64
	onProgress func(int64, int64)
}

// Read 读取组件下载内容并报告进度。
func (r *installProgressReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	if count > 0 {
		r.received += int64(count)
		if r.onProgress != nil {
			r.onProgress(r.received, r.total)
		}
	}
	return count, err
}

// writeCamoufoxVersionFile 按 camoufox-js 约定在组件根目录写入 version.json，缺失时才写入。
func (m *Manager) writeCamoufoxVersionFile(targetDir string, version string) error {
	content := camoufoxVersionJSON(version)
	if content == "" {
		return fmt.Errorf("浏览器版本号为空")
	}
	versionPath := filepath.Join(targetDir, "version.json")
	if fileExists(versionPath) {
		return nil
	}
	return os.WriteFile(versionPath, []byte(content), 0o644)
}

// camoufoxVersionJSON 把清单版本号转换为 camoufox-js version.json 内容，无法解析时返回空字符串。
func camoufoxVersionJSON(version string) string {
	trimmed := strings.TrimSpace(version)
	if trimmed == "" {
		return ""
	}
	release := ""
	if index := strings.Index(trimmed, "-"); index >= 0 {
		release = trimmed[index+1:]
		trimmed = trimmed[:index]
	}
	if release == "" {
		release = "stable"
	}
	payload, err := json.Marshal(map[string]string{"version": trimmed, "release": release})
	if err != nil {
		return ""
	}
	return string(payload)
}
