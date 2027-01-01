/** 本文件使用完全模拟接口回归充值赠送、活动配置保存、订单展示及赠送余额退款边界。 */
import { test, expect, type Page } from "@playwright/test";

const previewOrigin = new URL(process.env.UI_TEST_BASE_URL || "http://127.0.0.1:5190").origin;
const activities = [
  { amount_cents: 5000, bonus_cents: 500 },
  { amount_cents: 10000, bonus_cents: 2000 },
  { amount_cents: 20000, bonus_cents: 5000 },
];
const policy = "充值后随时可退。";
type MockState = {
  appConfig: Record<string, unknown>;
  calls: { path: string; method: string; body: any }[];
  errors: string[];
};
test.use({
  storageState: { cookies: [], origins: [{ origin: previewOrigin, localStorage: [
    { name: "goodhr5_access_token", value: "test-only-recharge-token" },
  ] }] },
});

/** mockRecharge 拦截全部业务接口和外部资源，所有订单与退款仅写入测试内存。 */
async function mockRecharge(page: Page, options: { trial?: boolean; noActivities?: boolean; refundable?: number; historicalRefund?: boolean; omitLedgerVersion?: boolean } = {}): Promise<MockState> {
  const state: MockState = {
    appConfig: { builtin_ai: { api_key: "test-only-key", default_model: "qwen-test" },
      admin_banners: [{ title: "原有横幅", enabled: false }], future_setting: { keep: true },
      ai_recharge_promotions: options.noActivities ? [] : activities },
    calls: [], errors: [],
  };
  const install = page.getByRole("dialog", { name: "本地程序未连接", exact: true });
  await page.addLocatorHandler(install, async () => {
    await install.getByRole("button", { name: "关闭", exact: true }).click();
  });
  page.on("pageerror", (error) => state.errors.push(error.message));
  await page.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.origin === previewOrigin && !path.startsWith("/api/")) return route.continue();
    if (!["127.0.0.1", "localhost", "goodhr.58it.cn"].includes(url.hostname)) return route.abort();
    const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*", "access-control-allow-methods": "*" };
    if (request.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
    const method = request.method(), body = request.postData() ? request.postDataJSON() : null;
    state.calls.push({ path, method, body });
    let data: any = { ok: true, config: {}, items: [] };
    if (path === "/api/auth/me") data = { user: { id: "recharge-test", email: "recharge@example.invalid", role: "super_admin", has_openid: true } };
    else if (path === "/api/subscription/status") data = { subscription: { active: true, member_type: "max", remaining_days: 30, allow_ai: true, allow_auto_reply: true } };
    else if (path === "/api/ai-wallet") data = {
      time_package: options.trial ? { active: true, expires_at: new Date(Date.now() + (state.calls.some(call => call.path === "/api/payment/refund" && call.method === "POST") ? 20 : 44) * 3600000).toISOString() } : undefined,
      balance: "30.0000", balance_units: 300000, bonus_balance: "20.0000", bonus_balance_units: 200000,
      refundable_balance: "10.0000", default_model: "qwen-test", models: [{ id: "qwen-test", name: "测试模型", description: "千问旗下顶级模型", input_price_per_1m_cents: 50, output_price_per_1m_cents: 70 }],
      recharge_promotions: options.noActivities ? [] : activities };
    else if (path === "/api/wechat-official/status") data = { enabled: false, configured: false, bound: true, followed: true, gift_granted: true };
    else if (path === "/api/config/notification-profile") data = { profile: { completed: true } };
    else if (path === "/api/tenants/invitations/pending") data = { invitations: [] };
    else if (path === "/api/config/user-ai") data = { config: { base_url: "https://goodhr.58it.cn/api/ai-compatible/v1/chat/completions", model: "qwen-test", enabled: true } };
    else if (path === "/api/user-flow") data = { flow: { version: 2, state: "completed", stage: "completed", stage_name: "流程完成", steps: {} } };
    else if (path === "/api/user-flow/state") data = { state: "completed", steps: {} };
    else if (path === "/api/subscription/plans") data = { plans: [] };
    else if (path === "/api/positions") data = { positions: [] };
    else if (path === "/api/candidates") data = { candidates: [], total: 0 };
    else if (path === "/api/v1/runtime/status") data = { version: "6.2.10.1", node_installed: true, camoufox_installed: true, ocr_installed: true, system_runtime: { ready: true } };
    else if (path === "/api/v1/app-update/status") data = { stage: "idle", current_version: "6.2.10.1" };
    else if (path === "/health") data = { ok: true, version: "6.2.10.1" };
    else if (path === "/api/payment/orders" || path === "/api/admin/payment/orders") data = { orders: [{ order_no: "test-paid", order_type: "ai_balance", plan_name: "AI 余额充值", amount_cents: 10000, bonus_amount_cents: 2000, status: "paid" }] };
    else if (path.startsWith("/api/payment/orders/")) data = { order: { status: "pending" } };
    else if (path === "/api/payment/time-plans") data = { plans: [
      { id: "test-trial", name: "合成体验套餐", duration_days: 2, price_cents: 590, balance_cents: 100000 },
      { id: "test-month", name: "合成月套餐", duration_days: 30, price_cents: 2900, balance_cents: 100000 },
      { id: "test-quarter", name: "合成季套餐", duration_days: 90, price_cents: 7900, balance_cents: 100000 },
      { id: "test-year", name: "合成年套餐", duration_days: 365, price_cents: 29900, balance_cents: 100000 },
    ] };
    else if (path === "/api/payment/time-plan") data = {
      order: { order_no: "test-time", plan_name: "合成月套餐", amount: "29.00", amount_cents: 2900 },
      payment: { code_url: "weixin://wxpay/test-time" },
    };
    else if (path === "/api/payment/ai-balance") data = { order: { order_no: "test-pending", plan_name: "AI 余额充值", amount: body.amount_yuan, amount_cents: Number(body.amount_yuan) * 100,
      bonus_amount: "20.00", bonus_amount_cents: 2000 }, payment: { code_url: "weixin://wxpay/test-only" } };
    else if (path === "/api/ai-wallet/records") data = { records: [options.historicalRefund
      ? { id: "legacy-refund", category: "refund", ...(options.omitLedgerVersion ? {} : { wallet_ledger_version: 0 }), change_units: -50000, change: "-5.0000", bonus_change_units: -7000,
        balance_after: "0.0000", reason: "历史退款", created_at: "2026-10-01T10:00:00+08:00" }
      : { id: "refund-record", category: "refund", wallet_ledger_version: 1, change_units: -300000, change: "-30.0000", bonus_change_units: -200000,
        balance_after: "0.0000", reason: "退款并收回赠送", created_at: "2026-10-12T10:00:00+08:00" }], total: 1 };
    else if (path === "/api/payment/refund") {
      const refundable = options.refundable ?? 1000;
      data = method === "POST" ? { message: "测试退款已提交" } : {
        ai_time: options.trial ? { available: true, max_amount_cents: 345, max_amount: "3.45", orders: [
          { order_no: "test-trial", plan_name: "体验套餐", paid_amount: "6.90", duration_days: 2, paid_at: "2026-12-13T12:00:00Z", deducted_days: 1, available: true, max_amount_cents: 345, max_amount: "3.45" },
          { order_no: "test-long", plan_name: "合成季套餐", paid_amount: "79.00", duration_days: 90, paid_at: "2026-12-12T12:00:00Z", deducted_days: 89, available: true, max_amount_cents: 7812, max_amount: "78.12" },
        ] } : undefined,
        membership: { available: false, max_amount_cents: 0, max_amount: "0.00" },
        ai_balance: { available: refundable > 0, max_amount_cents: refundable, max_amount: (refundable / 100).toFixed(2), message: "赠送余额不可退款，当前没有可退金额。" },
      };
    } else if (path === "/api/admin/system/configs/") data = { configs: [
      { config_key: "system.app_config", config_value: JSON.stringify(state.appConfig), enabled: true },
      { config_key: "system.ai_time_plans", config_value: '[{"id":"monthly","name":"包月套餐","duration_days":30,"price_cents":6900,"balance_cents":999900,"enabled":true}]', enabled: true },
      { config_key: "system.wechat_official_account", config_value: '{"enabled":false}', enabled: true },
    ] };
    else if (path === "/api/admin/system/configs/system.app_config" && method === "PUT") state.appConfig = JSON.parse(body.config_value);
    return route.fulfill({ status: 200, headers, json: data });
  });
  return state;
}

