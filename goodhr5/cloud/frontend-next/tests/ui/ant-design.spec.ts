/** 本文件回归验证账号主题选择、激活与本地绑定、表单取消、嵌套图片预览和不可关闭的系统弹窗。 */
import { test, expect, type Locator, type Page } from "@playwright/test";
import { createOnboardingState, onboardingStorageKey } from "../../lib/onboarding-state";

const {
  runHeavyChecks,
}: {
  runHeavyChecks: (baseURL: string) => Promise<string[]>;
} = require("./flows/heavy.cjs");
const {
  runAdminPageChecks,
}: {
  runAdminPageChecks: (baseURL: string) => Promise<string[]>;
} = require("./flows/admin-pages.cjs");
const {
  runFloatingChecks,
}: {
  runFloatingChecks: (baseURL: string) => Promise<string[]>;
} = require("./flows/floating.cjs");

type MockOptions = {
  signedOut?: boolean;
  diagnostic?: boolean;
  member?: string;
  memberName?: string;
  disconnected?: boolean;
  tutorialState?: "pending" | "completed";
  missingRuntime?: boolean;
  update?: string;
  passwordSetup?: boolean;
  invitation?: boolean;
  delayInvitation?: boolean;
  runtimeStatusGate?: Promise<void>;
  onRuntimeStatusRequest?: () => void;
  userId?: string;
  email?: string;
};

const fullAIReply = `测试开头\n${"完整的 AI 实际回复\n".repeat(300)}测试原文末尾`;

/** mockSession 拦截全部云端和本地程序请求，避免测试写入真实账号或操作浏览器。 */
async function mockSession(page: Page, options: MockOptions = {}) {
  const calls: { path: string; method: string }[] = [];
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    return ["127.0.0.1", "localhost", "goodhr.58it.cn"].includes(url.hostname)
      ? route.continue()
      : route.abort();
  });
  if (!options.signedOut) {
    await page.addInitScript(() => {
      if (!localStorage.getItem("goodhr5_access_token"))
        localStorage.setItem("goodhr5_access_token", "test-only-token");
    });
  }
  await page.route(
    /^https?:\/\/(127\.0\.0\.1:(8084|43129)|goodhr\.58it\.cn)\//,
    async (route) => {
      const request = route.request();
      const { pathname: path, port } = new URL(request.url());
      const method = request.method();
      if (port !== "43129" && !path.startsWith("/api/"))
        return route.fallback();
      if (method === "OPTIONS")
        return route.fulfill({
          status: 204,
          headers: {
            "access-control-allow-origin": "*",
            "access-control-allow-headers": "*",
            "access-control-allow-methods": "*",
          },
        });
      calls.push({ path, method });
      let data: Record<string, unknown> = { ok: true };
      if (port === "43129") {
        if (options.disconnected) return route.abort("connectionrefused");
        if (path === "/health") data = { ok: true, version: "6.2.10.1" };
        else if (path === "/api/v1/runtime/status") {
          options.onRuntimeStatusRequest?.();
          await options.runtimeStatusGate;
          data = {
            version: "6.2.10.1",
            node_installed: !options.missingRuntime,
            camoufox_installed: !options.missingRuntime,
            ocr_installed: !options.missingRuntime,
            system_runtime: { ready: true, required: false },
          };
        }
        else if (path === "/api/v1/app-update/status")
          data = { current_version: "6.2.10.1", stage: "idle" };
      } else {
        if (
          (path === "/api/admin/logs" ||
            path.startsWith("/api/public/position-log-shares/")) &&
          options.diagnostic
        ) {
          data = {
            logs: [
              {
                id: "test-ai-log",
                category: "错误",
                level: "error",
                position_name: "测试诊断岗位",
                created_at: "2026-10-09T10:00:00+08:00",
                message: "AI 解析失败",
                event: {
                  task_id: "test-only-task",
                  is_error: true,
                  message: "AI 解析失败",
                  error_message: "测试解析错误",
                  input: {},
                  output: {
                    status: "failed",
                    ai_response_diagnostic: {
                      model: "qwen-test",
                      response: fullAIReply,
                      response_kind: "model_content",
                      parse_error: "返回不符合 JSON 格式",
                      parse_offset: 0,
                      response_complete: false,
                    },
                  },
                },
              },
            ],
            total: 1,
            expires_at: "2026-10-10T10:00:00+08:00",
          };
        } else if (path === "/api/auth/me")
          data = {
            user: {
              email: options.email ?? "ui-test@example.invalid",
              role: "super_admin",
              id: options.userId ?? "test-user",
            },
            requires_password_setup: Boolean(options.passwordSetup),
          };
        else if (path === "/api/subscription/status")
          data = {
            subscription: {
              active: options.member !== "free",
              member_type: options.member || "max",
              member_name: options.memberName || "测试会员",
              remaining_days: 20,
              allow_ai: true,
              allow_auto_reply: true,
              features: [],
            },
          };
        else if (path === "/api/user-flow" && options.tutorialState)
          data = { flow: { state: options.tutorialState } };
        else if (path === "/api/system/app-config") data = { config: {} };
        else if (path === "/api/runtime/config")
          data = {
            config: options.update
              ? {
                  local_agent: [
                    {
                      version: options.update,
                      url: "https://example.invalid/test-only-installer.exe",
                    },
                  ],
                }
              : {},
          };
        else if (path === "/api/ai-wallet")
          data = { wallet: { balance: "12.00" } };
        else if (path === "/api/tenants/invitations/pending")
          data = {
            invitations: options.invitation
              ? [{ id: "test-invite", tenant_name: "测试团队", role: "member" }]
              : [],
          };
        else if (
          path.includes("/invitations/test-invite/") &&
          options.delayInvitation
        )
          await new Promise((resolve) => setTimeout(resolve, 700));
        else if (path === "/api/platform-accounts")
          data = {
            accounts: [
              {
                id: "test-account",
                platform_id: "boss",
                display_name: "测试账号",
                status: "available",
              },
            ],
          };
        else if (path === "/api/platforms") data = { platforms: [] };
        else if (path === "/api/config/notification-profile")
          data = { profile: { completed: true } };
        else
          data = {
            ok: true,
            items: [],
            records: [],
            users: [],
            resumes: [],
            orders: [],
            plans: [],
            positions: [],
            templates: [],
            tenants: [],
            accounts: [],
            config: {},
          };
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        headers: { "access-control-allow-origin": "*" },
        body: JSON.stringify(data),
      });
    },
  );
  return calls;
}

test("会员激活使用后端已有兑换接口，提交前去除首尾空格", async ({ page }) => {
  const calls = await mockSession(page);
  const bodies: unknown[] = [];
  await page.route("**/api/activation-codes/redeem", async (route) => {
    expect(route.request().method()).toBe("POST");
    bodies.push(route.request().postDataJSON());
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ ok: true }),
    });
  });
  await page.goto("/admin/subscription");
  const headerActions = page.locator(".admin-page-header").getByRole("button");
  await expect(headerActions).toHaveText(["使用激活码", "退款"]);
  await expect(page.getByLabel("会员激活码", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "使用激活码", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "激活会员" });
  const input = dialog.getByLabel("会员激活码", { exact: true });
  await input.fill("  TEST-ONLY-CODE  ");
  await dialog.getByRole("button", { name: "立即激活", exact: true }).click();
  await expect.poll(() => bodies.length).toBe(1);
  expect(bodies).toEqual([{ code: "TEST-ONLY-CODE" }]);
  expect(calls.some((call) => call.path === "/api/subscription/redeem")).toBe(
    false,
  );
  await expect(dialog).toBeHidden();
  await expect(
    page.getByText("激活成功，会员时间已到账。", { exact: true }),
  ).toBeVisible();
});

/** dismissNotices 按真实关闭按钮依次收起通知，避免提示层遮住待验证的重新连接入口。 */
async function dismissNotices(page: Page, text = "") {
  const notices = text ? page.locator(".ant-notification-notice").filter({hasText:text}) : page.locator(".ant-notification-notice");
  for(let count=await notices.count();count>0;count--){
    await notices.last().locator(".ant-notification-notice-close").click();await expect(notices).toHaveCount(count-1);
  }
}

