// 文件作用说明：串行执行页面操作，取消过期请求，并在操作卡住时隔离队列，禁止旧动作与新动作重叠。
import type { ActionContext, JsonObject } from "../../contracts/common.js";
import { WorkerError } from "../../errors/worker-error.js";
import { WorkerLogger } from "../../logging/logger.js";
import { finishRequestProgress, markRequestProgress } from "../../logging/request-progress.js";
import { exitDiagnostics } from "../../logging/exit-diagnostics.js";
import { actionContextStorage } from "../../logging/operation.js";
import { waitForNativeInputs } from "../primitives/input-lifecycle.js";

/** ActionQueue 保证鼠标、键盘及页面切换一次只执行一个动作。 */
export class ActionQueue {
  private tail: Promise<void> = Promise.resolve();
  private fault: WorkerError | undefined;
  private scrollDrainFault: WorkerError | undefined;
  private faultSignal = new AbortController();
  private active: ActionContext | undefined;
  private pending = 0;
  private readonly logger = new WorkerLogger();

  /** 创建队列；故障回调只记录隔离信息，不能关闭浏览器或直接放行新动作。 */
  constructor(private readonly onFault: (context: ActionContext) => void = () => {}) {}

  /** status 区分 Worker 存活、输入隔离及旧操作是否已结束。 */
  status(): JsonObject {
    // 只标识已经开始、因本请求截止而隔离的输入。断连、点击和原生鼠标故障都不允许自动恢复。
    const draft = this.fault?.action === "element.input" && this.fault.step === "queue" &&
      this.fault.details.reason === "deadline_exceeded" ? this.fault.details.request_id : undefined;
    return { ...(typeof draft === "string" ? { timed_out_draft: draft } : {}), blocked: Boolean(this.fault), recoverable: Boolean(this.fault) && !this.active && this.pending === 0, pending: this.pending,
      active_action: this.active?.action ?? "", active_request_id: this.active?.request_id ?? "",
      active_ms: this.active ? Date.now() - this.active.started_at : 0 };
  }

  /** runAfterRecovery 仅在明确重新启动且旧动作已结束时恢复队列，不自动重放历史请求。 */
  runAfterRecovery<T>(operation: () => Promise<T>, context: ActionContext): Promise<T> {
    if (context.signal?.aborted || Date.now() >= (context.deadline_at ?? Infinity)) {
      return Promise.reject(this.cancelError(context, false));
    }
    if (this.fault) {
      if (this.active || this.pending > 0) return Promise.reject(new WorkerError({
        code: "WORKER_UNRESPONSIVE", message: "上一次浏览器操作尚未结束",
        action: context.action, step: "queue_recovery_wait", trace_id: context.trace_id, retryable: false,
        details: { browser_retained: true, output: { queue: this.status() } },
      }));
      this.fault = undefined;
      this.scrollDrainFault = undefined;
      this.faultSignal = new AbortController();
      this.logger.info(context, "queue_recovery", "success", { browser_retained: true, input_replayed: false });
    }
    return this.run(operation, context);
  }

  /** runRead 让查找和读取共用操作队列；取消后排空旧读取再自动解除只读隔离，不重放输入。 */
  runRead<T>(operation: () => Promise<T>, context: ActionContext): Promise<T> {
    if (this.fault && this.fault === this.scrollDrainFault) return this.readAfterScrollDrain(operation, context);
    return this.run(operation, context, true);
  }

  /** runScroll 只允许预算耗尽的真实滚轮在完全排空后恢复，点击、输入和真实协议故障仍保持隔离。 */
  runScroll<T>(operation: () => Promise<T>, context: ActionContext): Promise<T> {
    return this.run(operation, context, false, true);
  }

