/** 本文件负责在 Next.js 服务端读取官网公开数据。 */

import { normalizeFirefoxTemporaryRelease, type FirefoxTemporaryRelease } from "./firefox-temporary-release";
import { SITE_URL } from "./seo";
import { normalizeGuideVideos, type GuideVideo } from "./guide-videos";
import { validGreetingLimit } from "./greeting-quota";
import { publicTimePlans } from "./ai-time-plan-pricing";

export type { FirefoxTemporaryRelease } from "./firefox-temporary-release";
export type { GuideVideo } from "./guide-videos";

export type PublicStatsData = {
  processedResumeCount: number | null;
  todayRegisteredCount: number | null;
};

export type PublicPlanData = {
	id: string;
	name: string;
	memberType: string;
  durationDays: number;
  originalPrice: number;
  discountAmount: number;
  allowAutoReply: boolean;
	description: string;
	features: string[];
};

export type LocalAgentUpdate = {
	version: string;
	urlWin: string;
	urlMac: string;
	sha256: string;
	note: string;
};

/** BrowserExtensionRelease 表示后台维护的插件兼容版本及各浏览器实际开放的安装包版本。 */
export type BrowserExtensionRelease = {
  version: string; note: string; url_chrome: string; url_firefox: string;
  version_chrome?: string; version_firefox?: string;
  sha256_chrome: string; sha256_firefox: string; firefox_signed: boolean;
};

/** getBrowserExtensionRelease 在服务端读取插件下载配置，按浏览器展示实际可下载的版本。 */
export async function getBrowserExtensionRelease(): Promise<BrowserExtensionRelease | null> {
  if (process.env.GOODHR_STATIC_EXPORT === "1") return null;
  try {
    const response = await fetch(`${cloudBaseURL()}/api/system/browser-extension`, {cache: "no-store"});
    if (!response.ok) return null;
    const data = await response.json();
    return data?.release?.version ? data.release as BrowserExtensionRelease : null;
  } catch { return null; }
}

/** getFirefoxTemporaryRelease 读取与本地程序相同的临时发布清单，失败时不冒充最新版本。 */
export async function getFirefoxTemporaryRelease(): Promise<FirefoxTemporaryRelease | null> {
  if (process.env.GOODHR_STATIC_EXPORT === "1") return null;
  try {
    const response = await fetch(new URL("/zip/goodhr-resume-firefox-latest.json", SITE_URL), {
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(3000),
    });
    if (!response.ok || Number(response.headers.get("content-length")) > 16384) return null;
    const body = await response.text();
    if (body.length > 16384) return null;
    return normalizeFirefoxTemporaryRelease(JSON.parse(body), SITE_URL);
  } catch {
    return null;
  }
}

/** getPublicStats 在服务端读取官网统计，失败时返回空数据且不影响页面。 */
export async function getPublicStats(): Promise<PublicStatsData> {
  const baseURL = cloudBaseURL();
  try {
    const response = await fetch(`${baseURL}/api/public/stats/today`, { next: { revalidate: 300 } });
    if (!response.ok) return emptyStats();
    const data = await response.json();
    return {
      processedResumeCount: safeNumber(data.processed_resume_count),
      todayRegisteredCount: safeNumber(data.today_registered_count),
    };
  } catch {
    return emptyStats();
  }
}

/** readPricingData 按次读取官网定价所需的公开配置，单个接口超时不影响另一项展示。 */
async function readPricingData(path: "/api/payment/time-plans" | "/api/system/app-config") {
  if (process.env.GOODHR_STATIC_EXPORT === "1") return null;
  try {
    const response = await fetch(`${cloudBaseURL()}${path}`, { cache: "no-store", signal: AbortSignal.timeout(3000) });
    return response.ok ? await response.json() : null;
  } catch {
    return null;
  }
}

