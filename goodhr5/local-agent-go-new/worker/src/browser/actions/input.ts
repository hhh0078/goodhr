// 文件作用说明：实现封装输入，统一平铺执行查找、滚动、移动、聚焦、清空、原子输入和结果验证。

import type { ElementInputRequest } from "../../contracts/actions.js";
import type { ActionContext, JsonObject } from "../../contracts/common.js";
import { normalizeWorkerError } from "../../errors/worker-error.js";
import { markRequestProgress } from "../../logging/request-progress.js";
import { WorkerLogger } from "../../logging/logger.js";
import { KeyboardPrimitive } from "../primitives/keyboard.js";
import { MousePrimitive } from "../primitives/mouse.js";
import { ReadPrimitive } from "../primitives/read.js";
import { FindAction } from "./find.js";
import { MoveAction } from "./move.js";
import { ScrollAction } from "./scroll.js";
import { LocatorPrimitive } from "../primitives/locator.js";
import { HoverFailure } from "./hover-diagnostic.js";
import { moveToStablePosition } from "./stable-position.js";

const DEFAULT_CHARACTER_DELAY_MIN_MS = 50;
const DEFAULT_CHARACTER_DELAY_MAX_MS = 100;
const WORD_DELAY_MIN_MS = 50;
const WORD_DELAY_MAX_MS = 120;
const FOCUS_HOLD_MIN_MS = 40;
const FOCUS_HOLD_MAX_MS = 90;

/** InputResult 表示封装输入结果。 */
export interface InputResult extends JsonObject {
  typed: boolean;
  length: number;
  verified: boolean;
  element_ref: string;
}

/** InputAction 实现所有平台共用的完整输入能力。 */
export class InputAction {
  private readonly read = new ReadPrimitive();
  private readonly locator = new LocatorPrimitive();

  /** 创建封装输入能力。 */
  constructor(
    private readonly find: FindAction,
    private readonly scroll: ScrollAction,
    private readonly move: MoveAction,
    private readonly mouse: MousePrimitive,
    private readonly keyboard: KeyboardPrimitive,
    private readonly logger: WorkerLogger,
  ) {}

