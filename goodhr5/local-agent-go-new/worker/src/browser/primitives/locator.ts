// 文件作用说明：提供只供封装能力调用的最小选择器解析、Locator 查询和元素状态读取能力。

import type { ViewportStartOptions } from "../../contracts/actions.js";
import { findViewportStart } from "./locator-viewport.js";

import type {
  Locator,
  Page,
} from "playwright-core";
import type {
  ElementBox,
  ElementView,
  SelectorAttempt,
  SelectorCandidate,
  SelectorGroup,
  SelectorSpec,
} from "../../contracts/selector.js";
import { WorkerError } from "../../errors/worker-error.js";
import { safeURL } from "../session/navigation.js";
import type {
  FrameScope,
  LocatorScope,
  ResolvedElement,
} from "./locator-types.js";
import { ViewportPrimitive } from "./viewport.js";
import { assertRequestActive } from "./request-lifecycle.js";

export type { ResolvedElement } from "./locator-types.js";

const DEFAULT_SELECTOR_TIMEOUT_MS = 6_000;
const SELECTOR_RETRY_DELAY_MS = 300;

/** LocatorPrimitive 提供最小元素定位能力，不允许直接注册 HTTP 路由。 */
export class LocatorPrimitive {
  private readonly viewport = new ViewportPrimitive();

  /** resolve 按 iframe、父级和目标顺序解析元素；只读模式复用状态检查，不采集交互所需几何。 */
  async resolve(
    page: Page,
    spec: SelectorSpec,
    context: {
      trace_id: string;
      action: string;
      step: string;
      require_unique: boolean;
      view_mode?: "geometry" | "state";
    },
  ): Promise<ResolvedElement> {
    return this.resolveWithPolling(
      page,
      spec,
      context,
      (attempts, variant, framePath) =>
        this.resolveOnce(
          page,
          variant,
          attempts,
          context.require_unique,
          { ...context, frame_path: framePath },
        ),
    );
  }

  /** resolveAll 查找目标层级的全部匹配元素。 */
  async resolveAll(
    page: Page,
    spec: SelectorSpec,
    maxItems: number,
    context: {
      trace_id: string;
      action: string;
      step: string;
    },
    startIndex = 0,
    fromEnd = false,
    pinUniqueId = false,
    viewportStart?: ViewportStartOptions,
  ): Promise<ResolvedElement[]> {
    return this.resolveWithPolling(
      page,
      spec,
      context,
      (attempts, variant, framePath) =>
        this.resolveAllOnce(
          page,
          variant,
          maxItems,
          attempts,
          { ...context, frame_path: framePath },
          startIndex,
          fromEnd,
          pinUniqueId,
          viewportStart,
        ),
    );
  }

