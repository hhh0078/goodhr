// 文件作用说明：只在悬停核验失败时用标准定位器采样，不保存页面文字、元素属性或候选人信息。
import type { Locator } from "playwright-core";
import type { ActionContext, JsonObject } from "../../contracts/common.js";
import type { ElementBox } from "../../contracts/selector.js";
import type { MoveResult } from "./move.js";

const reasons: Record<string, string> = {
  unstable: "目标一直在动",
  target_missing: "目标消失或不再可见",
  box_read_failed: "目标位置读取失败",
  landing_missing: "未收到移动落点",
  moved: "目标位置发生变化",
  resized: "目标尺寸发生变化",
  moved_resized: "目标位置和尺寸均变化",
  hover_multiple: "多个元素同时命中",
  hover_read_failed: "悬停状态读取失败",
  hover_miss: "目标稳定，但没有确认悬停",
  hover_changed: "首次未命中，复查时悬停状态已改变",
  target_changed: "复查时目标数量已变化",
  no_hover: "目标稳定，当前页面未检出悬停元素",
  ancestor_hovered: "目标稳定，悬停在它的上层容器",
  other_at_point: "目标稳定，复查时另一个元素的悬停区域与落点重叠",
  away_from_point: "目标稳定，悬停区域偏离计划落点",
};

/** hoverErrorKind 只区分异常类别，避免把定位器中的候选人文字带进日志。 */
export function hoverErrorKind(error: unknown): string {
  if (!(error instanceof Error)) return "unknown";
  if (/timeout/i.test(error.name + error.message)) return "timeout";
  if (/strict mode violation/i.test(error.message)) return "multiple_matches";
  if (/closed|destroyed/i.test(error.message)) return "page_closed";
  if (/detached/i.test(error.message)) return "detached";
  return "read_error";
}

/** hoverFailure 为每轮保留具体原因，沿用点击与输入各自原有的错误码。 */
export class HoverFailure extends Error {
  /** 仅使用固定原因文案，结构化细节交给现有岗位日志。 */
  constructor(readonly checks: JsonObject[]) {
    super(checks.map(c => "第" + c.attempt + "次" + reasons[String(c.reason)]).join("，") + "，鼠标没有按下");
  }
}

/** contains 核对计划落点是否仍在边界内，坐标来自移动指令，不能当作系统光标读数。 */
export function contains(box: ElementBox, point: MoveResult): boolean {
  return point.x >= box.x && point.x < box.x + box.width && point.y >= box.y && point.y < box.y + box.height;
}

/** inspectMiss 失败后只读复核同一文档的最内层悬停区域，读不到时保留原始未命中，不推断遮挡。 */
export async function inspectMiss(target: Locator, point: MoveResult, context: ActionContext): Promise<JsonObject> {
  const budget = 140;
  if (context.signal?.aborted || (context.deadline_at ?? Infinity) - Date.now() < budget + 100) {
    return { probe: "skipped_deadline" };
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const leaf = ":nth-child(n):hover:not(:has(:nth-child(n):hover))";
    const root = target.locator("xpath=ancestor-or-self::*[last()]");
    const hovered = root.locator(":scope" + leaf + ", " + leaf);
    const sample = await Promise.race([
      Promise.all([
        target.count(), hovered.count(), target.locator("xpath=ancestor::*").locator(":scope" + leaf).count(),
        hovered.first().boundingBox({ timeout: budget - 20 }).catch(() => null),
        target.locator(":scope:nth-child(n):hover").count(),
      ]),
      new Promise<null>(resolve => { timer = setTimeout(() => resolve(null), budget); }),
    ]);
    if (!sample) return { probe: "timeout" };
    const [targets, leaves, ancestors, box, recheck] = sample;
    const result: JsonObject = { probe: "sampled", target_count: targets, leaf_count: leaves, recheck_count: recheck };
    if (targets !== 1) return { ...result, reason: "target_changed" };
    if (recheck > 0) return { ...result, reason: "hover_changed" };
    if (!leaves) return { ...result, reason: "no_hover" };
    if (leaves !== 1 || !box) return { ...result, probe: leaves !== 1 ? "ambiguous" : "box_unavailable" };
    result.hovered_box = { x: box.x, y: box.y, width: box.width, height: box.height };
    result.reason = !contains(box, point) ? "away_from_point" : ancestors ? "ancestor_hovered" : "other_at_point";
    return result;
  } catch (error) {
    return { probe: "failed", probe_error: hoverErrorKind(error) };
  } finally {
    clearTimeout(timer);
  }
}
