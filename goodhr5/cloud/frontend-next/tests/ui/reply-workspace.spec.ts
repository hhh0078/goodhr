/** 本文件仅以合成的云端与本机回包测试批量问答、试答、可跳过提醒、复用和实际启动边界。 */
import { test, expect, type Page } from "@playwright/test";
import { mockUniformAdmin, uniformOrigin } from "./admin-uniform-fixture";
import type { ReplyJob } from "../../lib/reply-workspace";

test.use({
  storageState: {
    cookies: [],
    origins: [
      {
        origin: uniformOrigin,
        localStorage: [
          { name: "goodhr5_access_token", value: "reply-synthetic" },
          {
            name: "goodhr5_local_agent_detect_cache",
            value: JSON.stringify({ baseURL: "http://127.0.0.1:43129", checkedAt: Date.now() }),
          },
        ],
      },
    ],
  },
});

/** setup 隔绝实际服务，准备两个同公司岗位、一个跨公司岗位与不存在岗位的账号。 */
async function setup(page: Page, empty = false) {
  const base = await mockUniformAdmin(page);
  // 本组模拟云端操作。并行跑用例时，本机探测可能超时，关闭独立提示后继续操作工作台。
  await page.addLocatorHandler(page.getByRole("dialog", { name: "本地程序未连接", exact: true }), async () => {
    await page.keyboard.press("Escape");
  });
  const state = {
    jobs: [] as ReplyJob[],
    email: "",
    sends: 0,
    starts: 0,
    logs: 0,
    failure: "",
    logRows: [] as Record<string, unknown>[],
    previews: 0,
    phraseSaves: [] as { position: string; body: Record<string, unknown> }[],
    wrong: false,
    shared: [] as string[],
    conflict: false,
    stops: 0,
  };
  if (!empty)
    state.jobs = ["课程顾问", "课程助教", "教研老师", "人事专员"].map((name, i) => ({
      name,
      id: "j" + i,
      platform_id: "boss",
      company_profile_id: i === 3 ? "b" : "a",
      enabled: i === 0,
      version: 1,
      faq_answers:
        i === 0
          ? ({ rest: "周末双休", holiday: "按法定节假日放假", hours: "09:00–18:00" } as Record<string, string>)
          : ({} as Record<string, string>),
      position_description: "",
      requirement: "",
    }));
  const headers = {
    "access-control-allow-origin": "*",
    "access-control-allow-methods": "*",
    "access-control-allow-headers": "*",
  };
  await page.route(
    /\/api\/(?:auto-reply\/|v1\/local\/auto-reply\/|v1\/page\/url|platforms\/config\/)/,
    async (route) => {
      const req = route.request(),
        method = req.method(),
        path = new URL(req.url()).pathname;
      if (method === "OPTIONS") return route.fulfill({ status: 204, headers });
      let data: unknown;
      if (path.endsWith("/config") && path.includes("/positions/")) {
        const position = path.split("/").at(-2)!;
        const j = state.jobs.find((job) => job.id === position)!;
        const defaults = [
          "首次问候",
          "索要简历",
          "收到简历",
          "附件打不开",
          "索要手机号",
          "收到手机号",
          "索要微信",
          "收到微信",
          "确认通话时间",
          "澄清候选人的问题",
          "确认工作地点",
          "询问到岗时间",
          "信息需要核实",
          "候选人暂不考虑",
          "必要条件明确不符",
        ].map((title, i) => ({
          id: "p" + i,
          title,
          category: i < 4 ? "开场与简历" : "沟通跟进",
          scene: title,
          content: "默认话术 " + title,
        }));
        if (method === "PUT") state.phraseSaves.push({ position, body: req.postDataJSON() });
        data = {
          config: {
            position_id: j.id,
            version: j.version,
            enabled: j.enabled,
            company_profile_id: j.company_profile_id,
            position_description: "原岗位说明",
            conditions: [],
            phrases_version: "v1",
            default_phrases: defaults,
            phrase_overrides: [
              { ...defaults[0], content: "您好，方便聊聊吗？" },
              { ...defaults[1], content: "" },
              { ...defaults[2], content: "", deleted: true },
              { ...defaults[3], id: "existing", title: "原有自定义话术", content: "原话术保留" },
            ],
          },
        };
      } else if (path.endsWith("/workspace")) {
        if (method === "PUT") {
          if (state.conflict) return route.fulfill({ headers, status: 409, json: { message: "岗位有变化" } });
          const items = req.postDataJSON().jobs;
          expect(items).toHaveLength(state.jobs.length);
          state.jobs = state.jobs.map((j) => ({
            ...j,
            ...items.find((c: ReplyJob) => c.id === j.id),
            version: j.version + 1,
          }));
        }
        data = { jobs: state.jobs };
      } else if (path.endsWith("/company-profiles"))
        data = {
          company_profiles: [
            { id: "a", name: "山禾教育", address: "北京" },
            { id: "b", name: "星河科技" },
          ],
        };
      else if (path.endsWith("/mailbox")) {
        if (method === "POST") {
          const body = req.postDataJSON();
          if (body.action === "send") state.sends++;
          else {
            expect(body.code).toBe("123456");
            state.email = body.email;
          }
        }
        data = { email: state.email };
      } else if (path.endsWith("/preview")) {
        state.previews++;
        if (req.postDataJSON().question === "公司有班车吗？") {
          expect(req.postDataJSON().faq_answers["custom:公司有班车吗？"]).toBe("早晚各一班");
          data = { reply: "班车早晚各一班。" };
        } else {
          expect(req.postDataJSON().question).toBe("周末上班吗？");
          data = { reply: "您好，我们是周末双休。" };
        }
      } else if (path.endsWith("/supplements")) {
        if (method === "POST") state.shared = req.postDataJSON().targets.map((j: ReplyJob) => j.id);
        data = {
          items: [
            {
              id: "f",
              position_id: "j0",
              position_name: "课程顾问",
              company_profile_id: "a",
              version: 1,
              fact: "面试可以安排在周一下午。",
            },
          ],
        };
      } else if (path.endsWith("/page/url"))
        data = {
          ok: true,
          data: { url: state.wrong ? "https://other.example.invalid/" : "https://example.invalid/chat" },
        };
      else if (path.endsWith("/platforms/config/"))
        data = {
          platforms: [
            {
              platform_id: "boss",
              auth: { pages: [{ url: "https://example.invalid/chat" }] },
              public: { pages: [{ url: "https://example.invalid/login", code: "login" }] },
            },
          ],
        };
      else if (path.endsWith("/logs")) {
        if (method === "DELETE") state.logs++;
        data = { ok: true, items: state.logRows, next_cursor: "", deleted_count: 0 };
      } else if (path.endsWith("/start")) {
        state.starts++;
        expect(req.postDataJSON().platform_account_id).toBe("演示用户");
        data = { ok: true, data: { status: "running" } };
      } else if (path.endsWith("/stop")) {
        state.stops++;
        data = { ok: true, data: { status: "stopped" } };
      } else if (path.endsWith("/status"))
        data = {
          ok: true,
          data: state.failure
            ? { status: "failed", error_message: state.failure }
            : { status: state.starts > state.stops ? "running" : "stopped" },
        };
      else return route.fallback();
      return route.fulfill({ headers, json: data });
    },
  );
  return { base, state };
}