  /** resolveAllOnce 执行一次列表作用域解析、候选选择器匹配和状态过滤。 */
  private async resolveAllOnce(
    page: Page,
    spec: SelectorSpec,
    maxItems: number,
    attempts: SelectorAttempt[],
    context: {
      trace_id: string;
      action: string;
      step: string;
      frame_path?: number;
    },
    startIndex: number,
    fromEnd: boolean,
    pinUniqueId: boolean,
    viewportStart?: ViewportStartOptions,
  ): Promise<ResolvedElement[]> {
    const scope = await this.resolveScope(page, spec, attempts, context);
    for (const candidate of spec.target.selectors) {
      assertRequestActive();
      let locator = this.candidateLocator(scope, candidate, spec.target);
      if (spec.target.index === undefined && Object.keys(spec.target.attributes ?? {}).length > 0) {
        // 无显式序号时先按属性收紧候选集，再计数和分页；否则小窗口会漏掉原列表靠后的目标。
        // 显式序号仍针对原始列表选中后核验属性，保持与单元素定位一致的旧语义。
        locator = locator.and(scope.locator(attributeFilter(spec.target.attributes!)));
      }
      let queryError: string | undefined;
      const count = await locator.count().catch(error => { queryError = queryErrorType(error); return 0; });
      assertRequestActive();
      const attempt: SelectorAttempt = {
        ...(context.frame_path !== undefined ? { frame_path: context.frame_path } : {}),
        level: "target",
        selector_type: candidate.type,
        selector_value: candidate.value,
        matches: count,
        selected_index: spec.target.index ?? -1,
        ...(queryError ? { query_error_type: queryError } : {}),
        state_checked: spec.state ?? "visible", state_matches: 0, attribute_matches: 0,
      };
      attempts.push(attempt);
      if (count === 0) {
        continue;
      }
      if (viewportStart) {
        const found = await findViewportStart(page, locator, count, viewportStart, this.viewport, context.trace_id);
        if (!found) return [];
        if (!(await this.matchesState(locator.nth(found.index), spec, found.view))) throw this.notFound(page, spec, attempts, context);
        return [{ page, locator: locator.nth(found.index), matched_selector: candidate, attempts,
          view: found.view, list_index: found.index, list_total: count, resolved_spec: spec }];
      }
      const start = spec.target.index ?? (fromEnd ? Math.max(0, count - Math.max(1, maxItems)) : Math.max(0, startIndex));
      const end =
        spec.target.index !== undefined
          ? Math.min(count, start + 1)
          : Math.min(count, start + Math.max(1, maxItems));
      if (spec.target.index === undefined && start >= count) return [];
      const results: ResolvedElement[] = [];
      for (let index = start; index < end; index += 1) {
        assertRequestActive();
        const item = locator.nth(index);
        if (!(await this.matchesAttributes(item, spec.target))) {
          continue;
        }
        attempt.attribute_matches!++;
        const view = await this.readView(item, spec);
        if (view.visibility_error_type) attempt.visibility_error_type = view.visibility_error_type;
        if (!(await this.matchesState(item, spec, view))) {
          continue;
        }
        attempt.state_matches!++;
        results.push({
          page,
          locator: item,
          ...(pinUniqueId ? { list_read_locator: await this.pinListItem(page, scope, item, (spec.frames?.length ?? 0) === 0) } : {}),
          matched_selector: candidate,
          attempts: [...attempts],
          view,
          list_index: index,
          list_total: count,
          resolved_spec: spec,
        });
      }
      if (results.length > 0) {
        return results;
      }
    }
    throw this.notFound(page, spec, attempts, context);
  }

  /** pinListItem 在本次只读请求内用作用域唯一的公开id固定列表项，避免每读一个字段都重新遍历整张可见名单。 */
  private async pinListItem(page: Page, scope: LocatorScope, item: Locator, mainDocument: boolean): Promise<Locator> {
    assertRequestActive();
    const id = await item.getAttribute("id", { timeout: 1500 });
    assertRequestActive();
    if (!id) return item;
    // 主文档id唯一时直接用Page定位，不在后续字段读取中重复计算复合祖先的可见性；iframe不得跨到主文档找同名id。
    if (mainDocument) {
      const direct = page.locator(attributeFilter({ id }));
      if (await direct.count() === 1) { assertRequestActive(); return direct.nth(0); }
      assertRequestActive();
    }
    const pinned = scope.locator(attributeFilter({ id }));
    const count = await pinned.count();
    assertRequestActive();
    // 无id或id重复时保留原定位语义；不把短生命周期Locator换成易过期的ElementHandle。
    return count === 1 ? pinned.nth(0) : item;
  }

  /** resolveRelative 在已找到的父元素范围内继续解析子元素。 */
  async resolveRelative(
    page: Page,
    root: Locator,
    spec: SelectorSpec,
    context: {
      trace_id: string;
      action: string;
      step: string;
      require_unique: boolean;
    },
  ): Promise<ResolvedElement> {
    return this.resolveWithPolling(
      page,
      spec,
      context,
      (attempts, variant, framePath) =>
        this.resolveRelativeOnce(
          page,
          root,
          variant,
          attempts,
          { ...context, frame_path: framePath },
        ),
    );
  }

