/** 本文件负责新版后台统一访问云端和本地程序接口。 */
"use client";

import { apiRequest, TOKEN_KEY } from "./api";
import { runtimeMilestones } from "./admin-runtime";

const DEFAULT_CLOUD_API_BASE =
  process.env.NODE_ENV === "production"
    ? "https://goodhr.58it.cn"
    : "http://127.0.0.1:8084";

export const CLOUD_API_BASE = (
  process.env.NEXT_PUBLIC_CLOUD_API_BASE || DEFAULT_CLOUD_API_BASE
).replace(/\/$/, "");
export const LOCAL_AGENT_PORTS = [43129];
const CONFIGURED_LOCAL_AGENT_PORT_RAW = (process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT || "").trim();
const CONFIGURED_LOCAL_AGENT_PORT = normalizeLocalAgentPort(CONFIGURED_LOCAL_AGENT_PORT_RAW);
const HAS_CONFIGURED_LOCAL_AGENT_PORT = Boolean(CONFIGURED_LOCAL_AGENT_PORT_RAW);
const CONFIGURED_LOCAL_AGENT_BASE = CONFIGURED_LOCAL_AGENT_PORT ? `http://127.0.0.1:${CONFIGURED_LOCAL_AGENT_PORT}` : "";
const LOCAL_AGENT_DETECT_CACHE_MS = 2000;
const LOCAL_AGENT_DETECT_CACHE_KEY = "goodhr5_local_agent_detect_cache";
const LOCAL_AGENT_PORT_QUERY_KEY = "local_port";
const LOCAL_AGENT_PORT_CACHE_KEY = "goodhr5_local_agent_port";

/** APIRequestError 保存统一接口返回的稳定错误码和 HTTP 状态。 */
export class APIRequestError extends Error {
  constructor(
    message: string,
    public readonly code: string,
    public readonly status: number,
  ) {
    super(message);
    this.name = "APIRequestError";
  }
}

type RequestOptions = Omit<RequestInit, "body"> & {
  body?: unknown;
  auth?: boolean;
  timeoutMS?: number;
};

type LocalAgentDetectState = {
  detecting: Promise<string> | null;
  cache: { baseURL: string; checkedAt: number };
};

declare global {
  interface Window {
    __goodhrLocalAgentDetectState?: LocalAgentDetectState;
  }
}

const localAgentDetectFallbackState: LocalAgentDetectState = {
  detecting: null,
  cache: { baseURL: "", checkedAt: 0 },
};

/** getToken 返回浏览器缓存的登录凭证。 */
export function getToken() {
  return typeof window === "undefined"
    ? ""
    : localStorage.getItem(TOKEN_KEY) || "";
}

/** cloudRequest 统一请求云端接口并处理鉴权与错误。 */
export async function cloudRequest(path: string, options: RequestOptions & { responseType?: "xlsx" } = {}) {
  const { body, auth = true, headers, responseType, ...rest } = options;
  const token = auth ? getToken() : "";
  let response: Response;
  try {
    response = await fetch(`${CLOUD_API_BASE}${path}`, {
      ...rest,
      cache: "no-store",
      headers: {
        "Content-Type": "application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...(headers || {}),
      },
      body:
        body == null
          ? undefined
          : typeof body === "string"
            ? body
            : JSON.stringify(body),
    });
  } catch {
    throw new Error("无法连接云端服务，请检查网络后重试");
  }
  // 只有 Excel 成功响应走文件下载，错误响应仍由统一的登录和错误提示逻辑处理。
  if (responseType === "xlsx" && response.ok &&
      response.headers.get("content-type")?.split(";")[0] === "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet") {
    const file = await response.blob();
    if (!token || getToken() !== token) throw new Error("登录账号已变化，请重新导出。");
    if (!file.size) throw new Error("表格内容为空，请重新导出。");
    return { file, headers: response.headers };
  }
  const result = await parseResponse(response, "云端请求失败", token);
  if (responseType === "xlsx") throw new Error("没收到 Excel 文件，请稍后重试。");
  return result;
}

