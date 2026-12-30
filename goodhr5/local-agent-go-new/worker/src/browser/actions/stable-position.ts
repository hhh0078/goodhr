// 文件作用说明：等待目标连续稳定，避免弹框动画期间按旧坐标点击或聚焦输入框。
import type { FoundElement } from "./find.js";
import type { LocatorPrimitive } from "../primitives/locator.js";
import type { ElementBox } from "../../contracts/selector.js";
import { contains, HoverFailure, hoverErrorKind, inspectMiss } from "./hover-diagnostic.js";
import type { ActionContext, JsonObject } from "../../contracts/common.js";
import { assertInputAllowed } from "../primitives/input-lifecycle.js";
import type { MoveResult } from "./move.js";

/** samePosition 按原有一像素容差核对完整目标边界。 */
function samePosition(a: ElementBox, b: ElementBox): boolean {
  return Math.abs(a.x - b.x) <= 1 && Math.abs(a.y - b.y) <= 1 &&
    Math.abs(a.width - b.width) <= 1 && Math.abs(a.height - b.height) <= 1;
}

/** waitForStablePosition 等待连续三次位置稳定，并把最后一次位置交给后续鼠标操作。 */
export async function waitForStablePosition(found: FoundElement, locator: Pick<LocatorPrimitive, "box">,
  context?: ActionContext, onSample?: (stableCount: number) => void, checks?: JsonObject[]): Promise<void> {
  let previous = found.resolved.view.box;
  let stableCount = 0;
  for (let check = 0; check < 10; check += 1) {
    await new Promise(resolve => setTimeout(resolve, 150));
    assertInputAllowed(context);
    const attempt = checks?.at(-1);
    const current = await locator.box(found.resolved.locator, error => {
      if (attempt) attempt.box_error = hoverErrorKind(error);
    });
    assertInputAllowed(context);
    if (attempt) {
      attempt.samples = check + 1;
      attempt.previous_box = { ...previous };
      attempt.current_box = current ? { ...current } : null;
    }
    if (!current) {
      if (attempt && checks) {
        attempt.reason = attempt.box_error ? "box_read_failed" : "target_missing";
        throw new HoverFailure(checks);
      }
      throw new Error("元素在操作前消失了，已取消本次操作");
    }
    stableCount = samePosition(current, previous) ? stableCount + 1 : 0;
    found.resolved.view.box = current;
    onSample?.(stableCount);
    if (stableCount >= 3) return;
    previous = current;
  }
  if (checks?.length) {
    checks.at(-1)!.reason = "unstable";
    throw new HoverFailure(checks);
  }
  throw new Error("元素位置持续变化，已取消本次操作以避免点错");
}

/** moveToStablePosition 在第一段稳定后开始真实悬停，其余两段继续观测；按下前核对实际悬停目标，变化时仅重定位一次。 */
export async function moveToStablePosition(found: FoundElement, locator: Pick<LocatorPrimitive, "box">,
  context: ActionContext, move: () => Promise<MoveResult>): Promise<MoveResult> {
  const checks: JsonObject[] = [];
  for (let attempt = 0; attempt < 2; attempt++) {
    const check: JsonObject = { attempt: attempt + 1, phase: "stabilize", hover_count: null };
    checks.push(check);
    let motion: Promise<MoveResult> | undefined;
    let landing: MoveResult | undefined;
    try {
      await waitForStablePosition(found, locator, context, stableCount => {
        if (!motion && stableCount === (attempt === 0 ? 1 : 3)) {
          motion = move();
          // 观察仍在进行时原生移动可能已经拒绝，先接住拒绝，退出前一定等旧移动收尾。
          void motion.catch(() => undefined);
        }
      }, checks);
    } finally {
      landing = await motion;
      if (landing) {
        check.planned_point = { x: landing.x, y: landing.y };
        check.planned_box = { ...landing.view.box };
      }
    }
    assertInputAllowed(context);
    check.phase = "after_move";
    delete check.previous_box;
    const target = found.resolved.locator;
    const current = await locator.box(target, error => { check.box_error = hoverErrorKind(error); });
    assertInputAllowed(context);
    check.current_box = current ? { ...current } : null;
    if (!current) {
      check.reason = check.box_error ? "box_read_failed" : "target_missing";
      throw new HoverFailure(checks);
    }
    found.resolved.view.box = current;
    if (!landing) { check.reason = "landing_missing"; continue; }
    const box = landing.view.box;
    check.point_in_target = contains(current, landing);
    if (!samePosition(box, current)) {
      const moved = Math.abs(box.x - current.x) > 1 || Math.abs(box.y - current.y) > 1;
      const resized = Math.abs(box.width - current.width) > 1 || Math.abs(box.height - current.height) > 1;
      check.reason = moved && resized ? "moved_resized" : moved ? "moved" : "resized";
      continue;
    }
    // 保持原有唯一命中规则。复查只作诊断，绝不以复查结果放行点击。
    try {
      check.hover_count = await target.locator(":scope:nth-child(n):hover").count();
    } catch (error) {
      assertInputAllowed(context);
      check.reason = "hover_read_failed";
      check.hover_error = hoverErrorKind(error);
      throw new HoverFailure(checks);
    }
    assertInputAllowed(context);
    if (check.hover_count === 1) return landing;
    check.reason = check.hover_count ? "hover_multiple" : "hover_miss";
    if (check.hover_count === 0) Object.assign(check, await inspectMiss(target, landing, context));
    assertInputAllowed(context);
  }
  throw new HoverFailure(checks);
}
