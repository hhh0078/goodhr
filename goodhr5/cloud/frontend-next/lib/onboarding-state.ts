/** 本文件保存按账号隔离的新手引导位置，只记录界面进度，不替代云端的真实完成事实。 */
import { positionUsesAI } from "./position-start-guard.ts";
import { positionDetailMode } from "./position-detail-mode.ts";
export const ONBOARDING_VERSION = 2;
export const ONBOARDING_SKIP_PHRASE = "让开，我不需要教程";
export const ONBOARDING_EXIT_PHRASE = "我已经清楚goodhr的基础操作";
export const ONBOARDING_STEPS = [
  "agent-menu", "agent-download", "agent-connect", "runtime-install", "runtime-system", "platform-select", "platform-open", "platform-login",
  "position-menu", "position-create", "position-edit", "position-platform", "position-name", "position-filter-mode", "position-detail-mode", "position-requirement", "position-keywords", "position-save",
  "position-start", "platform-filter", "position-run", "position-start-check", "position-start-error", "position-start-update", "first-result", "complete",
] as const;
export type OnboardingStep = typeof ONBOARDING_STEPS[number];
export type OnboardingStatus = "invited" | "active" | "paused" | "declined" | "completed";
export type OnboardingState = {
  version: number;
  status: OnboardingStatus;
  step: OnboardingStep;
  platformId: string;
  positionId: string;
  environmentReady: boolean;
  platformLoggedIn: boolean;
  positionStarted: boolean;
  filterMode: "ai" | "keyword";
  detailMode: string;
  completedFields: string[];
  celebrated: string[];
  updatedAt: number;
  // 运行方式取自启动的岗位，刷新时重新核对云端配置，不沿用表单选项或缓存结果。
  runningMode?: "ai" | "keyword";
  completionKind?: "ai" | "keyword";
  reviewPosition: boolean;
  replaying: boolean;
};
export const ONBOARDING_STAGES = ["准备本地程序", "创建岗位", "登录招聘平台", "筛选并开始", "看到筛选结果"];

/** createOnboardingState 为首次进入当前账号的用户创建尚未接受邀请的引导。 */
export function createOnboardingState(): OnboardingState {
  return { version: ONBOARDING_VERSION, status: "invited", step: "agent-menu", platformId: "boss", positionId: "", environmentReady: false, platformLoggedIn: false, positionStarted: false, filterMode: "ai", detailMode: "ai", completedFields: [], celebrated: [], reviewPosition: false, replaying: false, updatedAt: Date.now() };
}

/** restartOnboardingState 仅重置当前账号的教程微步骤，复核原岗位而不删除、复制或启停业务岗位。 */
export function restartOnboardingState(state: OnboardingState, environmentReady: boolean): OnboardingState {
  return { ...createOnboardingState(), platformId: state.platformId, positionId: state.positionId,
    filterMode: "ai", detailMode: positionDetailMode(state.platformId), environmentReady,
    reviewPosition: Boolean(state.positionId), replaying: true,
    step: environmentReady ? state.positionId ? "position-edit" : "position-menu" : "agent-menu" };
}

/** onboardingStorageKey 将版本和账号同时加入缓存键，换号时不会继承别人的进度。 */
export function onboardingStorageKey(identity: string): string {
  return `goodhr_onboarding_v${ONBOARDING_VERSION}_${encodeURIComponent(identity.trim().toLowerCase())}`;
}

