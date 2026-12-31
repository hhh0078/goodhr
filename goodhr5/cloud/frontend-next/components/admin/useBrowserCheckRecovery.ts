/** 文件作用说明：浏览器首次检查未启动或停滞时，有限次恢复本地程序的检查，失败后允许手动重试。 */
"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { getToken } from "@/lib/admin-api";
import type { browserStartupPhase } from "@/lib/admin-runtime";

const maxRetries = 2;

/** useBrowserCheckRecovery 复用后台连接流程，等待中的检查尽快恢复，已在运行的检查先留出正常响应时间。 */
export function useBrowserCheckRecovery(
  phase: ReturnType<typeof browserStartupPhase>,
  refreshAgent: (fresh: boolean, retryToken: string) => Promise<boolean>,
) {
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const reason = useRef("");
  const generation = useRef(0);
  const waitingSince = useRef(0);
  const active = Boolean(phase);
  const account = useRef("");

  useEffect(() => {
    account.current = active ? getToken() : "";
    waitingSince.current = Date.now();
    reason.current = "";
    setAttempt(0);
    setPending(false);
    setError("");
    return () => { generation.current++; };
  }, [active]);

  /** recover 只在原账号与当前检查仍有效时处理结果，手动点击从新一轮开始。 */
  const recover = useCallback(async (manual: boolean) => {
    if (!active || pending) return;
    if (!account.current || account.current !== getToken()) {
      setError("登录状态已变化，请刷新页面后再试。");
      return;
    }
    const current = generation.current;
    setError("");
    setPending(true);
    reason.current = "";
    try {
      await refreshAgent(true, account.current);
    } catch (cause) {
      if (current !== generation.current) return;
      const message = cause instanceof Error ? cause.message : "";
      reason.current = !message || /failed to fetch|networkerror|load failed/i.test(message)
        ? "没收到本地程序的回应，请确认 GoodHR 已打开，再点「重新检查」。"
        : message;
    } finally {
      if (current === generation.current) {
        waitingSince.current = Date.now();
        setPending(false);
        setAttempt((count) => manual ? 0 : count + 1);
      }
    }
  }, [active, pending, refreshAgent]);

  useEffect(() => {
    if (!phase || pending || error) return;
    // 每秒轮询的同一阶段不能不断重置计时。最后一次恢复后再等一次状态回包，避免误报失败。
    const elapsed = Math.max(0, Date.now() - waitingSince.current);
    const timer = window.setTimeout(() => {
      if (attempt < maxRetries) {
        void recover(false);
        return;
      }
      setError(reason.current || (phase === "checking"
        ? "浏览器组件检查超时，请重启 GoodHR 本地程序后点「重新检查」。"
        : "本地程序还没开始检查浏览器组件，请重启 GoodHR 后点「重新检查」。"));
    }, Math.max(0, (phase === "checking" ? 15000 : 1500) - elapsed));
    return () => window.clearTimeout(timer);
  }, [phase, pending, attempt, error, recover]);

  return { error, retry: () => void recover(true), retrying: pending || attempt > 0 };
}