test("本地会话同步失败时显示原因，手动重试不会产生未处理错误", async ({
  page,
}) => {
  await mockSession(page,{tutorialState:"completed"});
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  let sessionCalls = 0;
  const sessionError = "模拟会话同步超时，请重新连接";
  await page.route("**/api/v1/cloud/session", async (route) => {
    const headers = {
      "access-control-allow-origin": "*",
      "access-control-allow-methods": "POST,OPTIONS",
      "access-control-allow-headers": "*",
    };
    if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
    sessionCalls += 1;
    await route.fulfill({
      status: 503,
      headers,
      json: { ok: false, message: sessionError },
    });
  });
  await page.goto("/admin/accounts");
  await expect(
    page.getByText(sessionError, { exact: true }).first(),
  ).toBeVisible();
  // 错误通知位于连接按钮上方，先按真实用户操作关闭通知，再点击重新连接。
  await dismissNotices(page, sessionError);
  const previousCalls = sessionCalls;
  await page
    .locator(".goodhr-admin-toolbar")
    .getByTestId("local-agent-status")
    .click();
  await expect.poll(() => sessionCalls).toBeGreaterThan(previousCalls);
  await expect(
    page.getByText(sessionError, { exact: true }).first(),
  ).toBeVisible();
  expect(errors).toEqual([]);
});

const themeChoices = [
  { preset: "green", label: "松绿色（默认）", accent: "#159a62", rgb: "rgb(21, 154, 98)" },
  { preset: "ink", label: "深墨黑", accent: "#242424", rgb: "rgb(36, 36, 36)" },
  { preset: "gold", label: "黑金色", accent: "#8a6518", rgb: "rgb(138, 101, 24)" },
] as const;
type ThemeChoice = (typeof themeChoices)[number];

/** themePreferenceKey 按邮箱优先且忽略大小写的约定生成账号主题存储键。 */
function themePreferenceKey(email = "ui-test@example.invalid", userId = "test-user") {
  return `goodhr_admin_theme_v1:${encodeURIComponent(email.trim().toLowerCase() || userId)}`;
}

/** openThemeDialog 从顶部真实按钮打开主题选项，确认选择立即生效且不提供取消按钮。 */
async function openThemeDialog(page: Page) {
  await page.locator(".goodhr-admin-toolbar").getByRole("button", { name: "切换主题", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "切换主题", exact: true });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: "取消", exact: true })).toHaveCount(0);
  for (const choice of themeChoices)
    await expect(dialog.getByRole("radio", { name: choice.label })).toBeEnabled();
  return dialog;
}

/** expectThemeColors 核对全局、正文和浮层变量，并确认浮层主按钮实际使用所选颜色。 */
async function expectThemeColors(page: Page, choice: ThemeChoice, dialog?: Locator) {
  await expect(page.locator("body")).toHaveCSS("--goodhr-primary", choice.accent);
  await expect(page.locator(".goodhr-admin-content")).toHaveCSS("--goodhr-primary", choice.accent);
  if (dialog) {
    await expect(dialog).toHaveCSS("--goodhr-primary", choice.accent);
    await expect(dialog.getByRole("button", { name: "完成", exact: true })).toHaveCSS("background-color", choice.rgb);
  }
}

/** chooseTheme 通过单选框真实选择主题，验证正文与浮层同步后关闭已保存的弹窗。 */
async function chooseTheme(page: Page, choice: ThemeChoice) {
  const dialog = await openThemeDialog(page);
  const radio = dialog.getByRole("radio", { name: choice.label });
  await radio.check();
  await expect(radio).toBeChecked();
  await expectThemeColors(page, choice, dialog);
  await dialog.getByRole("button", { name: "完成", exact: true }).click();
  await expect(dialog).not.toBeVisible();
}

/** waitForAgentProbeCacheExpiry 等待两秒探测缓存真实过期，让模拟断开进入新探测而非沿用缓存直接绑定。 */
async function waitForAgentProbeCacheExpiry(page: Page) {
  await expect.poll(() => page.evaluate(() => {
    try {
      const cached = JSON.parse(localStorage.getItem("goodhr5_local_agent_detect_cache") || "{}");
      return typeof cached.checkedAt === "number" && Number.isFinite(cached.checkedAt) && Date.now() - cached.checkedAt > 2000;
    } catch {
      return false;
    }
  }), { message: "等待本地程序两秒探测缓存过期" }).toBe(true);
}

for (const member of ["free", "plus", "max"]) {
  test(`${member} 会员未设置主题时，正文和弹窗都默认绿色`, async ({ page }) => {
    await mockSession(page, { member });
    await page.goto("/admin/accounts");
    await expect(
      page.getByRole("heading", { name: "平台账号", exact: true }),
    ).toBeVisible();
    const dialog = await openThemeDialog(page);
    await expect(dialog.getByRole("radio", { name: themeChoices[0].label })).toBeChecked();
    await expectThemeColors(page, themeChoices[0], dialog);
    await dialog.getByRole("button", { name: "完成", exact: true }).click();
    await expect(dialog).not.toBeVisible();
  });

  test(`${member} 会员可自由选择三个主题，正文和浮层立即同步`, async ({ page }) => {
    await mockSession(page, { member });
    await page.goto("/admin/accounts");
    await expect(page.getByRole("heading", { name: "平台账号", exact: true })).toBeVisible();
    for (const choice of [themeChoices[1], themeChoices[2], themeChoices[0]]) {
      await chooseTheme(page, choice);
      await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), themePreferenceKey())).toBe(choice.preset);
    }
  });
}

test("主题选择按账号保存，刷新后正文和弹窗继续使用选择", async ({ page }) => {
  await mockSession(page, { member: "free", tutorialState: "completed" });
  await page.goto("/admin/accounts");
  await chooseTheme(page, themeChoices[2]);
  await page.reload();
  await expect(page.getByRole("heading", { name: "平台账号", exact: true })).toBeVisible();
  const dialog = await openThemeDialog(page);
  await expect(dialog.getByRole("radio", { name: themeChoices[2].label })).toBeChecked();
  await expectThemeColors(page, themeChoices[2], dialog);
  await dialog.getByRole("button", { name: "完成", exact: true }).click();
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), themePreferenceKey())).toBe("gold");
});

test("主题按邮箱隔离，公开页面和注销后恢复绿色", async ({ page }) => {
  const options: MockOptions = { member: "max", userId: "theme-user-a", email: "Theme-A@Example.Invalid", tutorialState:"completed" };
  const calls = await mockSession(page, options);
  await page.goto("/admin/accounts");
  await chooseTheme(page, themeChoices[1]);
  const keyA = themePreferenceKey(options.email);
  const keyB = themePreferenceKey("theme-b@example.invalid");
  await expect(page.getByTestId("local-agent-status")).toHaveText("6.2.10.1");
  await dismissNotices(page);
  options.disconnected = true;
  await waitForAgentProbeCacheExpiry(page);
  await page.locator(".goodhr-admin-toolbar").getByTestId("local-agent-status").click();
  const installation = page.getByRole("dialog", { name: "本地程序未连接", exact: true });
  await expect(installation).toBeVisible();
  const documentRequests: string[] = [];
  page.on("request", (request) => {
    if (request.isNavigationRequest() && request.frame() === page.mainFrame())
      documentRequests.push(request.url());
  });
  await installation.getByRole("radio", { name: /未下载/ }).click();
  let downloads = 0;
  page.on("download", () => { downloads++; });
  const popup = page.waitForEvent("popup");
  await installation.getByRole("link", { name: "前往下载页" }).click();
  const downloadPage = await popup;
  await expect(downloadPage).toHaveURL(/\/download(?:\?|$)/);
  await expect(downloadPage.locator("#local-agent").getByRole("link", { name: "下载安装程序" })).toHaveCount(2);
  await expect(downloadPage.locator("body")).toHaveCSS("--goodhr-primary", themeChoices[0].accent);
  await downloadPage.close();
  await expect(page).toHaveURL(/\/admin\/accounts$/);
  await expect(installation.getByRole("radio", { name: /未下载/ })).toBeChecked();
  await expect(page.locator("body")).toHaveCSS("--goodhr-primary", themeChoices[1].accent);
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), keyA)).toBe("ink");
  expect(documentRequests).toEqual([]);
  expect(downloads).toBe(0);
  expect(calls.some(call => call.path === "/api/statistics/download-click")).toBe(false);

  options.disconnected = false;
  await installation.getByRole("button", { name: "重新检测" }).click();
  await expect(installation).toBeHidden();
  await waitForAgentProbeCacheExpiry(page);
  options.email = "theme-b@example.invalid";
  options.userId = "theme-user-b";
  await page.evaluate(() => localStorage.setItem("goodhr5_access_token", "test-only-token-b"));
  await page.goto("/admin/accounts");
  await expect(page.getByRole("heading", { name: "平台账号", exact: true })).toBeVisible();
  await expectThemeColors(page, themeChoices[0]);
  await expect.poll(() => page.evaluate(() => localStorage.getItem("goodhr5_access_token"))).toBe("test-only-token-b");
  await chooseTheme(page, themeChoices[2]);
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), keyA)).toBe("ink");
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), keyB)).toBe("gold");

  options.email = "theme-a@example.invalid";
  options.userId = "theme-user-a-after-invitation";
  await page.evaluate(() => localStorage.setItem("goodhr5_access_token", "test-only-token-a"));
  await page.goto("/admin/accounts");
  await expect(page.getByRole("heading", { name: "平台账号", exact: true })).toBeVisible();
  await expectThemeColors(page, themeChoices[1]);
  await page.locator(".goodhr-admin-sidebar").getByRole("button", { name: "退出登录", exact: true }).click();
  await expect(page).toHaveURL(/\/login(?:\?|$)/);
  await expect(page.locator("body")).toHaveCSS("--goodhr-primary", themeChoices[0].accent);
  await expect.poll(() => page.evaluate(() => localStorage.getItem("goodhr5_access_token"))).toBeNull();
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), keyA)).toBe("ink");
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), keyB)).toBe("gold");
});

