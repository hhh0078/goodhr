// 本文件用模拟接口验证新用户七天曲线和每日数字，不访问真实账号或下载真实程序。
import { test, expect } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin, expectUniformNetwork } from "./admin-uniform-fixture";

const storageState = { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [{ name: "goodhr5_access_token", value: "week-synthetic" }] }] };

test.describe("管理员新用户统计", () => {
  test.use({ storageState });
  for (const width of [1366, 390]) {
    test(`注册当天表现 ${width}px 八条折线、缺失值和日期切换`, async ({ page }, info) => {
      await page.setViewportSize({ width, height: width > 600 ? 920 : 844 });
      const state = await mockUniformAdmin(page);
      await page.goto("/admin/statistics");
      const week = page.getByTestId("registration-week");
      await expect(week).toBeVisible({ timeout: 30000 });
      await expect(week.locator("[data-series]")).toHaveCount(8);
      await expect(week.locator('[data-series="download_clicks"] circle')).toHaveCount(5);
      await expect(week.locator("rect")).toHaveCount(7);
      await expect(week.locator('[data-series="runtime_downloads"] circle')).toHaveCount(4);
      await expect(week.getByRole("button", { name: /^开始下载组件/ })).toContainText("15人");
      await expect(week.getByRole("button", { name: /^下载或安装失败/ })).toContainText("3人");
      await expect(week.getByRole("button", { name: /^注册账号/ })).toContainText("29人");
      await expect(week.getByRole("button", { name: /^打招呼成功/ })).toContainText("7人");
      const bounds = await week.boundingBox();
      expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width);
      await page.screenshot({ path: info.outputPath(`overview-${width}.png`) });
      await week.screenshot({ path: info.outputPath(`week-${width}.png`) });
      await week.locator("rect").first().click();
      await expect(week.getByRole("button", { name: /^安装包点击/ })).toContainText("—");
      await expect(week.getByRole("button", { name: /^下载或安装失败/ })).toContainText("—");
      await week.getByRole("button", { name: /^下载或安装失败/ }).click();
      await expect(week.locator('[data-series="runtime_failures"]')).toHaveCount(0);
      await week.getByRole("button", { name: /^下载或安装失败/ }).click();
      const registered = week.getByRole("button", { name: /^注册账号/ });
      await expect(registered).toContainText("8人");
      await registered.click();
      await expect(week.locator("[data-series]")).toHaveCount(7);
      await registered.click();
      await expect(week.locator("[data-series]")).toHaveCount(8);
      await page.getByTestId("statistics-toolbar").locator(".ant-select").first().click();
      await page.locator(".ant-select-item-option").filter({ hasText: "昨天" }).click();
      await expect(week).not.toContainText("截至现在");
      await expect(week.locator("rect")).toHaveCount(7);
      expectUniformNetwork(state);
    });
  }

  test("无注册时展示真实零值", async ({ page }) => {
    await mockUniformAdmin(page, true);
    await page.goto("/admin/statistics");
    const week = page.getByTestId("registration-week");
    await expect(week.getByRole("button", { name: /^安装包点击/ })).toContainText("0次");
    await expect(week.getByRole("button", { name: /^注册账号/ })).toContainText("0人");
    await expect(week.getByRole("button", { name: /^下载或安装失败/ })).toContainText("0人");
    await expect(week.locator("svg")).not.toHaveAttribute("viewBox", /NaN/);
  });
});