/** logoutCloudSession 撤销本次点击时的网页登录；失效凭证视为已退出，暂时故障交由页面保留账号并重试。 */
export async function logoutCloudSession(token: string) {
  if (!token) return;
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), 10000);
  try {
    await cloudRequest("/api/auth/logout", {
      method: "POST", auth: false, headers: { Authorization: `Bearer ${token}` }, signal: controller.signal,
    });
  } catch (error) {
    if (!(error instanceof APIRequestError && error.status === 401)) throw error;
  } finally {
    window.clearTimeout(timer);
  }
}

/** fetchCandidateReplyAttachment 使用网页登录凭据读取已核实的候选人附件，不把令牌或服务器目录放进地址栏。 */
export async function fetchCandidateReplyAttachment(candidateID: string, threadID: string, attachmentID: string, preview: boolean, signal: AbortSignal) {
  const token = getToken();
  if (!token) throw new Error("登录后才能读取这份附件。");
  const params = new URLSearchParams({ thread_id: threadID });
  if (preview) params.set("inline","1");
  const path = `/api/candidates/${encodeURIComponent(candidateID)}/auto-reply/attachments/${encodeURIComponent(attachmentID)}?${params}`;
  let response: Response;
  try {
    response = await fetch(CLOUD_API_BASE + path, {
      headers: { Authorization: `Bearer ${token}` }, cache: "no-store", redirect: "error", signal,
    });
  } catch {
    throw new Error("附件服务暂时连不上，可以重试。");
  }
  if (!response.ok) await parseResponse(response, "附件暂时没读出来，可以重试。", token);
  const blob = await response.blob();
  if (getToken() !== token) throw new Error("登录账号已变化，请重新打开简历。");
  return blob;
}

// 只在本页内合并重复的进度轮询；刷新、多标签页及手动重试由服务端按账号去重。
let runtimeReport = { token: "", seen: new Map<string, number>() };

/** runtimeObserverToken 在请求前固定身份，存储不可用时仍允许读取本地组件进度。 */
function runtimeObserverToken(path: string) {
  if (path !== "/api/v1/runtime/status" && path !== "/api/v1/runtime/install") return "";
  try { return getToken(); } catch { return ""; }
}

/** reportRuntimeProgress 异步记录自动安装和手动重试。统计异常时不改变会话，不打断本地安装。 */
async function reportRuntimeProgress(token: string, status: unknown) {
  if (!token || token !== getToken()) return;
  const events = runtimeMilestones(status);
  if (!events.download_at && !events.failure_at) return;
  if (token !== runtimeReport.token) runtimeReport = { token, seen: new Map() };
  const { seen } = runtimeReport;
  const sent: string[] = [];
  // 同一次下载可能上报几百个不同的时间，只发送第一次。旧安装时间不应拦截后来的真实下载。
  const progress = (status as { install_progress?: { stage?: string; updated_at?: string } })?.install_progress;
  const downloaded = ["installed", "skipped", "idle", "queued"].includes(progress?.stage || "") || !progress;
  const keys = {
    download_at: downloaded ? `installed:${events.download_at}` : "downloading",
    failure_at: `failed:${progress?.updated_at || "legacy"}`,
  };
  for (const field of ["download_at", "failure_at"] as const) {
    if (!events[field]) continue;
    const key = keys[field];
    if ((seen.get(key) ?? 0) > Date.now()) {
      delete events[field];
      continue;
    }
    seen.set(key, Infinity);
    sent.push(key);
  }
  if (!sent.length) return;
  try {
    await apiRequest("/api/statistics/runtime-install", {
      method: "POST", keepalive: true,
      headers: { Authorization: `Bearer ${token}` },
      body: JSON.stringify(events),
    });
  } catch {
    // 暂时失败只限制同一事件，不耽误后续失败或重试成功的上报。
    for (const key of sent) seen.set(key, Date.now() + 10000);
  }
}