test("主题不会被会员刷新或邀请编号变化覆盖", async ({ page }) => {
  const options: MockOptions = { member: "free", userId: "before-invitation" };
  const calls = await mockSession(page, options);
  await page.goto("/admin/subscription");
  await chooseTheme(page, themeChoices[1]);
  const previousRefreshes = calls.filter((call) => call.path === "/api/subscription/status").length;
  options.member = "max";
  options.memberName = "测试 Max 刷新会员";
  options.userId = "after-invitation";
  const refreshed = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/subscription/status");
  await page.getByRole("button", { name: "使用激活码", exact: true }).click();
  const activationDialog = page.getByRole("dialog", { name: "激活会员" });
  await activationDialog.getByLabel("会员激活码", { exact: true }).fill("THEME-REFRESH-ONLY");
  await activationDialog.getByRole("button", { name: "立即激活", exact: true }).click();
  expect((await refreshed).status()).toBe(200);
  await expect.poll(() => calls.filter((call) => call.path === "/api/subscription/status").length).toBeGreaterThan(previousRefreshes);
  await expect(page.locator(".goodhr-admin-toolbar").getByText(/测试 Max 刷新会员/)).toBeVisible();
  const dialog = await openThemeDialog(page);
  await expect(dialog.getByRole("radio", { name: themeChoices[1].label })).toBeChecked();
  await expectThemeColors(page, themeChoices[1], dialog);
  await dialog.getByRole("button", { name: "完成", exact: true }).click();
  await page.reload();
  await expectThemeColors(page, themeChoices[1]);
  await expect.poll(() => page.evaluate((key) => localStorage.getItem(key), themePreferenceKey())).toBe("ink");
});

test("非法主题偏好和旧全局主题键不会覆盖默认绿色", async ({ page }) => {
  await mockSession(page, { member: "max" });
  await page.addInitScript((key) => {
    localStorage.setItem("goodhr_admin_theme_v1", "gold");
    localStorage.setItem(key, "purple");
  }, themePreferenceKey());
  await page.goto("/admin/accounts");
  const dialog = await openThemeDialog(page);
  await expect(dialog.getByRole("radio", { name: themeChoices[0].label })).toBeChecked();
  await expectThemeColors(page, themeChoices[0], dialog);
});

for (const operation of ["getItem", "setItem"] as const) {
  test(`主题存储 ${operation} 被浏览器拒绝时仍可切换，刷新安全回到绿色`, async ({ page }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await mockSession(page, { member: "plus" });
    await page.addInitScript((method) => {
      if (method === "getItem") {
        const original = Storage.prototype.getItem;
        /** rejectThemeRead 只模拟主题偏好读取失败，登录与其他缓存继续使用原方法。 */
        Storage.prototype.getItem = function rejectThemeRead(key: string) {
          if (key.startsWith("goodhr_admin_theme_v1"))
            throw new DOMException("模拟主题存储不可用", "SecurityError");
          return original.call(this, key);
        };
      } else {
        const original = Storage.prototype.setItem;
        /** rejectThemeWrite 只模拟主题偏好保存失败，登录与其他缓存继续使用原方法。 */
        Storage.prototype.setItem = function rejectThemeWrite(key: string, value: string) {
          if (key.startsWith("goodhr_admin_theme_v1"))
            throw new DOMException("模拟主题存储不可用", "SecurityError");
          return original.call(this, key, value);
        };
      }
    }, operation);
    await page.goto("/admin/accounts");
    await expectThemeColors(page, themeChoices[0]);
    await chooseTheme(page, themeChoices[2]);
    await page.reload();
    await expectThemeColors(page, themeChoices[0]);
    expect(errors).toEqual([]);
  });
}

test("新增账号取消后保留草稿，空名称不能提交", async ({ page }) => {
  const calls = await mockSession(page);
  await page.goto("/admin/accounts");
  await page.getByRole("button", { name: "新增账号", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "新增平台账号" });
  await expect(
    dialog.getByRole("button", { name: "创建并登录" }),
  ).toBeDisabled();
  await dialog.getByPlaceholder("例如：成都招聘账号").fill("保留这个草稿");
  await dialog.getByRole("radio", { name: /智联招聘/ }).check();
  await page.screenshot({
    path: "artifacts/antd-account-modal-desktop.png",
    animations: "disabled",
  });
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  await page.getByRole("button", { name: "新增账号", exact: true }).click();
  await expect(dialog.getByPlaceholder("例如：成都招聘账号")).toHaveValue(
    "保留这个草稿",
  );
  await expect(dialog.getByRole("radio", { name: /智联招聘/ })).toBeChecked();
  await page.keyboard.press("Escape");
  expect(
    calls.filter(
      (call) =>
        call.path === "/api/platform-accounts" && call.method === "POST",
    ),
  ).toHaveLength(0);
});

