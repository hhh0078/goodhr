/** 本文件负责浏览器端岗位运行启动前的 AI 余额和本地程序版本强制校验。 */
import { positionDetailMode } from "./position-detail-mode.ts";

export const MINIMUM_POSITION_BALANCE_YUAN = 0.1;
export const INSUFFICIENT_START_BALANCE_MESSAGE = "当前余额不足 0.1 元，请充值余额或订阅后再试。";
export const POSITION_RECREATE_MESSAGE = "这个岗位还在使用旧版配置，暂时不能启动。请先复制岗位名称和要求，再删除该岗位并重新创建。";

/** positionRequiresRecreate 根据云端原始配置标记判断是否必须重建，兼容旧接口的原始模式字段。 */
export function positionRequiresRecreate(position: any): boolean {
  const common = position?.common_config;
  return position?.requires_recreate === true
    || (String(common?.mode_default || "").trim().toLowerCase() === "keyword" && position?.keyword_config?.rules_version !== "v1")
    || String(common?.detail_mode || "").trim().toLowerCase() === "ocr";
}

export type PositionStartGuardFailure = {
  code: string;
  title: string;
  message: string;
};

/** latestLocalAgentRelease 读取当前系统对应的本地程序版本要求。 */
export function latestLocalAgentRelease(config: any) {
  const isWindows = typeof navigator !== "undefined" && navigator.userAgent.toLowerCase().includes("windows");
  const releases = Array.isArray(config?.local_agent) ? config.local_agent : [];
  const item = releases.find((release: any) => release && String(release.version || "").trim() && (isWindows
    ? release.url_win || release.url_windows || release.url
    : release.url_mac || release.url_macos || release.url)) || {};
  return {
    version: String(item.version || "").trim(),
    url: String(isWindows ? item.url_win || item.url_windows || item.url || "" : item.url_mac || item.url_macos || item.url || "").trim(),
    sha256: String(item.sha256 || "").trim(),
    note: String(item.note || item.changelog || item.description || item.release_note || "").trim(),
  };
}

/** evaluatePositionStartGuard 按岗位是否使用 AI 判断余额和本地程序版本是否允许启动。 */
export function evaluatePositionStartGuard(wallet: any, currentVersion: unknown, requiredVersion: unknown, usesAI = true): PositionStartGuardFailure | null {
  if (usesAI) {
    const balance = walletBalanceYuan(wallet);
    if (balance == null) {
      return {
        code: "ai_balance_unavailable",
        title: "余额检查失败",
        message: "暂时没有读到 AI 余额。为了避免岗位运行中途停下，本次不会开始，请刷新页面后重试。",
      };
    }
    if (balance < MINIMUM_POSITION_BALANCE_YUAN) {
      return {
        code: "ai_balance_insufficient",
        title: "AI 余额不足",
        message: INSUFFICIENT_START_BALANCE_MESSAGE,
      };
    }
  }
  const current = String(currentVersion || "").trim();
  const required = String(requiredVersion || "").trim();
  if (!current) {
    return {
      code: "agent_version_unavailable",
      title: "本地程序版本没读到",
      message: "暂时没读到本地程序的版本。请确认本地程序已启动，再点“重新检查”；招聘页面和筛选条件都会保留。",
    };
  }
  if (!required) {
    return {
      code: "agent_release_unavailable",
      title: "后台版本要求暂缺",
      message: "后台暂时没有提供当前系统的版本要求，我先不冒险启动。可以稍后点“重新检查”，已设置的筛选条件会保留。",
    };
  }
  if (isMandatoryLocalAgentUpdate(current, required)) {
    return {
      code: "agent_version_outdated",
      title: "本地程序版本过低",
      message: `当前版本为 ${current}，后台要求版本为 ${required}。请立即刷新浏览器或重启浏览器，刷新后会自动弹出更新提醒。本次岗位运行不会开始。`,
    };
  }
  return null;
}

/** isInsufficientStartBalance 识别服务端最终校验的余额不足结果，覆盖检查后余额又发生变化的情况。 */
export function isInsufficientStartBalance(cause: unknown): boolean {
  const value = cause as { code?: unknown; message?: unknown } | null;
  return String(value?.code || "").toLowerCase() === "ai_balance_insufficient"
    || /余额\s*不足/.test(typeof value?.message === "string" ? value.message : "");
}

/** positionUsesAI 判断岗位的基础筛选或详情筛选是否启用了 AI 模式。 */
export function positionUsesAI(position: any) {
  const commonConfig = position?.common_config || {};
  const baseMode = String(commonConfig.mode_default || "").trim().toLowerCase();
  const detailMode = positionDetailMode(position?.platform_id);
  return baseMode !== "keyword" || position?.keyword_config?.rules_version !== "v1" || detailMode === "ai";
}

/** walletBalanceYuan 将钱包接口的不同余额字段统一转换为元。 */
export function walletBalanceYuan(wallet: any): number | null {
  const source = wallet?.wallet || wallet || {};
  if (source.balance_units != null) return finiteNumber(source.balance_units, 10000);
  if (source.balance != null) return finiteNumber(source.balance, 1);
  if (source.balance_cents != null) return finiteNumber(source.balance_cents, 100);
  return null;
}

/** isVersionLower 判断当前版本是否低于目标版本。 */
export function isVersionLower(current: string, target: string) {
  return compareVersion(target, current) > 0;
}

/** isMandatoryLocalAgentUpdate 仅在目标版本前三段升高时要求更新，第四段及之后的小补丁可忽略。 */
export function isMandatoryLocalAgentUpdate(current: string, target: string) {
  if (!String(current || "").trim() || !String(target || "").trim()) return false;
  const currentBase = parseVersionParts(current).slice(0, 3).join(".");
  const targetBase = parseVersionParts(target).slice(0, 3).join(".");
  return compareVersion(targetBase, currentBase) > 0;
}

/** compareVersion 按点分数字比较版本号。 */
export function compareVersion(left: string, right: string) {
  const leftParts = parseVersionParts(left);
  const rightParts = parseVersionParts(right);
  const maxLen = Math.max(leftParts.length, rightParts.length);
  for (let index = 0; index < maxLen; index += 1) {
    const leftValue = leftParts[index] || 0;
    const rightValue = rightParts[index] || 0;
    if (leftValue > rightValue) return 1;
    if (leftValue < rightValue) return -1;
  }
  return 0;
}

/** parseVersionParts 将版本号拆成数字片段。 */
function parseVersionParts(value: string) {
  return String(value || "").trim().replace(/^v/i, "").split(".").map((part) => {
    const match = part.trim().match(/^\d+/);
    return match ? Number(match[0]) : 0;
  });
}

/** finiteNumber 读取有限数值并按指定单位换算。 */
function finiteNumber(value: unknown, divisor: number) {
  const number = Number(value);
  return Number.isFinite(number) ? number / divisor : null;
}