  /** execute 平铺执行查找、滚动、移动、聚焦、清空、输入和验证。 */
  async execute(
    request: ElementInputRequest,
    actionContext: ActionContext,
  ): Promise<InputResult> {
    this.logger.info(actionContext, "input", "start", {
      target_description: request.selector.description,
      text_length: request.text.length,
    });
    let phase = "input_find";
    let started = Date.now();
    const durations: JsonObject = {};
    /** advance 只记录步骤和耗时，绝不写入草稿正文。 */
    const advance = (next: string): void => {
      const now = Date.now();
      durations[phase] = now - started;
      started = now;
      phase = next;
      markRequestProgress(actionContext, phase);
      actionContext.signal?.throwIfAborted();
    };
    markRequestProgress(actionContext, phase);
    try {
      const found = await this.find.one(
        request.selector,
        actionContext,
        true,
      );
      advance("input_visible");
      const visibleArea = await this.scroll.ensureVisible(
        found,
        {
          distance: 160,
          max_attempts: 24,
          require_full: true,
        },
        actionContext,
      );
      advance("input_move");
      await moveToStablePosition(found, this.locator, actionContext,
        () => this.move.toElement(found.resolved, actionContext, { visibleArea }));
      advance("input_focus");
      try {
        await this.mouse.down(found.resolved.page, "left");
        await delay(randomInteger(FOCUS_HOLD_MIN_MS, FOCUS_HOLD_MAX_MS));
      } finally {
        await this.mouse.up(found.resolved.page, "left");
      }
      if (!(await this.read.focused(found.resolved.locator))) {
        throw new Error("输入框没有获得焦点，已停止全选和输入，请先关闭遮挡弹框");
      }
      advance("input_write");
      if (request.clear ?? true) {
        const selectAll =
          process.platform === "darwin" ? "Meta+A" : "Control+A";
        await this.keyboard.press(found.resolved.page, selectAll);
        await this.keyboard.press(found.resolved.page, "Backspace");
      }
      if (request.insert_text) {
        // 原生提交整段草稿，不会模拟回车。只有单独的发送动作可以发出消息。
        if (!(await this.read.focused(found.resolved.locator))) throw new Error("输入框焦点已变化，暂不输入草稿");
        actionContext.signal?.throwIfAborted();
        await this.keyboard.insertText(found.resolved.page, request.text);
      } else {
        await this.typeHumanized(
          found.resolved.page,
          request.text,
          request.min_delay_ms ?? DEFAULT_CHARACTER_DELAY_MIN_MS,
          request.max_delay_ms ?? DEFAULT_CHARACTER_DELAY_MAX_MS,
        );
      }
      advance("input_verify");
      let verified = true;
      if (request.insert_text || (request.verify ?? true)) {
        const actual = await this.read.editableValue(found.resolved.locator);
        verified = actual === request.text;
        if (!verified) {
          throw new Error("输入后的内容没有通过验证");
        }
      }
      const result: InputResult = {
        typed: true,
        length: request.text.length,
        verified,
        element_ref: found.result.element_ref,
      };
      this.logger.info(actionContext, "input", "success", {
        target_description: request.selector.description,
        text_length: request.text.length,
        verified,
      });
      return result;
    } catch (error) {
      const normalized = normalizeWorkerError(error, {
        code: "INPUT_FAILED",
        message: error instanceof HoverFailure ? error.message : `${request.selector.description} 没输入成功，我已经记下卡住的位置`,
        action: actionContext.action,
        step: "input",
        trace_id: actionContext.trace_id,
        retryable: true,
        details: {
          target_description: request.selector.description,
          text_length: request.text.length,
        },
      });
      if (error instanceof HoverFailure) normalized.details.hover_checks = error.checks;
      this.logger.failure(actionContext, normalized);
      throw normalized;
    } finally {
      if (request.insert_text) {
        durations[phase] = Date.now() - started;
        this.logger.info(actionContext, "input_timing", "finished", {
          diagnostic: true, output: { last_phase: phase, duration_ms_by_step: durations },
        });
      }
    }
  }

  /** typeHumanized 按词语分段输入，并在词语之间增加真人式停顿。 */
  private async typeHumanized(
    page: Parameters<KeyboardPrimitive["press"]>[0],
    text: string,
    minimumDelay: number,
    maximumDelay: number,
  ): Promise<void> {
    const min = Math.max(0, Math.min(minimumDelay, maximumDelay));
    const max = Math.max(min, maximumDelay);
    const segments = humanTextSegments(text);
    for (const [segmentIndex, segment] of segments.entries()) {
      for (const character of segment) {
        if (/^[\x20-\x7E]$/.test(character)) {
          await this.keyboard.typeCharacter(page, character);
        } else {
          await this.keyboard.insertText(page, character);
        }
        await delay(randomInteger(min, max));
      }
      if (segmentIndex + 1 < segments.length) {
        await delay(randomInteger(WORD_DELAY_MIN_MS, WORD_DELAY_MAX_MS));
      }
    }
  }
}

/** humanTextSegments 使用 Node 原生分词器整理适合逐段输入的文本。 */
export function humanTextSegments(text: string): string[] {
  if (text === "") {
    return [];
  }
  const segmenter = new Intl.Segmenter("zh-CN", { granularity: "word" });
  const segments = [...segmenter.segment(text)]
    .map((item) => item.segment)
    .filter((item) => item !== "");
  return segments.length > 0 ? segments : [...text];
}

/** delay 使用 Node 定时器模拟字符间等待。 */
function delay(milliseconds: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, milliseconds));
}

/** randomInteger 返回包含边界的随机整数。 */
function randomInteger(minimum: number, maximum: number): number {
  return Math.round(minimum + Math.random() * (maximum - minimum));
}