for (const width of [1366, 390]) {
  test("消息入口未找到时展示下一步和两次检查，旧日志不要求切页 " + width, async ({ page }) => {
    const { state } = await setup(page);
    state.failure =
      "没找到 BOSS 直聘的消息悬浮按钮。请在 GoodHR 打开的浏览器里确认已登录，看到消息按钮后再试。";
    const log = { title: "initialize_auto_reply_page", occurred_at: "2026-12-30T06:05:22Z", status: "failed" };
    state.logRows = [
      {
        ...log,
        id: "failed",
        cursor: 3,
        duration_ms: 7800,
        description: state.failure,
        error_detail: [
          "没找到 BOSS 直聘的消息悬浮按钮。",
          "第 1 次检查 · BOSS 沟通页，共 2 个标签页",
          "消息列表未找到（603 毫秒），消息悬浮按钮未找到（607 毫秒），未读角标未找到（610 毫秒），消息栏收起按钮未找到（605 毫秒）",
          "原地等待 3 秒后复查。",
          "第 2 次检查 · BOSS 沟通页，共 2 个标签页",
          "消息列表未找到（605 毫秒），消息悬浮按钮未找到（603 毫秒），未读角标未找到（604 毫秒），消息栏收起按钮未找到（603 毫秒）",
        ].join("\n"),
      },
      { ...log, id: "start", cursor: 2, status: "start", occurred_at: "2026-12-30T06:05:14Z" },
      {
        ...log,
        id: "old",
        cursor: 1,
        occurred_at: "2026-12-29T06:05:22Z",
        description: "消息页准备失败，请展开运行日志里的「准备消息页」查看具体原因。",
        error_detail: "请先切回 BOSS 直聘的「推荐牛人」页，再查看右侧消息列表。",
      },
    ];
    await page.setViewportSize({ width, height: width === 390 ? 844 : 860 });
    await page.goto("/admin/auto-reply");
    const root = page.getByRole("region", { name: "自动回复工作台", exact: true });
    await root.getByRole("button", { name: "运行日志" }).click();
    await expect(root.getByText(state.failure, { exact: true }).first()).toBeVisible();
    const rows = root.locator("details[data-step='initialize_auto_reply_page']");
    await expect(rows).toHaveCount(3);
    await expect(rows.first().locator("summary")).toContainText("检查候选人消息入口");
    await rows.first().locator("summary").click();
    for (const part of ["第 1 次检查", "原地等待 3 秒", "第 2 次检查"]) {
      await expect(rows.first().getByRole("note")).toContainText(part);
    }
    await page.screenshot({
      path: "artifacts/inbox-" + width + ".png",
      animations: "disabled",
      fullPage: true,
    });
    await rows.last().locator("summary").click();
    await expect(rows.last().getByRole("note")).toContainText("旧版本");
    await expect(root).not.toContainText(/准备消息页|消息页准备失败|推荐牛人/);
    expect(state.starts + state.sends + state.logs).toBe(0);
  });

  test("自定义问题批量与单岗互不覆盖，话术保留原配置 " + width, async ({ page }) => {
    const { state } = await setup(page);
    await page.setViewportSize({ width, height: width === 390 ? 844 : 860 });
    await page.goto("/admin/auto-reply");
    const root = page.getByRole("region", { name: "自动回复工作台", exact: true });
    await root.getByRole("button", { name: /课程助教 还没/ }).click();
    await root.getByRole("button", { name: "自定义问题", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "添加自定义问题" });
    await expect(dialog.getByText(/修改所选 2 个岗位/)).toBeVisible();
    await dialog.getByLabel("自定义问题").fill("每周休几天?");
    await expect(dialog.getByRole("button", { name: "添加到问答" })).toBeDisabled();
    await dialog.getByLabel("自定义问题").fill("公司有班车吗？");
    await dialog.getByLabel("自定义答案").fill("早晚各一班");
    await page.screenshot({ path: "artifacts/faq-add-" + width + ".png", animations: "disabled" });
    await dialog.getByRole("button", { name: "添加到问答" }).click();
    await root.getByRole("button", { name: /公司有班车吗？ 早晚各一班/ }).click();
    const trial = page.getByRole("dialog", { name: "测试回答" });
    await expect(trial.getByLabel("模拟候选人提问")).toHaveValue("公司有班车吗？");
    await trial.getByRole("button", { name: "发送测试问题" }).click();
    await expect(trial.getByText("班车早晚各一班。")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(trial).toBeHidden();
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    const key = "custom:公司有班车吗？";
    await expect.poll(() => state.jobs[1].faq_answers[key]).toBe("早晚各一班");
    expect(state.jobs[0].faq_answers[key]).toBe("早晚各一班");
    expect(state.jobs[2].faq_answers[key]).toBeUndefined();
    expect(state.jobs[3].faq_answers[key]).toBeUndefined();
    await expect(root.getByRole("button", { name: "沟通话术" })).toBeEnabled();
    for (const close of await page.locator(".ant-notification-notice-close").all())
      if (await close.isVisible()) await close.click();
    await expect(page.locator(".ant-notification-notice")).toHaveCount(0);
    await root.getByRole("button", { name: "沟通话术" }).scrollIntoViewIfNeeded();
    await page.screenshot({ path: "artifacts/faq-" + width + ".png", animations: "disabled", fullPage: true });
    await root.getByRole("button", { name: "沟通话术" }).click();
    const phrases = page.getByRole("dialog", { name: "沟通话术", exact: true });
    await expect(phrases.getByText("您好，方便聊聊吗？")).toBeVisible();
    await expect(phrases.getByText("原有自定义话术")).toBeVisible();
    await expect(phrases.getByText("留空，不发文字", { exact: true })).toBeVisible();
    await expect(phrases.getByText("已移除的默认话术（1）")).toBeVisible();
    await expect(phrases.getByRole("button", { name: /编辑话术：/ })).toHaveCount(15);
    await page.screenshot({ path: "artifacts/phrases-" + width + ".png", animations: "disabled" });
    await phrases.getByRole("button", { name: "编辑话术：首次问候" }).click();
    const editor = page.getByRole("dialog", { name: "编辑话术", exact: true });
    await editor.getByLabel("回复内容").fill("最近有考虑新机会吗？");
    await editor.getByRole("button", { name: /确\s*定/ }).click();
    await phrases.getByRole("button", { name: "保存话术" }).click();
    await expect.poll(() => state.phraseSaves.length).toBe(1);
    expect(state.phraseSaves[0]).toMatchObject({
      position: "j0",
      body: {
        position_description: "原岗位说明",
        enabled: true,
        phrase_overrides: [
          { content: "最近有考虑新机会吗？" },
          { content: "" },
          { deleted: true, content: "" },
          { content: "原话术保留" },
        ],
      },
    });
    expect(state.phraseSaves[0].body).not.toHaveProperty("faq_answers");
    await root.getByRole("button", { name: "编辑岗位 课程助教", exact: true }).click();
    await root.getByRole("button", { name: "编辑问题：公司有班车吗？" }).click();
    const edit = page.getByRole("dialog", { name: "编辑自定义问题" });
    await edit.getByLabel("自定义答案").fill("晚班有车");
    await edit.getByRole("button", { name: "应用修改" }).click();
    await root.getByRole("button", { name: /答案填空/ }).click();
    await expect(root.getByText("晚班有车", { exact: true })).toBeVisible();
    await root.getByRole("button", { name: /批量填写 · 2 个岗位/ }).click();
    await root.getByRole("button", { name: "编辑问题：公司有班车吗？" }).click();
    await expect(edit.getByLabel("自定义答案")).toBeDisabled();
    await edit.getByLabel("自定义问题").fill("通勤有班车吗？");
    await edit.getByRole("button", { name: "应用修改" }).click();
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    const renamed = "custom:通勤有班车吗？";
    await expect.poll(() => state.jobs[1].faq_answers[renamed]).toBe("晚班有车");
    expect(state.jobs[0].faq_answers[renamed]).toBe("早晚各一班");
    expect(state.jobs[0].faq_answers[key]).toBeUndefined();
    await root.getByRole("button", { name: "编辑岗位 课程助教", exact: true }).click();
    await root.getByRole("button", { name: "删除问题：通勤有班车吗？" }).click();
    await page
      .getByRole("dialog", { name: "删除这个问题？" })
      .getByRole("button", { name: /确\s*认/ })
      .click();
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    await expect.poll(() => state.jobs[1].faq_answers[renamed]).toBeUndefined();
    expect(state.jobs[0].faq_answers[renamed]).toBe("早晚各一班");
    await root.getByRole("button", { name: /答案填空/ }).click();
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    await expect.poll(() => state.jobs[1].faq_answers[renamed]).toBe("早晚各一班");
    expect(state.starts + state.logs + state.sends).toBe(0);
    expect(state.previews).toBe(1);
  });

  test("工作台完整操作 " + width, async ({ page }) => {
    const { base, state } = await setup(page);
    await page.setViewportSize({ width, height: width === 390 ? 844 : 860 });
    await page.goto("/admin/auto-reply");
    const root = page.getByRole("region", { name: "自动回复工作台", exact: true });
    await expect(root.getByText("课程助教", { exact: true })).toBeVisible();
    await root.getByRole("button", { name: /课程助教 还没/ }).click();
    await root.getByRole("button", { name: /答案填空/ }).click();
    await expect(root.getByText("各岗位答案不同")).toHaveCount(0);
    for (const close of await page.locator(".ant-notification-notice-close").all())
      if (await close.isVisible()) await close.click();
    await expect(page.locator(".ant-notification-notice")).toHaveCount(0);
    await page.screenshot({
      path: "artifacts/reply-" + width + ".png",
      animations: "disabled",
      fullPage: true,
    });
    const box = await root.boundingBox();
    expect(box!.x + box!.width).toBeLessThanOrEqual(width + 1);
    await root.getByRole("button", { name: "编辑岗位 课程助教", exact: true }).click();
    await root.getByLabel("每周休几天？", { exact: true }).fill("每周单休");
    await root.getByRole("button", { name: /答案填空/ }).click();
    await expect(root.getByLabel("每周休几天？", { exact: true })).toHaveValue("每周单休");
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    await expect.poll(() => state.jobs[1].faq_answers.rest).toBe("每周单休");
    expect(state.jobs[0].faq_answers.rest).toBe("周末双休");
    expect(state.jobs[1].faq_answers.hours).toBe("09:00–18:00");
    expect(state.jobs[3].enabled).toBe(false);
    await root.getByRole("button", { name: /批量填写 · 2 个岗位/ }).click();
    await expect(root.getByText("各岗位答案不同")).toBeVisible();
    await root.getByRole("button", { name: "测试回答" }).click();
    const trial = page.getByRole("dialog", { name: "测试回答" });
    await trial.getByLabel("模拟候选人提问").fill("周末上班吗？");
    await trial.getByRole("button", { name: "发送测试问题" }).click();
    await expect(trial.getByText("您好，我们是周末双休。", { exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(trial).toBeHidden();
    expect(state.starts + state.logs + state.sends).toBe(0);
    await root.getByRole("button", { name: "开始自动回复" }).click();
    const dialog = page.getByRole("dialog", { name: "确认当前招聘账号" });
    await expect(dialog.getByText(/本次将回复 2 个岗位/)).toBeVisible();
    await expect(dialog.getByRole("button", { name: "先跳过" })).toBeVisible();
    await expect(page.locator(".ant-notification-notice")).toHaveCount(0);
    await expect(dialog.getByText("待补充邮件提醒")).toBeInViewport();
    await page.screenshot({ path: "artifacts/review-" + width + ".png", animations: "disabled" });
    if (width === 390) {
      await dialog.getByLabel("提醒邮箱").fill("demo@example.invalid");
      await dialog.getByRole("button", { name: "发送验证码" }).click();
      await dialog.getByLabel("邮箱验证码").fill("123456");
      await dialog.getByRole("button", { name: "验证并绑定" }).click();
      await expect(dialog.getByText("demo@example.invalid")).toBeVisible();
    } else await dialog.getByRole("button", { name: "先跳过" }).click();
    await dialog.getByLabel("当前招聘账号").fill("演示用户");
    state.wrong = true;
    await dialog.getByRole("button", { name: "清空日志并开始" }).click();
    await expect(page.getByText(/请先在 GoodHR 招聘浏览器里/)).toBeVisible();
    expect(state.starts + state.logs).toBe(0);
    state.wrong = false;
    await dialog.getByRole("button", { name: "清空日志并开始" }).click();
    await expect(root.getByRole("button", { name: "停止自动回复" })).toBeVisible();
    expect(state.starts).toBe(1);
    expect(state.logs).toBe(1);
    await root.getByRole("button", { name: "停止自动回复" }).click();
    await expect.poll(() => state.stops).toBe(1);
    await root.getByRole("button", { name: "已补充", exact: true }).click();
    await root.getByText("复用到其他岗位").click();
    const select = page.getByRole("dialog", { name: "复用到同公司岗位" });
    await expect(select.getByText(/人事专员/)).toHaveCount(0);
    await select.getByText(/课程助教/).click();
    await select.getByRole("button", { name: /添加到 1/ }).click();
    await expect.poll(() => state.shared).toEqual(["j1"]);
    expect(base.errors).toEqual([]);
    expect(base.unknown).toEqual([]);
  });
  test("工作台空状态 " + width, async ({ page }) => {
    await setup(page, true);
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/admin/auto-reply");
    await expect(page.getByRole("button", { name: "去新建岗位" })).toBeVisible();
    await page.screenshot({ path: "artifacts/empty-reply-" + width + ".png", animations: "disabled" });
  });
}
test("邮箱登录自动沿用，冲突保留草稿，未保存不开启", async ({ page }) => {
  const { state } = await setup(page);
  state.email = "verified@example.invalid";
  await page.goto("/admin/auto-reply");
  await page.getByRole("button", { name: "开始自动回复" }).click();
  await expect(page.getByText(state.email)).toBeVisible();
  await expect(page.getByLabel("提醒邮箱")).toHaveCount(0);
  await page.getByRole("button", { name: /取\s*消/ }).click();
  state.conflict = true;
  await page.getByLabel("每周休几天？", { exact: true }).fill("每周单休");
  await page.getByRole("button", { name: "开始自动回复" }).click();
  await expect(page.getByText(/资料刚有更新/)).toBeVisible();
  await expect(page.getByLabel("每周休几天？", { exact: true })).toHaveValue("每周单休");
  expect(state.starts + state.logs + state.sends).toBe(0);
});

/** 在无公司、无预设答案的首次使用场景验证可直接创建和选择，不会默认代发。 */
test("新用户直接填公司名称，勾选岗位后答案仍为空", async ({ page }) => {
  const { state } = await setup(page);
  state.jobs.forEach((job) => {
    job.enabled = false;
    job.company_profile_id = "";
    job.faq_answers = {};
    job.version = 0;
  });
  let profile: { id: string; name: string } | null = null;
  await page.route("**/api/auto-reply/company-profiles", (route) => {
    const headers = {
      "access-control-allow-origin": "*",
      "access-control-allow-headers": "*",
      "access-control-allow-methods": "*",
    };
    const req = route.request();
    if (req.method() === "OPTIONS") return route.fulfill({ headers, status: 204 });
    if (req.method() === "POST") {
      profile = { id: "first", name: req.postDataJSON().name };
      return route.fulfill({ headers, json: { company_profile: profile } });
    }
    return route.fulfill({ headers, json: { company_profiles: profile ? [profile] : [] } });
  });
  await page.setViewportSize({ width: 1366, height: 860 });
  await page.goto("/admin/auto-reply");
  await page.getByLabel("公司名称").fill("知禾设计");
  await page.screenshot({ path: "artifacts/first-1366.png", animations: "disabled" });
  await page.getByRole("button", { name: "保存公司" }).click();
  const job = page.getByRole("button", { name: /课程顾问 还没/ });
  await job.click();
  await expect(job).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("每周休几天？", { exact: true })).toHaveValue("");
  await page.getByRole("button", { name: "保存设置" }).click();
  await expect.poll(() => state.jobs[0].company_profile_id).toBe("first");
  expect(state.jobs[0].faq_answers).toEqual({});
  expect(state.jobs[1].company_profile_id).toBe("");
  expect(state.starts + state.sends + state.previews).toBe(0);
});

for (const width of [1366, 390]) {
  test("自动回复对话草稿与手填共用并可撤销 " + width, async ({ page }) => {
    const { state } = await setup(page);
    let writes = 0,
      asks = 0;
    const headers = {
      "access-control-allow-origin": "*",
      "access-control-allow-methods": "*",
      "access-control-allow-headers": "*",
    };
    const profiles = [
      {
        id: "a",
        name: "山禾教育",
        address: "北京",
        contact: "人事部",
        overview: "教育服务",
        extra_info: "",
        updated_at: "2026-01-01T00:00:00Z",
      },
      {
        id: "b",
        name: "星河科技",
        address: "深圳",
        contact: "",
        overview: "",
        extra_info: "",
        updated_at: "2026-01-01T00:00:00Z",
      },
    ];
    const library = {
      condition_options: ["接受出差"],
      phrases: [{ id: "greeting", title: "首次问候", scene: "初次聊天", category: "开场", content: "你好" }],
    };
    for (const name of ["运营专员", "语文老师", "教研主管", "实习生", "招生顾问"])
      state.jobs.push({ ...state.jobs[1], id: name, name });
    state.jobs = state.jobs.map((j) => ({
      ...j,
      settings: {
        phrases_version: "fixture",
        conditions: [],
        phrase_overrides: [],
        position_description: "",
        poll_interval_seconds: 5,
        max_threads_per_checkpoint: 3,
      },
    }));
    await page.route(/\/api\/auto-reply\/(workspace|company-profiles)/, async (route) => {
      const req = route.request();
      if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      if (req.url().includes("company-profiles"))
        return route.fulfill({ headers, json: { company_profiles: profiles } });
      if (req.method() === "POST") {
        const { jobs, companies, message } = req.postDataJSON();
        if (message === "现在有哪些岗位")
          return route.fulfill({ headers, json: { ok: true, message: "当前列表有 2 个岗位\n1. 课程顾问（已勾选）\n2. 课程助教" } });
        if (message === "帮我修改话术")
          return route.fulfill({
            headers,
            status: 402,
            json: { ok: false, error: { code: "AI_BALANCE_INSUFFICIENT", message: "AI 余额不足，充值后就能继续。你也可以先在左侧手动填写。" } },
          });
        asks++;
        expect(jobs[0].faq_answers.rest).toBe("每周单休");
        expect(companies[0].confirmed_facts).toBeUndefined();
        jobs[1].faq_answers.rest = "大小周";
        jobs[1].settings.ai_note = "开头叫亲";
        jobs[1].settings.phrase_overrides = [{ ...library.phrases[0], content: "欢迎咨询" }];
        companies[0].address = "杭州";
        return route.fulfill({
          headers,
          json: {
            message: "已改到左侧草稿，保存后生效。",
            changes: ["课程助教 · 修改话术 · 首次问候 → 欢迎咨询", "山禾教育 · 地址 → 杭州"],
            touched: ["j1"],
            jobs,
            companies,
          },
        });
      }
      if (req.method() === "PUT") {
        writes++;
        const body = req.postDataJSON();
        expect(body.jobs[0].settings).toBeUndefined();
        expect(body.companies).toHaveLength(1);
        profiles[0] = body.companies[0];
        state.jobs = state.jobs.map((j) => ({
          ...j,
          ...body.jobs.find((row: ReplyJob) => row.id === j.id),
          version: 2,
        }));
      }
      return route.fulfill({ headers, json: { jobs: state.jobs, can_delete_company: true, library } });
    });
    await page.setViewportSize({ width, height: width === 390 ? 844 : 860 });
    await page.goto("/admin/auto-reply");
    const root = page.getByRole("region", { name: "自动回复工作台", exact: true });
    await expect(root.getByText("需要多久到岗？", { exact: true })).toBeVisible();
    await expect(root.getByRole("button", { name: "沟通话术" })).toBeVisible();
    const header = root.locator("header").first();
    await expect(header.getByRole("heading", { name: "自动回复" })).toHaveCount(0);
    const tabs = header.getByRole("navigation", { name: "自动回复内容" });
    const tabsBox = (await tabs.boundingBox())!;
    for (const name of ["回复设置", "已补充", "运行日志", "测试回答", "邮件提醒", "待补充消息"]) {
      const action = header.getByRole("button", { name, exact: true });
      await expect(action).toBeInViewport();
      const box = (await action.boundingBox())!;
      expect(Math.abs(box.y + box.height / 2 - tabsBox.y - tabsBox.height / 2)).toBeLessThan(6);
    }
    const footer = root.locator("footer");
    const contact = footer.getByRole("link", {name: "添加作者微信", exact: true});
    const selected = footer.getByText("已选 1 个岗位", {exact: true});
    await expect(selected).toBeVisible();
    await expect(contact).toHaveAttribute("href", "https://goodhr.58it.cn/contact");
    await expect(contact).toHaveAttribute("target", "_blank");
    await expect(root.getByRole("link", {name: "添加作者微信", exact: true})).toHaveCount(1);
    await expect(root.getByText("确认前不会给候选人发消息。")).toHaveCount(0);
    const selectedBounds = (await selected.boundingBox())!;
    expect((await contact.boundingBox())!.y).toBeGreaterThan(selectedBounds.y);
    await footer.screenshot({path: "artifacts/foot-" + width + ".png", animations: "disabled"});
    await header.scrollIntoViewIfNeeded();
    await page.screenshot({ path: "artifacts/desk-" + width + ".png", animations: "disabled" });
    await root.getByLabel("每周休几天？", { exact: true }).fill("每周单休");
    const toggle = root.getByRole("button", { name: "AI 设置助手", exact: true });
    for (let i = 0; i < 2; i++) {
      if (width === 390) await toggle.click();
      const field = root.getByLabel("告诉 AI 怎么改");
      if (i === 0) {
        const chat = root.getByRole("complementary", { name: "AI 设置助手" });
        await expect(chat.getByText(/将岗位和公司资料发给当前 AI|已勾选.*个岗位/)).toHaveCount(0);
        await field.fill("现在有哪些岗位");
        const send = chat.getByRole("button", { name: "发送给 AI" });
        const inputBox = (await field.boundingBox())!;
        const sendBox = (await send.boundingBox())!;
        expect(sendBox.x).toBeGreaterThanOrEqual(inputBox.x + inputBox.width);
        expect(Math.abs(sendBox.y + sendBox.height / 2 - inputBox.y - inputBox.height / 2)).toBeLessThan(5);
        await send.click();
        await expect(chat.getByText(/当前列表有 2 个岗位/)).toBeVisible();
        await field.fill("帮我修改话术");
        await field.press("Enter");
        await expect(chat.getByText(/AI 余额不足/)).toBeVisible();
        await expect(field).toHaveValue("帮我修改话术");
        await expect(chat.getByText("撤销上次 AI 修改")).toHaveCount(0);
        expect(writes + asks).toBe(0);
      }
      await field.fill("把课程助教改为大小周，首次问候改为欢迎咨询，公司地址改为杭州");
      await field.press("Enter");
      await expect(root.getByText("欢迎咨询", { exact: true })).toBeVisible();
      if (width === 390) await toggle.click();
      if (i === 0) {
        await root.getByRole("button", { name: "撤销上次 AI 修改" }).click();
        await expect(root.getByLabel("每周休几天？", { exact: true })).toHaveValue("每周单休");
      }
    }
    expect(writes).toBe(0);
    expect(asks).toBe(2);
    await page.screenshot({ path: "artifacts/desk-chat-" + width + ".png", animations: "disabled" });
    await root.getByLabel("收起 AI 助手").click();
    await expect(root.getByLabel("告诉 AI 怎么改")).toBeHidden();
    await root.getByRole("button", { name: "公司资料", exact: true }).click();
    await expect(root.getByLabel("公司地址")).toHaveValue("杭州");
    const findCompany = root.getByRole("combobox", { name: "搜索并切换公司" });
    await expect(root.getByRole("button", { name: "删除公司", exact: true })).toBeDisabled();
    await findCompany.fill("星河");
    await page.locator('.ant-select-item-option[title="星河科技"]').click();
    await expect(root.getByLabel("公司地址")).toHaveValue("深圳");
    await root.getByRole("button", { name: "新增公司", exact: true }).click();
    await root.getByLabel("公司名称", { exact: true }).fill("临时测试公司");
    await root.getByLabel("公司地址").fill("上海");
    await page.screenshot({ path: "artifacts/companies-" + width + ".png", animations: "disabled" });
    await root.getByRole("button", { name: "删除公司", exact: true }).click();
    await expect(root.getByLabel("公司地址")).toHaveValue("杭州");
    expect(writes).toBe(0);
    await root.getByLabel("公开联系方式").fill("张老师");
    await root.getByRole("button", { name: "编辑岗位 课程助教", exact: true }).click();
    await root.getByRole("button", { name: "岗位设置", exact: true }).click();
    const note = root.getByLabel("AI 备注", {exact: true});
    await expect(note).toHaveValue("开头叫亲");
    await note.fill("");
    await expect(note).toHaveAttribute("placeholder", /优先索要简历.*微信/);
    await page.screenshot({ path: "artifacts/note-" + width + ".png", animations: "disabled" });
    await note.fill("开头叫亲，语气温和");
    const jd = root.getByRole("textbox", { name: "岗位 JD", exact: true });
    await expect(jd).toHaveAttribute("placeholder", /粘贴.*岗位职责.*任职要求.*薪资福利.*工作时间和地点/);
    await expect(root.getByText("AI 会据此回复候选人，请只填可公开的信息。")).toBeVisible();
    await jd.fill("");
    await jd.focus();
    await page.screenshot({ path: "artifacts/jd-" + width + ".png", animations: "disabled" });
    await jd.fill("协助老师备课\n工作时间为周一至周五");
    await root.getByRole("button", { name: "自定义待确认点" }).click();
    await root.getByLabel("待确认点内容 1").fill("有教学经验");
    await expect(root.getByRole("heading", { name: "待确认点", exact: true })).toBeVisible();
    await page.screenshot({ path: "artifacts/confirm-" + width + ".png", animations: "disabled" });
    await root.getByRole("button", { name: "保存设置", exact: true }).click();
    await expect.poll(() => writes).toBe(1);
    await expect(root.getByRole("button", { name: "保存设置", exact: true })).toBeDisabled();
    expect(state.jobs[1].settings?.position_description).toBe("协助老师备课\n工作时间为周一至周五");
    expect(state.jobs[1].settings?.ai_note).toBe("开头叫亲，语气温和");
    expect(state.jobs[0].settings?.ai_note).toBeUndefined();
    expect(state.jobs[1].settings?.conditions[0].content).toBe("有教学经验");
    expect(state.jobs[1].settings?.phrase_overrides[0].content).toBe("欢迎咨询");
    expect(state.jobs[1].faq_answers.rest).toBe("大小周");
    expect(profiles[0].contact).toBe("张老师");
    expect(profiles[0].address).toBe("杭州");
    expect(state.starts + state.logs + state.sends).toBe(0);
  });
}

/** slowAssistant 暂停合成 AI 响应，留出手填、切岗或保存的时间，验证慢请求不会覆盖新草稿。 */
async function slowAssistant(page: Page, width: number) {
  const { state } = await setup(page);
  const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
  let release = () => {};
  const gate = new Promise<void>(resolve => { release = resolve; });
  state.jobs.forEach(job => {
    job.settings = { position_description: "", conditions: [], phrase_overrides: [], phrases_version: "fixture",
      poll_interval_seconds: 5, max_threads_per_checkpoint: 3 };
  });
  await page.route(/\/api\/auto-reply\/workspace/, async route => {
    const req = route.request();
    if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
    if (req.method() === "PUT") return route.fallback();
    if (req.method() === "GET") return route.fulfill({ headers, json: { jobs: state.jobs, library: { phrases: [], condition_options: [] } } });
    const { jobs, companies } = req.postDataJSON();
    companies[0].address = "成都";
    jobs[0].faq_answers.rest = "大小周";
    jobs[0].settings.ai_note = "开头叫亲";
    await gate;
    await route.fulfill({ headers, json: { jobs, companies, touched: ["j0"], open: "settings",
      message: "改好了", changes: ["公司地址改为成都", "休息改为大小周", "开头叫亲"] } });
  });
  await page.setViewportSize({ width, height: 880 });
  await page.goto("/admin/auto-reply");
  const root = page.getByRole("region", { name: "自动回复工作台" });
  const toggle = root.getByRole("button", { name: "AI 设置助手", exact: true });
  if (width === 390) await toggle.click();
  const input = root.getByLabel("告诉 AI 怎么改");
  await input.fill("公司地址改为成都，课程顾问大小周，开头叫亲");
  await input.press("Enter");
  await expect(root.getByText("正在核对岗位和设置…")).toBeVisible();
  if (width === 390) await root.getByLabel("收起 AI 助手").click();
  return { root, state, release, toggle, input };
}

for (const width of [1366, 390]) test("等待设置助手时可切岗和手填，同项保留手填，撤销只撤 AI " + width, async ({page}) => {
  const { root, release, toggle, state } = await slowAssistant(page, width);
  try {
    await expect(root.getByLabel("招聘平台", {exact:true})).toBeEnabled();
    await expect(root.getByLabel("所属公司", {exact:true})).toBeEnabled();
    await expect(root.getByRole("button", { name: "全选本公司" })).toBeEnabled();
    await expect(root.getByRole("button", { name: "测试回答" })).toBeEnabled();
    await root.getByRole("button", { name: "编辑岗位 课程助教" }).click();
    await root.getByLabel("每周休几天？", {exact:true}).fill("每周一休息");
    await root.getByRole("button", { name: "公司资料", exact:true }).click();
    const address = root.getByLabel("公司地址");
    await address.fill("重庆");
    await root.getByLabel("公开联系方式").fill("刘老师");
    await expect(root.getByRole("button", { name: "保存设置" })).toBeEnabled();
    await page.screenshot({path: "artifacts/parallel-edit-" + width + ".png", animations: "disabled"});
    release();
    await expect(root.getByText(/有些内容你刚改过/)).toHaveCount(1);
    await expect(address).toHaveValue("重庆");
    await expect(root.getByLabel("公开联系方式")).toBeFocused();
    await root.getByRole("button", { name: "编辑岗位 课程顾问" }).click();
    await expect(root.getByLabel("每周休几天？", {exact:true})).toHaveValue("大小周");
    if (width === 390) await toggle.click();
    await root.getByRole("button", { name: "撤销上次 AI 修改" }).click();
    await expect(root.getByLabel("每周休几天？", {exact:true})).toHaveValue("每周一休息");
    await root.getByRole("button", { name: "编辑岗位 课程顾问" }).click();
    await expect(root.getByLabel("每周休几天？", {exact:true})).toHaveValue("周末双休");
    await root.getByRole("button", { name: "公司资料", exact:true }).click();
    await expect(address).toHaveValue("重庆");
    await expect(root.getByLabel("公开联系方式")).toHaveValue("刘老师");
    expect(state.starts + state.sends).toBe(0);
  } finally { release(); }
});

test("先保存手填设置，迟到的助手结果不会写回新草稿", async ({page}) => {
  const { root, state, release, input } = await slowAssistant(page, 1366);
  try {
    const rest = root.getByLabel("每周休几天？", {exact:true});
    await rest.fill("每周二休息");
    const save = root.getByRole("button", {name:"保存设置"});
    await save.click();
    await expect.poll(() => state.jobs[0].version).toBe(2);
    release();
    await expect(root.getByText(/本次 AI 修改未应用/)).toBeVisible();
    await expect(input).toBeEnabled();
    await expect(rest).toHaveValue("每周二休息");
    await expect(save).toBeDisabled();
    expect(state.jobs[0].faq_answers.rest).toBe("每周二休息");
    expect(state.jobs[0].settings?.ai_note).toBeUndefined();
  } finally { release(); }
});

test("测试回答期间助手返回，测试输入和打开时的草稿不会丢失", async ({page}) => {
  const { root, release } = await slowAssistant(page, 1366);
  try {
    await root.getByRole("button", { name: "测试回答" }).click();
    const trial = page.getByRole("dialog", { name: "测试回答" });
    const input = trial.getByLabel("模拟候选人提问");
    await input.fill("这个月怎么休息");
    release();
    await expect(root.getByLabel("每周休几天？", {exact:true})).toHaveValue("大小周");
    await expect(input).toHaveValue("这个月怎么休息");
    await page.keyboard.press("Escape");
    await expect(trial).toBeHidden();
    await expect(root.getByLabel("每周休几天？", {exact:true})).toHaveValue("大小周");
  } finally { release(); }
});

/** prepareSimulation 模拟一次岗位出题与分题试答，校验每道问题的实际顺序及同岗位历史。 */
async function prepareSimulation(page: Page, width: number) {
  const { state } = await setup(page);
  const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
  const questions = Array.from({ length: 20 }, (_, i) => `课程顾问第${i + 1}项工作是什么？`);
  const run = { generations: 0, active: 0, calls: [] as string[], fail: 0, hold: 0, malformed: false };
  let release = () => {};
  const gate = new Promise<void>(resolve => { release = resolve; });
  await page.route("**/api/auto-reply/positions/*/preview", async route => {
    const req = route.request();
    if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
    const payload = req.postDataJSON();
    expect(req.url()).toContain("/positions/j0/preview");
    expect(payload.faq_answers.rest).toBe("每周三休息");
    expect(payload.company_profile_id).toBe("a");
    expect(payload.version).toBe(1);
    if (payload.generate_questions) {
      run.generations++;
      expect(payload.history).toBeUndefined();
      expect(payload.ai_note).toBeUndefined();
      expect(payload.question).toBeUndefined();
      return route.fulfill({ headers, json: { questions: run.malformed ? questions.slice(1) : questions } });
    }
    const index = questions.indexOf(payload.question);
    expect(index).toBeGreaterThanOrEqual(0);
    expect(payload.history).toEqual(questions.slice(0, index).slice(-6).map(question => ({ question, answer: "答复" + question })));
    run.calls.push(payload.question);
    run.active++;
    expect(run.active).toBe(1);
    if (run.hold === index + 1) await gate;
    run.active--;
    if (run.fail === index + 1) {
      run.fail = 0;
      return route.fulfill({ headers, status: 402, json: { ok: false, error: { code: "AI_BALANCE_INSUFFICIENT", message: "模拟额度不足" } } });
    }
    return route.fulfill({ headers, json: { reply: "答复" + payload.question } });
  });
  await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
  await page.goto("/admin/auto-reply");
  const root = page.getByRole("region", { name: "自动回复工作台" });
  await root.getByLabel("每周休几天？", {exact:true}).fill("每周三休息");
  await root.getByRole("button", { name: "测试回答" }).click();
  const trial = page.getByRole("dialog", { name: "测试回答" });
  const start = trial.getByRole("button", { name: "模拟候选人提问 20 次" });
  return { state, run, release, trial, start, questions };
}

for (const width of [1366, 390]) test("模拟候选人按当前草稿出题一次，逐题回答 20 次 " + width, async ({ page }) => {
  const { state, run, release, trial, start, questions } = await prepareSimulation(page, width);
  run.hold = 2;
  const input = trial.getByLabel("模拟候选人提问");
  await input.fill("未发出的手填问题");
  await expect(start).toBeInViewport();
  await page.screenshot({path:"artifacts/sim-start-" + width + ".png", animations:"disabled"});
  try {
    await start.click();
    await expect.poll(() => run.calls.length).toBe(2);
    await expect(trial.getByText("第 2 / 20 题")).toBeVisible();
    await expect(trial.getByRole("button", {name:"停止", exact:true})).toBeInViewport();
    await expect(input).toBeDisabled();
    await page.screenshot({path:"artifacts/sim-running-" + width + ".png", animations:"disabled"});
    expect(run.calls).toEqual(questions.slice(0,2));
  } finally { release(); }
  await expect(trial.getByText("已完成 20 / 20 题")).toBeVisible({timeout:20000});
  await expect(input).toHaveValue("未发出的手填问题");
  await expect(trial.getByText("答复" + questions[19], {exact:true})).toBeInViewport();
  expect(run.generations).toBe(1);
  expect(run.calls).toEqual(questions);
  expect(state.starts + state.logs + state.sends).toBe(0);
  expect(state.jobs[0].faq_answers.rest).toBe("周末双休");
  await page.screenshot({path:"artifacts/sim-done-" + width + ".png", animations:"disabled"});
});

test("模拟出题异常不试答，余额不足暂停，从失败题继续且不重做已成功的问题", async ({page}) => {
  const { run, trial, start, questions } = await prepareSimulation(page, 1366);
  run.malformed = true;
  await start.click();
  await expect(page.getByText("题目没生成完整，请重新开始模拟。")).toBeVisible();
  expect(run.calls).toHaveLength(0);
  run.malformed = false;
  run.fail = 3;
  await start.click();
  await expect(trial.getByText("已暂停 · 2 / 20 题")).toBeVisible();
  await expect(page.getByText("模拟额度不足")).toHaveCount(1);
  expect(run.calls).toEqual(questions.slice(0,3));
  await trial.getByRole("button", { name:"继续模拟" }).click();
  await expect(trial.getByText("已完成 20 / 20 题")).toBeVisible({ timeout:20000 });
  expect(run.generations).toBe(2);
  expect(run.calls).toEqual([...questions.slice(0,3), ...questions.slice(2)]);
});

for (const action of ["停止", "切岗", "关闭", "清空"]) test("模拟提问中途" + action + "后不再续发", async ({page}) => {
  const { run, release, trial, start, questions } = await prepareSimulation(page, 1366);
  run.hold = 2;
  try {
    await start.click();
    await expect.poll(() => run.calls.length).toBe(2);
    if (action === "关闭") await page.keyboard.press("Escape");
    if (action === "停止") await trial.getByRole("button", { name: "停止", exact:true }).click();
    if (action === "清空") await trial.getByRole("button", { name: "清空测试对话" }).click();
    if (action === "切岗") {
      await trial.getByRole("combobox", { name: "测试岗位" }).click();
      await page.locator('.ant-select-item-option[title="课程助教"]').click();
    }
    if (action === "关闭") await expect(trial).toBeHidden();
    else if (action === "停止") await expect(trial.getByText("已暂停 · 1 / 20 题")).toBeVisible();
    else await expect(trial.getByText("回复示例 · 不消耗 AI")).toBeVisible();
  } finally { release(); }
  await expect.poll(() => run.active).toBe(0);
  if (action !== "关闭") await expect(trial.getByText("答复" + questions[1], {exact:true})).toHaveCount(0);
  expect(run.calls).toEqual(questions.slice(0,2));
});

for (const width of [1366, 390]) {
  test("测试回答只带同岗最近六轮，切换岗位清空，失败只提示一次 " + width, async ({ page }) => {
    const { state } = await setup(page);
    const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "*", "access-control-allow-headers": "*" };
    state.jobs.forEach((job, i) => {
      job.settings = { ai_note: i ? "语气正式" : "开头叫亲", position_description: "", conditions: [],
        phrase_overrides: [], phrases_version: "fixture", poll_interval_seconds: 5, max_threads_per_checkpoint: 3 };
    });
    const calls: { history: { question: string; answer: string }[]; question: string; id: string; ai_note: string }[] = [];
    await page.route("**/api/auto-reply/positions/*/preview", async route => {
      const req = route.request();
      if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      const body = req.postDataJSON();
      calls.push({ ...body, id: new URL(req.url()).pathname.split("/").at(-2) });
      if (body.question === "余额不足") return route.fulfill({
        status: 402, headers, json: { ok: false, error: { code: "AI_BALANCE_INSUFFICIENT", message: "AI 余额不足，充值后就能继续。" } },
      });
      return route.fulfill({ headers, json: { ok: true, reply: "模拟回答 " + calls.length } });
    });
    await page.setViewportSize({ width, height: width === 390 ? 844 : 860 });
    await page.goto("/admin/auto-reply");
    const root = page.getByRole("region", { name: "自动回复工作台" });
    const initial = JSON.stringify(state.jobs);
    await expect(root.getByLabel("每周休几天？", { exact: true })).toHaveValue("周末双休");
    await expect(root.getByRole("button", { name: "自己填" })).toHaveCount(0);
    await expect(root.getByRole("combobox", { name: "填写范围" })).toHaveCount(0);
    await root.getByRole("button", { name: "测试回答", exact: true }).click();
    const trial = page.getByRole("dialog", { name: "测试回答" });
    const input = trial.getByLabel("模拟候选人提问");
    await expect(trial.getByText("回复示例 · 不消耗 AI")).toBeVisible();
    expect(calls).toHaveLength(0);
    for (let i = 1; i <= 8; i++) {
      await input.fill(i === 1 ? "周末休息吗？" : "追问 " + i);
      await input.press("Enter");
      await expect(trial.getByText("模拟回答 " + i, { exact: true })).toBeVisible();
      if (i === 2) await page.screenshot({ path: "artifacts/trial-" + width + ".png", animations: "disabled" });
    }
    expect(calls[1].history).toEqual([{ question: "周末休息吗？", answer: "模拟回答 1" }]);
    expect(calls[7].history).toHaveLength(6);
    expect(calls[7].history[0].question).toBe("追问 2");
    await trial.getByRole("combobox", { name: "测试岗位" }).click();
    await expect(page.locator('.ant-select-item-option[title="人事专员"]')).toHaveCount(0);
    await page.locator('.ant-select-item-option[title="课程助教"]').click();
    await expect(trial.getByText(/模拟回答/)).toHaveCount(0);
    await input.fill("余额不足");
    await input.press("Enter");
    await expect(page.getByText("AI 余额不足，充值后就能继续。", { exact: true })).toHaveCount(1);
    await expect(input).toHaveValue("余额不足");
    await input.fill("几点上班？");
    await input.press("Enter");
    await expect(trial.getByText("模拟回答 10")).toBeVisible();
    expect(calls[0].ai_note).toBe("开头叫亲");
    expect(calls[9].ai_note).toBe("语气正式");
    expect(calls[9].id).toBe("j1");
    expect(calls[9].history).toEqual([]);
    await trial.getByRole("button", { name: "清空测试对话" }).click();
    await expect(trial.getByText("模拟回答 10")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(trial).toBeHidden();
    expect(state.starts + state.logs + state.sends).toBe(0);
    expect(JSON.stringify(state.jobs)).toBe(initial);
  });
}

/** prepareJD 模拟 JD 识别与保存，记录写操作，确保测试不会修改真实账号。 */
async function prepareJD(page: Page, width: number, empty = false) {
  const { state } = await setup(page, empty);
  const headers = {
    "access-control-allow-origin": "*",
    "access-control-allow-methods": "*",
    "access-control-allow-headers": "*",
  };
  const writes: Record<string, any>[] = [];
  const settings = {
    position_description: "",
    conditions: [],
    phrase_overrides: [],
    phrases_version: "fixture",
    poll_interval_seconds: 5,
    max_threads_per_checkpoint: 3,
  };
  for (const job of state.jobs) job.settings = { ...settings, ai_note: "保持亲切" };
  if (state.jobs[1]) state.jobs[1].version = 0;
  const result = {
    name: empty ? "招生专员" : "课程顾问",
    company: { name: "山禾教育", address: "西区", overview: "专注英语教育" },
    faq_answers: { rest: "每周单休", pay: "底薪 5000 元", meals: "不包吃住" },
    conditions: [{ content: "接受周末排班", type: "confirm" }],
  };
  const jd =
    result.name +
    "\n山禾教育，专注英语教育。公司地址：西区。每周单休，底薪 5000 元，不包吃住，需接受周末排班。";
  await page.route(/\/api\/auto-reply\/workspace/, async (route) => {
    const req = route.request();
    if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers });
    if (req.method() === "GET")
      return route.fulfill({
        headers,
        json: { jobs: state.jobs, library: { phrases: [], condition_options: [] } },
      });
    const payload = req.postDataJSON();
    if (req.method() === "POST") {
      expect(Object.keys(payload)).toEqual(["jd"]);
      return route.fulfill({ headers, json: { ok: true, result } });
    }
    writes.push(payload);
    if (req.url().endsWith("/jd")) {
      state.jobs.push({
        name: payload.name,
        platform_id: payload.platform_id,
        enabled: false,
        id: "first",
        version: 1,
        company_profile_id: "a",
        settings: { ...settings, position_description: payload.jd, conditions: payload.conditions },
        position_description: payload.jd,
        faq_answers: payload.faq_answers,
        requirement: payload.jd,
      });
      return route.fulfill({ headers, json: { ok: true, position_id: "first" } });
    }
    for (const next of payload.jobs) Object.assign(state.jobs.find((j) => j.id === next.id)!, next);
    return route.fulfill({ headers, json: { ok: true } });
  });
  await page.setViewportSize({ width, height: 820 });
  await page.goto("/admin/auto-reply");
  const root = page.getByRole("region", { name: "自动回复工作台" });
  const open = root.getByRole("button", { name: "粘贴 JD 一键配置" });
  const dialog = page.getByRole("dialog", { name: /粘贴 JD 一键配置|核对一键配置/ });
  await expect(open).toBeVisible();
  return { writes, root, open, dialog, jd, result, state };
}

for (const width of [1366, 390])
  test("粘贴 JD 匹配已有岗位，保留原答案和公司，只填到草稿 " + width, async ({ page }) => {
    const { writes, root, open, dialog, jd, state } = await prepareJD(page, width);
    await open.click();
    await dialog.getByLabel("粘贴岗位 JD").fill(jd);
    await page.screenshot({ animations: "disabled", path: "artifacts/jd-input-" + width + ".png" });
    await dialog.getByRole("button", { name: "一键识别" }).click();
    await expect(dialog.getByText("常见问答 · 可补 2 项")).toBeVisible();
    await expect(dialog.getByText("每周单休")).toHaveCount(0);
    await expect(dialog.getByText("西区")).toHaveCount(0);
    await dialog.getByRole("checkbox", { name: /不包吃住/ }).uncheck();
    await page.screenshot({ animations: "disabled", path: "artifacts/jd-check-" + width + ".png" });
    await dialog.getByRole("button", { name: "填入草稿" }).click();
    await expect(root.getByLabel("每周休几天？", { exact: true })).toHaveValue("周末双休");
    await expect(root.getByLabel("底薪多少，工资怎么算？", { exact: true })).toHaveValue("底薪 5000 元");
    await expect(root.getByLabel("包吃住吗？", { exact: true })).toHaveValue("");
    expect(writes).toHaveLength(0);
    await root.getByRole("button", { name: "保存设置" }).click();
    await expect.poll(() => writes.length).toBe(1);
    const { companies, jobs } = writes[0];
    expect(companies[0]).toMatchObject({ name: "山禾教育", address: "北京", overview: "专注英语教育" });
    expect(jobs[0].settings).toMatchObject({
      ai_note: "保持亲切",
      position_description: jd,
      conditions: [{ content: "接受周末排班" }],
    });
    expect(jobs[1].settings).toBeUndefined();
    expect(jobs[1].faq_answers).toEqual({});
    expect(state.starts + state.sends).toBe(0);
  });

test("粘贴 JD 空账号新建岗位需要显式保存，保存后回到原问答", async ({ page }) => {
  const { writes, root, open, dialog, jd, state } = await prepareJD(page, 1366, true);
  await open.click();
  await dialog.getByLabel("粘贴岗位 JD").fill(jd);
  await dialog.getByRole("button", { name: "一键识别" }).click();
  await expect(dialog.getByLabel("岗位名称")).toHaveValue("招生专员");
  await dialog.getByRole("button", { name: "返回修改 JD" }).click();
  await expect(dialog.getByLabel("粘贴岗位 JD")).toHaveValue(jd);
  await dialog.getByRole("button", { name: "一键识别" }).click();
  expect(writes).toHaveLength(0);
  await dialog.getByRole("button", { name: "新建岗位并保存" }).click();
  await expect(root.getByRole("button", { name: "编辑岗位 招生专员" })).toBeVisible();
  await expect(root.getByLabel("包吃住吗？", { exact: true })).toHaveValue("不包吃住");
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({
    name: "招生专员",
    jd,
    platform_id: "boss",
    company_profile_id: "a",
    faq_answers: { rest: "每周单休" },
  });
  expect(state.starts + state.sends).toBe(0);
});

test("粘贴 JD 初次配置可以跳过，不用同名新建，也不串公司", async ({ page }) => {
  const { writes, root, dialog, open, jd, result } = await prepareJD(page, 1366);
  const edit = root.getByRole("button", { name: "编辑岗位 课程助教" });
  await edit.click();
  await dialog.getByRole("button", { name: "先手动填" }).click();
  await edit.click();
  await expect(dialog).toHaveCount(0);
  result.name = "课程助教";
  result.company.name = "星河科技";
  await open.click();
  await dialog.getByLabel("粘贴岗位 JD").fill(jd.replace("课程顾问", "课程助教"));
  await dialog.getByRole("button", { name: "一键识别" }).click();
  await expect(dialog.getByText(/不会写入这家公司的资料/)).toBeVisible();
  await dialog.getByLabel("核对岗位").click();
  await page.getByText("＋ 新建岗位", { exact: true }).last().click();
  await expect(dialog.getByRole("button", { name: "新建岗位并保存" })).toBeDisabled();
  await expect(dialog.getByText(/该平台已有同名岗位/)).toBeVisible();
  expect(writes).toHaveLength(0);
});

test("粘贴 JD 识别到另一个已有岗位时需重新选择，不能静默改目标", async ({ page }) => {
  const { root, dialog, jd, writes } = await prepareJD(page, 1366);
  await root.getByRole("button", { name: "编辑岗位 课程助教" }).click();
  await dialog.getByLabel("粘贴岗位 JD").fill(jd);
  await dialog.getByRole("button", { name: "一键识别" }).click();
  await expect(dialog.getByText(/识别到「课程顾问」/)).toBeVisible();
  await expect(dialog.getByRole("button", { name: "填入草稿" })).toBeDisabled();
  expect(writes).toHaveLength(0);
});

test("粘贴 JD 识别失败后保留原文，重试时可以同时新建公司", async ({ page }) => {
  const { writes, open, dialog, jd, result } = await prepareJD(page, 390, true);
  const headers = { "access-control-allow-origin": "*" };
  let fail = true;
  await page.route("**/api/auto-reply/workspace/jd", async (route) => {
    if (fail && route.request().method() === "POST") {
      fail = false;
      return route.fulfill({
        headers, status: 502, json: { ok: false, error: { code: "AI_RESULT_INVALID", message: "没有读完整，请再试一次。" } },
      });
    }
    return route.fallback();
  });
  result.company.name = "蓝天示例教育";
  const pasted = jd.replace("山禾教育", result.company.name);
  await open.click();
  await dialog.getByLabel("粘贴岗位 JD").fill(pasted);
  await dialog.getByRole("button", { name: "一键识别" }).click();
  await expect(dialog.getByText("没有读完整，请再试一次。")).toBeVisible();
  await expect(dialog.getByLabel("粘贴岗位 JD")).toHaveValue(pasted);
  expect(writes).toHaveLength(0);
  await dialog.getByRole("button", { name: "一键识别" }).click();
  await expect(dialog.getByLabel("新公司名称")).toHaveValue(result.company.name);
  await page.screenshot({path:"artifacts/jd-new-company.png",animations:"disabled"});
  await dialog.getByRole("button", { name: "新建岗位并保存" }).click();
  await expect.poll(() => writes.length).toBe(1);
  expect(writes[0].company_profile_id).toMatch(/^new_/);
  expect(writes[0].profile).toMatchObject({id:writes[0].company_profile_id, ...result.company});
});
