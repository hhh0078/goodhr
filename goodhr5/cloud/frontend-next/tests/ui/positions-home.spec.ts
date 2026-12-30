/** 本文件验证后台默认进入自动打招呼，空岗位引导与关闭列表、加载失败和已有岗位互不干扰。 */
import { expect, test, type Page } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [
  { name: "goodhr5_access_token", value: "positions-home-fixture" },
] }] } });

/** mockNewUser 为教程准备尚未建岗且本地组件就绪的新账号，拦截所有业务请求。 */
async function mockNewUser(page: Page) {
  await mockUniformAdmin(page, true);
  await page.route(/\/api\/user-flow$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({
      headers: { "access-control-allow-origin": "*" },
      json: { flow: { version: 2, state: "active", tutorial_completed: false, steps: {} } },
    });
  });
}

for (const width of [1440, 390]) {
  test(`${width}px 新用户从新增岗位退回教程邀请，重新进入时仍在岗位页`, async ({ page }) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await mockNewUser(page);
    await page.goto("/admin/positions");
    const invite = page.getByRole("button", { name: "好，带我跑一遍" });
    await invite.click();
    const tour = page.getByTestId("onboarding-tour");
    await expect(tour).toHaveAttribute("data-step", "position-create");
    await page.getByRole("button", { name: "上一步", exact: true }).click();
    await expect(invite).toBeVisible();
    await expect(page).toHaveURL(/\/admin\/positions$/);
    await invite.click();
    await expect(tour).toHaveAttribute("data-step", "position-create");
    await page.locator('[data-onboarding="position-create"]').click();
    await expect(tour).toHaveAttribute("data-step", "position-platform");
  });

  test(`${width}px 旧入口保留参数，空列表居中新增并打开原有表单`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await mockUniformAdmin(page, true);
    await page.goto("/admin?source=local#jobs");
    await expect(page).toHaveURL(/\/admin\/positions\?source=local#jobs$/);
    await expect(page.getByRole("menuitem", { name: "控制台", exact: true })).toHaveCount(0);
    if (width > 768) {
      await expect(page.getByRole("menuitem", { name: "自动打招呼", exact: true })).toHaveClass(/ant-menu-item-selected/);
    }
    const create = page.getByRole("button", { name: "新增岗位", exact: true });
    await expect(create).toBeVisible();
    await expect(page.locator('[data-onboarding="position-create"]')).toHaveCount(1);
    const button = (await create.boundingBox())!;
    const content = (await page.locator(".goodhr-admin-content").boundingBox())!;
    expect(button.height).toBeGreaterThanOrEqual(44);
    expect(Math.abs(button.x + button.width / 2 - content.x - content.width / 2)).toBeLessThan(5);
    expect(button.y + button.height).toBeLessThan(content.y + content.height);
    await page.screenshot({ path: info.outputPath(`empty-${width}.png`), animations: "disabled" });
    await create.click();
    const form = page.getByRole("dialog", { name: "新建岗位模板", exact: true });
    await expect(form).toBeVisible();
    await form.getByRole("button", { name: "取消", exact: true }).click();
    await expect(form).toBeHidden();
    await page.getByTestId("positions-toolbar").getByText("关闭", { exact: true }).click();
    await expect(page.getByText("暂时没有关闭的岗位")).toBeVisible();
    await expect(create).toHaveCount(0);
  });
}

test("读取失败给出重试，已有岗位保留右上角入口", async ({ page }) => {
  await mockUniformAdmin(page);
  await page.route(/\/api\/positions\?is_open=true$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ status: 503, headers: { "access-control-allow-origin": "*" }, json: { error: "读取岗位失败" } });
  });
  await page.goto("/admin/positions");
  const retry = page.getByRole("button", { name: "重试", exact: true });
  await expect(retry).toBeVisible();
  await expect(page.getByRole("button", { name: "新增岗位", exact: true })).toHaveCount(0);
  await page.unroute(/\/api\/positions\?is_open=true$/);
  await retry.click();
  await expect(page.locator("[data-position-id]").first()).toBeVisible();
  await expect(page.getByTestId("positions-toolbar").getByRole("button", { name: "新建岗位", exact: true })).toBeVisible();
});

