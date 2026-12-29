/** 本文件用合成的健康检查与下载接口验证登录提示、直接下载、二维码及 Windows 安装教程。 */
import { expect, test, type Page } from "@playwright/test";

const permission = "Chrome 设备上的应用权限开关位置";
const windowsPicture = "Windows 已保护你的电脑提示示意图";
const loginNotice = "未检测到本地程序启动";

/** mockConnection 隔离本机探测、官网安装包与登录接口，禁止向真实服务提交会话。 */
async function mockConnection(page: Page, readyAt: number) {
  const state = { checks: 0, binds: 0, tracked: 0, readyAt };
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*", "access-control-allow-methods": "*" };
    if (req.method() === "OPTIONS") return route.fulfill({status:204, headers});
    if (url.hostname === "example.invalid") return route.fulfill({body:"mock",headers:{"content-disposition":'attachment; filename="demo.zip"'}});
    if (url.hostname !== "127.0.0.1" && url.hostname !== "localhost") return route.abort();
    if (url.pathname === "/health") {
      state.checks++;
      if (state.checks < state.readyAt) return route.abort("connectionrefused");
      return route.fulfill({headers,json:{ok:true}});
    }
    if (url.pathname === "/api/system/local-agent-updates") return route.fulfill({headers,json:{local_agent:[
      {version:"mac",url_mac:"https://example.invalid/mac.pkg"},
      {version:"win",url_win:"https://example.invalid/win.zip"},
    ]}});
    if (url.pathname.includes("/session/")) state.binds++;
    if (url.pathname.endsWith("/download-click")) state.tracked++;
    if (url.pathname.startsWith("/api/")) return route.fulfill({headers,json:{ok:true}});
    return route.continue();
  });
  return state;
}

for (const width of [1440,390]) {
  test(`登录页两次失败再提示，分步查看、下载和重试 ${width}px`,async({page})=>{
    await page.setViewportSize({width,height:width===390?844:920});
    const state=await mockConnection(page,4);
    await page.goto("/login");
    const modal=page.getByRole("dialog",{name:loginNotice});
    await expect.poll(()=>state.checks).toBe(1);
    await expect(modal).toBeHidden();
    await expect(modal).toBeVisible();
    expect(state.checks).toBe(2);
    await expect(modal.getByRole("img",{name:permission})).toHaveCount(0);
    await expect(modal.getByRole("img",{name:"GoodHR 作者微信二维码"})).toHaveCount(0);
    await expect(modal).toHaveCSS("transform","none");
    await page.screenshot({path:`artifacts/agent-login-${width}.png`,animations:"disabled"});
    await modal.getByRole("radio",{name:/已下载/}).click();
    await expect(modal.getByRole("img",{name:permission})).toBeVisible();
    await page.screenshot({path:`artifacts/agent-installed-${width}.png`,animations:"disabled"});
    await modal.getByRole("radio",{name:/未下载/}).click();
    await expect(modal.getByRole("img",{name:permission})).toHaveCount(0);
    const win=modal.getByRole("link",{name:"下载 Windows 版"});
    await expect(win).toHaveAttribute("href","https://example.invalid/win.zip");
    await expect(modal.getByRole("link",{name:"下载 macOS 版"})).toHaveAttribute("href","https://example.invalid/mac.pkg");
    const download=page.waitForEvent("download");
    await win.click();
    expect((await download).suggestedFilename()).toBe("demo.zip");
    await expect(modal.getByRole("img",{name:windowsPicture})).toBeVisible();
    await page.screenshot({path:`artifacts/agent-download-${width}.png`,animations:"disabled"});
    await modal.getByRole("button",{name:/还是无法解决/}).click();
    await expect(modal.getByRole("img",{name:"GoodHR 作者微信二维码"})).toBeVisible();
    await page.screenshot({path:`artifacts/agent-contact-${width}.png`,animations:"disabled"});
    const retry=modal.getByRole("button",{name:"重新检测"});
    await retry.click();
    await expect(modal.getByText(/这次还没连上/)).toBeVisible();
    await retry.click();
    await expect(modal).toBeHidden();
    expect(state.checks).toBe(4);
    expect(state.binds).toBe(0);
    expect(state.tracked).toBe(0);
  });

  test(`官网 Windows 安装原图与下载按钮 ${width}px`,async({page})=>{
    await page.setViewportSize({width,height:width===390?844:920});
    await mockConnection(page,1);
    await page.goto("/download");
    await page.locator("#local-agent").getByRole("link",{name:"下载安装程序",exact:true}).first().click();
    const dialog=page.getByRole("dialog",{name:"安装 Windows 版 GoodHR"});
    await expect(dialog).toHaveCSS("transform","none");
    await expect(dialog.getByRole("img",{name:windowsPicture})).toBeInViewport();
    await expect(dialog.getByRole("link",{name:"下载 Windows 版"})).toBeInViewport();
    await page.screenshot({path:`artifacts/windows-guide-${width}.png`,animations:"disabled"});
  });
}

test("第二次探测成功不弹窗，登录前不绑定本地账号", async ({page})=>{
  const state=await mockConnection(page,2);
  await page.goto("/login");
  await expect.poll(()=>state.checks).toBe(2);
  await page.getByRole("button",{name:"邮箱密码",exact:true}).click();
  await expect(page.getByRole("dialog",{name:loginNotice})).toBeHidden();
  expect(state.binds).toBe(0);
});

test("两次失败仍可选择先登录",async({page})=>{
  const state=await mockConnection(page,99);
  await page.goto("/login");
  await page.getByRole("button",{name:"先登录",exact:true}).click();
  await page.getByRole("button",{name:"邮箱密码",exact:true}).click();
  await expect(page.getByLabel("邮箱",{exact:true})).toBeVisible();
  expect(state.checks).toBe(2);
});

test.describe("Mac 访客", () => {
  test.use({ userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)" });
  test("默认只显示 Mac 说明，切换到 Windows 下载时才出现原图", async ({ page }) => {
    await mockConnection(page, 99);
    await page.goto("/login");
    const modal = page.getByRole("dialog", { name: loginNotice });
    await modal.getByRole("radio", { name: /未下载/ }).click();
    await expect(modal.getByText(/应用程序/)).toBeVisible();
    const picture = modal.getByRole("img", { name: windowsPicture });
    await expect(picture).toHaveCount(0);
    const download = page.waitForEvent("download");
    await modal.getByRole("link", { name: "下载 Windows 版" }).click();
    await (await download).delete();
    await expect(picture).toBeVisible();
  });
});