  /** resolveRelativeOnce 在已找到的父元素范围内执行一次子元素解析。 */
  private async resolveRelativeOnce(
    page: Page,
    root: Locator,
    spec: SelectorSpec,
    attempts: SelectorAttempt[],
    context: {
      trace_id: string;
      action: string;
      step: string;
      require_unique: boolean;
      frame_path?: number;
    },
  ): Promise<ResolvedElement> {
    let scope: LocatorScope = root;
    for (const [index, parent] of (spec.parents ?? []).entries()) {
      const selectedParent = await this.selectFromGroup(
        scope,
        parent,
        `relative_parent[${index}]`,
        attempts,
        true,
        context,
      );
      scope = selectedParent.locator;
    }
    const selected = await this.selectFromGroup(
      scope,
      spec.target,
      "relative_target",
      attempts,
      context.require_unique,
      context,
    );
    const view = await this.readView(selected.locator, spec);
    if (!(await this.matchesState(selected.locator, spec, view))) {
      throw new WorkerError({
        code:
          spec.state === "enabled"
            ? "ELEMENT_NOT_ENABLED"
            : "ELEMENT_NOT_VISIBLE",
        message: `${spec.description} 找到了，但当前状态还不能使用`,
        action: context.action,
        step: context.step,
        trace_id: context.trace_id,
        retryable: true,
        details: { description: spec.description, visibility_error_type: view.visibility_error_type ?? null },
      });
    }
    return {
      page,
      locator: selected.locator,
      matched_selector: selected.candidate,
      attempts,
      view,
      resolved_spec: spec,
    };
  }

  /** resolveWithPolling 让全部选择器入口复用同一套超时、间隔和错误整理规则。 */
  private async resolveWithPolling<T>(
    page: Page,
    spec: SelectorSpec,
    context: { trace_id: string; action: string; step: string },
    resolveOnce: (attempts: SelectorAttempt[], variant: SelectorSpec, framePath: number) => Promise<T>,
  ): Promise<T> {
    const timeoutMS = spec.timeout_ms ?? DEFAULT_SELECTOR_TIMEOUT_MS;
    const deadline = Date.now() + timeoutMS;
    let lastAttempts: SelectorAttempt[] = [];
    let lastError: unknown;
    let pollAttempts = 0;
    const variants = selectorVariants(spec).flatMap(variant =>
      [variant, ...(variant.frame_fallbacks ?? []).map(frames => ({ ...variant, frames }))],
    );
    while (true) {
      assertRequestActive();
      pollAttempts += 1;
      const attempts: SelectorAttempt[] = [];
      // 每次轮询完整检查主路径与备用路径，所有路径共用一个等待期限。
      for (const [framePath, variant] of variants.entries()) {
        try {
          assertRequestActive();
          const result = await resolveOnce(attempts, variant, framePath);
          assertRequestActive();
          return result;
        } catch (error) {
          assertRequestActive();
          lastError = error;
          lastAttempts = attempts;
          if (error instanceof WorkerError && error.code === "ELEMENT_AMBIGUOUS") {
            throw error;
          }
        }
      }
      const remainingMS = deadline - Date.now();
      if (remainingMS <= 0) break;
      await delay(Math.min(SELECTOR_RETRY_DELAY_MS, remainingMS));
    }
    if (
      lastError instanceof WorkerError &&
      lastError.code !== "ELEMENT_NOT_FOUND"
    ) {
      throw new WorkerError({
        code: lastError.code,
        message: lastError.message,
        action: context.action,
        step: context.step,
        trace_id: context.trace_id,
        retryable: lastError.retryable,
        details: {
          ...lastError.details,
          description: spec.description,
          attempts: safeAttempts(lastAttempts),
          poll_attempts: pollAttempts,
          timeout_ms: timeoutMS,
          page_url: safeURL(page.url()),
        },
        cause: lastError,
      });
    }
    throw this.notFound(
      page,
      spec,
      lastAttempts,
      context,
      lastError,
      pollAttempts,
    );
  }

