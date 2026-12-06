// Package runtime 文件作用：把双档窗口能力装入受支持的 Camoufox 浏览器界面资源。
package runtime

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

//go:embed fixed_window.sys.mjs
var fixedWindowModule []byte

const fixedWindowResource = "modules/GoodHRWindow.sys.mjs"
const fixedWindowImport = `ChromeUtils.importESModule("resource:///modules/GoodHRWindow.sys.mjs")`

// EnsureCamoufoxFixedWindow 在浏览器界面和 Playwright 的原生新窗口入口启用固定尺寸。
func EnsureCamoufoxFixedWindow(camoufoxDir string) error {
	if camoufoxDir == "" {
		return fmt.Errorf("Camoufox 目录为空")
	}
	resources := camoufoxResourceDir(camoufoxDir)
	browserArchive := filepath.Join(resources, "browser", "omni.ja")
	if _, err := os.Stat(browserArchive); os.IsNotExist(err) {
		return nil // 简化的历史运行组件检测夹具没有完整浏览器界面。
	}
	browserPatches := []fixedWindowPatch{
		{"modules/BrowserWindowTracker.sys.mjs", "    let win = Services.ww.openWindow(",
			"    windowFeatures = " + fixedWindowImport + ".fixedWindowFeatures(windowFeatures);\n    let win = Services.ww.openWindow("},
		{"modules/BrowserGlue.sys.mjs", "!Services.prefs.getBoolPref(\"browser.startup.blankWindow\", false)",
			"Services.env.exists(\"GOODHR_FIXED_WINDOW_REPORT\") ||\n      !Services.prefs.getBoolPref(\"browser.startup.blankWindow\", false)"},
		{"chrome/browser/content/browser/browser-init.js", "    window.resizeTo(1280, 1040);",
			"    if (!" + fixedWindowImport + ".applyFixedWindow(window)) {\n      window.resizeTo(1280, 1040);\n    }"},
	}
	if err := installFixedWindowResources(browserArchive, browserPatches, true); err != nil {
		return err
	}
	return installFixedWindowResources(filepath.Join(resources, "omni.ja"), []fixedWindowPatch{
		{nativeRegistryResource, "const features = \"chrome,dialog=no,all\";",
			"const features = " + fixedWindowImport + ".fixedWindowFeatures(\"chrome,dialog=no,all\");"},
	}, false)
}

type fixedWindowPatch struct{ name, before, after string }

// installFixedWindowResources 先核对唯一原始锚点，仅在内容变化时原子更新归档。
func installFixedWindowResources(path string, patches []fixedWindowPatch, addModule bool) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer reader.Close()
	entries := make(map[string]*zip.File, len(reader.File))
	for _, file := range reader.File {
		entries[file.Name] = file
	}
	replacements := map[string][]byte{}
	for _, patch := range patches {
		content, pending := replacements[patch.name]
		if !pending {
			content, err = readFixedWindowResource(entries[patch.name])
			if err != nil {
				return fmt.Errorf("读取浏览器窗口资源 %s 失败：%w", patch.name, err)
			}
		}
		if bytes.Count(content, []byte(patch.after)) == 1 {
			continue
		}
		if bytes.Count(content, []byte(patch.before)) != 1 {
			return fmt.Errorf("当前浏览器窗口资源无法识别：%s", patch.name)
		}
		replacements[patch.name] = bytes.Replace(content, []byte(patch.before), []byte(patch.after), 1)
	}
	if addModule {
		var installed []byte
		if file := entries[fixedWindowResource]; file != nil {
			installed, err = readFixedWindowResource(file)
			if err != nil {
				return err
			}
		}
		if !bytes.Equal(installed, fixedWindowModule) {
			replacements[fixedWindowResource] = fixedWindowModule
		}
	}
	if len(replacements) == 0 {
		return nil
	}
	if err := reader.Close(); err != nil {
		return err
	}
	return replaceBrowserArchiveResources(path, replacements)
}

// readFixedWindowResource 读出待核对的单个浏览器界面资源。
func readFixedWindowResource(file *zip.File) ([]byte, error) {
	if file == nil {
		return nil, os.ErrNotExist
	}
	stream, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	return io.ReadAll(stream)
}
