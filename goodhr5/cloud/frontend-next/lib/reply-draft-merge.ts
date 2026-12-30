/** 本文件核对 AI 请求发出时、返回时和 HR 当前的三份草稿，只合并没有覆盖人工输入的修改。 */
import type { CompanyProfile } from "./auto-reply";
import type { ReplyJob } from "./reply-workspace";

type Draft = { jobs: ReplyJob[]; companies: CompanyProfile[] };

/** same 逐项比较接口中的普通数据，忽略对象键顺序，保留数组顺序和空字符串。 */
function same(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (!a || !b || typeof a !== "object" || typeof b !== "object" || Array.isArray(a) !== Array.isArray(b)) return false;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length &&
    keys.every(key => Object.hasOwn(b, key) && same(Reflect.get(a, key), Reflect.get(b, key)));
}

/** mergeDraftEdits 以岗位、公司和每条问答的原始身份核对差异。切换公司不能把上家公司的答复带到新公司。 */
export function mergeDraftEdits(base: Draft, current: Draft, proposal: Draft) {
  let conflict = false;

  /** choose 只采纳 AI 确实改过的值。双方分别改了同一项时保留 HR 当前的值。 */
  function choose<T>(before: T, now: T, suggested: T): T {
    if (same(before, suggested) || same(now, suggested)) return now;
    if (same(before, now)) return suggested;
    conflict = true;
    return now;
  }

  /** mergeRows 按稳定编号保留话术和待确认点的增删。未保存的待确认点尚无编号，冲突时不按下标猜测。 */
  function mergeRows<T extends { id: string }>(before: T[], now: T[], suggested: T[]) {
    if ([...before, ...now, ...suggested].some(row => !row.id)) return choose(before, now, suggested);
    const merged = new Map(now.map(row => [row.id, row]));
    const proposed = new Map(suggested.map(row => [row.id, row]));
    for (const row of before) {
      const value = choose(row, merged.get(row.id), proposed.get(row.id));
      if (value) merged.set(row.id, value);
      else merged.delete(row.id);
    }
    for (const row of suggested) {
      if (before.some(old => old.id === row.id)) continue;
      if (!merged.has(row.id)) merged.set(row.id, row);
      else if (!same(merged.get(row.id), row)) conflict = true;
    }
    return Array.from(merged.values());
  }

  const jobs = current.jobs.map(job => {
    const old = base.jobs.find(row => row.id === job.id);
    const ai = proposal.jobs.find(row => row.id === job.id);
    if (!old?.settings || !ai?.settings || !job.settings || old.version !== job.version ||
      old.settings.phrases_version !== job.settings.phrases_version) {
      throw new Error("岗位资料已更新，请核对后再试。");
    }
    if (same(old, ai)) return job;
    // 更换公司会清空原问答，不能拆开应用；也不能把 AI 的修改挂到 HR 刚删除的公司上。
    const rebound = old.company_profile_id !== ai.company_profile_id || old.company_profile_id !== job.company_profile_id;
    const removed = base.companies.some(c => c.id === ai.company_profile_id) && !current.companies.some(c => c.id === ai.company_profile_id);
    if (removed || (rebound && !same(old, job) && !same(ai, job))) {
      conflict = true;
      return job;
    }
    const faq_answers = { ...job.faq_answers };
    for (const key of new Set([...Object.keys(old.faq_answers), ...Object.keys(ai.faq_answers)])) {
      const answer = choose(old.faq_answers[key], job.faq_answers[key], ai.faq_answers[key]);
      if (answer === undefined) delete faq_answers[key];
      else faq_answers[key] = answer;
    }
    const settings = { ...job.settings };
    for (const key of ["ai_note", "position_description", "poll_interval_seconds", "max_threads_per_checkpoint"] as const) {
      const value = choose(old.settings[key], job.settings[key], ai.settings[key]);
      if (value !== settings[key]) Object.assign(settings, { [key]: value });
    }
    settings.conditions = mergeRows(old.settings.conditions, job.settings.conditions, ai.settings.conditions);
    settings.phrase_overrides = mergeRows(old.settings.phrase_overrides, job.settings.phrase_overrides, ai.settings.phrase_overrides);
    return {
      ...job, settings, faq_answers, position_description: settings.position_description,
      enabled: choose(old.enabled, job.enabled, ai.enabled),
      company_profile_id: ai.company_profile_id,
    };
  });
  const companies: CompanyProfile[] = [];
  for (const company of current.companies) {
    const old = base.companies.find(row => row.id === company.id);
    const ai = proposal.companies.find(row => row.id === company.id);
    if (!old) {
      companies.push(company);
    } else if (!ai) {
      if (jobs.some(job => job.company_profile_id === company.id) || !same(old, company)) {
        conflict = true;
        companies.push(company);
      }
    } else {
      const next = { ...company };
      for (const key of ["name", "address", "contact", "overview", "extra_info"] as const) {
        const value = choose(old[key], company[key], ai[key]);
        if (value !== company[key]) next[key] = value;
      }
      companies.push(next);
    }
  }
  for (const ai of proposal.companies) {
    const old = base.companies.find(row => row.id === ai.id);
    if (!old) companies.push(ai);
    else if (!current.companies.some(row => row.id === ai.id) && !same(old, ai)) conflict = true;
  }
  const names = companies.map(c => c.name.trim()).filter(Boolean);
  if (new Set(names).size !== names.length || jobs.some(j => j.company_profile_id && !companies.some(c => c.id === j.company_profile_id)))
    throw new Error("公司名称或岗位归属刚有变化，已保留你的修改。请核对后再试。");
  return { jobs, companies, conflict, changed: !same(jobs, current.jobs) || !same(companies, current.companies) };
}