  /** view 读取元素位置和可见状态。 */
  async view(page: Page, locator: Locator): Promise<ElementView> {
    assertRequestActive();
    const visible = await locator.isVisible().catch(() => false);
    assertRequestActive();
    if (!visible) {
      return {
        box: { x: 0, y: 0, width: 0, height: 0 },
        viewport: { width: 0, height: 0 },
        visible: false,
        enabled: false,
        in_viewport: false,
        fully_in_viewport: false,
      };
    }
    const [box, viewport, enabled] = await Promise.all([
      locator.boundingBox().catch(() => null),
      this.viewport.size(page).catch(() => ({ width: 0, height: 0 })),
      locator.isEnabled().catch(() => false),
    ]);
    assertRequestActive();
    const normalizedBox: ElementBox = box
      ? {
          x: box.x,
          y: box.y,
          width: box.width,
          height: box.height,
        }
      : { x: 0, y: 0, width: 0, height: 0 };
    const right = normalizedBox.x + normalizedBox.width;
    const bottom = normalizedBox.y + normalizedBox.height;
    const inViewport =
      visible &&
      right > 0 &&
      bottom > 0 &&
      normalizedBox.x < viewport.width &&
      normalizedBox.y < viewport.height;
    const fullyInViewport =
      visible &&
      normalizedBox.x >= 0 &&
      normalizedBox.y >= 0 &&
      right <= viewport.width &&
      bottom <= viewport.height;
    return {
      box: normalizedBox,
      viewport,
      visible,
      enabled,
      in_viewport: inViewport,
      fully_in_viewport: fullyInViewport,
    };
  }

  /** box 只读取元素最新边界，供点击前的轻量稳定检查使用。 */
  async box(locator: Locator, onReadError?: (error: unknown) => void): Promise<ElementBox | null> {
    assertRequestActive();
    const box = await locator.boundingBox().catch((error: unknown) => {
      onReadError?.(error);
      return null;
    });
    assertRequestActive();
    if (!box) {
      return null;
    }
    return {
      x: box.x,
      y: box.y,
      width: box.width,
      height: box.height,
    };
  }

  /** readView 为列表和相对字段只读取必要状态，不重复计算坐标和视口。 */
  private async readView(
    locator: Locator,
    spec: SelectorSpec,
  ): Promise<ElementView & { visibility_error_type?: string }> {
    assertRequestActive();
    const state = spec.state ?? "visible";
    let visibilityErrorType: string | undefined;
    const visible =
      state === "attached"
        ? true
        : await locator.isVisible().catch(error => {
            visibilityErrorType = error instanceof Error && error.name === "TimeoutError" ? "TimeoutError" : "Error";
            return false;
          });
    assertRequestActive();
    const enabled =
      state === "enabled"
        ? await locator.isEnabled().catch(() => false)
        : visible;
    assertRequestActive();
    return {
      box: { x: 0, y: 0, width: 0, height: 0 },
      viewport: { width: 0, height: 0 },
      visible,
      enabled,
      in_viewport: false,
      fully_in_viewport: false,
      ...(visibilityErrorType ? { visibility_error_type: visibilityErrorType } : {}),
    };
  }

  /** resolveOnce 执行一次完整定位。 */
  private async resolveOnce(
    page: Page,
    spec: SelectorSpec,
    attempts: SelectorAttempt[],
    requireUnique: boolean,
    context: { trace_id: string; action: string; step: string; frame_path?: number; view_mode?: "geometry" | "state" },
  ): Promise<ResolvedElement> {
    const scope = await this.resolveScope(page, spec, attempts, context);
    const selected = await this.selectFromGroup(
      scope,
      spec.target,
      "target",
      attempts,
      requireUnique,
      context,
    );
    const view = context.view_mode === "state"
      ? await this.readView(selected.locator, spec)
      : await this.view(page, selected.locator);
    if (!(await this.matchesState(selected.locator, spec, view))) {
      throw new WorkerError({
        code:
          spec.state === "enabled"
            ? "ELEMENT_NOT_ENABLED"
            : "ELEMENT_NOT_VISIBLE",
        message:
          spec.state === "enabled"
            ? `${spec.description} 找到了，但现在还不能操作`
            : `${spec.description} 找到了，但现在看不见`,
        action: context.action,
        step: context.step,
        trace_id: context.trace_id,
        retryable: true,
        details: {
          description: spec.description,
          state: spec.state ?? "visible",
        },
      });
    }
    return {
      page,
      locator: selected.locator,
      matched_selector: selected.candidate,
      attempts: [...attempts],
      view,
      resolved_spec: spec,
    };
  }

