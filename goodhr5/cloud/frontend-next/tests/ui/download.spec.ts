/** 文件作用说明：用合成公开配置验证下载分区、近期更新、展开历史和无脚本预渲染内容。 */
import { test, expect } from "@playwright/test";
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";

const fixtureOrigin = `http://127.0.0.1:${process.env.DOWNLOAD_FIXTURE_PORT || "5239"}`;

/** setFirefoxReleaseMode 切换合成接口的旧签名包或最新临时清单状态。 */
async function setFirefoxReleaseMode(mode: "signed" | "unsigned" | "temporary-unavailable" | "temporary-invalid" | "temporary-pending") {
  const response = await fetch(`${fixtureOrigin}/__test__/firefox-release?mode=${mode}`);
  if (!response.ok) throw new Error(`切换 Firefox 合成配置失败：${response.status}`);
}

test("下载入口分区，更新记录默认三条并可展开收起", async ({ page }) => {
  await setFirefoxReleaseMode("signed");
  await page.goto("/download");
  const local = page.locator("#local-agent");
  const extension = page.locator("#browser-extension");
  const installGuide = page.getByRole("dialog", {
    name: "安装浏览器插件",
    exact: true,
  });
  const windowsGuide = page.getByRole("dialog", {
    name: "安装 Windows 版 GoodHR",
    exact: true,
  });
  const macGuide = page.getByRole("dialog", {
    name: "安装 macOS 版 GoodHR",
    exact: true,
  });
  const history = page.getByRole("region", { name: "本地程序更新记录", exact: true });
  await expect(local.getByRole("heading", { name: "本地程序下载", exact: true, level: 1 })).toBeVisible();
  await expect(page.getByRole("heading", { name: "下载并安装 GoodHR", exact: true })).toHaveCount(0);
  await expect(page.getByRole("navigation", { name: "下载分类", exact: true })).toHaveCount(0);
  const windowsCard = local.locator(".public-panel").filter({ hasText: "Windows" });
  const windowsIconBox = await windowsCard.locator(".anticon-windows").boundingBox();
  const windowsTitleBox = await windowsCard.getByRole("heading", { name: "Windows", exact: true }).boundingBox();
  expect(windowsIconBox).not.toBeNull();
  expect(windowsTitleBox).not.toBeNull();
  expect(Math.abs((windowsIconBox!.y + windowsIconBox!.height / 2) - (windowsTitleBox!.y + windowsTitleBox!.height / 2))).toBeLessThan(4);
  expect((await windowsCard.boundingBox())!.height).toBeLessThan(220);
  const windowsDownload = windowsCard.getByRole("link", { name: "下载安装程序", exact: true });
  await expect(windowsDownload).toHaveAttribute("href", "https://example.invalid/goodhr-windows.zip");
  await windowsDownload.click();
  await expect(windowsGuide).toBeVisible();
  const picture = windowsGuide.getByRole("img", { name: "Windows 已保护你的电脑提示示意图" });
  await expect(picture).toHaveAttribute("src", "/assets/help/windows-install-guide.jpg");
  await picture.click();
  await expect(page.locator(".ant-image-preview:focus-within")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.locator(".ant-image-preview")).toBeHidden();
  await expect(windowsGuide).toContainText("360、安全管家");
  await expect(windowsGuide).toContainText("直接打开下载好的压缩包");
  await expect(windowsGuide).toContainText("双击安装程序");
  await expect(windowsGuide).toContainText("无需先解压");
  await expect(windowsGuide).toContainText("联系作者协助");
  await expect(windowsGuide.getByRole("link", { name: "下载 Windows 版", exact: true })).toHaveAttribute("href", "https://example.invalid/goodhr-windows.zip");
  await windowsGuide.getByRole("button", { name: "先不下载", exact: true }).click();
  await expect(windowsGuide).not.toBeVisible();
  const macCard = local.locator(".public-panel").filter({ hasText: "macOS" });
  const macDownload = macCard.getByRole("link", { name: "下载安装程序", exact: true });
  await expect(macDownload).toHaveAttribute("href", "https://example.invalid/goodhr-mac.zip");
  await macDownload.click();
  await expect(macGuide).toBeVisible();
  await expect(macGuide.getByRole("img", { name: "Windows 已保护你的电脑提示示意图" })).toHaveCount(0);
  await expect(macGuide).toContainText("首次打开 macOS 安装包或程序");
  await expect(macGuide).toContainText("移到废纸篓");
  await expect(macGuide).toContainText("系统设置 → 隐私与安全性");
  await expect(macGuide).toContainText("仍要打开");
  await expect(macGuide).toContainText("联系作者协助");
  await expect(macGuide.getByRole("link", { name: "下载 macOS 版", exact: true })).toHaveAttribute("href", "https://example.invalid/goodhr-mac.zip");
  await macGuide.getByRole("button", { name: "先不下载", exact: true }).click();
  await expect(macGuide).not.toBeVisible();
  await expect(extension.getByRole("heading", { name: "浏览器插件下载", exact: true })).toBeVisible();
  await expect(extension.locator(".public-panel").filter({ has: page.getByRole("heading", { name: "Chrome", exact: true }) })).toContainText("当前版本 1.0.4。");
  await expect(extension.locator(".public-panel").filter({ has: page.getByRole("heading", { name: "Firefox", exact: true }) })).toContainText("当前版本 1.0.16。");
  await expect(extension.getByText(/当前支持：BOSS直聘、猎聘企业端、猎聘猎头端、智联招聘、前程无忧/)).toBeVisible();
  const chromeDownload = extension.getByRole("link", {
    name: "下载 Chrome 插件",
    exact: true,
  });
  await expect(installGuide).not.toBeVisible();
  await expect(chromeDownload).toHaveAttribute(
    "href",
    "/downloads/goodhr-extension-chrome-1.0.4.zip",
  );
  await chromeDownload.click();
  await expect(installGuide).toBeVisible();
  await expect(
    installGuide.getByRole("heading", { name: "安装方法", exact: true }),
  ).toBeVisible();
  await expect(
    installGuide.getByRole("heading", { name: "使用方法", exact: true }),
  ).toBeVisible();
  await expect(installGuide).toContainText("开发者模式");
  await expect(installGuide).toContainText("无需解压");
  await expect(installGuide).toContainText("直接拖到扩展管理页");
  await expect(installGuide).not.toContainText("加载已解压的扩展程序");
  await expect(installGuide).toContainText("登录你的 GoodHR 账号");
  await expect(installGuide).toContainText("当前支持 BOSS直聘、猎聘企业端、猎聘猎头端、智联招聘、前程无忧");
  await expect(installGuide).toContainText("助手会自动识别并打开");
  await expect(installGuide).toContainText("手机号是入库必填项");
  await expect(
    installGuide.getByRole("link", {
      name: "前往插件下载",
      exact: true,
    }),
  ).toHaveAttribute("href", "/downloads/goodhr-extension-chrome-1.0.4.zip");
  await installGuide
    .getByRole("button", { name: "先不安装", exact: true })
    .click();
  await expect(installGuide).not.toBeVisible();
  const firefoxDownload = extension.getByRole("link", {
    name: "下载 Firefox 插件",
    exact: true,
  });
  await expect(firefoxDownload).toHaveAttribute(
    "href",
    `${fixtureOrigin}/zip/goodhr-resume-firefox-unsigned-1.0.16.xpi`,
  );
  await expect(firefoxDownload).toHaveAttribute("download", "");
  await firefoxDownload.click();
  await expect(installGuide).toBeVisible();
  await expect(installGuide).toContainText("GoodHR 自带火狐会自动更新并加载");
  await expect(installGuide).toContainText("about:debugging#/runtime/this-firefox");
  await expect(installGuide).toContainText("临时载入附加组件");
  await expect(installGuide).toContainText("关闭后需重新加载");
  await expect(installGuide).not.toContainText("经过 Mozilla 签名");
  await expect(installGuide.getByRole("link", { name: "下载 Firefox 插件", exact: true })).toHaveAttribute("download", "");
  await installGuide.getByRole("button", { name: "先不安装", exact: true }).click();
  await expect(history.getByRole("article")).toHaveCount(3);
  await expect(history.getByText("synthetic-40", { exact: true })).toBeVisible();
  await expect(history.getByText("synthetic-37", { exact: true })).toHaveCount(0);
  await history.getByRole("button", { name: "展示更多", exact: true }).click();
  await expect(history.getByRole("article")).toHaveCount(40);
  await expect(history.getByText("synthetic-1", { exact: true })).toBeVisible();
  await history.getByRole("button", { name: "收起", exact: true }).click();
  await expect(history.getByRole("article")).toHaveCount(3);
  await expect(history.getByRole("button", { name: "展示更多", exact: true })).toHaveAttribute("aria-expanded", "false");
  mkdirSync(resolve("artifacts/resume-library"), { recursive: true });
  await page.screenshot({ path: resolve("artifacts/resume-library/download-groups.png"), fullPage: true });
});