  /** readAfterScrollDrain 让紧随取消到达的身份读取短暂等待旧滚动结束，不重放旧请求或提前发送输入。 */
  private async readAfterScrollDrain<T>(operation: () => Promise<T>, context: ActionContext): Promise<T> {
    const fault = this.fault!;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let onAbort: (() => void) | undefined;
    try {
      await Promise.race([this.tail, new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(fault), Math.max(1, Math.min(2000, (context.deadline_at ?? Infinity) - Date.now())));
        onAbort = () => reject(this.cancelError(context, false));
        context.signal?.addEventListener("abort", onAbort, { once: true });
        if (context.signal?.aborted) onAbort();
      })]);
    } finally {
      clearTimeout(timer);
      if (onAbort) context.signal?.removeEventListener("abort", onAbort);
    }
    return this.run(operation, context, true);
  }

  /** run 排队执行；超时后保留浏览器并隔离输入，等待底层旧操作结束后才允许明确恢复。 */
  run<T>(operation: () => Promise<T>, context: ActionContext = {
    trace_id: "", action: "interaction", started_at: Date.now(),
  }, readOnly = false, recoverCancelledScroll = false): Promise<T> {
    if (this.fault) return Promise.reject(this.fault);
    const requestSignal = context.signal;
    const executionCancel = new AbortController();
    const executionContext: ActionContext = { ...context,
      signal: requestSignal ? AbortSignal.any([requestSignal, executionCancel.signal]) : executionCancel.signal };
    const faultSignal = this.faultSignal.signal;
    this.pending++;
    markRequestProgress(context, "queued");
    this.logger.info(context, "queue", "queued", this.status());
    let readFault: WorkerError | undefined;
    let started = false;
    let finished = false;
    let rejectResult!: (error: Error) => void;
    const result = new Promise<T>((resolve, reject) => {
      rejectResult = reject;
      const queued = this.tail.then(async () => {
        if (finished) return;
        if (this.fault) throw this.fault;
        if (requestSignal?.aborted || Date.now() >= (context.deadline_at ?? Infinity)) throw this.cancelError(context, false);
        started = true;
        this.active = context;
        markRequestProgress(context, "executing");
        this.logger.info(context, "queue", "start", this.status());
        try {
          const value = await actionContextStorage.run(executionContext, operation);
          if (!finished) resolve(value);
        } catch (error) {
          // 同步计算或原生回执可能先于定时器发现整份截止；统一走原cancel路径，不能误报为未开始的普通取消。
          if (error instanceof WorkerError && error.code === "ACTION_CANCELLED" && error.details.reason === "deadline_exceeded" &&
              !requestSignal?.aborted && Date.now() >= (context.deadline_at ?? Infinity)) {
            cancel();
            return;
          }
          // 只有本队列主动取消的同一错误可安全恢复；原生限时、断连和其他真实错误不能借预算取消放行。
          if (recoverCancelledScroll && this.scrollDrainFault && !causedBy(error, this.scrollDrainFault)) this.scrollDrainFault = undefined;
          if (error instanceof WorkerError && error.code === "WORKER_UNRESPONSIVE") {
            this.isolate(context, error, executionCancel);
            if (readOnly) readFault = this.fault;
          }
          reject(error);
        } finally {
          // 鼠标独立限时可能先返回，但原生 Promise 仍在执行，不能在这里提前放行下一次启动。
          await waitForNativeInputs(executionContext);
        }
      });
      this.tail = queued.then(() => undefined, (error: unknown) => {
        reject(error);
      }).finally(() => {
        if (this.active === context) this.active = undefined;
        // 只读请求排空后可以接收新请求；输入故障仍必须由明确启动恢复。
        if (readFault && this.fault === readFault) {
          this.fault = undefined;
          this.faultSignal = new AbortController();
          this.logger.info(context, "read_queue_drained", "success", { input_replayed: false });
        }
        if (recoverCancelledScroll && this.scrollDrainFault && this.fault === this.scrollDrainFault && !requestSignal?.aborted) {
          this.fault = undefined;
          this.scrollDrainFault = undefined;
          this.faultSignal = new AbortController();
          this.logger.info(context, "scroll_queue_drained", "success", { input_replayed: false });
        }
      });
    });
    /** cancel 取消未执行请求；已开始的动作无法安全撤销，因此隔离整个队列。 */
    const cancel = (): void => {
      if (finished) return;
      finishRequestProgress(context.request_id);
      const error = this.cancelError(context, started);
      if (started) {
        if (recoverCancelledScroll && !this.fault && !requestSignal?.aborted) this.scrollDrainFault = error;
        this.isolate(context, error, executionCancel);
        if (readOnly) readFault = this.fault;
      }
      rejectResult(error);
    };
    /** rejectFault 让等待中的请求立即收到队列故障，不再各等一次超时。 */
    const rejectFault = (): void => { if (this.fault) rejectResult(this.fault); };
    faultSignal.addEventListener("abort", rejectFault, { once: true });
    const timer = setTimeout(cancel, Math.max(1, (context.deadline_at ?? Date.now() + 40_000) - Date.now()));
    requestSignal?.addEventListener("abort", cancel, { once: true });
    if (requestSignal?.aborted) cancel();
    return result.finally(() => {
      finished = true;
      clearTimeout(timer);
      faultSignal.removeEventListener("abort", rejectFault);
      requestSignal?.removeEventListener("abort", cancel);
      this.pending--;
      this.logger.info(context, "queue", this.fault ? "blocked" : "finished", this.status());
    });
  }

  /** isolate 取消当前请求的后续输入并拒绝排队请求，保留浏览器供人工检查。 */
  private isolate(context: ActionContext, error: WorkerError, executionCancel: AbortController): void {
    if (this.fault) { executionCancel.abort(error); return; }
    this.fault = error;
    this.logger.failure(context, error);
    this.faultSignal.abort();
    executionCancel.abort(error);
    this.onFault(context);
  }

  /** cancelError 区分尚未执行的过期请求与需要保留窗口、隔离输入的进行中请求。 */
  private cancelError(context: ActionContext, started: boolean): WorkerError {
    return new WorkerError({
      code: started ? "WORKER_UNRESPONSIVE" : "ACTION_CANCELLED",
      message: started ? (context.signal?.aborted ? "浏览器操作连接已中断" : "浏览器操作超时") : "这次操作已取消，还没有执行页面动作",
      action: context.action, step: "queue", trace_id: context.trace_id, retryable: false,
      details: { request_id: context.request_id ?? "", elapsed_ms: Date.now() - context.started_at,
        timeout_ms: context.deadline_at ? context.deadline_at - context.started_at : 40_000,
        reason: context.signal?.aborted ? "client_disconnected" : "deadline_exceeded", recovery_required: started, browser_retained: true,
        output: { queue: this.status(), diagnostics: exitDiagnostics(context.trace_id) } },
    });
  }
}

/** causedBy 只按错误对象及标准cause链确认主动取消，不用错误文案猜测浏览器是否安全。 */
function causedBy(error: unknown, expected: Error): boolean {
  for (let depth = 0; depth < 5 && error instanceof Error; depth++) {
    if (error === expected) return true;
    error = error.cause;
  }
  return false;
}
