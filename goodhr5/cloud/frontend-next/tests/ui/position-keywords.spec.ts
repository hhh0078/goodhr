/** 本文件通过本机模拟接口验证桌面、手机关键词规则编辑与缺少组件时的自动安装。 */
import { expect, test } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [{ name: "goodhr5_access_token", value: "keyword-fixture" }] }] } });
const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };

for (const width of [1440, 390]) {
  test(`${width}px 旧零值需重新填写才按首轮打招呼，改回正分恢复双轮`, async ({ page }) => {
    await page.setViewportSize({ width, height: 930 });
    await mockUniformAdmin(page);
    let item: Record<string, any> = {
      id: "legacy-zero", name: "历史岗位", is_open: true, platform_id: "boss", status: "stopped",
      common_config: { mode_default: "ai" }, keyword_config: { selection: "ai" },
      ai_config: { detail_score_threshold: 0, greet_score_threshold: 0, position_requirement: "工艺工程师" },
    };
    await page.route(/\/api\/positions(?:\?|$)/, async route => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      if (route.request().method() === "POST") {
        item = { ...item, ...route.request().postDataJSON() };
        return route.fulfill({ headers, json: { ok: true, position: item } });
      }
      return route.fulfill({ headers, json: { positions: [item], total: 1 } });
    });
    await page.goto("/admin/positions");
    const edit = page.locator('[data-position-id="legacy-zero"]').first().getByRole("button", { name: "编辑", exact: true });
    const dialog = page.getByRole("dialog", { name: "编辑岗位模板", exact: true });
    const advanced = dialog.getByText("高级设置", { exact: true });
    const score = dialog.getByLabel("打招呼阈值分", { exact: true });
    const save = dialog.getByRole("button", { name: /保存修改/ });
    const active = dialog.getByText(/首轮达到 60 分就直接打招呼/);
    await edit.click();
    await advanced.click();
    await expect(dialog.getByText(/这是旧设置，仍按两轮筛选/)).toBeVisible();
    await dialog.getByLabel("岗位名称", { exact: true }).fill("只改名称");
    await save.click();
    await expect(dialog).toBeHidden();
    expect(item.ai_config).toMatchObject({ greet_score_threshold: 0, greet_from_card: false });
    await edit.click();
    await advanced.click();
    await score.clear();
    await score.blur();
    await expect(active).toHaveCount(0);
    await score.fill("0");
    await score.blur();
    await expect(active).toBeVisible();
    await save.click();
    await expect(dialog).toBeHidden();
    expect(item.ai_config).toMatchObject({ greet_score_threshold: 0, greet_from_card: true });
    await edit.click();
    await advanced.click();
    await expect(active).toBeVisible();
    await score.fill("81");
    await score.blur();
    await save.click();
    await expect(dialog).toBeHidden();
    expect(item.ai_config).toMatchObject({ greet_score_threshold: 81, greet_from_card: false });
  });

  test(`${width}px 自动规则回显、增删和手动保存`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 930 });
    const state = await mockUniformAdmin(page);
    let position: Record<string, any> = {
      id: "synthetic-rule", name: "工艺工程师", platform_id: "boss", creator_email: "uniform@example.invalid", is_open: true, status: "stopped",
      common_config: { mode_default: "keyword", detail_mode: "ai" }, keyword_config: { selection: "auto", rules_version: "v1" },
      keywords: ["光刻", "刻蚀", "Spring Boot"], exclude_keywords: ["Big Data", "销售"], is_and_mode: true, ai_config: { position_requirement: "必须包含光刻、刻蚀，排除销售" },
    };
    const saves: Record<string, any>[] = [];
    await page.route(/\/api\/platforms\/config\//, route => route.fulfill({ headers, json: { configs: [
      { config_key: "platform.boss", config_value: { id: "boss", open: true } },
      { config_key: "platform.hliepin", config_value: { id: "hliepin", open: true } },
    ] } }));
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
    const modes = dialog.locator('[data-onboarding="position-filter-mode"]');
    const rules = modes.locator("..");
    const requirement = dialog.locator('[data-onboarding="position-requirement"]');
    const optimize = dialog.getByRole("button", { name: /AI 优化岗位要求/ });
    const cards = modes.locator(".goodhr-choice");
    await expect(cards).toHaveCount(3);
    await expect(cards.locator(".goodhr-choice-description")).toHaveText([/保存时根据岗位要求/, /不消耗 AI 余额/, /按用量扣 AI 余额/]);
    await expect(modes.getByRole("radio", { name: /自动选择/ })).toBeChecked();
    await expect(requirement).toHaveValue("必须包含光刻、刻蚀，排除销售");
    const matching = dialog.getByRole("radiogroup", { name: "匹配方式" });
    const any = matching.getByRole("radio", { name: "任意匹配" });
    const all = matching.getByRole("radio", { name: "全部匹配" });
    const anyExample = dialog.getByText(/「Java，Python」。出现任意一个词就匹配/);
    const allExample = dialog.getByText(/「Java，Python」。两个词都出现才匹配/);
    const excludeExample = dialog.getByText(/「实习，兼职」。出现任意一个词就跳过/);
    await expect(matching.getByRole("radio").first()).toHaveAccessibleName("任意匹配");
    await expect(all).toBeChecked();
    await expect(allExample).toBeVisible();
    await expect(excludeExample).toBeVisible();
    await requirement.fill("保留这份岗位要求");
    const include = dialog.getByRole("combobox", { name: "匹配关键词" });
    await include.fill("薄膜");
    await include.press("Enter");
    await expect(modes.getByRole("radio", { name: /关键词模式/ })).toBeChecked();
    await expect(any).toBeChecked();
    await expect(anyExample).toBeVisible();
    await all.click();
    await expect(allExample).toBeVisible();
    await expect(excludeExample).toBeVisible();
    await expect(requirement).toHaveCount(0);
    await expect(optimize).toHaveCount(0);
    const boss = dialog.locator('[data-onboarding="position-platform"]').getByRole("radio", { name: /Boss直聘/ });
    await expect(boss).toHaveAccessibleName(/只用本地 OCR，不调用 AI/);
    await expect(dialog.getByText("岗位要求与筛选")).toHaveCount(0);
    await expect(dialog.getByText(/多个词用中文逗号隔开/)).toHaveCount(2);
    await modes.getByText("AI 模式", { exact: true }).click();
    await expect(requirement).toHaveValue("保留这份岗位要求");
    const advanced = dialog.getByText("高级设置", { exact: true });
    await advanced.click();
    const threshold = dialog.getByLabel("打招呼阈值分", { exact: true });
    await expect(threshold).toHaveValue("70");
    await threshold.fill("0");
    await threshold.blur();
    await expect(dialog.getByText(/首轮评分达标就直接打招呼/)).toBeVisible();
    const hint = dialog.getByText(/首轮达到 60 分就直接打招呼/);
    await expect(hint).toBeVisible();
    await hint.scrollIntoViewIfNeeded();
    await page.screenshot({ path: info.outputPath(`card-score-${width}.png`), animations: "disabled" });
    await threshold.fill("70");
    await threshold.blur();
    await expect(hint).toHaveCount(0);
    await expect(dialog.getByText(/主动填 0 后，首轮达标就直接打招呼/)).toBeVisible();
    await advanced.click();
    await expect(optimize).toBeVisible();
    await expect(boss).toHaveAccessibleName(/仅 AI 模式可用 AI 识图/);
    await expect(include).toHaveCount(0);
    await modes.getByText("关键词模式", { exact: true }).click();
    await expect(any).toBeChecked();
    await all.click();
    await modes.getByText("自动选择", { exact: true }).click();
    await expect(requirement).toHaveValue("保留这份岗位要求");
    await modes.getByText("关键词模式", { exact: true }).click();
    await expect(any).toBeChecked();
    await expect(anyExample).toBeVisible();
    await include.fill("薄膜，CVD,清洗 研磨、SPC；spc   光刻");
    await any.click();
    const exclude = dialog.getByRole("combobox", { name: "排除关键词" });
    await exclude.press("Backspace");
    await exclude.fill("实习生，行政,财务 兼职、外包　外包");
    await expect(dialog.locator(".ant-select-selection-item-content").filter({ hasText: "实习生" })).toBeVisible();
    await expect(modes.getByRole("radio", { name: /关键词模式/ })).toBeChecked();
    await rules.screenshot({ path: info.outputPath(`screening-${width}.png`), animations: "disabled" });
    const box = await dialog.boundingBox();
    expect(box && box.x >= 0 && box.x + box.width <= width).toBeTruthy();
    await page.screenshot({ path: info.outputPath(`rules-${width}.png`), animations: "disabled" });
    await dialog.getByRole("button", { name: "保存修改", exact: true }).click();
    await expect(dialog).toBeHidden();
    expect(saves).toHaveLength(1);
    expect(saves[0]).toMatchObject({
      keywords: ["光刻", "刻蚀", "Spring Boot", "薄膜", "CVD", "清洗", "研磨", "SPC"],
      exclude_keywords: ["Big Data", "实习生", "行政", "财务", "兼职", "外包"],
      is_and_mode: false, keyword_config: { selection: "keyword" }, ai_config: { position_requirement: "保留这份岗位要求" },
    });
    await expect(card).toContainText("任意匹配");
    await card.getByRole("button", { name: "编辑", exact: true }).click();
    await expect(modes.getByRole("radio", { name: /关键词模式/ })).toBeChecked();
    await expect(requirement).toHaveCount(0);
    await expect(dialog.locator(".ant-select-selection-item-content")).toHaveText([...saves[0].keywords, ...saves[0].exclude_keywords]);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await page.getByRole("button", { name: "新建岗位", exact: true }).click();
    const create = page.getByRole("dialog", { name: "新建岗位模板", exact: true });
    await create.getByLabel("岗位名称", { exact: true }).fill("仅排除实习岗位");
    await create.getByText("关键词模式", { exact: true }).click();
    await expect(create.getByRole("radio", { name: "任意匹配" })).toBeChecked();
    await expect(create.getByText(/「Java，Python」。出现任意一个词就匹配/)).toBeVisible();
    await expect(create.getByText(/「实习，兼职」。出现任意一个词就跳过/)).toBeVisible();
    await expect(create.locator('[data-onboarding="position-requirement"]')).toHaveCount(0);
    await create.getByText("猎聘猎头端", { exact: true }).click();
    await expect(create.locator('[data-onboarding="position-requirement"]')).toHaveCount(0);
    await expect(create.getByText("BOSS 简历用本地 OCR 识别，读不全就跳过。")).toHaveCount(0);
    await expect(create.getByRole("checkbox", { name: "隐藏已查看" })).toBeChecked();
    await create.getByLabel("猎聘快捷搜索名", { exact: true }).fill("工艺研发");
    // 复用上一次编辑弹框时，Ant Design 退场图标可能给按钮名称临时加上 loading 前缀。
    const saveNew = create.getByRole("button", { name: /^(?:loading )?创建岗位$/ });
    await expect(saveNew).toBeEnabled();
    await saveNew.click();
    await expect(page.getByText("请至少填一个匹配词或排除词。")).toBeVisible();
    expect(saves).toHaveLength(1);
    await create.getByRole("combobox", { name: "排除关键词" }).fill("实习");
    await saveNew.click();
    await expect(create).toBeHidden();
    expect(saves[1]).toMatchObject({
      platform_id: "hliepin", common_config: { hliepin_shortcut_search_name: "工艺研发", hliepin_hide_viewed: true },
      keywords: [], exclude_keywords: ["实习"], is_and_mode: false, keyword_config: { selection: "keyword" }, ai_config: { position_requirement: "" },
    });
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
  await page.route("**/api/v1/runtime/status", route => route.fulfill({ headers, json: { platform: "darwin-arm64", node_installed: requests > 0, camoufox_installed: true, ocr_installed: true, install_progress: { stage: "installed", running: false } } }));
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
