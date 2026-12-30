/** 本文件统一处理手动触发的自动回复 AI 请求，忽略已取消、切岗或账号切换前的响应。 */
"use client";

import { APIRequestError, getToken } from "@/lib/admin-api";
import { useAdmin } from "./AdminApp";

/** useReplyAIRequest 复用云端的错误码和安全文案，只弹一次后台提示，轮询不会触发。 */
export function useReplyAIRequest() {
  const { notify } = useAdmin();
  return async function request<T>(signal: AbortSignal, action: () => Promise<T>): Promise<T | undefined> {
    const token = getToken();
    try {
      const result = await action();
      if (!signal.aborted && token === getToken()) return result;
    } catch (error) {
      if (signal.aborted || token !== getToken()) return;
      const balance = error instanceof APIRequestError && error.code === "AI_BALANCE_INSUFFICIENT";
      notify(error instanceof Error ? error.message : "请求没完成，请稍后再试。", balance ? "warning" : "error");
    }
  };
}
