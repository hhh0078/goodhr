/** 本文件通过本地合成接口验证后台额度配置、关键词免余额启动与额度用完提醒，绝不访问招聘网站。 */
import { expect, test } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";

test.use({ storageState: { cookies: [], origins: [{ origin: uniformOrigin, localStorage: [{ name: "goodhr5_access_token", value: "quota-fixture" }] }] } });
const headers = { "access-control-allow-origin":"*", "access-control-allow-methods":"*", "access-control-allow-headers":"*" };

for (const width of [1440, 390]) {
  test(`${width}px 未订阅关键词岗位按账号提醒，再次启动时给出订阅和充值入口`, async ({ page }, info) => {
    await page.setViewportSize({width,height:930});
    const state = await mockUniformAdmin(page);
    let remaining = 13;
    const position = { id: "daily-test", name: "芯片工艺工程师", platform_id: "boss", is_open: true, status: "stopped", creator_email: "uniform@example.invalid", common_config:{mode_default:"keyword",detail_mode:"ai"}, keyword_config:{rules_version:"v1",selection:"keyword"},keywords:["光刻"] };
    await page.route(/\/api\/positions(?:\?|$)/, route => route.fulfill({ headers, json: { positions: [position], total:1 } }));
    await page.route(/\/api\/ai-wallet$/, route => route.fulfill({headers,json:{balance_units:0,balance:"0.00"}}));
    await page.route(/\/api\/positions\/greeting-quota$/, route => route.fulfill({headers,json:{ok:true, unlimited:false, remaining, message:remaining ? "今天已打 55 个招呼，满 68 个后暂停启动新任务。这一轮可以跑完。订阅任意套餐或 AI 余额超过 5 元，启动不限次。" : "今天的 68 个免费招呼用完啦，明天零点恢复。想现在开新任务，可以订阅任意套餐，或把 AI 余额充到超过 5 元。"}}));
    await page.route("**/api/v1/local/positions/daily-test/logs**", route => route.fulfill({ headers, json:{ok:true,data:{logs:[]}} }));
    await page.route("**/api/payment/time-plans", route => route.fulfill({headers,json:{plans:[{id:"test",name:"合成月套餐",price_cents:6900,duration_days:30,enabled:true}]}}));
    await page.goto("/admin/positions");
    const start = page.locator('[data-onboarding="position-start"]').first();
    await start.click();
    await expect(page.getByText(/这一轮可以跑完/)).toBeVisible();
    await page.getByRole("dialog").first().waitFor({state:"visible"});
    await page.getByRole("button",{name:/取\s*消/}).first().click({trial:true});
    await page.screenshot({ path: info.outputPath("remaining.png"), animations:"disabled" });
    await page.getByRole("button",{name:/取\s*消/}).first().click();
    await expect(page.getByText(/这一轮可以跑完/)).toBeHidden();
    remaining=0;
    await start.click();
    const exhausted=page.getByRole("dialog",{name:"今天的免费招呼已用完"});
    await expect(exhausted.getByText(/明天零点恢复/)).toBeVisible();
    await exhausted.getByRole("button",{name:"明天再来"}).click({trial:true});
    await page.screenshot({ path:info.outputPath("exhausted.png"), animations:"disabled"});
    await exhausted.getByRole("button",{name:"明天再来"}).click();
    await expect(exhausted).toBeHidden();
    await start.click();
    await exhausted.getByRole("button",{name:"订阅或充值"}).click();
    await expect(exhausted).toBeHidden();
    await expect(page.getByText("订阅套餐，不限招呼数量，不限Tokens",{exact:true})).toBeVisible();
    expect(state.writes).toEqual([]);
    expect(state.errors).toEqual([]);
  });

  test(`${width}px 修改上限保留其他配置`, async ({page},info) => {
    await page.setViewportSize({width,height:930});
    await mockUniformAdmin(page);
    let saved: Record<string, unknown> | null = null;
    await page.route("**/api/admin/system/configs/system.app_config", route => {
      if (route.request().method() === "PUT") saved=JSON.parse(route.request().postDataJSON().config_value);
      return route.fulfill({headers,json:{ok:true}});
    });
    await page.goto("/admin/system-config?key=system.app_config");
    const input=page.locator("#free-daily-greet-limit");
    await expect(input).toHaveValue("50");
    await input.fill("68");
    await input.press("Tab");
    await expect(input).toHaveValue("68");
    await expect(page.getByText(/registration_enabled/).first()).toBeVisible();
    await page.screenshot({path:info.outputPath("config.png"),animations:"disabled"});
    await page.getByRole("button",{name:"保存当前配置"}).click();
    await expect.poll(()=>saved).toEqual({registration_enabled:true,free_daily_greet_limit:68});
  });
}
