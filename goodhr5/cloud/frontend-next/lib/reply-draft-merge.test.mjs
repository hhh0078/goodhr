/** 本文件验证设置助手返回时不覆盖等待期间的手填、清空、转岗和删除操作。 */
import assert from "node:assert/strict";
import test from "node:test";
import { mergeDraftEdits } from "./reply-draft-merge.ts";

/** drafts 生成同一岗位的请求前草稿、当前手填草稿和助手建议。 */
function drafts() {
  const base = {
    companies: [{ id: "a", name: "甲", address: "旧地址" }, { id: "b", name: "乙" }],
    jobs: [{
      id: "1", version: 1, company_profile_id: "a", enabled: true, position_description: "原说明",
      faq_answers: { rest: "周一", meals: "包吃" },
      settings: { position_description: "原说明", ai_note: "亲切", phrases_version: "1", poll_interval_seconds: 5,
        conditions: [{ id: "c", content: "能出差" }], phrase_overrides: [{ id: "g", content: "您好" }] },
    }],
  };
  return [base, structuredClone(base), structuredClone(base)];
}

test("手动清空备注和答案优先，其他岗位字段和公司字段独立更新", () => {
  const [base, current, ai] = drafts();
  current.jobs[0].settings.ai_note = "";
  delete current.jobs[0].faq_answers.meals;
  current.companies[0].contact = "人事";
  ai.jobs[0].settings.ai_note = "正式";
  ai.jobs[0].settings.position_description = "新说明";
  ai.jobs[0].faq_answers = { meals: "不包吃", rest: "双休" };
  ai.companies[0].address = "新地址";
  const { jobs, companies, changed, conflict } = mergeDraftEdits(base, current, ai);
  assert.ok(changed && conflict);
  assert.equal(jobs[0].settings.ai_note, "");
  assert.equal(jobs[0].position_description, "新说明");
  assert.deepEqual(jobs[0].faq_answers, { rest: "双休" });
  assert.equal(companies[0].contact, "人事");
  assert.equal(companies[0].address, "新地址");
  assert.equal(current.companies[0].address, "旧地址");
});

test("话术和待确认点按原编号合并，不恢复人工已移除的条目", () => {
  const [base, current, ai] = drafts();
  const manual = current.jobs[0].settings;
  manual.phrase_overrides[0] = { id: "g", deleted: true };
  manual.conditions = [];
  ai.jobs[0].settings.phrase_overrides = [{ id: "g", content: "亲" }, { id: "n", content: "方便面试吗" }];
  ai.jobs[0].settings.conditions[0].content = "能长期出差";
  const result = mergeDraftEdits(base, current, ai);
  assert.ok(result.conflict);
  assert.deepEqual(result.jobs[0].settings.conditions, []);
  assert.deepEqual(result.jobs[0].settings.phrase_overrides, [{ id: "g", deleted: true }, { id: "n", content: "方便面试吗" }]);
});

test("改绑公司后拒绝原公司的问答，也不能删除刚被使用的公司", () => {
  const [base, current, ai] = drafts();
  current.jobs[0].company_profile_id = "b";
  current.jobs[0].faq_answers = {};
  ai.jobs[0].faq_answers.rest = "周二";
  ai.companies.pop();
  const result = mergeDraftEdits(base, current, ai);
  assert.ok(result.conflict && !result.changed);
  assert.equal(result.companies.length, 2);
  assert.deepEqual(result.jobs, current.jobs);
});

test("同名新公司或旧岗位版本不会写入草稿", () => {
  const [base, current, ai] = drafts();
  current.companies.push({ id: "new_hr", name: "丙" });
  ai.companies.push({ id: "new_ai", name: "丙" });
  assert.throws(() => mergeDraftEdits(base, current, ai), /公司名称/);
  current.jobs[0].version++;
  assert.throws(() => mergeDraftEdits(base, current, ai), /岗位资料/);
});
