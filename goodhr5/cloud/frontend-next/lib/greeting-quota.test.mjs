/** 本文件验证后台额度校验和无订阅提醒，不读取真实账号数据。 */
import assert from "node:assert/strict";
import test from "node:test";
import { greetingNotice, validateGreetingLimit, DEFAULT_GREETING_LIMIT } from "./greeting-quota.ts";

test("招呼上限缺省 50，调整时拒绝小数、非正整数和空值", () => {
  assert.equal(DEFAULT_GREETING_LIMIT, 50);
  assert.equal(validateGreetingLimit("{}"), "");
  for (const n of [1, 75, 100]) assert.equal(validateGreetingLimit(JSON.stringify({free_daily_greet_limit:n})), "");
  for (const n of [0, -3, 0.5, "30", null, false]) assert.ok(validateGreetingLimit(JSON.stringify({free_daily_greet_limit:n})));
});

test("会员或无有效结果时不误报额度用完，剩余额度取本次云端值", () => {
  const q = { ok: true, unlimited: false, remaining: 0, message: "已用完" };
  assert.equal(greetingNotice(null), null);
  assert.equal(greetingNotice({ ...q, unlimited: true }), null);
  assert.equal(greetingNotice({ ...q, ok: false }), null);
  assert.deepEqual(greetingNotice(q), { exhausted: true, message: q.message });
  assert.deepEqual(greetingNotice({ ...q, remaining: 17, message: "还剩 17 个" }), { exhausted: false, message: "还剩 17 个" });
});