test("删除确认的取消与确认分别返回正确结果", async ({ page }) => {
  const calls = await mockSession(page);
  await page.goto("/admin/accounts");
  await page.getByRole("button", { name: "删除", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  expect(calls.filter((call) => call.method === "DELETE")).toHaveLength(0);
  await page.getByRole("button", { name: "删除", exact: true }).click();
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  await expect
    .poll(() => calls.filter((call) => call.method === "DELETE").length)
    .toBe(1);
});

test("嵌套图片预览关闭后仍保留父弹窗", async ({ page }) => {
  await mockSession(page, { disconnected: true, tutorialState: "completed" });
  await page.goto("/admin/accounts");
  const parent = page.getByRole("dialog", { name: "本地程序未连接" });
  await expect(parent).toBeVisible();
  await parent.getByRole("radio", { name: /已下载/ }).click();
  await parent
    .getByRole("img", { name: "Chrome 设备上的应用权限开关位置" })
    .click();
  await expect(page.locator(".ant-image-preview")).toBeVisible();
  await page
    .getByRole("dialog", {
      name: "Chrome 设备上的应用权限开关位置",
      exact: true,
    })
    .getByRole("button", { name: "close", exact: true })
    .click();
  await expect(page.locator(".ant-image-preview")).not.toBeVisible();
  await expect(parent).toBeVisible();
  await parent
    .getByRole("img", { name: "Chrome 设备上的应用权限开关位置" })
    .click();
  await expect(page.locator(".ant-image-preview")).toBeVisible();
  // 等待预览接管键盘，避免 Escape 被下层弹窗接收。
  await expect(page.locator(".ant-image-preview:focus-within")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.locator(".ant-image-preview")).not.toBeVisible();
  await expect(parent).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(parent).not.toBeVisible();
});

for (const width of [1440, 390]) {
  test(`教程未连接先在当前页提示并可重试 ${width}px`, async ({ page }, testInfo) => {
    const options: MockOptions = { disconnected: true, tutorialState: "pending" };
    await mockSession(page, options);
    await page.setViewportSize({ width, height: width === 390 ? 844 : 960 });
    await page.goto("/admin/accounts");
    await page.getByRole("button", { name: "好，带我跑一遍", exact: true }).click();
    const prompt = page.getByRole("dialog", { name: "本地小助手还没连上", exact: true });
    const image = prompt.getByRole("img", { name: "Chrome 设备上的应用权限开关位置" });
    await expect(prompt).toBeVisible();
    await expect(page).toHaveURL(/\/admin\/accounts$/);
    await expect(prompt).toContainText("可能是浏览器权限");
    await expect(image).toBeVisible();
    await expect(prompt.getByRole("button", { name: "前往组件信息" })).toBeInViewport();
    await prompt.getByRole("button", { name: "检查连接", exact: true }).click();
    await expect(prompt).toContainText("这次还没连上");
    await page.screenshot({ path: testInfo.outputPath(`agent-connection-${width}.png`) });

    if (width === 1440) {
      await prompt.getByRole("button", { name: "前往组件信息" }).click();
      await expect(page).toHaveURL(/\/admin\/agent-download$/);
      await expect(page.getByTestId("onboarding-tour")).toHaveAttribute("data-step", "agent-download");
      const operation = page.getByRole("region", { name: "当前教程操作" });
      await operation.getByRole("button", { name: "检查连接", exact: true }).click();
      await expect(operation).toContainText("这次还没连上");
      await page.locator(".ant-tour").getByRole("button", { name: "遇到问题" }).click();
      const help = page.getByRole("dialog", { name: /这一步怎么做/ });
      await expect(help.getByRole("img", { name: "Chrome 设备上的应用权限开关位置" })).toBeVisible();
      await expect(help.getByRole("button", { name: "从头开始" })).toBeVisible();
      await help.getByRole("button", { name: "我再试试" }).click();
      await page.goBack();
      await expect(page).toHaveURL(/\/admin\/accounts$/);
      await expect(prompt).toBeVisible();
    }

    options.disconnected = false;
    await expect(prompt).toBeHidden();
    await expect(page.getByTestId("onboarding-experience")).toHaveAttribute("data-step", "position-menu");
    await expect(page).toHaveURL(/\/admin\/accounts$/);
  });
}

test("教程等首轮结果时掉线，去组件页下载后仍续读原岗位", async ({ page }) => {
  const options: MockOptions = { disconnected: true, tutorialState: "pending" };
  const calls = await mockSession(page, options);
  const positionId = "saved-onboarding-job";
  const key = onboardingStorageKey("test-user");
  const state = {
    ...createOnboardingState(),
    status: "active",
    step: "first-result",
    positionId,
    environmentReady: true,
    platformLoggedIn: true,
    positionStarted: true,
  };
  await page.addInitScript(({ key, state }) => localStorage.setItem(key, JSON.stringify(state)), { key, state });
  await page.route("**/api/positions", (route) => route.fulfill({
    json: { positions: [{ id: positionId, platform_id: "boss", is_open: true }] },
    headers: { "access-control-allow-origin": "*" },
  }));
  await page.context().route("**/download", (route) => route.fulfill({ body: "本地程序下载测试页" }));
  await page.goto("/admin/positions");
  const prompt = page.getByRole("dialog", { name: "本地小助手还没连上", exact: true });
  await prompt.getByRole("button", { name: "前往组件信息" }).click();
  const popup = page.context().waitForEvent("page");
  await page.getByRole("button", { name: "下载本地程序", exact: true }).click();
  await (await popup).close();
  await expect(page.getByTestId("onboarding-tour")).toHaveAttribute("data-step", "agent-connect");
  await expect.poll(() => page.evaluate((key) => JSON.parse(localStorage.getItem(key) || "{}"), key))
    .toMatchObject({ step: "first-result", positionId, positionStarted: true });
  await page.locator(".ant-tour").getByRole("button", { name: "上一步", exact: true }).click();
  await expect(page.getByTestId("onboarding-tour")).toHaveAttribute("data-step", "agent-download");
  await page.goBack();
  options.disconnected = false;
  await expect(page.getByTestId("onboarding-experience")).toHaveAttribute("data-step", "first-result");
  await expect.poll(() => calls.some(({ path }) => path === `/api/v1/local/positions/${positionId}/status`)).toBe(true);
});

test.describe("新手引导的招聘平台登录", () => {
  const position = {
    id: "guide-job", platform_id: "boss", name: "合成招聘岗位", status: "stopped", is_current_user: true,
    is_open: true, common_config: { mode_default: "ai", detail_mode: "ai" },
  };
  const state = { ...createOnboardingState(), status: "active", step: "position-start", positionId: position.id, environmentReady: true };
  test.use({ storageState: { cookies: [], origins: [{
    origin: new URL(process.env.UI_TEST_BASE_URL || "http://127.0.0.1:5190").origin,
    localStorage: [
      { name: "goodhr5_access_token", value: "synthetic-guide-session" },
      { name: onboardingStorageKey("test-user"), value: JSON.stringify(state) },
    ],
  }] } });

  for (const width of [1366, 390]) {
    test(`引导打开平台时高亮，登录确认后改为高亮开始按钮 ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
      const calls = await mockSession(page, { signedOut: true, tutorialState: "pending" });
      const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
      const url = "https://guide.example.invalid/recruiting";
      const config = { id: "boss", open: true, auth: { pages: [{ url, match: "exact", entry: true }] },
        public: { pages: [{ url: "https://guide.example.invalid/login", code: "login" }] } };
      await page.route(url => url.pathname === "/api/positions", route => route.fulfill({ headers, json: { positions: [position] } }));
      await page.route("**/api/positions/running", route => route.fulfill({ headers, json: { running: false } }));
      await page.route("**/api/platforms/config/", route => route.fulfill({ headers, json: { configs: [{ config_key: "platform.boss", config_value: config }] } }));
      await page.route("**/api/v1/page/url", route => route.fulfill({ headers, json: { ok: true, data: { url } } }));
      await page.goto("/admin/positions");
      const tour = page.getByTestId("onboarding-experience");
      await expect(tour).toHaveAttribute("data-step", "position-start");
      await page.locator('[data-onboarding="position-start"]').click({ timeout: 9000 });
      const open = page.locator('[data-onboarding="position-open-platform"]');
      const confirm = page.locator('[data-onboarding="position-run-confirm"]');
      for (const step of ["platform-filter", "platform-login"]) {
        await expect(tour).toHaveAttribute("data-step", step);
        await page.mouse.move(1, 1);
        await expect(open).toBeEnabled();
        await expect(open).toHaveCSS("background-color", themeChoices[0].rgb);
        await expect(open).toHaveCSS("color", "rgb(255, 255, 255)");
        await expect(confirm).toBeDisabled();
        await page.screenshot({ path: `artifacts/guide-${step}-${width}.png`, animations: "disabled" });
        if (step === "platform-filter") await open.click();
      }
      await expect(tour).toHaveAttribute("data-step", "position-run", { timeout: 25_000 });
      await expect(open).not.toHaveClass(/ant-btn-primary/);
      await expect(confirm).toBeEnabled();
      await expect(confirm).toHaveCSS("background-color", themeChoices[0].rgb);
      expect(calls.some(({ path }) => path.endsWith("/run"))).toBe(false);
      await page.screenshot({ path: `artifacts/guide-ready-${width}.png`, animations: "disabled" });
    });
  }
});

test.describe("旧版本地程序的浏览器检查", () => {
  const token = "synthetic-legacy-session";
  test.use({ storageState: { cookies: [], origins: [{
    origin: new URL(process.env.UI_TEST_BASE_URL || "http://127.0.0.1:5190").origin,
    localStorage: [{ name: "goodhr5_access_token", value: token }],
  }] } });

  for (const width of [1366, 390]) {
    test(`6.3.4.6 ${width === 1366 ? "连接时" : "安装遇到进程重启时"}自动恢复检查 ${width}px`, async ({ page }, testInfo) => {
      const calls = await mockSession(page, { signedOut: true, tutorialState: "completed" });
      await page.setViewportSize({ width, height: 900 });
      const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
      const asset = { version: "synthetic", url: "https://example.invalid/runtime.zip", sha256: "a".repeat(64) };
      const restart = width === 390;
      let pending = !restart, completed = false, confirmations = 0, attempts = 0;
      await page.route("**/api/runtime/config", (route) => route.fulfill({ headers, json: { config: { runtime_components: {
        node_runtime: { "win-x64": asset }, camoufox: { "win-x64": asset },
      } } } }));
      await page.route("**/api/v1/runtime/status", (route) => route.fulfill({ headers, json: { ok: true, data: {
        agent_version: "6.3.4.6", platform: "win-x64", node_installed: true, camoufox_installed: completed, ocr_installed: true,
        system_runtime: { required: true, ready: true },
        install_progress: {
          component: "camoufox", stage: completed ? "installed" : pending ? "queued" : "idle",
          running: confirmations > 0 && !completed, percent: completed ? 100 : confirmations ? 1 : 0,
          message: completed ? "检查完成" : confirmations ? "正在检查浏览器修补包，请稍等" : "正在等账号连接，随后自动检查浏览器修补包",
        },
      } } }));
      await page.route("**/api/v1/runtime/install", async (route) => {
        if (route.request().method() === "OPTIONS") return route.fallback();
        attempts++;
        pending = true;
        await route.fulfill({ status: 401, headers, json: { ok: false, error: { code: "SESSION_BIND_REQUIRED", message: "请刷新后台重新连接账号，再检查浏览器更新" } } });
      });
      await page.route("**/api/v1/session/bind", async (route) => {
        if (route.request().method() === "OPTIONS") return route.fallback();
        expect(route.request().postDataJSON()).toEqual({ token });
        expect(calls.filter(({ path }) => path === "/api/v1/cloud/session").length).toBeGreaterThanOrEqual(restart ? 2 : 1);
        confirmations++;
        await route.fulfill({ headers, json: { ok: true, data: {} } });
      });
      await page.goto("/admin/accounts");
      const dialog = page.getByRole("dialog", { name: "准备必要组件", exact: true });
      await expect(dialog.getByRole("status")).toContainText("正在检查浏览器组件");
      await expect(dialog.getByText(/等账号连接|连接后自动安装/)).toHaveCount(0);
      await expect(dialog.getByRole("progressbar")).toHaveCount(0);
      await expect(dialog.getByText("未安装", { exact: true })).toHaveCount(0);
      await expect(dialog.getByText(/请刷新后台/)).toHaveCount(0);
      await expect(dialog).toHaveCSS("transform", "none");
      await page.screenshot({ path: testInfo.outputPath(`legacy-check-${width}.png`), animations: "disabled" });
      completed = true;
      await expect(dialog).toBeHidden();
      expect(confirmations).toBe(1);
      expect(attempts).toBe(restart ? 1 : 0);
    });
  }
});

for (const width of [1280, 390]) {
  test(`仅缺 OCR 时展示预检、重试及 OCR 进度且不遮挡 ${width}px`, async ({ page }, testInfo) => {
    const options: MockOptions = { disconnected: true, tutorialState: "pending" };
    await mockSession(page, options);
    await page.setViewportSize({ width, height: width === 390 ? 844 : 720 });
    const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
    const asset = { version: "fixture", url: "https://example.invalid/runtime.zip", sha256: "a".repeat(64) };
    let attempts = 0;
    const reports: string[][] = [];
    await page.route("**/api/statistics/runtime-install", (route) => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
      reports.push(Object.keys(route.request().postDataJSON()));
      // 模拟统计服务暂时不可用，原始报错、手动重试及新手引导都要继续工作。
      return route.fulfill({ headers, status: width === 390 ? 503 : 204 });
    });
    const message = "D 盘空间不足。当前可用 85 MB，安装需要 256 MB，请再清理至少 171 MB 后重试安装。";
    let progress = { stage: "failed", component: "", running: false, percent: 0, message };
    await page.route("**/api/runtime/config", route => route.fulfill({ headers, json: { config: { runtime_components: {
      node_runtime: { win: asset }, camoufox: { win: asset }, ocr: { win: asset },
    } } } }));
    await page.route("**/api/v1/runtime/status", route => route.fulfill({ headers, json: { ok: true, data: {
      platform: "win-x64", node_installed: true, camoufox_installed: progress.stage === "installed",
      camoufox_verified: true, ocr_installed: progress.stage === "installed",
      system_runtime: { required: true, ready: true }, install_progress: progress,
    } } }));
    await page.route("**/api/v1/runtime/install", route => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
      attempts++;
      expect(route.request().postDataJSON().manifest.ocr).toBeUndefined();
      progress = { stage: "download", component: "ocr", running: true, percent: 45, message: "正在下载本地文字识别（OCR）" };
      return route.fulfill({ headers, json: { ok: true } });
    });
    await page.goto("/admin/accounts");
    await page.getByRole("button", { name: "好，带我跑一遍", exact: true }).click();
    const prompt = page.getByRole("dialog", { name: "本地小助手还没连上", exact: true });
    await expect(prompt).toBeVisible();
    options.disconnected = false;
    await prompt.getByRole("button", { name: "检查连接", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "准备必要组件" });
    await expect(dialog.getByText("本地文字识别（OCR）", { exact: true })).toBeVisible();
    await expect(dialog.getByText("已安装", { exact: true })).toBeVisible();
    await expect(page.getByTestId("onboarding-experience")).toBeHidden();
    await expect(dialog.getByText(message, { exact: true })).toBeInViewport();
    const retry = dialog.getByRole("button", { name: "重试安装" });
    await expect(retry).toBeInViewport();
    await expect(dialog.getByRole("progressbar")).toHaveCount(0);
    expect(attempts).toBe(0);
    const authorQr = dialog.getByRole("img", { name: "GoodHR 作者微信二维码" });
    await expect(authorQr).toBeVisible();
    await expect.poll(() => reports).toEqual([["failure_at"]]);
    await page.screenshot({ path: testInfo.outputPath(`disk-${width}.png`), animations: "disabled" });
    await retry.click();
    await expect(dialog.getByText("45%", { exact: true })).toBeInViewport();
    await expect.poll(() => reports).toEqual([["failure_at"], ["download_at"]]);
    await expect(page.getByTestId("onboarding-experience")).toBeHidden();
    await expect(dialog.getByText(message)).toHaveCount(0);
    await expect(authorQr).toHaveCount(0);
    await page.screenshot({ path: testInfo.outputPath(`ocr-${width}.png`), animations: "disabled" });
    progress = { stage: "extract", component: "ocr", running: true, percent: 75, message: "正在解压本地文字识别（OCR）" };
    await expect(dialog.getByText("75%", { exact: true })).toBeVisible();
    progress = { stage: "installed", component: "", running: false, percent: 100, message: "必要组件已就绪" };
    await expect(dialog).toBeHidden();
    await expect(page.getByTestId("onboarding-experience")).toHaveAttribute("data-step", "position-menu");
    expect(attempts).toBe(1);
  });
}

test("必要组件缺失时不能用遮罩或 Escape 关闭弹窗", async ({ page }) => {
  await mockSession(page, { missingRuntime: true, tutorialState: "completed" });
  await page.goto("/admin/accounts");
  const dialog = page.getByRole("dialog", { name: "准备必要组件" });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  await page.mouse.click(3, 3);
  await expect(dialog).toBeVisible();
  await expect(dialog.locator(".ant-modal-close")).toHaveCount(0);
});

for (const width of [1366, 390]) {
  test(`浏览器解压失败时在报错下方展示可放大的作者微信 ${width}px`, async ({ page }, testInfo) => {
    await mockSession(page, { missingRuntime: true, tutorialState: "completed" });
    await page.setViewportSize({ width, height: width === 390 ? 844 : 768 });
    const message = String.raw`浏览器修补包还没准备好，请重新检查：浏览器更新还没完成，请刷新后台重试：解压 Camoufox 浏览器失败：open D:\下载\GoodHRLocalAgent\data\runtime\camoufox-runtime-1234567890\concrt140.dll: Access is denied.`;
    await page.route("**/api/v1/runtime/status", route => route.fulfill({
      headers: { "access-control-allow-origin": "*" },
      json: { ok: true, data: {
        platform: "win-x64", system_runtime: { required: true, ready: true },
        node_installed: false, camoufox_installed: false, ocr_installed: false,
        install_progress: { stage: "failed", component: "camoufox", running: false, percent: 76, message },
      } },
    }));
    await page.goto("/admin/accounts");
    const dialog = page.getByRole("dialog", { name: "准备必要组件" });
    const error = dialog.getByText(message, { exact: true });
    const help = dialog.getByText("出现问题别慌", { exact: true });
    await expect(dialog.getByText(/360、电脑管家.*重试后请立即恢复防护/)).toBeVisible();
    await expect(dialog.getByText("如果还不行，请添加作者微信，我来免费处理。")).toBeVisible();
    const qr = dialog.getByRole("img", { name: "GoodHR 作者微信二维码" });
    const retry = dialog.getByRole("button", { name: "重试安装" });
    for (const item of [error, help, qr, retry]) await expect(item).toBeInViewport({ ratio: 1 });
    await expect(qr).toHaveAttribute("src", "/assets/contact/wechat-developer.jpg");
    await expect(qr).not.toHaveJSProperty("naturalWidth", 0);
    expect((await help.boundingBox())!.y).toBeGreaterThan((await error.boundingBox())!.y);
    await page.screenshot({ path: testInfo.outputPath(`install-help-${width}.png`), animations: "disabled" });
    await qr.click();
    const preview = page.locator(".ant-image-preview-img");
    await expect(preview).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(preview).toBeHidden();
    await expect(retry).toBeEnabled();
  });

  test(`浏览器补丁完成仍缺Node时准确提示并继续安装 ${width}px`, async ({ page }, testInfo) => {
    await mockSession(page, { missingRuntime: true, tutorialState: "completed" });
    await page.setViewportSize({ width, height: 960 });
    let nodeInstalled = false;
    let attempts = 0;
    const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
    const asset = { version: "synthetic", url: "https://example.invalid/synthetic-runtime.zip", sha256: "a".repeat(64) };
    await page.route("**/api/runtime/config", (route) => route.fulfill({ headers, json: { config: { runtime_components: { node_runtime: { "darwin-arm64": asset }, camoufox: { "darwin-arm64": asset } } } } }));
    await page.route("**/api/v1/runtime/status", (route) => route.fulfill({ headers, json: {
      platform: "darwin-arm64", node_installed: nodeInstalled, camoufox_installed: true, ocr_installed: true,
      system_runtime: { required: false, ready: true },
      install_progress: { running: false, component: nodeInstalled ? "" : "camoufox", stage: "installed", percent: 100, message: nodeInstalled ? "运行组件安装完成" : "浏览器修补包已就绪，可以继续搬砖了" },
    } }));
    await page.route("**/api/v1/runtime/install", async (route) => {
      if (route.request().method() === "OPTIONS") return route.fallback();
      attempts++;
      expect(route.request().postDataJSON().manifest.node_runtime["darwin-arm64"]).toEqual({ ...asset, note: "" });
      // 桌面先模拟终态仍缺项，验证能立即重试；手机直接验证正常安装完成。
      nodeInstalled = width === 390 || attempts > 1;
      await route.fulfill({ headers, json: { ok: true, data: {} } });
    });
    await page.goto("/admin/accounts");
    const dialog = page.getByRole("dialog", { name: "准备必要组件", exact: true });
    await expect.poll(() => attempts).toBe(1);
    if (width === 1366) {
      await expect(dialog.getByText("还差Node 运行环境", { exact: true })).toBeVisible();
      await expect(dialog.getByRole("progressbar")).toHaveCount(0);
      await expect(dialog.getByText("安装完成", { exact: true })).toHaveCount(0);
      await expect(dialog).toHaveCSS("transform", "none");
      await expect(dialog).toHaveCSS("opacity", "1");
      await page.screenshot({ path: testInfo.outputPath(`runtime-partial-${width}.png`), fullPage: true });
      const install = dialog.locator('[data-onboarding="runtime-install"]');
      await expect(install).toBeEnabled();
      await install.click();
    }
    await expect(dialog).toBeHidden();
    expect(attempts).toBe(width === 390 ? 1 : 2);
  });
}

test("必要组件状态没返回时保持关闭，确认缺失后才显示弹窗", async ({
  page,
}) => {
  let releaseRuntimeStatus!: () => void;
  let markRuntimeStatusRequested!: () => void;
  const runtimeStatusGate = new Promise<void>((resolve) => {
    releaseRuntimeStatus = resolve;
  });
  const runtimeStatusRequested = new Promise<void>((resolve) => {
    markRuntimeStatusRequested = resolve;
  });
  await mockSession(page, {
    missingRuntime: true,
    tutorialState: "completed",
    runtimeStatusGate,
    onRuntimeStatusRequest: markRuntimeStatusRequested,
  });
  await page.goto("/admin/accounts", { waitUntil: "domcontentloaded" });
  await runtimeStatusRequested;
  const dialog = page.getByRole("dialog", {
    name: "准备必要组件",
    exact: true,
  });
  // 状态接口保持未完成一小段时间，旧实现会在这里把空状态误判成组件缺失。
  await page.waitForTimeout(200);
  await expect(dialog).not.toBeVisible();
  releaseRuntimeStatus();
  await expect(dialog).toBeVisible();
});

test("补设密码不能关闭且不匹配的输入不能保存", async ({ page }) => {
  const calls = await mockSession(page, { passwordSetup: true });
  await page.goto("/admin/accounts");
  const dialog = page.getByRole("dialog", { name: "给老账号补一个密码" });
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  await dialog.getByLabel("新密码", { exact: true }).fill("test-only-password");
  await dialog
    .getByLabel("再输入一次", { exact: true })
    .fill("different-password");
  await dialog.getByRole("button", { name: "设置密码并继续" }).click();
  await expect(dialog.getByText("两次密码不一样，我先不敢保存")).toBeVisible();
  expect(
    calls.filter((call) => call.path === "/api/auth/password/setup"),
  ).toHaveLength(0);
});

test("团队邀请提交期间按钮和关闭操作都被锁住", async ({ page }) => {
  const calls = await mockSession(page, {
    invitation: true,
    delayInvitation: true,
  });
  await page.goto("/admin/accounts");
  const dialog = page.getByRole("dialog", { name: "有人想拉你进团队" });
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "拒绝邀请" }).click();
  await expect(dialog.getByRole("button", { name: "拒绝邀请" })).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  await expect(dialog).not.toBeVisible();
  expect(
    calls.filter(
      (call) =>
        call.path.includes("/invitations/test-invite/") &&
        call.method === "POST",
    ),
  ).toHaveLength(1);
});

test("手机上的长表单和菜单都能打开关闭", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await mockSession(page, { tutorialState: "completed" });
  await page.goto("/admin/accounts");
  await page.getByRole("button", { name: "打开菜单", exact: true }).click();
  const menu = page.getByRole("dialog", { name: "GoodHR 菜单" });
  await expect(menu).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(menu).not.toBeVisible();
  await page.getByRole("button", { name: "新增账号", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "新增平台账号" });
  await expect(dialog).toHaveCSS("animation-name", "none");
  await expect(dialog).toHaveCSS("transform", "none");
  await expect(dialog).toHaveCSS("opacity", "1");
  await expect(dialog.locator(".goodhr-choice-grid")).toHaveCSS(
    "display",
    "grid",
  );
  const choiceBox = await dialog
    .locator(".goodhr-choice")
    .first()
    .boundingBox();
  expect(choiceBox!.width).toBeGreaterThanOrEqual(270);
  const box = await dialog.boundingBox();
  expect(box).not.toBeNull();
  expect(box!.width).toBeGreaterThanOrEqual(300);
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(391);
  await page.screenshot({ path: "artifacts/antd-account-modal-mobile.png" });
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(dialog).not.toBeVisible();
});

test("必要升级无法用遮罩或 Escape 关闭", async ({ page }) => {
  await mockSession(page, { update: "6.2.11.0" });
  await page.goto("/admin/accounts");
  const required = page.getByRole("dialog", { name: "更新本地程序" });
  await expect(required).toBeVisible();
  await expect(required.getByRole("button", { name: "暂时忽略" })).toHaveCount(
    0,
  );
  await page.keyboard.press("Escape");
  await expect(required).toBeVisible();
  await page.mouse.click(3, 3);
  await expect(required).toBeVisible();
});

test("岗位、会员、支付和个人配置的 59 项交互", async ({ baseURL }) => {
  test.setTimeout(120_000);
  expect((await runHeavyChecks(baseURL!)).length).toBeGreaterThanOrEqual(59);
});

test("后台业务弹框和表格的 24 项交互", async ({ baseURL }) => {
  test.setTimeout(120_000);
  expect((await runAdminPageChecks(baseURL!)).length).toBeGreaterThanOrEqual(
    24,
  );
});

test("置顶小窗在独立窗口内显示样式，并正确更新和关闭", async ({ baseURL }) => {
  test.setTimeout(120_000);
  expect((await runFloatingChecks(baseURL!)).length).toBeGreaterThanOrEqual(15);
});

test("AI 诊断折叠后能完整显示长原文和零字节位置", async ({ page }) => {
  await mockSession(page, { diagnostic: true, tutorialState: "completed" });
  await page.goto("/admin/logs");
  await page.getByRole("row").filter({ hasText: "测试诊断岗位" }).click();
  await page
    .getByText("查看 AI 实际返回（qwen-test）", { exact: true })
    .click();
  await expect(
    page.getByText("返回不符合 JSON 格式", { exact: false }),
  ).toBeVisible();
  await expect(page.getByText(/第 0 字节/)).toBeVisible();
  const original = page.locator("pre").filter({ hasText: "测试原文末尾" });
  await expect(original).toHaveText(fullAIReply);
  await expect(
    page.getByText(/连接中断，以下是已收到的全部内容/),
  ).toBeVisible();
});

test("分享日志的参数、任务编号和 AI 原文都能独立展开", async ({ page }) => {
  await mockSession(page, { signedOut: true, diagnostic: true });
  await page.goto(`/diagnostics/${"a".repeat(64)}`);
  await expect(
    page.getByRole("heading", { name: "岗位排障日志", exact: true }),
  ).toBeVisible();
  await page.getByText("查看入参、出参和任务编号", { exact: true }).click();
  await expect(
    page.getByText("任务编号：test-only-task", { exact: true }),
  ).toBeVisible();
  await expect(page.locator(".public-diagnostic-panel.ant-card")).toHaveCount(
    2,
  );
  const normalOutput = page
    .locator("pre")
    .filter({ hasText: '"status": "failed"' });
  await expect(normalOutput).toBeVisible();
  await expect(normalOutput).not.toContainText("ai_response_diagnostic");
  await page
    .getByText("查看 AI 实际返回（qwen-test）", { exact: true })
    .click();
  await expect(
    page.locator("pre").filter({ hasText: "测试原文末尾" }),
  ).toHaveText(fullAIReply);
});

test("手机协议弹窗可滚动，不滚到底部也能确认", async ({ page }) => {
  await mockSession(page, { signedOut: true });
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto("/login");
  await page.getByRole("button", { name: "《使用协议与隐私说明》", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "GoodHR 使用协议与隐私说明",
  });
  await expect(dialog.getByRole("button", { name: "我已阅读", exact: true })).toBeEnabled();
  const box = await dialog.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(376);
  await page.screenshot({
    path: "artifacts/antd-login-agreement-mobile.png",
    animations: "disabled",
  });
  await dialog.getByRole("button", { name: "先不登录", exact: true }).click();
  await expect(dialog).not.toBeVisible();
});

test("重置密码校验错误时不提交，取消重开会清空输入", async ({ page }) => {
  const calls = await mockSession(page, { signedOut: true });
  await page.goto("/login");
  await page.getByLabel("邮箱", { exact: true }).fill("test@example.invalid");
  await page.getByRole("button", { name: "忘记密码", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "忘记密码", exact: true });
  await dialog.getByRole("button", { name: "重设密码", exact: true }).click();
  await expect(
    dialog.getByText("请输入 4 位验证码", { exact: true }),
  ).toBeVisible();
  await dialog.getByLabel("验证码", { exact: true }).fill("1234");
  await dialog.getByLabel("新密码", { exact: true }).fill("test-only-password");
  await dialog
    .getByLabel("再输入一次新密码", { exact: true })
    .fill("different-password");
  await dialog.getByRole("button", { name: "重设密码", exact: true }).click();
  await expect(
    dialog.getByText("两次新密码不一样，再核对一下", { exact: true }),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "先不换了", exact: true }).click();
  await page.getByRole("button", { name: "忘记密码", exact: true }).click();
  await expect(dialog.getByLabel("验证码", { exact: true })).toHaveValue("");
  await expect(dialog.getByLabel("新密码", { exact: true })).toHaveValue("");
  expect(calls.filter((call) => call.method === "POST")).toHaveLength(0);
});

test("小补丁允许忽略，并记住当前版本的选择", async ({ page }) => {
  await mockSession(page, { update: "6.2.10.2" });
  await page.goto("/admin/accounts");
  const optional = page.getByRole("dialog", { name: "更新本地程序" });
  await expect(optional).toBeVisible();
  await optional.getByRole("button", { name: "暂时忽略" }).click();
  await expect(optional).not.toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "平台账号", exact: true }),
  ).toBeVisible();
  await expect(optional).not.toBeVisible();
});

test("官网原始 HTML 保留正文、元信息及抓取入口", async ({ request }) => {
  for (const path of [
    "/",
    "/features",
    "/pricing",
    "/contact",
    "/download",
    "/videos",
  ]) {
    const response = await request.get(path);
    expect(response.status()).toBe(200);
    const html = await response.text();
    expect(html).toMatch(/<h1[ >]/);
    expect(html).toMatch(/<title>/);
    expect(html).toMatch(/name="description"/);
    expect(html).toMatch(/rel="canonical"/);
    expect(html).toContain("application/ld+json");
    expect(html).toContain("antd-cssinjs");
    expect(html).not.toContain("MuiButton-root");
  }
  for (const path of ["/sitemap.xml", "/robots.txt", "/llms.txt"])
    expect((await request.get(path)).status()).toBe(200);
  const oldURL = await request.get("/features.html", { maxRedirects: 0 });
  expect(oldURL.status()).toBe(308);
  expect(oldURL.headers().location).toBe("/features");
});

test("官网服务端正文、结构化数据和 llms 说明三段招聘能力", async ({ request }) => {
  const response = await request.get("/");
  expect(response.status()).toBe(200);
  const html = await response.text();
  for (const title of ["结构化简历库", "猎头推荐流程", "企业 HR 招聘流程"])
    expect(html).toContain(title);
  expect(html).toContain("候选人先进入简历库");
  expect(html).toContain("不会互相覆盖");

  const scripts = [...html.matchAll(/<script type="application\/ld\+json">([^<]+)<\/script>/g)]
    .map((match) => JSON.parse(match[1]))
    .flat();
  const application = scripts.find((item) => item?.["@type"] === "SoftwareApplication");
  expect(application?.featureList).toEqual(
    expect.arrayContaining(["结构化简历库", "猎头推荐流程", "企业 HR 招聘流程"]),
  );

  const llmsResponse = await request.get("/llms.txt");
  expect(llmsResponse.status()).toBe(200);
  const llms = await llmsResponse.text();
  for (const text of ["结构化简历库", "猎头推荐流程", "企业 HR 招聘流程", "不会互相覆盖"])
    expect(llms).toContain(text);
});

/** browserLogFixture 构造同一份公开快照和本地岗位记录，覆盖假值、零下标和旧文本。 */
function browserLogFixture() {
  const event = {
    timestamp: "2026-11-09T08:00:00Z", category: "错误", action: "platform", step: "find_candidates", is_error: true,
    task_id: "fixture-task", message: "候选人列表读取超时", input: {},
    output: { browser_diagnostic: {
      list: { stage: "读取候选人卡片", last_success_stage: "找到候选人列表", cards_read: 2,
        timeline: ["+12 ms 找到候选人列表", "+20 ms 开始读取卡片", "+45680 ms 请求超时"] },
      request: { request_id: "fixture-request-001", phase: "wait_response_headers", reason: "request_deadline", worker_phase: "read_field", elapsed_ms: 45680, item_index: 0, response_received: false,
        pending_reads: [{ worker_phase: "read_field", item_index: 1, field_key: "name", elapsed_ms: 45000 }] },
      os: "windows", arch: "amd64", agent_version: "6.2.12.4（模拟）",
    } },
  };
  return {
    share: [{ id: "err", level: "error", created_at: event.timestamp, event, message: event.message },
      { id: "old", level: "info", created_at: event.timestamp, message: "旧版纯文本日志" }],
    local: [{ ...event, id: "err", level: "error", created_at: event.timestamp }],
  };
}

for (const width of [1366, 390]) {
  test(`浏览器排障详情 ${width}px 支持本地日志和公开快照`, async ({ page }, testInfo) => {
    await mockSession(page, { tutorialState: "completed" });
    await page.setViewportSize({ width, height: 900 });
    const { share, local } = browserLogFixture();
    await page.route("**/api/public/position-log-shares/*", route => route.fulfill({ json: { logs: share, expires_at: "2026-11-16T08:00:00Z" } }));
    await page.goto(`/diagnostics/${"a".repeat(64)}`);
    await expect(page.getByText("旧版纯文本日志", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "查看浏览器排障详情" })).toHaveCount(1);
    await page.getByRole("textbox").fill("fixture-request-001");
    await expect(page.getByText("旧版纯文本日志", { exact: true })).toHaveCount(0);
    await expect(page.getByText(/失败时的步骤：读取候选人卡片/)).toBeVisible();
    await page.getByRole("button", { name: "查看浏览器排障详情" }).click();
    await expect(page.getByText("+12 ms 找到候选人列表")).toBeVisible();
    await expect(page.getByText("45.68 秒（45680 ms）", { exact: true })).toBeVisible();
    await expect(page.getByText(/卡片下标（从 0 起）：1 · 字段：姓名（name）/)).toBeVisible();
    await expect(page.locator("dd").getByText("否", { exact: true })).toBeVisible();
    await expect(page.locator("dd").getByText("0", { exact: true })).toBeVisible();
    const bounds = await page.getByText("fixture-request-001", { exact: true }).boundingBox();
    expect(bounds && bounds.x + bounds.width).toBeLessThanOrEqual(width);
    await page.screenshot({ path: testInfo.outputPath(`share-${width}.png`), fullPage: true, animations: "disabled", style: "nextjs-portal { display:none }" });

    await page.route(/\/api\/positions(?:\?.*)?$/, route => route.fulfill({ json: { positions: [
      { id: "fixture-position", name: "合成测试岗位", status: "stopped", is_open: true, platform_id: "51job", config: {} },
    ] } }));
    await page.route("**/api/v1/local/positions/fixture-position/logs?*", route => route.fulfill({ json: { logs: local } }));
    await page.goto("/admin/positions");
    await page.getByRole("button", { name: "日志", exact: true }).first().click();
    await page.getByRole("button", { name: "查看浏览器排障详情" }).click();
    await expect(page.getByText("fixture-request-001", { exact: true })).toBeVisible();
    await expect(page.locator("dd").getByText("否", { exact: true })).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`position-${width}.png`), fullPage: true, animations: "disabled", style: "nextjs-portal { display:none }" });
  });
}

for (const width of [1366, 390]) {
  test(`故障来源和业务影响 ${width}px 在岗位和分享日志一致`, async ({ page }, testInfo) => {
    await mockSession(page, { tutorialState: "completed" });
    await page.setViewportSize({ width, height: 900 });
    const event = {
      timestamp: "2026-11-09T07:44:51Z", message: "候选人处理结束", category: "错误", is_error: true,
      action: "greeting", step: "candidate_timeout", status: "failed", input: {},
      output: { ai_response_diagnostic: { model: "模拟模型", response: "{", response_complete: false, response_completion_unknown: true }, failure_diagnostics: [
        { source: "岗位流程", operation: "处理单个候选人", reason: "单个候选人已用完五分钟预算", limit_ms: 300000 },
        { source: "AI", operation: "最终评分", phase: "等待首段内容", reason: "上层步骤的时限已到", attempt: 2 },
      ] },
    };
    const item = { id: "sample", created_at: event.timestamp, level: "error", message: event.message, event };
    await page.route("**/api/public/position-log-shares/*", route => route.fulfill({ json: { logs: [item] } }));
    await page.goto(`/diagnostics/${"b".repeat(64)}`);
    await page.getByRole("textbox").fill("五分钟预算");
    await expect(page.getByText("AI · 最终评分 · 等待首段内容：上层步骤的时限已到")).toBeVisible();
    await expect(page.getByText("时限 300 秒")).toBeVisible();
    await page.getByText("查看 AI 实际返回（模拟模型）").click();
    await expect(page.getByText(/未见流结束标记，回复是否完整未知/)).toBeVisible();
    await page.getByText("查看 AI 实际返回（模拟模型）").click();
    await page.screenshot({ path: testInfo.outputPath(`sources-${width}.png`), fullPage: true, animations: "disabled" });
    await page.route(/\/api\/positions(?:\?.*)?$/, route => route.fulfill({ json: { positions: [
      { id: "sources", name: "模拟测试岗位", status: "stopped", is_open: true, platform_id: "51job", config: {} },
    ] } }));
    await page.route("**/api/v1/local/positions/sources/logs?*", route => route.fulfill({ json: { logs: [
      { ...event, id: "sample", level: "error", created_at: event.timestamp },
    ] } }));
    await page.goto("/admin/positions");
    await page.getByRole("button", { name: "日志", exact: true }).first().click();
    await expect(page.getByText("岗位流程 · 处理单个候选人：单个候选人已用完五分钟预算")).toBeVisible();
    await expect(page.getByText("尝试次数 2")).toBeVisible();
  });
}

test("手机后台未连接时保留下载入口、作者微信和手动重试", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const options: MockOptions = { disconnected: true, tutorialState: "completed" };
  await mockSession(page, options);
  await page.goto("/admin/accounts");
  const dialog = page.getByRole("dialog", { name: "本地程序未连接", exact: true });
  await dialog.getByRole("radio", { name: /未下载/ }).click();
  const downloadLink = dialog.getByRole("link", { name: "前往下载页" });
  await expect(downloadLink).toHaveAttribute("target", "_blank");
  await expect(downloadLink).toHaveCSS("height", "52px");
  await expect(dialog).toHaveCSS("transform", "none");
  const buttonBox = await downloadLink.boundingBox();
  const groupBox = await dialog.getByRole("radiogroup").boundingBox();
  if (!buttonBox || !groupBox) throw new Error("下载按钮或选项卡未显示");
  expect(buttonBox.width).toBeCloseTo(Math.min(360, groupBox.width), 0);
  expect(buttonBox.x + buttonBox.width / 2).toBeCloseTo(groupBox.x + groupBox.width / 2, 0);
  await page.screenshot({ path: "artifacts/agent-admin-phone.png", animations: "disabled" });
  await dialog.getByRole("button", { name: /还是无法解决/ }).click();
  await expect(dialog.getByRole("img", { name: "GoodHR 作者微信二维码" })).toBeVisible();
  const retry = dialog.getByRole("button", { name: "重新检测" });
  await retry.click();
  await expect(dialog.getByText(/这次还没连上/)).toBeVisible();
  options.disconnected = false;
  await retry.click();
  await expect(dialog).toBeHidden();
});

test("离线弹窗按安装情况提供帮助，前往下载页不计下载，重连后自动关闭", async ({ page }) => {
  const options: MockOptions = { disconnected: true, tutorialState: "completed" };
  const calls = await mockSession(page, options);
  await page.goto("/admin/accounts");
  const dialog = page.getByRole("dialog", { name: "本地程序未连接", exact: true });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("img", { name: "GoodHR 作者微信二维码" })).toHaveCount(0);
  await dialog.getByRole("radio", { name: /未下载/ }).click();
  /** clicks 统计实际提交的安装包点击，展开帮助不应上报。 */
  const clicks = () => calls.filter(call => call.path === "/api/statistics/download-click" && call.method === "POST").length;
  expect(clicks()).toBe(0);
  const downloadLink = dialog.getByRole("link", { name: "前往下载页" });
  await expect(downloadLink).toHaveAttribute("target", "_blank");
  await expect(downloadLink).toHaveCSS("height", "52px");
  await expect(downloadLink).toHaveCSS("width", "360px");
  await expect(downloadLink).toHaveCSS("font-size", "18px");
  await expect(dialog.getByRole("link", { name: /下载 (Windows|macOS) 版/ })).toHaveCount(0);
  await page.screenshot({ path: "artifacts/agent-admin-download.png", animations: "disabled" });
  await dialog.getByRole("button", { name: "稍后处理" }).click();
  await expect(dialog).toBeHidden();
  await page.getByTestId("local-agent-status").click();
  await expect(dialog).toBeVisible();
  await dialog.getByRole("radio", { name: /已下载/ }).click();
  await expect(dialog.getByRole("img", { name: "Chrome 设备上的应用权限开关位置" })).toBeVisible();
  await page.screenshot({ path: "artifacts/agent-admin-connected-help.png", animations: "disabled" });
  options.disconnected = false;
  await dialog.getByRole("button", { name: "重新检测" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByTestId("local-agent-status")).toHaveText("6.2.10.1");
  expect(clicks()).toBe(0);
});