/** localRequest 统一请求本地程序接口。 */
export async function localRequest(
  baseURL: string,
  path: string,
  options: RequestOptions = {},
) {
  const reportToken = runtimeObserverToken(path);
  const { body, headers, timeoutMS = 45000, ...rest } = options;
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), timeoutMS);
  try {
    const response = await fetch(`${baseURL.replace(/\/$/, "")}${path}`, {
      ...rest,
      signal: controller.signal,
      cache: "no-store",
      headers: { "Content-Type": "application/json", ...(headers || {}) },
      body:
        body == null
          ? undefined
          : typeof body === "string"
            ? body
            : JSON.stringify(body),
    });
    const data = await parseResponse(response, "本地程序请求失败", false);
    const result = data?.data ?? data;
    if (reportToken) void reportRuntimeProgress(reportToken, result).catch(() => {});
    return result;
  } catch (error) {
    if (error instanceof Error && error.name === "AbortError")
      throw new Error("本地程序请求超时，请稍后重试");
    throw error instanceof Error ? error : new Error("无法连接本地程序");
  } finally {
    window.clearTimeout(timeout);
  }
}

/** openLocalPage 通过本地程序打开当前浏览器页面。 */
export async function openLocalPage(baseURL: string, payload: unknown) {
  await ensureLocalAgentReady(baseURL);
  return localRequest(baseURL, "/api/v1/page/open", {
    method: "POST",
    body: payload,
  });
}

/** currentLocalPageURL 读取本地浏览器当前页面地址。 */
export async function currentLocalPageURL(baseURL: string) {
  const data = await localRequest(baseURL, "/api/v1/page/url");
  return String(data?.url || "");
}

/** detectLocalAgent 探测本地程序端口，明确重试时跳过历史缓存，仍合并进行中的请求。 */
export async function detectLocalAgent(preferredBaseURL = "", fresh = false) {
  const state = localAgentDetectState();
  syncLocalAgentDetectCacheFromStorage(state);
  if (!fresh && isLocalAgentDetectCacheValid(state, preferredBaseURL))
    return state.cache.baseURL;
  if (state.detecting) {
    const pendingBase = await state.detecting;
    if (!HAS_CONFIGURED_LOCAL_AGENT_PORT || !pendingBase || pendingBase === CONFIGURED_LOCAL_AGENT_BASE) return pendingBase;
  }
  state.detecting = detectLocalAgentOnce(state, preferredBaseURL).finally(
    () => {
      state.detecting = null;
    },
  );
  return state.detecting;
}

/** requirePaymentLocalAgent 在前端支付前检查本地程序，并实时确认连接仍然可用。 */
export async function requirePaymentLocalAgent(preferredBaseURL = "") {
  try {
    const baseURL = await detectLocalAgent(preferredBaseURL);
    if (!baseURL) throw new Error("本地程序未连接");
    await localRequest(baseURL, "/health", { timeoutMS: 1500 });
  } catch {
    throw new Error("请先下载本地程序、连接成功后才能支付。");
  }
}

/** captureLocalAgentPortFromURL 读取本地程序写入页面链接的端口，并持久化供登录页和后台共用。 */
export function captureLocalAgentPortFromURL(search?: string) {
  if (typeof window === "undefined") return 0;
  const port = normalizeLocalAgentPort(
    new URLSearchParams(search ?? window.location.search).get(
      LOCAL_AGENT_PORT_QUERY_KEY,
    ),
  );
  if (!port || (HAS_CONFIGURED_LOCAL_AGENT_PORT && port !== CONFIGURED_LOCAL_AGENT_PORT)) return 0;
  localStorage.setItem(LOCAL_AGENT_PORT_CACHE_KEY, String(port));
  clearLocalAgentDetectCache();
  return port;
}

/** syncCloudSessionToLocalAgent 同步云端凭证；timeoutMS限制等待，sessionToken可固定本次身份。 */
export async function syncCloudSessionToLocalAgent(baseURL: string, timeoutMS = 45000, sessionToken?: string) {
  const token = sessionToken ?? getToken();
  if (!token) throw new Error("登录状态已经失效，请重新登录");
  return localRequest(baseURL, "/api/v1/cloud/session", {
    method: "POST",
    body: { token },
    timeoutMS,
  });
}