  /** resolveScope 依次进入 iframe 和父级层级。 */
  private async resolveScope(
    page: Page,
    spec: SelectorSpec,
    attempts: SelectorAttempt[],
    context: { trace_id: string; action: string; step: string; frame_path?: number },
  ): Promise<LocatorScope> {
    let scope: LocatorScope = page;
    for (const [index, frame] of (spec.frames ?? []).entries()) {
      const selected = await this.selectFromGroup(
        scope,
        frame,
        `frame[${index}]`,
        attempts,
        true,
        context,
      );
      scope = selected.locator.contentFrame() as FrameScope;
    }
    for (const [index, parent] of (spec.parents ?? []).entries()) {
      const selected = await this.selectFromGroup(
        scope,
        parent,
        `parent[${index}]`,
        attempts,
        true,
        context,
      );
      scope = selected.locator;
    }
    return scope;
  }

  /** selectFromGroup 从一个层级的候选选择器中选中元素。 */
  private async selectFromGroup(
    scope: LocatorScope,
    group: SelectorGroup,
    level: string,
    attempts: SelectorAttempt[],
    requireUnique: boolean,
    context: { trace_id: string; action: string; step: string; frame_path?: number },
  ): Promise<{ locator: Locator; candidate: SelectorCandidate }> {
    for (const candidate of group.selectors) {
      assertRequestActive();
      let locator = this.candidateLocator(scope, candidate, group);
      if (group.index === undefined && Object.keys(group.attributes ?? {}).length > 0) {
        // 无序号时属性用于收紧候选集；显式序号继续针对原列表定位，再按原有规则核验属性。
        locator = locator.and(scope.locator(attributeFilter(group.attributes!)));
      }
      let queryError: string | undefined;
      const count = await locator.count().catch(error => { queryError = queryErrorType(error); return 0; });
      assertRequestActive();
      const selectedIndex = group.index ?? 0;
      attempts.push({
        ...(context.frame_path !== undefined ? { frame_path: context.frame_path } : {}),
        level,
        selector_type: candidate.type,
        selector_value: candidate.value,
        matches: count,
        selected_index: selectedIndex,
        ...(queryError ? { query_error_type: queryError } : {}),
      });
      if (count === 0 || selectedIndex >= count) {
        continue;
      }
      if (requireUnique && group.index === undefined && count > 1) {
        throw new WorkerError({
          code: "ELEMENT_AMBIGUOUS",
          message: "找到了多个相似元素，需要告诉我具体选第几个",
          action: context.action,
          step: context.step,
          trace_id: context.trace_id,
          retryable: false,
          details: {
            level,
            selector_type: candidate.type,
            selector_value: candidate.value,
            matches: count,
          },
        });
      }
      const selected = locator.nth(selectedIndex);
      const attributesMatch = await this.matchesAttributes(selected, group);
      attempts.at(-1)!.attribute_matches = attributesMatch ? 1 : 0;
      if (!attributesMatch) {
        continue;
      }
      return { locator: selected, candidate };
    }
    throw new WorkerError({
      code: "ELEMENT_NOT_FOUND",
      message: "页面里暂时没找到这个位置，我把尝试过程记下来了",
      action: context.action,
      step: context.step,
      trace_id: context.trace_id,
      retryable: true,
      details: { level },
    });
  }

  /** candidateLocator 根据选择器类型创建 Playwright Locator。 */
  private candidateLocator(
    scope: LocatorScope,
    candidate: SelectorCandidate,
    group: SelectorGroup,
  ): Locator {
    let locator: Locator;
    switch (candidate.type) {
      case "role":
        locator = scope.getByRole(
          candidate.value as Parameters<Page["getByRole"]>[0],
          group.text
            ? { name: group.text, exact: group.exact_text ?? false }
            : undefined,
        );
        break;
      case "text":
        locator = scope.getByText(candidate.value, {
          exact: group.exact_text ?? false,
        });
        break;
      case "test_id":
        locator = scope.getByTestId(candidate.value);
        break;
      case "css":
      default:
        locator = scope.locator(candidate.value);
        if (group.text) {
          locator = locator.filter({
            hasText: group.exact_text
              ? exactTextPattern(group.text)
              : group.text,
          });
        }
        break;
    }
    for (const text of group.texts ?? []) {
      locator = locator.filter({ hasText: group.text_layout_whitespace ? layoutTextPattern(text) : text });
    }
    return locator;
  }

