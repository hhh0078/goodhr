/** 本文件用模拟接口回放浏览器检查卡在零进度、会话失败和进程重启，不会下载真实组件。 */
import { expect, test, type Page } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

const token = "runtime-test-only";
test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [{ name: "goodhr5_access_token", value: token }] }] } });
const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*", "access-control-allow-methods": "*" };
type Phase = "queued" | "checking" | "failed" | "idle" | "download" | "installed";

/** simulateCheck 按请求顺序模拟已启动的 Windows 本地程序与云端清单，记录每次恢复和安装。 */
async function simulateCheck(page: Page, initial: Phase, width = 1366) {
  const fixture = await mockUniformAdmin(page);
  await page.setViewportSize({ width, height: width === 390 ? 844 : 768 });
  const state = {
    phase: initial, syncs: 0, installs: 0, failures: 0, changeAt: 0, afterSync: "installed" as Phase,
    afterInstall: "download" as Phase, errors: fixture.errors,
  };
  const asset = { version: "sample", url: "https://example.invalid/browser.zip", sha256: "a".repeat(64) };
  await page.route("**/api/runtime/config", route => route.fulfill({ headers, json: { config: { runtime_components: {
    camoufox: { win: asset }, node_runtime: { win: asset },
  } } } }));
  await page.route("**/api/v1/cloud/session", route => {
    if (route.request().method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
    expect(route.request().postDataJSON()).toEqual({ token });
    state.syncs++;
    if (state.syncs <= state.failures) return route.fulfill({ headers, status: 503, json: { ok: false, error: { message: "本地程序请求超时，请稍后重试" } } });
    if (state.syncs === state.changeAt) state.phase = state.afterSync;
    return route.fulfill({ headers, json: { ok: true } });
  });
  await page.route("**/api/v1/runtime/status", route => {
    const phase = state.phase;
    const running = phase === "checking" || phase === "download";
    const percent = phase === "download" ? 36 : phase === "installed" ? 100 : phase === "failed" ? 1 : 0;
    const message = phase === "queued" ? "正在等账号连接，随后自动检查浏览器修补包"
      : phase === "failed" ? "浏览器更新清单没读到，请刷新后台重试" : "";
    return route.fulfill({ headers, json: { ok: true, data: {
      agent_version: "6.3.6.1", platform: "win-x64", node_installed: true, camoufox_installed: phase === "installed",
      ocr_installed: true, system_runtime: { required: true, ready: true },
      install_progress: { component: "camoufox", stage: phase === "checking" ? "queued" : phase, running, percent, message },
    } } });
  });
  await page.route("**/api/v1/runtime/install", route => {
    if (route.request().method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
    state.installs++;
    state.phase = state.afterInstall;
    return route.fulfill({ headers, json: { ok: true } });
  });
  return state;
}

/** openInstaller 验证展示的是可理解的检查状态，不再把内部登录同步或零进度显示给用户。 */
async function openInstaller(page: Page) {
  await page.goto("/admin/positions");
  const dialog = page.getByRole("dialog", { name: "准备必要组件" });
  await expect(dialog.getByText("检查中", { exact: true })).toBeVisible();
  await expect(dialog.getByText(/等账号连接|连接后自动安装|0%/)).toHaveCount(0);
  await expect(dialog.getByRole("progressbar")).toHaveCount(0);
  return dialog;
}

test("登录同步失败后重试两次，确认缺浏览器才自动补装一次", async ({ page }, info) => {
  const state = await simulateCheck(page, "queued");
  state.failures = 2;
  state.changeAt = 3;
  state.afterSync = "idle";
  const dialog = await openInstaller(page);
  await expect(dialog).toHaveCSS("transform", "none");
  await page.screenshot({ path: info.outputPath("checking.png"), animations: "disabled" });
  await expect(dialog.getByText("36%", { exact: true })).toBeVisible({ timeout: 16000 });
  expect(state.syncs).toBe(3);
  expect(state.installs).toBe(1);
  state.phase = "installed";
  await expect(dialog).toBeHidden();
  expect(state.errors).toEqual([]);
});

test("启动时本地程序响应较慢，检查时短暂断线仍可自动恢复", async ({ page }) => {
  const state = await simulateCheck(page, "queued");
  state.changeAt = 2;
  let probes = 0;
  await page.route("**/health", async route => {
    probes++;
    if (probes === 1) await new Promise(resolve => setTimeout(resolve, 750));
    if (probes === 3) return route.abort();
    await route.fulfill({ headers, json: { ok: true, ready: true, version: "6.3.6.1" } });
  });
  const dialog = await openInstaller(page);
  await expect(dialog).toBeHidden({ timeout: 16000 });
  await expect(page.getByRole("dialog", { name: "本地程序未连接" })).toHaveCount(0);
  expect(state.syncs).toBe(2);
  expect(probes).toBeGreaterThanOrEqual(4);
  expect(state.installs).toBe(0);
});

test("手机一直等待时停止重试，用户重新检查后复用已装好的浏览器", async ({ page }, info) => {
  const state = await simulateCheck(page, "queued", 390);
  const dialog = await openInstaller(page);
  const retry = dialog.getByRole("button", { name: "重新检查", exact: true });
  await expect(retry).toBeEnabled({ timeout: 15000 });
  await expect(retry).toBeInViewport({ ratio: 1 });
  await expect(dialog.getByText(/本地程序还没开始检查/)).toBeVisible();
  await expect(dialog.getByText(/账号连接|连接后自动安装|杀毒软件/)).toHaveCount(0);
  await page.screenshot({ path: info.outputPath("check-retry-phone.png"), animations: "disabled" });
  await page.waitForTimeout(2100);
  expect(state.syncs).toBe(3);
  state.changeAt = 4;
  await retry.click();
  await expect(dialog).toBeHidden();
  expect(state.installs).toBe(0);
  expect(state.syncs).toBe(4);
});

test("同步连续失败时给出具体原因，允许重试，不会越过校验发起安装", async ({ page }) => {
  const state = await simulateCheck(page, "queued");
  state.failures = 3;
  const dialog = await openInstaller(page);
  await expect(dialog.getByText("本地程序请求超时，请稍后重试", { exact: true })).toBeVisible({ timeout: 15000 });
  expect(state.syncs).toBe(3);
  expect(state.installs).toBe(0);
  state.changeAt = 4;
  await dialog.getByRole("button", { name: "重新检查", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(state.syncs).toBe(4);
});

test("安装中本地程序重启，交回启动检查，不重复提交安装", async ({ page }) => {
  const state = await simulateCheck(page, "idle");
  state.afterInstall = "queued";
  state.changeAt = 2;
  const dialog = await openInstaller(page);
  await expect(dialog).toBeHidden();
  expect(state.installs).toBe(1);
  expect(state.syncs).toBe(2);
});

test("读取清单失败后自动恢复，已安装的组件无需再下载", async ({ page }) => {
  const state = await simulateCheck(page, "failed");
  state.changeAt = 2;
  const dialog = await openInstaller(page);
  await expect(dialog).toBeHidden();
  expect(state.syncs).toBe(2);
  expect(state.installs).toBe(0);
});

test("本地程序一直声称检查中也有超时出口，迟到的成功结果仍能关掉弹窗", async ({ page }) => {
  test.setTimeout(80000);
  const state = await simulateCheck(page, "checking");
  const dialog = await openInstaller(page);
  await expect(dialog.getByText(/浏览器组件检查超时/)).toBeVisible({ timeout: 65000 });
  await expect(dialog.getByRole("button", { name: "重新检查", exact: true })).toBeEnabled();
  expect(state.syncs).toBe(3);
  expect(state.installs).toBe(0);
  state.phase = "installed";
  await expect(dialog).toBeHidden();
});
