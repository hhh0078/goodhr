// 文件作用说明：用合成控件验证悬停失败分型、无正文日志、原有按下保护和浏览器兼容模式。
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import test from "node:test";
import { firefox } from "playwright-core";
import { ClickAction } from "../dist/browser/actions/click.js";
import { inspectMiss } from "../dist/browser/actions/hover-diagnostic.js";
import { WorkerLogger } from "../dist/logging/logger.js";

const initial = { x: 20, y: 20, width: 100, height: 36 };
const point = { x: 50, y: 44 };
/** failedClick 让实际点击链路读取模拟的布局和命中数量，返回发给 Go 的错误日志。 */
async function failedClick({ count, boxes = [], failBox = false }) {
  const lines = [];
  let presses = 0, reads = 0;
  const locator = { locator: () => ({ count }) };
  const found = { resolved: { page: {}, locator, view: { box: initial } }, result: {} };
  const action = new ClickAction({ one: async () => found }, { ensureVisible: async () => undefined },
    { toElement: async () => ({ ...point, view: { box: { ...found.resolved.view.box } } }) },
    { box: async (_, report) => {
      if (failBox) { report(new Error("Timeout: 私密正文")); return null; }
      return boxes[Math.floor(++reads / 4)] ?? initial;
    } },
    { down: async () => { presses++; }, up: async () => {} },
    new WorkerLogger(line => lines.push(JSON.parse(line))));
  await assert.rejects(action.execute({ selector: { description: "开聊职位" } },
    { trace_id: "test", action: "element.click", started_at: Date.now() }),
    error => error.code === "CLICK_FAILED" && error.details.click_started === false);
  assert.equal(presses, 0);
  const last = lines.at(-1);
  assert.equal(last.click_started, false);
  assert.ok(!JSON.stringify(last).includes("私密正文"));
  return last.output.hover_checks;
}

test("第一次位置改变，第二次尺寸改变，未执行的悬停检查不可记成零命中", async () => {
  const moved = { ...initial, x: 88 };
  const checks = await failedClick({ count: () => assert.fail(), boxes: [initial, moved, { ...moved, width: 88 }] });
  assert.deepEqual(checks.map(c => c.reason), ["moved", "resized"]);
  assert.deepEqual(checks[0].planned_box, initial);
  assert.deepEqual(checks[0].current_box, moved);
  assert.deepEqual(checks[0].planned_point, point);
  assert.equal(checks[0].point_in_target, false);
  assert.equal(checks[0].hover_count, null);
});

test("悬停多命中与读取异常能区分，异常中不带目标正文", async () => {
  let calls = 0;
  const checks = await failedClick({ count: async () => {
    if (++calls === 1) return 2;
    throw new Error("strict mode violation: 私密正文");
  } });
  assert.deepEqual(checks.map(c => c.reason), ["hover_multiple", "hover_read_failed"]);
  assert.equal(checks[0].hover_count, 2);
  assert.equal(checks[1].hover_error, "multiple_matches");
  const [missing] = await failedClick({ failBox: true });
  assert.equal(missing.reason, "box_read_failed");
  assert.equal(missing.box_error, "timeout");
});

test("附加诊断不可用也保留两次未命中，不改变原有重试或按下规则", async () => {
  const checks = await failedClick({ count: async () => 0 });
  assert.deepEqual(checks.map(c => c.hover_count), [0, 0]);
  assert.ok(checks.every(c => c.probe === "failed" && c.reason === "hover_miss"));
});

test("真实 Firefox 区分重叠元素、上层容器和偏离落点，兼容标准和旧文档模式",
  { skip: !existsSync(firefox.executablePath()) }, async () => {
    const browser = await firefox.launch({ headless: true });
    try {
      const page = await browser.newPage();
      for (const doc of ["", "<!doctype html>"]) {
        await page.goto("data:text/html," + encodeURIComponent(doc + '<html><body style="height:400px">' +
          '<button style="position:absolute;left:20px;top:20px;width:100px;height:100px;pointer-events:none">私密正文</button>' +
          '<span style="position:absolute;left:10px;top:10px;width:60px;height:60px">遮挡</span></body></html>'));
        const target = page.locator("button");
        await page.mouse.move(point.x, point.y);
        await page.locator("span:hover").waitFor({ timeout: 1500 });
        const overlap = await inspectMiss(target, point, {});
        assert.equal(overlap.reason, "other_at_point");
        assert.equal(overlap.hovered_box.width, 60);
        assert.equal((await inspectMiss(target, { x: 100, y: 100 }, {})).reason, "away_from_point");
        await page.mouse.move(100, 100);
        await page.locator("span:hover").waitFor({ state: "hidden", timeout: 1500 });
        assert.equal((await inspectMiss(target, { x: 100, y: 100 }, {})).reason, "ancestor_hovered");
      }
    } finally { await browser.close(); }
  });