/** readOnboardingState 安全读取当前账号的缓存，旧版本或损坏内容回到首次邀请。 */
export function readOnboardingState(identity: string, storage?: Pick<Storage, "getItem">): OnboardingState {
  const fallback = createOnboardingState();
  if (!identity.trim()) return fallback;
  try {
    const cache = storage || (typeof window !== "undefined" ? window.localStorage : undefined);
    const raw: unknown = JSON.parse(cache?.getItem(onboardingStorageKey(identity)) || "null");
    if (!isRecord(raw) || raw.version !== ONBOARDING_VERSION) return fallback;
    const statuses: OnboardingStatus[] = ["invited", "active", "paused", "declined", "completed"];
    const status = statuses.includes(raw.status as OnboardingStatus) ? raw.status as OnboardingStatus : "invited";
    const step = ONBOARDING_STEPS.includes(raw.step as OnboardingStep) ? raw.step as OnboardingStep : "agent-menu";
    const platformId = ["boss", "zhaopin", "liepin", "hliepin", "51job"].includes(String(raw.platformId)) ? String(raw.platformId) : "boss";
    const positionId = typeof raw.positionId === "string" ? raw.positionId.trim() : "";
    // 开始弹框不会跨刷新保留；新旧开窗等待缓存都回到原岗位开始入口，不自动打开或导航招聘页。
    const startDialogStep = ["platform-select", "platform-open", "platform-login", "platform-filter", "position-run", "position-start-check", "position-start-error", "position-start-update"].includes(step);
    const normalizedStep = startDialogStep ? positionId ? raw.reviewPosition === true ? "position-edit" : "position-start" : "position-menu" : step;
    const restored: OnboardingState = { ...fallback, status, step: normalizedStep, platformId, positionId, environmentReady: raw.environmentReady === true, platformLoggedIn: Boolean(positionId) && raw.platformLoggedIn === true, positionStarted: raw.positionStarted === true, filterMode: raw.filterMode === "keyword" ? "keyword" : "ai", detailMode: positionDetailMode(platformId), completedFields: stringList(raw.completedFields), celebrated: stringList(raw.celebrated), reviewPosition: Boolean(positionId) && raw.reviewPosition === true, replaying: raw.replaying === true, updatedAt: Number.isFinite(raw.updatedAt) ? Number(raw.updatedAt) : Date.now(), completionKind: raw.completionKind === "keyword" || raw.completionKind === "ai" ? raw.completionKind : undefined };
    return restored.step === "position-detail-mode" ? { ...restored, step: nextOnboardingFormStep(restored) } : restored;
  } catch { return fallback; }
}

/** saveOnboardingState 缓存不可写时返回失败，由界面提示当前会话仍可继续。 */
export function saveOnboardingState(identity: string, state: OnboardingState, storage?: Pick<Storage, "setItem">): boolean {
  if (!identity.trim()) return false;
  try {
    const cache = storage || (typeof window !== "undefined" ? window.localStorage : undefined);
    if (!cache) return false;
    cache.setItem(onboardingStorageKey(identity), JSON.stringify({ ...state, version: ONBOARDING_VERSION, updatedAt: Date.now() }));
    return true;
  } catch { return false; }
}

/** onboardingStage 返回当前操作所属的大阶段，字段教学不会额外增加总步数。 */
export function onboardingStage(step: OnboardingStep): number {
  if (step.startsWith("agent-") || step.startsWith("runtime-")) return 0;
  if (step.startsWith("platform-") || step === "position-start") return 2;
  if (step.startsWith("position-start") || step === "position-run") return 3;
  if (step === "first-result" || step === "complete") return 4;
  return 1;
}

/** onboardingDoneCount 只根据已经发生的真实里程碑计算总进度。 */
export function onboardingDoneCount(state: OnboardingState): number {
  return [state.environmentReady, Boolean(state.positionId.trim()) && !state.reviewPosition, state.platformLoggedIn && Boolean(state.positionId.trim()) && !state.reviewPosition, state.positionStarted, state.status === "completed"].filter(Boolean).length;
}

