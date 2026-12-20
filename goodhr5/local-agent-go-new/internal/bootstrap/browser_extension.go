// 文件作用：保留 Firefox 冷启动占用检查，暂停准备简历插件。
package bootstrap

import (
	"context"
	"fmt"
	"log"

	"goodhr5/local-agent-go-new/internal/browser/client"
	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/config"
	"goodhr5/local-agent-go-new/internal/profile"
	"goodhr5/local-agent-go-new/internal/runtime/browserextension"
)

// firefoxBeforeStart 新窗口仍需检查旧窗口占用，不访问插件更新服务。
func firefoxBeforeStart(cfg config.Config) client.BeforeBrowserStart {
	return func(ctx context.Context, request contract.BrowserStartRequest) (contract.BrowserStartRequest, error) {
		if err := profile.AssertFirefoxProfilesIdle(cfg.ProfilesDir); err != nil {
			return request, fmt.Errorf("浏览器窗口还留着，请先关闭后再打开：%w", err)
		}
		// 恢复扩展时重新启用原入口，并移除下面的空路径处理。
		// return prepareFirefoxExtension(ctx, cfg, request)
		request.ExtensionPaths = nil
		return request, nil
	}
}

// prepareFirefoxExtension 保留原简历助手校验和下载流程，供恢复扩展时使用。
func prepareFirefoxExtension(ctx context.Context, cfg config.Config, request contract.BrowserStartRequest) (contract.BrowserStartRequest, error) {
	destination, err := browserextension.ManagedFirefoxDestination(cfg.ExtensionsDir)
	if err != nil {
		return request, err
	}
	result, err := browserextension.PrepareFirefoxTemporary(ctx, browserextension.Options{CloudBaseURL: cfg.CloudURL, DestinationDir: destination})
	if err != nil {
		return request, fmt.Errorf("简历插件暂时没准备好，请检查网络后重新打开浏览器：%w", err)
	}
	request.ExtensionPaths = browserextension.WithManagedFirefoxPath(request.ExtensionPaths, result.Directory)
	log.Printf("event=firefox_extension_ready version=%q cached=%t already_current=%t", result.Version, result.UsedCached, result.AlreadyCurrent)
	return request, nil
}
