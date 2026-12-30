/** 本文件提供自动回复工作台的岗位快照、常用问题与启动前的只读校验。 */
import { cloudRequest, currentLocalPageURL } from "./admin-api";
import { isLoginURL, pickPlatformAuthConfig } from "./platform-login";
import { isAutoReplyPlatformSupported } from "./auto-reply-rollout";

/** replyStatusText 兼容历史运行的含糊提示，保留已说明原因的新记录。 */
export function replyStatusText(message?: string) {
  switch (message?.trim()) {
    case "消息页准备失败，请展开运行日志里的「准备消息页」查看具体原因。":
    case "initialize_auto_reply_page":
      return "没能查看候选人的消息。请确认招聘账号已登录，等消息入口出现后再试。";
    case "正在整理自动回复页面":
      return "正在检查能否看到候选人的消息";
    case "请先切回 BOSS 直聘的「推荐牛人」页，再查看右侧消息列表。":
      return "没找到 BOSS 直聘的消息悬浮按钮。请在 GoodHR 打开的浏览器里确认已登录，看到消息按钮后再试。";
    default:
      return message;
  }
}

export type ReplyJob = {
  id: string;
  name: string;
  platform_id: string;
  company_profile_id: string;
  version: number;
  enabled: boolean;
  faq_answers: Record<string, string>;
  position_description: string;
  requirement: string;
};
export type ReplyPlan = { platform: string; jobs: ReplyJob[]; companies: Record<string, string> };
export const platformLabels: Record<string, string> = {
  boss: "BOSS直聘",
  liepin: "猎聘企业端",
  hliepin: "猎聘猎头端",
  zhaopin: "智联招聘",
};
export const replyFields: [string, string, string[]][] = [
  ["rest", "每周休几天？", ["周末双休", "每周单休", "大小周", "排班轮休"]],
  ["holiday", "法定节假日能休息吗？", ["按法定节假日放假", "轮班调休"]],
  ["hours", "几点上班、几点下班？", ["09:00–18:00", "09:30–18:30", "弹性工作"]],
  ["overtime", "平时需要加班吗？", []],
  ["pay", "底薪多少，工资怎么算？", []],
  ["commission", "提成怎么算？", []],
  ["probation", "试用期多久，工资多少？", []],
  ["benefits", "五险一金怎么交？", []],
  ["payday", "每月几号发工资？", []],
  ["location", "工作地点在哪里？", []],
  ["commute", "有交通补贴吗？", []],
  ["meals", "包吃住吗？", []],
  ["interview", "线上还是现场面试？", ["线上面试", "现场面试"]],
  ["interview_time", "什么时候可以面试？", []],
  ["start", "需要多久到岗？", []],
];

export const customPrefix = "custom:";
export const maxQuestions = 30;

/** questionID 合并仅空格、大小写或末尾问号不同的题目，展示与保存仍用原文。 */
export function questionID(title: string) {
  return title
    .toLowerCase()
    .replace(/\s/g, "")
    .replace(/[?？]+$/, "");
}

/** customQuestions 返回规范题目与原始字段的对应关系，批量处理时保留各岗位原来的写法。 */
export function customQuestions(answers: ReplyJob["faq_answers"]) {
  return new Map(
    Object.keys(answers)
      .filter((k) => k.startsWith(customPrefix))
      .map((k) => [questionID(k.slice(customPrefix.length)), k]),
  );
}

/** answeredQuestions 启动前只核对有答案的项目，不把留待填写的题目当作已核实信息。 */
export function answeredQuestions(answers: ReplyJob["faq_answers"]) {
  return [
    ...replyFields.map(([key, title]) => [key, title]),
    ...Array.from(customQuestions(answers).values(), (key) => [key, key.slice(customPrefix.length)]),
  ].filter(([key]) => answers[key]?.trim());
}

/** loadReplyJobs 只接收完整的本人岗位记录，残缺的列表不能被当成全量保存。 */
export async function loadReplyJobs(): Promise<ReplyJob[]> {
  const data = await cloudRequest("/api/auto-reply/workspace");
  if (
    !Array.isArray(data?.jobs) ||
    data.jobs.some(
      (j: ReplyJob) => !j?.id || !Number.isInteger(j.version) || typeof j.enabled !== "boolean" || !j.faq_answers,
    )
  )
    throw new Error("岗位没读完整，请重试。");
  return data.jobs.filter((j: ReplyJob) => isAutoReplyPlatformSupported(j.platform_id));
}

/** jobChanges 只提交可编辑字段，原说明、条件、话术由各自的编辑器维护。 */
export function jobChanges(jobs: ReplyJob[]) {
  return jobs.map(({ id, version, company_profile_id, enabled, faq_answers }) => ({
    id,
    version,
    company_profile_id,
    enabled,
    faq_answers,
  }));
}

/** verifyReplyPlan 清空日志前再次核对本人岗位、版本和当前招聘浏览器的域名，不读取招聘页面内容。 */
export async function verifyReplyPlan(base: string, plan: ReplyPlan) {
  const [jobs, configs] = await Promise.all([
    loadReplyJobs(),
    cloudRequest("/api/platforms/config/", { auth: false }),
  ]);
  const live = jobs.filter((j) => j.platform_id === plan.platform && j.enabled);
  if (
    !live.length ||
    live.length !== plan.jobs.length ||
    live.some(
      (j) =>
        !plan.jobs.some(
          (k) => k.id === j.id && k.version === j.version && k.company_profile_id === j.company_profile_id,
        ),
    )
  )
    throw new Error("参与的岗位或答案有更新，请返回核对后再开始。");
  const auth = pickPlatformAuthConfig(configs.platforms || configs.configs || [], plan.platform);
  const current = await currentLocalPageURL(base);
  /** host 只比较完整主机名，空值及无效地址不参与匹配。 */
  function host(url: string) {
    try {
      return new URL(url).hostname.toLowerCase();
    } catch {
      return "";
    }
  }
  const name = host(current);
  if (
    !name ||
    isLoginURL(current, auth) ||
    ![...auth.pages, ...auth.public_pages].some((p) => host(p.url || "") === name)
  )
    throw new Error("请先在 GoodHR 招聘浏览器里打开并登录" + platformLabels[plan.platform] + "，再回来确认。");
}
