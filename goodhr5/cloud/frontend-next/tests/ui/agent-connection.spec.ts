/** 本文件用合成的健康检查与下载接口验证登录前不探测本地程序及官网 Windows 安装教程。 */
import { expect, test, type Page } from "@playwright/test";

const windowsPicture = "Windows 已保护你的电脑提示示意图";
const loginNotice = "未检测到本地程序启动";

/** mockConnection 隔离本机探测、官网安装包与登录接口，禁止向真实服务提交会话。 */
async function mockConnection(page: Page) {
  const state = { checks: 0, binds: 0, tracked: 0, updateRequests: 0 };
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*", "access-control-allow-methods": "*" };
    if (req.method() === "OPTIONS") return route.fulfill({status:204, headers});
    if (url.hostname !== "127.0.0.1" && url.hostname !== "localhost") return route.abort();
    if (url.pathname === "/health") {
      state.checks++;
      return route.abort("connectionrefused");
    }
    if (url.pathname === "/api/system/local-agent-updates") state.updateRequests++;
    if (url.pathname.includes("/session/")) state.binds++;
    if (url.pathname.endsWith("/download-click")) state.tracked++;
    if (url.pathname.startsWith("/api/")) return route.fulfill({headers,json:{ok:true}});
    return route.continue();
  });
  return state;
}

for (const width of [1440,390]) {
  test(`登录前不探测本地程序，切换登录方式不弹连接提示 ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 920 });
    const state = await mockConnection(page);
    await page.goto("/login");
    await expect(page.getByRole("button", { name: "微信扫码", exact: true })).toBeVisible();
    await page.screenshot({ path: `artifacts/agent-login-${width}.png`, animations: "disabled" });
    for (const method of ["邮箱密码", "邮箱验证码"]) {
      await page.getByRole("button", { name: method, exact: true }).click();
      await expect(page.getByLabel("邮箱", { exact: true })).toBeVisible();
    }
    await page.getByRole("button", { name: "微信扫码", exact: true }).click();
    await expect(page.getByRole("dialog", { name: loginNotice })).toHaveCount(0);
    await expect(page.getByRole("dialog", { name: "本地程序未连接" })).toHaveCount(0);
    expect(state).toEqual({ checks: 0, binds: 0, tracked: 0, updateRequests: 0 });
  });

  test(`官网 Windows 安装原图与下载按钮 ${width}px`,async({page})=>{
    await page.setViewportSize({width,height:width===390?844:920});
    await mockConnection(page);
    await page.goto("/download");
    await page.locator("#local-agent").getByRole("link",{name:"下载安装程序",exact:true}).first().click();
    const dialog=page.getByRole("dialog",{name:"安装 Windows 版 GoodHR"});
    await expect(dialog).toHaveCSS("transform","none");
    await expect(dialog.getByRole("img",{name:windowsPicture})).toBeInViewport();
    await expect(dialog.getByRole("link",{name:"下载 Windows 版"})).toBeInViewport();
    await page.screenshot({path:`artifacts/windows-guide-${width}.png`,animations:"disabled"});
  });
}
