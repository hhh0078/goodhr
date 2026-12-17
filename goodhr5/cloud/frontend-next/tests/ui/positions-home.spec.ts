/** 本文件验证后台默认进入岗位管理，空岗位引导与关闭列表、加载失败和已有岗位互不干扰。 */
import { expect, test } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [
  { name: "goodhr5_access_token", value: "positions-home-fixture" },
] }] } });

for (const width of [1440, 390]) {
  test(`${width}px 新用户从新增岗位退回教程邀请，重新进入时仍在岗位页`, async ({ page }) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    await mockUniformAdmin(page, true);
    await page.route(/\/api\/user-flow$/, async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      return route.fulfill({
        headers: { "access-control-allow-origin": "*" },
        json: { flow: { version: 2, state: "active", tutorial_completed: false, steps: {} } },
      });
    });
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
      await expect(page.getByRole("menuitem", { name: "岗位管理", exact: true })).toHaveClass(/ant-menu-item-selected/);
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