/** getPublicPricing 复用支付和注册的配置，只给官网返回在售套餐与有效的注册赠送金额。 */
export async function getPublicPricing() {
  const [timePlans, app] = await Promise.all([
    readPricingData("/api/payment/time-plans"),
    readPricingData("/api/system/app-config"),
  ]);
  const cents = app?.config?.builtin_ai?.signup_bonus_cents;
  return {
    plans: publicTimePlans(timePlans?.plans),
    greetingLimit: validGreetingLimit(app?.config?.free_daily_greet_limit) ? Number(app.config.free_daily_greet_limit) : null,
    signupBonus: Number.isSafeInteger(cents) && cents > 0 ? (cents / 100).toFixed(2) : null,
  };
}

/** getPublicPlans 在服务端读取无需登录的订阅套餐配置。 */
export async function getPublicPlans(): Promise<PublicPlanData[]> {
	const baseURL = cloudBaseURL();
	try {
    const response = await fetch(`${baseURL}/api/subscription/plans`, { next: { revalidate: 300 } });
    if (!response.ok) return [];
    const data = await response.json();
    return Array.isArray(data?.plans) ? data.plans.map(normalizePlan).filter((item: PublicPlanData) => item.id) : [];
  } catch {
		return [];
	}
}

/** getLocalAgentUpdates 在服务端读取官网本地程序更新记录。 */
export async function getLocalAgentUpdates(): Promise<LocalAgentUpdate[]> {
	if (process.env.GOODHR_STATIC_EXPORT === "1") return [];
	const baseURL = cloudBaseURL();
	try {
		const response = await fetch(`${baseURL}/api/system/local-agent-updates`, { cache: "no-store" });
		if (!response.ok) return [];
		const data = await response.json();
		return Array.isArray(data?.local_agent) ? data.local_agent.map(normalizeLocalAgentUpdate) : [];
	} catch {
		return [];
	}
}

/** getGuideVideos 在服务端读取官网视频教程配置。 */
export async function getGuideVideos(): Promise<GuideVideo[]> {
	if (process.env.GOODHR_STATIC_EXPORT === "1") return [];
	const baseURL = cloudBaseURL();
	try {
		const response = await fetch(`${baseURL}/api/help/guide`, { cache: "no-store" });
		if (!response.ok) return [];
		const data = await response.json();
		return normalizeGuideVideos(data);
	} catch {
		return [];
	}
}

/** cloudBaseURL 返回服务端访问云端 API 的统一地址。 */
function cloudBaseURL() {
	const fallback = process.env.NODE_ENV === "production"
		? "https://goodhr.58it.cn"
		: "http://127.0.0.1:8084";
	return (process.env.CLOUD_API_BASE || process.env.NEXT_PUBLIC_CLOUD_API_BASE || fallback).replace(/\/$/, "");
}

/** normalizePlan 将云端套餐字段转换为官网展示结构。 */
function normalizePlan(value: Record<string, unknown>): PublicPlanData {
  return {
    id: String(value?.id || ""),
    name: String(value?.name || "订阅套餐"),
    memberType: String(value?.member_type || "free"),
    durationDays: Math.max(0, Number(value?.duration_days || 0)),
    originalPrice: Math.max(0, Number(value?.original_price || 0)),
    discountAmount: Math.max(0, Number(value?.discount_amount || 0)),
    allowAutoReply: Boolean(value?.allow_auto_reply),
    description: String(value?.description || ""),
		features: Array.isArray(value?.features) ? value.features.map((item) => String(item)).filter(Boolean) : [],
	};
}

/** normalizeLocalAgentUpdate 将接口更新记录整理成下载页需要的字段。 */
function normalizeLocalAgentUpdate(value: any): LocalAgentUpdate {
	return {
		version: String(value?.version || ""),
		urlWin: String(value?.url_win || ""),
		urlMac: String(value?.url_mac || ""),
		sha256: String(value?.sha256 || ""),
		note: String(value?.note || ""),
	};
}

/** emptyStats 返回接口不可用时的空统计。 */
function emptyStats(): PublicStatsData {
	return { processedResumeCount: null, todayRegisteredCount: null };
}

/** safeNumber 将未知接口值转换为安全的非负数字。 */
function safeNumber(value: unknown) {
  const parsed = Number(value);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null;
}