/** onboardingRemainingTime 按全程约三分钟估计剩余用时，只随真实完成事实减少，不制造倒计时。 */
export function onboardingRemainingTime(state: OnboardingState): string {
  if (state.status === "completed") return "已跑通";
  const estimates = [1, 0.75, 0.5, 0.25, 0.5];
  const done = [state.environmentReady, Boolean(state.positionId.trim()) && !state.reviewPosition, state.platformLoggedIn && Boolean(state.positionId.trim()) && !state.reviewPosition, state.positionStarted, false];
  const remaining = estimates.reduce((sum, minutes, index) => done[index] ? sum : sum + minutes, 0);
  return `约 ${Math.ceil(remaining)} 分钟`;
}

/** needsPositionRequirement 只在手动关键词模式下跳过岗位要求，自动选择仍需读取原文。 */
export function needsPositionRequirement(state: Pick<OnboardingState, "filterMode" | "detailMode">): boolean {
  return state.filterMode !== "keyword";
}

/** nextOnboardingFormStep 在模式切换后重新选择真正缺少的字段，不把填写次数当业务完成。 */
export function nextOnboardingFormStep(state: OnboardingState): OnboardingStep {
  if (!state.completedFields.includes("platform")) return "position-platform";
  if (!state.completedFields.includes("name")) return "position-name";
  if (!state.completedFields.includes("filter-mode")) return "position-filter-mode";
  // 详情方式按平台固定，保留旧步骤类型兼容缓存，但不再要求用户选择或确认。
  if (needsPositionRequirement(state) && !state.completedFields.includes("position-requirement")) return "position-requirement";
  if (state.filterMode === "keyword" && !state.completedFields.includes("keywords")) return "position-keywords";
  return "position-save";
}

export type OnboardingPositionSnapshot = { id?: string; platform_id?: string; is_open?: boolean; keyword_config?: { selection?: string; rules_version?: string }; common_config?: { mode_default?: string; detail_mode?: string } };

/** normalizeOnboardingPosition 以实际保存的岗位确定平台，恢复时不沿用其他平台的登录事实或已失效岗位。 */
export function normalizeOnboardingPosition(state: OnboardingState, position: OnboardingPositionSnapshot | null): OnboardingState {
  if (!state.positionId) {
    const step = ["platform-select", "platform-open", "platform-login", "position-edit", "position-start", "platform-filter", "position-run"].includes(state.step) ? "position-menu" : state.step;
    return { ...state, reviewPosition: false, platformLoggedIn: false, step };
  }
  if (!position || position.id !== state.positionId || position.is_open === false) {
    return { ...state, positionId: "", reviewPosition: false, platformLoggedIn: false, positionStarted: false, completedFields: [], step: "position-menu", status: state.status === "completed" ? "active" : state.status, completionKind: undefined };
  }
  const platformId = typeof position.platform_id === "string" ? position.platform_id.trim() : "";
  // 实际岗位缺少有效平台时，不能回退到缓存平台打开错误网站；原岗位仍保留，由用户重新创建或修改。
  if (!["boss", "zhaopin", "liepin", "hliepin", "51job"].includes(platformId)) {
    return { ...state, platformId: "", platformLoggedIn: false, positionStarted: false, step: "position-create" };
  }
  const changed = platformId !== state.platformId;
  if (state.reviewPosition) return { ...state, platformId, platformLoggedIn: false, positionStarted: false };
  const platformLoggedIn = !changed && state.platformLoggedIn;
  const requiresStartEntry = changed || ["platform-select", "platform-open"].includes(state.step);
  return { ...state, platformId, platformLoggedIn,
    runningMode: state.positionStarted ? (positionUsesAI(position) ? "ai" : "keyword") : undefined,
    filterMode: position.keyword_config?.selection === "keyword" ? "keyword" : "ai",
    detailMode: positionDetailMode(platformId),
    step: requiresStartEntry && !state.positionStarted && state.status !== "completed" ? "position-start" : state.step };
}

/** stringList 只保留有限数量的短字符串，避免损坏缓存把异常值带入界面。 */
function stringList(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string" && item.length <= 80).slice(0, 30) : [];
}

/** isRecord 判断缓存是否是可安全读取字段的普通对象。 */
function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}
