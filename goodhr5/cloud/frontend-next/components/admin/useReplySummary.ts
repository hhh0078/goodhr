/** 本文件统一读取待补充数量，供菜单、岗位管理和自动回复共用一个轻量轮询。 */
"use client";
import { useCallback, useState, useRef, useEffect } from "react";
import { loadReplyInboxSummary, type ReplyInboxSummary } from "@/lib/auto-reply-inbox";

/** useReplySummary 根据当前登录身份串行轮询，切换账号时丢弃旧响应。 */
export function useReplySummary(owner: string) {
  const [summary, setSummary] = useState<ReplyInboxSummary | null>(null);
  const [summaryError, setSummaryError] = useState("");
  const [summaryLoading, setSummaryLoading] = useState(false);
  const summaryRead = useRef<AbortController | null>(null);
  const summaryGeneration = useRef(0);

  /** readSummary 独立读取云端待办计数，未连接本机时也可使用，慢请求不叠加。 */
  const readSummary = useCallback(async () => {
    if (!owner || summaryRead.current) return;
    const controller = new AbortController();
    summaryRead.current = controller;
    const generation = summaryGeneration.current;
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    setSummaryLoading(true);
    try {
      const data = await loadReplyInboxSummary(controller.signal);
      if (generation === summaryGeneration.current) {
        setSummary(data);
        setSummaryError("");
      }
    } catch (cause) {
      if (generation === summaryGeneration.current)
        setSummaryError(
          controller.signal.aborted
            ? "待确认数量读取超时，打开面板后可以重试。"
            : cause instanceof Error
              ? cause.message
              : "待确认数量暂时没读到。",
        );
    } finally {
      window.clearTimeout(timeout);
      if (summaryRead.current === controller) {
        summaryRead.current = null;
        setSummaryLoading(false);
      }
    }
  }, [owner]);

  /** refreshInbox 在打开面板或完成答复后重读服务器数量，不自行猜测扣减。 */
  const refreshInbox = useCallback(() => {
    void readSummary();
  }, [readSummary]);

  useEffect(() => {
    summaryGeneration.current += 1;
    summaryRead.current?.abort();
    summaryRead.current = null;
    setSummary(null);
    setSummaryError("");
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    /** pollSummary 只轮询轻量汇总，隐藏页面时不读取候选人详情。 */
    async function pollSummary() {
      if (document.visibilityState === "visible") await readSummary();
      if (!disposed) timer = setTimeout(() => void pollSummary(), 10000);
    }
    void pollSummary();
    return () => {
      disposed = true;
      clearTimeout(timer);
      summaryGeneration.current += 1;
      summaryRead.current?.abort();
      summaryRead.current = null;
    };
  }, [readSummary]);

  return { summary, summaryError, summaryLoading, refreshInbox };
}