test("不启用JavaScript时下载入口和近期更新仍有服务端正文", async ({ browser, baseURL }) => {
  await setFirefoxReleaseMode("signed");
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  await page.goto(`${baseURL}/download`);
  await expect(page.locator("#local-agent")).toContainText("Windows");
  const local = page.locator("#local-agent");
  await expect(local.getByRole("link", { name: "下载安装程序", exact: true })).toHaveCount(2);
  await expect(local.getByRole("link", { name: "下载安装程序", exact: true }).first()).toHaveAttribute("href", "https://example.invalid/goodhr-windows.zip");
  await expect(local.getByRole("link", { name: "下载安装程序", exact: true }).nth(1)).toHaveAttribute("href", "https://example.invalid/goodhr-mac.zip");
  const extension = page.locator("#browser-extension");
  await expect(extension).toContainText("Chrome");
  await expect(extension).toContainText("开发者模式");
  await expect(extension).toContainText("无需解压");
  await expect(
    extension.getByRole("link", { name: "下载 Chrome 插件", exact: true }),
  ).toHaveAttribute("href", "/downloads/goodhr-extension-chrome-1.0.4.zip");
  await expect(
    extension.getByRole("link", { name: "下载 Firefox 插件", exact: true }),
  ).toHaveAttribute("href", `${fixtureOrigin}/zip/goodhr-resume-firefox-unsigned-1.0.16.xpi`);
  await expect(extension).toContainText("当前版本 1.0.16。");
  await expect(page.getByRole("article")).toHaveCount(3);
  await expect(page.getByRole("heading", { name: "synthetic-40", exact: true })).toBeVisible();
  await context.close();
});