/** checkRuntimeAccount 防止切换账号后继续向本地程序发送上一个账号的凭证。 */
function checkRuntimeAccount(token: string) {
  if (!token || getToken() !== token) throw new Error("登录账号已变化，请重新操作");
}

/** readRuntimeAfterSession 在云端会话同步后，仅为仍在等待账号的旧版程序启动首次浏览器检查。 */
export async function readRuntimeAfterSession(baseURL: string, token: string, timeoutMS = 45000) {
  checkRuntimeAccount(token);
  const status = await localRequest(baseURL, "/api/v1/runtime/status", { timeoutMS });
  checkRuntimeAccount(token);
  const progress = status?.install_progress;
  const version = /^v?6\.3\.4\.(\d+)$/i.exec(String(status?.agent_version || status?.version || "").trim());
  // 6.3.4.18 已由 cloud/session 启动校验。旧版必须单独确认一次，普通进度轮询不走这里。
  if (!version || Number(version[1]) >= 18 || status.camoufox_installed !== false ||
      progress?.component !== "camoufox" || progress.stage !== "queued" ||
      progress.running !== false || progress.percent !== 0) return status;
  await localRequest(baseURL, "/api/v1/session/bind", { method: "POST", body: { token }, timeoutMS });
  checkRuntimeAccount(token);
  const refreshed = await localRequest(baseURL, "/api/v1/runtime/status", { timeoutMS });
  checkRuntimeAccount(token);
  return refreshed;
}

/** startRuntimeInstall 处理本地程序重启后丢失会话的情况，账号确认会自行启动检查，无需重复提交安装。 */
export async function startRuntimeInstall(baseURL: string, body: unknown, token: string) {
  checkRuntimeAccount(token);
  try {
    await localRequest(baseURL, "/api/v1/runtime/install", { method: "POST", body });
  } catch (error) {
    if (!(error instanceof APIRequestError) || error.code !== "SESSION_BIND_REQUIRED") throw error;
    checkRuntimeAccount(token);
    await syncCloudSessionToLocalAgent(baseURL, 45000, token);
    const status = await readRuntimeAfterSession(baseURL, token);
    const progress = status?.install_progress;
    if (!progress?.running && !["installed", "skipped", "failed"].includes(progress?.stage)) {
      throw new Error("浏览器检查还没启动，请更新 GoodHR 本地程序后重试");
    }
  }
  checkRuntimeAccount(token);
}

/** ensureLocalAgentReady 在用户执行浏览器动作前重新验证当前账号，并串行等待本次进程的浏览器检查，避免同端口重启后沿用旧连接状态。 */
export async function ensureLocalAgentReady(baseURL: string) {
  const token = getToken();
  await syncCloudSessionToLocalAgent(baseURL, 45000, token);
  const deadline = Date.now() + 30 * 60 * 1000;
  let status = await readRuntimeAfterSession(baseURL, token);
  while (Date.now() < deadline) {
    checkRuntimeAccount(token);
    const progress = status?.install_progress;
    if (!progress?.running) {
      if (progress?.stage === "failed") throw new Error(String(progress.message || "浏览器检查没完成，请再试一次"));
      // installed 已由 Agent 按启动门闩过滤；ready 依赖在线 Worker，不能用它阻止尚未启动的浏览器。
      if (status?.ocr_installed === false) throw new Error("本地文字识别（OCR）还没装好，请先完成组件安装");
      if (status?.camoufox_installed === true) return;
      throw new Error("浏览器组件还没准备好，请先完成组件安装，再试一次");
    }
    await new Promise<void>((resolve) => setTimeout(resolve, 1000));
    checkRuntimeAccount(token);
    status = await localRequest(baseURL, "/api/v1/runtime/status");
  }
  throw new Error("浏览器准备等太久了，请查看本地程序状态后重试");
}