for (const [width, height] of [[1440, 900], [390, 844], [375, 667]]) {
  test(`${width}px 岗位教程选模式、录入关键词、返回复核后仅修改原岗位`, async ({ page }, info) => {
    await page.setViewportSize({ width, height });
    await mockNewUser(page);
    const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
    const saves: Record<string, unknown>[] = [];
    let position: Record<string, unknown> | undefined;
    await page.route(/\/api\/platforms\/config\//, route => route.fulfill({ headers, json: { configs: [
      { config_key: "platform.boss", config_value: { id: "boss", open: true } },
    ] } }));
    await page.route(/\/api\/positions(?:\?|$)/, async route => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      if (route.request().method() === "POST") {
        const data = route.request().postDataJSON();
        saves.push(data);
        position = { ...data, keyword_config: { ...data.keyword_config, rules_version: "v1" }, id: "tour-position", creator_email: "uniform@example.invalid", is_open: true, status: "stopped" };
        return route.fulfill({ headers, json: { ok: true, position } });
      }
      return route.fulfill({ headers, json: { positions: position ? [position] : [], total: position ? 1 : 0 } });
    });
    await page.goto("/admin/positions");
    await page.getByRole("button", { name: "好，带我跑一遍" }).click();
    const tour = page.getByTestId("onboarding-tour");
    /** step 检查遮罩当前指向的真实字段。 */
    const step = (field: string) => expect(tour).toHaveAttribute("data-step", "position-" + field);
    /** target 定位弹窗和岗位卡片中实际可操作的入口。 */
    const target = (field: string) => page.locator(`[data-onboarding="position-${field}"]`);
    const back = page.getByRole("button", { name: "上一步", exact: true });
    /** checkTip 确认顶部进度条没有挡住气泡，且操作键没有盖住表单。 */
    async function checkTip(field: string) {
      const progress = page.getByRole("region", { name: "新手教程总进度" });
      await expect.poll(async () => {
        const [header, title, buttons, form] = await Promise.all([progress.boundingBox(), tour.boundingBox(), back.boundingBox(), target(field).boundingBox()]);
        if (!header || !title || !buttons || !form) return false;
        return title.y >= header.y + header.height && buttons.y + buttons.height <= height &&
          (buttons.y + buttons.height <= form.y || title.y >= form.y + form.height);
      }).toBeTruthy();
    }
    await step("create");
    await target("create").click();
    await step("platform");
    await target("platform").getByText(/Boss直聘/i).click();
    await step("name");
    await target("name").fill("工艺工程师");
    await target("name").press("Enter");
    await step("filter-mode");
    await page.reload();
    await step("filter-mode");
    await expect(target("name")).toHaveValue("工艺工程师");
    await checkTip("filter-mode");
    await page.screenshot({ path: info.outputPath("choices.png") });
    await target("filter-mode").getByText("自动选择", { exact: true }).click();
    await step("requirement");
    await back.click();
    await step("filter-mode");
    await target("filter-mode").getByText("关键词模式", { exact: true }).click();
    await step("keywords");
    await expect(target("keywords").getByRole("radio", { name: "任意匹配" })).toBeChecked();
    await expect(target("requirement")).toHaveCount(0);
    const include = page.getByRole("combobox", { name: "匹配关键词" });
    const exclude = page.getByRole("combobox", { name: "排除关键词" });
    await include.click();
    await include.fill("薄膜，光刻");
    await include.press("Enter");
    await expect(target("keywords").getByText("光刻", { exact: true })).toBeVisible();
    await page.reload();
    await step("keywords");
    await expect(target("keywords").getByText("光刻", { exact: true })).toBeVisible();
    await expect(target("requirement")).toHaveCount(0);
    await target("keywords").getByText("全部匹配").click();
    await expect(target("keywords").getByText(/两个词都出现才匹配/)).toBeVisible();
    await exclude.click();
    await exclude.fill("实习生");
    await page.locator(".ant-tour").getByText(/填好点这里继续/).click();
    await step("save");
    await target("save").click();
    await step("start");
    expect(saves[0]).toMatchObject({ keywords: ["薄膜", "光刻"], exclude_keywords: ["实习生"], is_and_mode: true, keyword_config: { selection: "keyword" } });
    await back.click();
    await step("edit");
    await target("edit").filter({ visible: true }).click();
    await step("save");
    await back.click();
    await step("keywords");
    await page.reload();
    await step("keywords");
    await expect(page.getByRole("dialog", { name: "编辑岗位模板" })).toBeVisible();
    await expect(target("keywords").getByRole("radio", { name: "全部匹配" })).toBeChecked();
    await expect(target("keywords").getByText("实习生", { exact: true })).toBeVisible();
    await checkTip("keywords");
    await page.screenshot({ path: info.outputPath("edit.png") });
    await back.click();
    await step("filter-mode");
    await target("filter-mode").getByText("AI 模式", { exact: true }).click();
    await step("requirement");
    await target("requirement").fill("有薄膜生产经验");
    await target("requirement").press("Tab");
    await step("save");
    await target("save").click();
    await step("start");
    expect(saves).toHaveLength(2);
    expect(saves[1]).toMatchObject({ id: "tour-position", keyword_config: { selection: "ai" }, ai_config: { position_requirement: "有薄膜生产经验" } });
  });
}

for (const width of [1366, 390])
  test("从 JD 创建的岗位须先配置打招呼 " + width, async ({ page }) => {
    await page.setViewportSize({ width, height: 850 });
    const state = await mockUniformAdmin(page);
    await page.route("**/api/positions?**", (route) =>
      route.fulfill({
        headers: { "access-control-allow-origin": "*" },
        json: {
          positions: [
            {
              id: "draft-only",
              name: "物流调度员",
              platform_id: "boss",
              creator_email: "uniform@example.invalid",
              is_open: true,
              status: "stopped",
              common_config: { greeting_pending: true },
              ai_config: { position_requirement: "有调度经验优先" },
            },
          ],
          total: 1,
        },
      }),
    );
    await page.goto("/admin/positions");
    await expect(page.getByText("BOSS直聘 · 打招呼待配置")).toBeVisible();
    await expect(page.getByRole("button", { name: "开始", exact: true })).toHaveCount(0);
    await page.screenshot({ path: "artifacts/jd-greeting-" + width + ".png", animations: "disabled" });
    await page.getByRole("button", { name: "配置打招呼" }).click();
    const form = page.getByRole("dialog", { name: "编辑岗位模板" });
    await expect(form).toBeVisible();
    await expect(form.locator("textarea").filter({ hasText: "有调度经验优先" }).first()).toBeVisible();
    expect(state.calls.filter((call) => /\/(run|start|page\/open)$/.test(call.path))).toEqual([]);
  });
