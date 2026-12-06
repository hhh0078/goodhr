// 文件作用说明：等待原生窗口在进入任务页面前确认选档，失败时返回明确的屏幕提示。

import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { setTimeout } from "node:timers/promises";
import type { LaunchOptions } from "playwright-core";
import type { ActionContext } from "../../contracts/common.js";
import { WorkerError } from "../../errors/worker-error.js";
import { assertInputAllowed } from "../primitives/input-lifecycle.js";

/** 为一次可见窗口启动创建私有报告目录，无窗口模式无需选档。 */
export async function createFixedWindowReport(headless: boolean | undefined): Promise<string> {
  if (headless || (process.platform !== "darwin" && process.platform !== "win32")) return "";
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "goodhr-window-"));
  return path.join(directory, "result.json");
}

/** 只给正式的可见浏览器传入报告路径，语言包初始化仍使用原启动选项。 */
export function withFixedWindowReport(options: LaunchOptions, report: string): LaunchOptions {
  if (!report) return options;
  return {
    ...options,
    env: {...options.env, GOODHR_FIXED_WINDOW_REPORT: report},
    firefoxUserPrefs: {...options.firefoxUserPrefs, "full-screen-api.enabled": false},
  };
}

type WindowTier = "large" | "compact";

/** 读取可信浏览器界面写入的结果，确保招聘页面只在窗口锁定后打开。 */
export async function waitForFixedWindow(report: string, context: ActionContext): Promise<{ width: number; height: number; tier?: WindowTier } | undefined> {
  if (!report) return undefined;
  const deadline = Date.now() + 4000;
  let result: { status?: string; width?: number; height?: number; tier?: WindowTier; available?: {width: number; height: number} } | undefined;
  while (Date.now() < deadline) {
    assertInputAllowed(context);
    try {
      result = JSON.parse(await fs.readFile(report, "utf8")) as typeof result;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") break;
      await setTimeout(50);
      continue;
    }
    break;
  }
  assertInputAllowed(context);
  if (result?.status === "locked" && typeof result.width === "number" && typeof result.height === "number") {
    const tier = result.tier;
    return {width: result.width, height: result.height, ...(tier === "large" || tier === "compact" ? {tier} : {})};
  }
  const tooSmall = result?.status === "too_small";
  throw new WorkerError({
    code: tooSmall ? "VIEWPORT_TOO_SMALL" : "BROWSER_WINDOW_NOT_READY",
    message: tooSmall
      ? "这块屏幕的可用区域放不下浏览器窗口，调低显示缩放或换块屏幕后再试"
      : "浏览器窗口没锁定好，请关闭后重开，或重新检查运行组件",
    action: context.action,
    step: "fixed_window",
    trace_id: context.trace_id,
    details: { status: result?.status ?? "missing", ...(result?.available ? {available: result.available} : {}) },
  });
}

/** 收尾本次私有报告及原子写入临时文件。 */
export async function removeFixedWindowReport(report: string): Promise<void> {
  if (report) await fs.rm(path.dirname(report), {recursive: true, force: true});
}