/** detectLocalAgentOnce 执行一次真实端口探测。 */
async function detectLocalAgentOnce(
  state: LocalAgentDetectState,
  preferredBaseURL = "",
) {
  const preferredPort = normalizeLocalAgentPort(
    preferredBaseURL.match(/:(\d+)$/)?.[1],
  );
  // 测试构建配置端口后只访问该端口；无效非空配置也禁止回退，避免误连正式Agent。
  const ports = HAS_CONFIGURED_LOCAL_AGENT_PORT ? (CONFIGURED_LOCAL_AGENT_PORT ? [CONFIGURED_LOCAL_AGENT_PORT] : []) : Array.from(
    new Set(
      [preferredPort, cachedLocalAgentPort(), ...LOCAL_AGENT_PORTS].filter(
        (port): port is number => Boolean(port),
      ),
    ),
  );
  for (const port of ports) {
    const baseURL = `http://127.0.0.1:${port}`;
    const controller = new AbortController();
    // 刚启动或正在解压组件时本地程序可能响应较慢，避免误报未安装。
    const timeout = window.setTimeout(() => controller.abort(), 1500);
    try {
      const response = await fetch(`${baseURL}/health`, {
        cache: "no-store",
        signal: controller.signal,
      });
      if (response.ok) {
        state.cache = { baseURL, checkedAt: Date.now() };
        saveLocalAgentDetectCache(state.cache);
        return baseURL;
      }
    } catch {
      // 当前端口不可用时继续检查下一个端口。
    } finally {
      window.clearTimeout(timeout);
    }
  }
  state.cache = { baseURL: "", checkedAt: Date.now() };
  saveLocalAgentDetectCache(state.cache);
  return "";
}

/** isLocalAgentDetectCacheValid 判断上次本地程序探测结果是否还能复用。 */
function isLocalAgentDetectCacheValid(
  state: LocalAgentDetectState,
  preferredBaseURL: string,
) {
  if (!state.cache.checkedAt) return false;
  if (HAS_CONFIGURED_LOCAL_AGENT_PORT && state.cache.baseURL && state.cache.baseURL !== CONFIGURED_LOCAL_AGENT_BASE) return false;
  const cachedPort = normalizeLocalAgentPort(
    state.cache.baseURL.match(/:(\d+)$/)?.[1],
  );
  if (state.cache.baseURL && !cachedPort) return false;
  if (Date.now() - state.cache.checkedAt > LOCAL_AGENT_DETECT_CACHE_MS)
    return false;
  if (
    !HAS_CONFIGURED_LOCAL_AGENT_PORT && preferredBaseURL &&
    state.cache.baseURL &&
    preferredBaseURL !== state.cache.baseURL
  )
    return false;
  return true;
}

/** cachedLocalAgentPort 返回页面最近缓存的合法本地程序端口。 */
function cachedLocalAgentPort() {
  if (HAS_CONFIGURED_LOCAL_AGENT_PORT) return CONFIGURED_LOCAL_AGENT_PORT;
  if (typeof window === "undefined") return 0;
  const port = normalizeLocalAgentPort(
    localStorage.getItem(LOCAL_AGENT_PORT_CACHE_KEY),
  );
  if (!port) localStorage.removeItem(LOCAL_AGENT_PORT_CACHE_KEY);
  return port;
}

/** normalizeLocalAgentPort 把外部端口值限制为有效的 TCP 端口整数。 */
function normalizeLocalAgentPort(value: unknown) {
  const raw = String(value ?? "").trim();
  if (!/^\d+$/.test(raw)) return 0;
  const port = Number(raw);
  return Number.isInteger(port) && port >= 1 && port <= 65535 ? port : 0;
}

/** localAgentDetectState 返回浏览器全局共享的本地程序探测状态。 */
function localAgentDetectState() {
  if (typeof window === "undefined") return localAgentDetectFallbackState;
  window.__goodhrLocalAgentDetectState ||= {
    detecting: null,
    cache: { baseURL: "", checkedAt: 0 },
  };
  return window.__goodhrLocalAgentDetectState;
}