  /** matchesAttributes 检查元素属性约束。 */
  private async matchesAttributes(
    locator: Locator,
    group: SelectorGroup,
  ): Promise<boolean> {
    for (const [name, expected] of Object.entries(group.attributes ?? {})) {
      assertRequestActive();
      const actual = await locator.getAttribute(name).catch(() => null);
      assertRequestActive();
      if (actual !== expected) {
        return false;
      }
    }
    return true;
  }

  /** matchesState 检查目标状态要求。 */
  private async matchesState(
    locator: Locator,
    spec: SelectorSpec,
    view: ElementView,
  ): Promise<boolean> {
    assertRequestActive();
    switch (spec.state ?? "visible") {
      case "attached": {
        const count = await locator.count().catch(() => 0);
        assertRequestActive();
        return count > 0;
      }
      case "enabled":
        return view.visible && view.enabled;
      case "visible":
      default:
        return view.visible;
    }
  }

  /** notFound 创建带完整尝试记录的元素未找到错误。 */
  private notFound(
    page: Page,
    spec: SelectorSpec,
    attempts: SelectorAttempt[],
    context: { trace_id: string; action: string; step: string },
    cause?: unknown,
    pollAttempts?: number,
  ): WorkerError {
    return new WorkerError({
      code: "ELEMENT_NOT_FOUND",
      message: `${spec.description} 暂时没找到，我已经把尝试过程记下来了`,
      action: context.action,
      step: context.step,
      trace_id: context.trace_id,
      retryable: true,
      details: {
        description: spec.description,
        page_url: safeURL(page.url()),
        state: spec.state ?? "visible",
        timeout_ms: spec.timeout_ms ?? DEFAULT_SELECTOR_TIMEOUT_MS,
        poll_attempts: pollAttempts ?? 1,
        attempts: safeAttempts(attempts),
      },
      cause,
    });
  }
}

/** selectorVariants 按顺序展开完整备用定位方案，旧对象仍只有原来的一条方案。 */
function selectorVariants(spec: SelectorSpec): SelectorSpec[] {
  return [spec, ...(spec.alternatives ?? []).flatMap(selectorVariants)];
}

/** exactTextPattern 创建允许首尾空白、但不允许额外正文的精确文本表达式。 */
function exactTextPattern(value: string): RegExp {
  const escaped = value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(`^\\s*${escaped}\\s*$`, "u");
}

/** layoutTextPattern 只允许完整文字之间的排版空白出现或消失，转义正文并保持片段顺序；不作为页面脚本执行。 */
function layoutTextPattern(value: string): RegExp {
  const escaped = value.trim().split(/\s+/u).map(part => part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("\\s*");
  return new RegExp(escaped, "iu");
}

/** attributeFilter 把属性等值条件编码为标准 CSS，转义名称、引号、反斜线和控制字符，防止正文扩展选择范围。 */
function attributeFilter(attributes: Record<string, string>): string {
  return Object.entries(attributes).map(([name, value]) => {
    const safeName = Array.from(name, char => `\\${char.codePointAt(0)!.toString(16)} `).join("");
    const safeValue = value.replace(/[\0-\x1f\x7f"\\]/g, char => `\\${char.codePointAt(0)!.toString(16)} `);
    return `[${safeName}="${safeValue}"]`;
  }).join("");
}

/** safeAttempts 把内部选择器尝试记录转换成可安全返回的 JSON 字段。 */
function safeAttempts(attempts: SelectorAttempt[]) {
  return attempts.map((item) => ({ ...item }));
}

/** queryErrorType 保留查询异常类别，避免把浏览器读取失败伪装成零匹配，不保存页面内容。 */
function queryErrorType(error: unknown): string {
  if (!(error instanceof Error)) return "UnknownError";
  if (/page, context or browser has been closed/i.test(error.message)) return "PageClosed";
  if (/Cannot find object with id/i.test(error.message)) return "StaleObjectReference";
  if (/connector.*disposed|has been disposed/i.test(error.message)) return "DisposedConnection";
  return ["TimeoutError", "Error", "TypeError"].includes(error.name) ? error.name : "UnknownError";
}

/** delay 使用 Node 定时器等待，避免发送浏览器内等待指令。 */
function delay(milliseconds: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, milliseconds));
}