test("旧签名通道不可用时仍下载新版临时 Firefox 包", async ({ page }) => {
  await setFirefoxReleaseMode("unsigned");
  try {
    await page.goto("/download");
    const extension = page.locator("#browser-extension");
    await expect(extension).toContainText("当前版本 1.0.16。");
    await expect(extension.getByRole("link", { name: "下载 Firefox 插件", exact: true })).toHaveAttribute("href", `${fixtureOrigin}/zip/goodhr-resume-firefox-unsigned-1.0.16.xpi`);
  } finally {
    await setFirefoxReleaseMode("signed");
  }
});

test("最新 Firefox 清单失效时明确停用下载，不退回旧签名版本", async ({ page }) => {
  try {
    // 先完成路由编译与正常读取，五秒预算只验证后续外部清单故障时的页面降级。
    await setFirefoxReleaseMode("signed");
    await page.goto("/download");
    for (const mode of ["temporary-unavailable", "temporary-invalid", "temporary-pending"] as const) {
      await setFirefoxReleaseMode(mode);
      await page.goto("/download", { timeout: 5000 });
      const extension = page.locator("#browser-extension");
      await expect(extension).toContainText("暂时没读到最新插件，请稍后重试。");
      await expect(extension.getByRole("link", { name: "下载 Firefox 插件", exact: true })).toHaveCount(0);
      await expect(extension).not.toContainText("当前版本 1.0.3。");
      await expect(extension.getByText("正在准备中", { exact: true })).toBeVisible();
      if (mode === "temporary-pending") {
        mkdirSync(resolve("artifacts/resume-library"), { recursive: true });
        await page.screenshot({ path: resolve("artifacts/resume-library/download-firefox-timeout.png"), fullPage: true });
      }
    }
  } finally {
    await setFirefoxReleaseMode("signed");
  }
});

// 使用空文件响应拦截合成下载，验证未登录、取消、重复点击以及统计失败时仍会下载。
for (const loggedIn of [true, false]) {
  test.describe(loggedIn ? "已登录" : "访客", () => {
    if (loggedIn) test.use({ storageState: { cookies: [], origins: [{
      origin: new URL(process.env.UI_TEST_BASE_URL || "http://127.0.0.1:5190").origin,
      localStorage: [{ name: "goodhr5_access_token", value: "download-synthetic" }],
    }] } });
    test("只在确认下载桌面安装包时按次上报", async ({ page }) => {
      let clicks = 0;
      await page.route("**/api/statistics/download-click", async (route) => {
        const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "authorization,content-type", "access-control-allow-methods": "POST,OPTIONS" };
        if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
        expect(route.request().method()).toBe("POST");
        expect(route.request().headers().authorization).toBe("Bearer download-synthetic");
        clicks++;
        await route.fulfill({ status: clicks === 1 ? 503 : 204, headers });
      });
      await page.route("https://example.invalid/**", (route) => route.fulfill({
        status: 200, headers: { "content-disposition": "attachment; filename=test.zip" }, body: "test",
      }));
      await page.goto("/download");
      const buttons = page.locator("#local-agent").getByRole("link", { name: "下载安装程序" });
      await buttons.first().click();
      await page.getByRole("button", { name: "先不下载" }).click();
      await expect(page.getByRole("dialog")).not.toBeVisible();
      expect(clicks).toBe(0);
      for (const platform of ["Windows", "macOS"]) {
        await buttons.nth(platform === "Windows" ? 0 : 1).click();
        const confirm = page.getByRole("link", { name: `下载 ${platform} 版` });
        await expect(confirm).toBeVisible();
        const before = clicks;
        for (let attempt = 1; attempt <= 2; attempt++) {
          const download = page.waitForEvent("download");
          await confirm.click();
          await (await download).delete();
          await expect.poll(() => clicks).toBe(loggedIn ? before + attempt : 0);
        }
        await page.getByRole("button", { name: "先不下载" }).click();
        await expect(page.getByRole("dialog")).not.toBeVisible();
      }
      expect(clicks).toBe(loggedIn ? 4 : 0);
    });
  });
}
