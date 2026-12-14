/** 本文件通过本机模拟接口验证桌面、手机关键词规则编辑与缺少组件时的自动安装。 */
import { expect, test } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [{ name: "goodhr5_access_token", value: "keyword-fixture" }] }] } });
const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };

for (const width of [1440, 390]) {
  test(`${width}px 自动规则回显、增删和手动保存`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 930 });
    const state = await mockUniformAdmin(page);
    let position: Record<string, any> = {
      id: "synthetic-rule", name: "工艺工程师", platform_id: "boss", creator_email: "uniform@example.invalid", is_open: true, status: "stopped",
      common_config: { mode_default: "keyword", detail_mode: "ai" }, keyword_config: { selection: "auto", rules_version: "v1" },
      keywords: ["光刻", "刻蚀"], exclude_keywords: ["销售"], is_and_mode: true, ai_config: { position_requirement: "必须包含光刻、刻蚀，排除销售" },
    };
    const saves: Record<string, any>[] = [];
    await page.route(/\/api\/platforms\/config\//, route => route.fulfill({ headers, json: { configs: [{ config_key: "platform.boss", config_value: { id: "boss", open: true } }] } }));
    await page.route(/\/api\/positions(?:\?|$)/, async route => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      if (route.request().method() === "POST") {
        const data = route.request().postDataJSON();
        saves.push(data);
        position = { ...position, ...data, keyword_config: { ...data.keyword_config, rules_version: "v1" } };
        return route.fulfill({ headers, json: { ok: true, position } });
      }
      return route.fulfill({ headers, json: { positions: [position], total: 1 } });
    });
    await page.goto("/admin/positions");
    const card = page.locator('[data-position-id="synthetic-rule"]').first();
    await expect(card).toContainText("光刻、刻蚀");
    await expect(card).toContainText("销售");
    await card.getByRole("button", { name: "编辑", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "编辑岗位模板", exact: true });
    await expect(dialog.getByRole("radio", { name: "自动选择" })).toBeChecked();
    await expect(dialog.getByRole("radio", { name: "全部匹配" })).toBeChecked();
    const include = dialog.getByRole("combobox", { name: "匹配关键词" });
    await include.fill("Spring Boot");
    await include.press("Enter");
    await expect(dialog.getByRole("radio", { name: "关键词", exact: true })).toBeChecked();
    await dialog.getByRole("radio", { name: "任意匹配" }).click();
    const exclude = dialog.getByRole("combobox", { name: "排除关键词" });
    await exclude.press("Backspace");
    await exclude.fill("实习生");
    await exclude.press("Enter");
    await expect(dialog.locator(".ant-select-selection-item-content").filter({ hasText: "实习生" })).toBeVisible();
    const box = await dialog.boundingBox();
    expect(box && box.x >= 0 && box.x + box.width <= width).toBeTruthy();
    await page.screenshot({ path: info.outputPath(`rules-${width}.png`), animations: "disabled" });
    await dialog.getByRole("button", { name: "保存修改", exact: true }).click();
    await expect(dialog).toBeHidden();
    expect(saves).toHaveLength(1);
    expect(saves[0]).toMatchObject({ keywords: ["光刻", "刻蚀", "Spring Boot"], exclude_keywords: ["实习生"], is_and_mode: false, keyword_config: { selection: "keyword" } });
    await expect(card).toContainText("任意匹配");
    expect(state.errors).toEqual([]);
    expect(state.writes).toEqual([]);
  });
}

test("浏览器就绪但缺少 Node 时自动补装，不需要确认", async ({ page }) => {
  await mockUniformAdmin(page);
  const asset = { url: "https://example.invalid/runtime.zip", sha256: "a".repeat(64) };
  const assets = { mac: asset };
  let requests = 0;
  await page.route("**/api/runtime/config", route => route.fulfill({ headers, json: { config: { runtime_components: { node_runtime: assets, camoufox: assets } } } }));
  await page.route("**/api/v1/runtime/status", route => route.fulfill({ headers, json: { platform: "darwin-arm64", node_installed: requests > 0, camoufox_installed: true, install_progress: { stage: "installed", running: false } } }));
  await page.route("**/api/v1/runtime/install", route => {
    if (route.request().method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
    requests++;
    return route.fulfill({ headers, json: { ok: true } });
  });
  await page.goto("/admin/positions");
  await expect.poll(() => requests).toBe(1);
  await expect(page.getByRole("dialog", { name: "准备必要组件" })).toBeHidden();
  expect(requests).toBe(1);
});