for (const [name, path] of [["会员页", "/admin/subscription"]]) {
  test(`${name}只展示订阅套餐，重开后仍可按选中的套餐下单`, async ({ page }, testInfo) => {
    const state = await mockRecharge(page);
    await page.goto(`${previewOrigin}${path}`, { waitUntil: "domcontentloaded" });
    await page.getByRole("button", { name: /^充\s*值$/ }).click();
    const dialog = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
    const month = dialog.getByRole("radio", { name: /30 天合成月套餐 · ￥29.00/ });
    await expect(month).toBeChecked();
    await expect(dialog.getByText("额度无限", { exact: true })).toHaveCount(0);
    await expect(dialog.getByText("约￥0.97/天", { exact: true })).toBeVisible();
    await expect(dialog.getByText(/按量充值|自定义金额|充值 .* 元/)).toHaveCount(0);
    await expect(dialog.getByLabel("充值金额（元）", { exact: true })).toHaveCount(0);
    await expect(dialog.getByText(policy, { exact: true })).toHaveCount(0);
    await expect(dialog.getByRole("button", { name: "去支付", exact: true })).toBeEnabled();
    const quarter = dialog.getByRole("radio", { name: /合成季套餐/ });
    await quarter.check();
    await page.screenshot({ path: testInfo.outputPath(`${name}-recharge.png`), animations: "disabled" });
    await dialog.getByRole("button", { name: "先等等", exact: true }).click();
    await page.getByRole("button", { name: /^充\s*值$/ }).click();
    await expect(quarter).toBeChecked();
    await month.check();
    await dialog.getByRole("button", { name: "去支付", exact: true }).click();
    const confirmation = page.getByRole("dialog", { name: "支付前请确认", exact: true });
    await expect(confirmation).toBeVisible();
    const agreement = confirmation.getByRole("checkbox", { name: "我已阅读并同意《支付协议》" });
    const continuePayment = confirmation.getByRole("button", { name: "继续支付", exact: true });
    await expect(agreement).not.toBeChecked();
    await expect(continuePayment).toBeDisabled();
    expect(state.calls.some(call => call.path === "/api/payment/ai-balance")).toBe(false);
    await agreement.check();
    await continuePayment.click();
    const payment = page.getByRole("dialog", { name: "微信扫码支付", exact: true });
    await expect(payment).toBeVisible();
    expect(state.calls.filter(call => call.path === "/api/payment/ai-balance")).toHaveLength(0);
    expect(state.calls.findLast(call => call.path === "/api/payment/time-plan")?.body).toEqual({ plan_id: "test-month" });
    expect(state.errors).toEqual([]);
  });
}