/** clearLocalAgentDetectCache 清空本地程序探测缓存。 */
export function clearLocalAgentDetectCache() {
  const state = localAgentDetectState();
  state.cache = { baseURL: "", checkedAt: 0 };
  state.detecting = null;
  if (typeof window === "undefined") return;
  try {
    localStorage.removeItem(LOCAL_AGENT_DETECT_CACHE_KEY);
  } catch {
    // 浏览器缓存不可写时忽略，页面状态已经清空。
  }
}

/** syncLocalAgentDetectCacheFromStorage 从浏览器缓存同步最近一次本地程序探测结果。 */
function syncLocalAgentDetectCacheFromStorage(state: LocalAgentDetectState) {
  if (typeof window === "undefined" || state.cache.checkedAt) return;
  try {
    const raw = localStorage.getItem(LOCAL_AGENT_DETECT_CACHE_KEY);
    const cache = raw ? JSON.parse(raw) : null;
    if (
      cache &&
      typeof cache.baseURL === "string" &&
      typeof cache.checkedAt === "number"
    ) {
      state.cache = cache;
    }
  } catch {
    // 浏览器缓存不可读时忽略，继续走实时探测。
  }
}

/** saveLocalAgentDetectCache 保存最近一次本地程序探测结果，减少页面切换后的重复 health 请求。 */
function saveLocalAgentDetectCache(cache: {
  baseURL: string;
  checkedAt: number;
}) {
  if (typeof window === "undefined") return;
  try {
    localStorage.setItem(LOCAL_AGENT_DETECT_CACHE_KEY, JSON.stringify(cache));
  } catch {
    // 浏览器缓存不可写时忽略，不影响本次探测结果。
  }
}

/** parseResponse 解析统一 JSON 响应并输出中文错误。 */
async function parseResponse(
  response: Response,
  fallback: string,
  requestToken: string | false,
) {
  const text = await response.text();
  let data: any = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    throw new Error("接口返回的数据格式不正确");
  }
  const code = Number(
    data.code || (response.ok && data.ok !== false ? 200 : response.status),
  );
  if (
    !response.ok ||
    data.ok === false ||
    (data.code != null && code !== 200)
  ) {
		// 旧账号请求晚到的 401 不得清除用户刚刚登录的新账号凭证。
		if (response.status === 401 && requestToken && getToken() === requestToken) {
			localStorage.removeItem(TOKEN_KEY);
			if (typeof window !== "undefined" && !window.location.pathname.startsWith("/login")) {
				const next = encodeURIComponent(window.location.pathname + window.location.search);
				window.location.replace(`/login?next=${next}`);
			}
		}
    throw new APIRequestError(
      responseErrorMessage(data, fallback),
      responseErrorCode(data),
      response.status,
    );
  }
  return data;
}

/** responseErrorCode 从统一错误对象中读取稳定错误码。 */
function responseErrorCode(data: unknown) {
  if (!isRecord(data)) return "";
  if (typeof data.code === "string") return data.code.trim();
  if (isRecord(data.error) && typeof data.error.code === "string")
    return data.error.code.trim();
  return "";
}

/** responseErrorMessage 从字符串或错误对象中读取用户可见信息，避免出现 object Object。 */
function responseErrorMessage(data: unknown, fallback: string) {
  if (!isRecord(data)) return fallback;
  for (const key of ["message", "msg", "error", "detail"]) {
    const value = data[key];
    if (typeof value === "string" && value.trim()) return value.trim();
    if (isRecord(value) && typeof value.message === "string" && value.message.trim()) {
      return value.message.trim();
    }
  }
  return fallback;
}

/** isRecord 判断未知接口值是否为可安全读取字段的普通对象。 */
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** formatDate 将接口日期转换为当前电脑的本地时间。 */
export function formatDate(value: unknown) {
  if (!value) return "--";
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? "--" : date.toLocaleDateString("zh-CN");
}