test("无充值活动时手机端也只能选择订阅套餐", async ({ page }, testInfo) => {
  const state = await mockRecharge(page, { noActivities: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${previewOrigin}/admin/subscription`, { waitUntil: "domcontentloaded" });
  await page.getByRole("button", { name: /^充\s*值$/ }).click();
  const dialog = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
  await expect(dialog.getByRole("radio", { name: /充值.*元/ })).toHaveCount(0);
  await expect(dialog.getByLabel("充值金额（元）", { exact: true })).toHaveCount(0);
  await expect(dialog.getByText("自定义金额")).toHaveCount(0);
  await expect(dialog.getByRole("radio").nth(1)).toBeChecked();
  await expect(dialog.getByText("日均最低", { exact: true })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "去支付", exact: true })).toBeEnabled();
  await expect(dialog.getByText(policy, { exact: true })).toHaveCount(0);
  await expect(dialog.getByText(/退款会收回该笔充值剩余的赠送余额|选好即保存/)).toHaveCount(0);
  await expect(dialog.getByText("输入 ¥0.50 / 输出 ¥0.70 · 每百万 Token", { exact: true })).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("recharge-mobile.png"), animations: "disabled" });
  expect(state.errors).toEqual([]);
});

test("仅一个在售套餐时默认选中，旧模型下架时不回显编号", async ({ page }) => {
  const state = await mockRecharge(page);
  const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*" };
  await page.route("**/api/payment/time-plans", route => route.fulfill({ headers, json: { plans: [
    { id: "hidden", name: "已停用", enabled: false, duration_days: 30, price_cents: 2900 },
    { id: "only", name: "体验套餐", duration_days: 2, price_cents: 590 },
  ] } }));
  await page.route("**/api/config/user-ai", route => route.fulfill({ headers, json: {
    config: { base_url: "https://goodhr.58it.cn/api/ai-compatible/v1/chat/completions", model: "retired-model-id" },
  } }));
  await page.goto("/admin/positions");
  await page.getByRole("button", { name: "AI余额充值", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
  await expect(dialog.getByRole("radio")).toHaveCount(1);
  await expect(dialog.getByRole("radio", { name: /体验套餐/ })).toBeChecked();
  await expect(dialog.getByText("请选择模型", { exact: true })).toBeVisible();
  await expect(dialog).not.toContainText("retired-model-id");
  expect(state.calls.some(call => call.path === "/api/payment/time-plan")).toBe(false);
});

test("时间套餐也要勾选协议，取消重开后重新确认", async ({ page }) => {
  const state = await mockRecharge(page);
  await page.goto("/admin/subscription");
  await page.getByRole("button", { name: "AI余额充值", exact: true }).click();
  const recharge = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
  const plan = recharge.getByRole("radio", { name: /30 天合成月套餐/ });
  await plan.check();
  await expect(recharge.getByRole("radio", { name: /充值 50 元/ })).toHaveCount(0);
  const start = recharge.getByRole("button", { name: "去支付", exact: true });
  await start.click();
  const confirmation = page.getByRole("dialog", { name: "支付前请确认", exact: true });
  const agreement = confirmation.getByRole("checkbox", { name: "我已阅读并同意《支付协议》" });
  const submit = confirmation.getByRole("button", { name: "继续支付", exact: true });
  await expect(confirmation).toContainText("合成月套餐，实付 ￥29.00");
  await expect(submit).toBeDisabled();
  await agreement.check();
  await confirmation.getByRole("button", { name: "我再想想" }).click();
  await expect(plan).toBeChecked();
  await start.click();
  await expect(agreement).not.toBeChecked();
  await expect(submit).toBeDisabled();
  expect(state.calls.some(call => call.path === "/api/payment/time-plan")).toBe(false);
  await agreement.check();
  await submit.click();
  await expect(page.getByRole("dialog", { name: "微信扫码支付", exact: true })).toBeVisible();
  expect(state.calls.filter(call => call.path === "/api/payment/time-plan").map(call => call.body)).toEqual([{ plan_id: "test-month" }]);
});

for (const width of [1366, 390]) {
  test(`多个订阅套餐在 ${width}px 矮窗口内可滚动，支付按钮始终可见`, async ({ page }, testInfo) => {
    await mockRecharge(page);
    await page.setViewportSize({ width, height: 580 });
    await page.goto("/admin/subscription");
    await page.getByRole("button", { name: "AI余额充值", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
    const pay = dialog.getByRole("button", { name: "去支付", exact: true });
    await expect(pay).toBeInViewport({ ratio: 1 });
    const plans = dialog.getByRole("radiogroup", { name: "订阅套餐" });
    await expect(plans.getByRole("radio")).toHaveCount(4);
    await expect(plans.getByRole("radio").nth(1)).toBeChecked();
    const selected = plans.locator("label").filter({ has: page.getByRole("radio", { checked: true }) });
    await expect(selected).not.toHaveCSS("background-color", "rgb(255, 255, 255)");
    await plans.getByRole("radio", { name: /合成年套餐/ }).check();
    await expect(selected).toContainText("合成年套餐");
    await expect(selected).not.toHaveCSS("background-color", "rgb(255, 255, 255)");
    await expect(pay).toBeInViewport({ ratio: 1 });
    await expect(pay).toBeEnabled();
    await page.screenshot({ path: testInfo.outputPath(`短屏充值-${width}.png`), animations: "disabled" });
    await pay.click();
    await expect(page.getByRole("dialog", { name: "支付前请确认" })).toContainText("合成年套餐，实付 ￥299.00");
  });

  test(`充值弹框的退款和消费记录入口可以使用 ${width}px`, async ({ page }, testInfo) => {
    const state = await mockRecharge(page);
    const requests: URLSearchParams[] = [];
    await page.route("**/api/ai-wallet/records?*", async route => {
      const params = new URL(route.request().url()).searchParams;
      requests.push(params);
      const hasFilter = params.get("category") === "ai_usage" && params.get("model") === "qwen" &&
        params.get("start_date") === "2026-12-02" && params.get("end_date") === "2026-12-03";
      return route.fulfill({ json: {
        records: [{
          id: "mock-usage", category: "ai_usage", reason: hasFilter ? "命中的消费记录" : "合成消费记录",
          model_id: "qwen-test", total_tokens: 1024, change: "-0.0123", balance_after: "19.9877",
          created_at: "2026-12-02T04:00:00Z",
        }],
        total: hasFilter ? 1 : 25,
      } });
    });
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/admin/subscription");
    await page.getByRole("button", { name: "AI余额充值", exact: true }).click();
    const recharge = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens", exact: true });
    await expect(recharge.getByText("测试模型", { exact: true })).toBeVisible();
    await expect(recharge).not.toContainText("qwen-test");
    await expect(recharge.getByText("输入 ¥0.50 / 输出 ¥0.70 · 每百万 Token", { exact: true })).toBeVisible();
    await expect(recharge.getByRole("radio", { name: /30 天合成月套餐/ })).toBeVisible();
    await expect(recharge.getByRole("radio").nth(1)).toBeChecked();
    await expect(recharge.getByText("千问旗下顶级模型", { exact: true })).toBeVisible();
    await expect(recharge.getByText("不好用，随时可按剩余时间退款。")).toBeVisible();
    await expect(recharge.getByText("可开发票，开票后无法退款。")).toBeVisible();
    const rechargeBox = await recharge.boundingBox();
    expect(rechargeBox && rechargeBox.x >= 0 && rechargeBox.x + rechargeBox.width <= width).toBeTruthy();
    await page.screenshot({ path: testInfo.outputPath(`充值-${width}.png`), animations: "disabled" });
    const plan = recharge.getByRole("radio", { name: /合成季套餐/ });
    await plan.check();
    await recharge.getByRole("button", { name: "退款", exact: true }).click();
    const refund = page.getByRole("dialog", { name: "申请退款", exact: true });
    await expect(refund.getByText("AI 余额退款", { exact: true })).toBeVisible();
    await expect(refund.getByLabel("退款金额（元）", { exact: true })).toHaveValue("10.00");
    await refund.getByRole("button", { name: "先不退", exact: true }).click();
    await expect(plan).toBeChecked();
    await recharge.getByRole("button", { name: "消费记录", exact: true }).click();
    const records = page.getByRole("dialog", { name: "消费记录", exact: true });
    await expect(records.getByText("合成消费记录", { exact: true }).filter({ visible: true })).toBeVisible();
    await records.locator(".ant-pagination-item-2").click();
    await expect.poll(() => requests.some(params => params.get("page") === "2")).toBe(true);
    await records.getByRole("combobox", { name: "流水类型" }).click();
    await page.locator(".ant-select-item-option").filter({ hasText: "AI调用" }).click();
    await records.getByRole("textbox", { name: "模型", exact: true }).fill("qwen");
    const start = records.getByRole("textbox", { name: "开始日期" });
    await start.fill("2026-12-02");
    await start.press("Enter");
    const end = records.getByRole("textbox", { name: "结束日期" });
    await end.fill("2026-12-03");
    await end.press("Enter");
    await expect(records.getByText("命中的消费记录", { exact: true }).filter({ visible: true })).toBeVisible();
    expect(requests.at(-1)?.get("page")).toBe("1");
    expect(requests.at(-1)?.has("email")).toBe(false);
    const box = await records.boundingBox();
    expect(box && box.x >= 0 && box.x + box.width <= width).toBeTruthy();
    await page.screenshot({ path: testInfo.outputPath(`账单-${width}.png`), animations: "disabled" });
    await page.keyboard.press("Escape");
    await expect(plan).toBeChecked();
    expect(state.calls.filter(call => call.method === "POST" && call.path.startsWith("/api/payment/"))).toEqual([]);
  });
}

test("其他配置中新增和删除充值活动，保存保留全部其他系统字段", async ({ page }, testInfo) => {
  const state = await mockRecharge(page, { noActivities: true });
  const original = structuredClone(state.appConfig);
  await page.goto(`${previewOrigin}/admin/system-config`, { waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "其他配置", exact: true }).click();
  await page.getByRole("menuitem", { name: /充值活动配置/ }).click();
  await page.getByRole("button", { name: "新增活动", exact: true }).click();
  await page.getByLabel("充值门槛 1（元）", { exact: true }).fill("100");
  await page.getByLabel("赠送金额 1（元）", { exact: true }).fill("20");
  await page.getByLabel("赠送金额 1（元）", { exact: true }).press("Tab");
  await page.getByRole("button", { name: "新增活动", exact: true }).click();
  await page.getByLabel("充值门槛 2（元）", { exact: true }).fill("100");
  await page.getByLabel("赠送金额 2（元）", { exact: true }).fill("5");
  await page.getByLabel("赠送金额 2（元）", { exact: true }).press("Tab");
  await expect(page.getByText("第 2 个活动的充值门槛重复了。", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "保存当前配置", exact: true })).toBeDisabled();
  await page.getByRole("button", { name: "删除活动 2", exact: true }).click();
  await page.screenshot({ path: testInfo.outputPath("recharge-config.png"), animations: "disabled" });
  await page.getByRole("button", { name: "保存当前配置", exact: true }).click();
  await expect.poll(() => state.appConfig.ai_recharge_promotions).toEqual([{ amount_cents: 10000, bonus_cents: 2000 }]);
  expect(state.appConfig).toEqual({ ...original, ai_recharge_promotions: [{ amount_cents: 10000, bonus_cents: 2000 }] });
  await page.getByRole("button", { name: "删除活动 1", exact: true }).click();
  await page.getByRole("button", { name: "保存当前配置", exact: true }).click();
  await expect.poll(() => state.appConfig.ai_recharge_promotions).toEqual([]);
  expect(state.appConfig).toEqual(original);
  expect(state.errors).toEqual([]);
});

test("退款额度由后端核定，流水区分 10 元实际退款和 20 元赠送收回", async ({ page }) => {
  const state = await mockRecharge(page);
  await page.goto(`${previewOrigin}/admin/subscription`, { waitUntil: "domcontentloaded" });
  await expect(page.getByRole("columnheader", { name: "实付金额", exact: true })).toBeVisible();
  await expect(page.getByText("赠送 ￥20.00", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "退款", exact: true }).click();
  const refund = page.getByRole("dialog", { name: "申请退款", exact: true });
  await expect(refund.getByLabel("退款金额（元）", { exact: true })).toHaveValue("10.00");
  await expect(refund.getByText(/退款会收回该笔充值剩余的赠送余额/)).toBeVisible();
  await refund.getByRole("button", { name: "先不退", exact: true }).click();
  await page.getByRole("tab", { name: "AI 使用记录", exact: true }).click();
  await expect(page.getByText("实际退款 ￥10.00", { exact: true })).toBeVisible();
  await expect(page.getByText("收回赠送 ￥20.0000", { exact: true })).toBeVisible();
  expect(state.errors).toEqual([]);
});

test("仅剩赠送余额时退款按钮禁止提交", async ({ page }) => {
  const state = await mockRecharge(page, { refundable: 0 });
  await page.goto(`${previewOrigin}/admin/subscription`, { waitUntil: "domcontentloaded" });
  await page.getByRole("button", { name: "退款", exact: true }).click();
  const refund = page.getByRole("dialog", { name: "申请退款", exact: true });
  await expect(refund.getByText("赠送余额不可退款，当前没有可退金额。", { exact: true })).toBeVisible();
  await expect(refund.getByRole("button", { name: "确认退款", exact: true })).toBeDisabled();
  expect(state.calls.filter((call) => call.path === "/api/payment/refund" && call.method === "POST")).toHaveLength(0);
  expect(state.errors).toEqual([]);
});

test("管理员支付记录分列显示 100 元实付和 20 元赠送", async ({ page }) => {
  const state = await mockRecharge(page);
  await page.goto(`${previewOrigin}/admin/payment-records`, { waitUntil: "domcontentloaded" });
  await expect(page.getByRole("columnheader", { name: "实付金额", exact: true })).toBeVisible();
  await expect(page.getByRole("columnheader", { name: "赠送余额", exact: true })).toBeVisible();
  await expect(page.getByRole("cell", { name: "￥100.00", exact: true })).toBeVisible();
  await expect(page.getByRole("cell", { name: "￥20.00", exact: true })).toBeVisible();
  expect(state.errors).toEqual([]);
});

for (const omitLedgerVersion of [false, true]) {
test(`历史退款${omitLedgerVersion ? "未提供版本" : "版本 0"}的迁移赠送变化不用于猜测实际退款现金`, async ({ page }) => {
  const state = await mockRecharge(page, { historicalRefund: true, omitLedgerVersion });
  await page.goto(`${previewOrigin}/admin/subscription`, { waitUntil: "domcontentloaded" });
  await page.getByRole("tab", { name: "AI 使用记录", exact: true }).click();
  await expect(page.getByText("￥-5.0000", { exact: true })).toBeVisible();
  await expect(page.getByText("历史退款，金额请以支付渠道记录为准。", { exact: true })).toBeVisible();
  await expect(page.getByText(/实际退款 ￥/)).toHaveCount(0);
  await expect(page.getByText(/收回赠送 ￥/)).toHaveCount(0);
  expect(state.errors).toEqual([]);
});
}

for (const width of [1366, 390]) {
  test(`套餐天数优先，按订单退回剩余整天并刷新顶部 ${width}px`, async ({ page }, info) => {
    const state = await mockRecharge(page, { trial: true });
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/admin/subscription");
    const balance = page.getByRole("button", { name: "查看套餐或充值" });
    await expect(balance).toHaveText("剩余 2 天");
    await page.screenshot({ path: info.outputPath(`days-${width}.png`), animations: "disabled" });
    await balance.click();
    const recharge = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens" });
    await recharge.getByRole("button", { name: "退款", exact: true }).click();
    const refund = page.getByRole("dialog", { name: "申请退款" });
    await expect(refund.getByText("套餐退款", { exact: true })).toBeVisible();
    await expect(refund).toContainText("已用 1 天，可退 1 天");
    const amount = refund.getByLabel("退款金额（元）");
    await expect(amount).toHaveValue("3.45");
    await expect(amount).not.toBeEditable();
    const order = refund.getByLabel("套餐订单");
    await order.click();
    await page.locator(".ant-select-item-option").filter({ hasText: "合成季套餐" }).click();
    await expect(amount).toHaveValue("78.12");
    await order.click();
    await page.locator(".ant-select-item-option").filter({ hasText: "体验套餐" }).click();
    await expect(amount).toHaveValue("3.45");
    await expect(page.locator(".ant-select-dropdown:visible")).toHaveCount(0);
    await page.screenshot({ path: info.outputPath(`trial-refund-${width}.png`), animations: "disabled" });
    await refund.getByRole("button", { name: "确认退款" }).click();
    await expect(refund).toBeHidden();
    await expect(balance).toHaveText("剩余 1 天");
    expect(state.calls.filter(call => call.path === "/api/payment/refund" && call.method === "POST").map(call => call.body))
      .toEqual([{ refund_type: "ai_time", amount_yuan: "3.45", order_no: "test-trial" }]);
    expect(state.errors).toEqual([]);
  });

  test(`官网预选套餐，查看协议不勾选、不下单，返回保留选择 ${width}px`, async ({ page }, info) => {
    const state = await mockRecharge(page);
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/admin/positions?time_plan=test-quarter");
    const recharge = page.getByRole("dialog", { name: "订阅套餐，不限招呼数量，不限Tokens" });
    await expect(recharge.getByRole("radio", { name: /合成季套餐/ })).toBeChecked();
    await recharge.getByRole("button", { name: "去支付" }).click();
    const confirmation = page.getByRole("dialog", { name: "支付前请确认" });
    const check = confirmation.getByRole("checkbox", { name: "我已阅读并同意《支付协议》" });
    const button = confirmation.getByRole("button", { name: "《支付协议》" });
    await expect(check).not.toBeChecked();
    await expect(confirmation).not.toHaveClass(/zoom/);
    await page.screenshot({ path: info.outputPath(`before-pay-${width}.png`), animations: "disabled" });
    await button.click();
    const agreement = page.getByRole("dialog", { name: "支付协议", exact: true });
    await expect(agreement).toContainText("合成季套餐，实付 ￥79.00，有效 90 天");
    await expect(agreement).toContainText("使用不足一天按一天算");
    await expect(agreement.getByRole("button", { name: "继续支付" })).toHaveCount(0);
    await page.screenshot({ path: info.outputPath(`terms-${width}.png`), animations: "disabled" });
    await agreement.getByRole("button", { name: "返回确认" }).click();
    await expect(check).not.toBeChecked();
    await expect(confirmation.getByRole("button", { name: "继续支付" })).toBeDisabled();
    await check.check();
    await button.click();
    await expect(agreement).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(check).toBeChecked();
    expect(state.calls.some(call => call.path === "/api/payment/time-plan")).toBe(false);
    expect(state.errors).toEqual([]);
  });
}

for (const width of [1366, 390]) {
  test(`后台套餐额度单位和默认值 ${width}px`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 880 });
    await mockRecharge(page);
    await page.goto(`${previewOrigin}/admin/system-config`, { waitUntil: "domcontentloaded" });
    await page.getByRole("tab", { name: "订阅支付", exact: true }).click();
    if (width > 600) {
      await page.getByRole("menuitem", { name: /AI 时间套餐/ }).click();
    } else {
      await page.getByRole("combobox", { name: "选择配置" }).click();
      await page.locator(".ant-select-item-option").filter({ hasText: "AI 时间套餐" }).click();
    }
    await expect(page.getByText(/省略 balance_cents 时默认 999900 分（9,999 元）/)).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`plan-${width}.png`), animations: "disabled" });
  });
}
