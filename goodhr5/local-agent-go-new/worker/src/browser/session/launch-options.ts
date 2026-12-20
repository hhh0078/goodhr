// 文件作用说明：把 Camoufox 返回的弱类型启动参数转换为 Playwright 的强类型配置。

import type { LaunchOptions } from "playwright-core";
import { launchOptions as camoufoxLaunchOptions } from "camoufox-js";
import type { BrowserStartRequest } from "../../contracts/actions.js";
import type { ActionContext } from "../../contracts/common.js";
import type { loadStableProfileFingerprint } from "./fingerprint.js";
// import { offlineAddonOptions } from "./bundled-addon.js";
import { useAutomaticWindowSize } from "./window-size.js";
import { useBackgroundWindowInput } from "./window-input.js";
import { useMacOSFontRendering } from "./font-rendering.js";
import { MOUSE_SPEED_DURATIONS, mouseSpeedPreferences, normalizeMouseSpeed } from "./mouse-speed.js";

/** toPlaywrightLaunchOptions 校验外部启动配置，不把未知字段直接传入浏览器。 */
export function toPlaywrightLaunchOptions(prepared: Record<string, unknown>): LaunchOptions {
  const options: LaunchOptions = {};
  const executablePath = prepared["executablePath"];
  if (typeof executablePath === "string" && executablePath) options.executablePath = executablePath;
  const headless = prepared["headless"];
  if (typeof headless === "boolean") options.headless = headless;
  const args = prepared["args"];
  if (Array.isArray(args)) options.args = args.filter((item): item is string => typeof item === "string");
  const env = prepared["env"];
  if (env && typeof env === "object" && !Array.isArray(env)) {
    const stringEnv: Record<string, string> = {};
    for (const [key, value] of Object.entries(env)) {
      if (["string", "number", "boolean"].includes(typeof value)) stringEnv[key] = String(value);
    }
    options.env = stringEnv;
  }
  const userPrefs = prepared["firefoxUserPrefs"];
  if (isPrimitiveRecord(userPrefs)) options.firefoxUserPrefs = userPrefs;
  const proxy = prepared["proxy"];
  if (isProxySettings(proxy)) options.proxy = proxy;
  return options;
}

/** CamoufoxProxySettings 与 Playwright 代理配置保持结构一致。 */
interface CamoufoxProxySettings { server: string; bypass?: string; username?: string; password?: string; }

/** isProxySettings 校验并收敛外部返回的代理配置。 */
function isProxySettings(value: unknown): value is CamoufoxProxySettings {
  if (!value || typeof value !== "object") return false;
  const candidate = value as { server?: unknown };
  return typeof candidate.server === "string" && candidate.server.length > 0;
}

/** isPrimitiveRecord 判断记录是否只包含基础类型，拒绝复杂对象或数组。 */
function isPrimitiveRecord(value: unknown): value is Record<string, string | number | boolean> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  return Object.values(value).every(item => typeof item === "string" || typeof item === "number" || typeof item === "boolean");
}

/** buildLaunchOptions 把启动请求转换为 Camoufox + Playwright 启动参数。 */
export async function buildLaunchOptions(
  request: BrowserStartRequest,
  actionContext: ActionContext,
  fingerprint?: Awaited<ReturnType<typeof loadStableProfileFingerprint>>,
): Promise<LaunchOptions> {
  const mouseSpeed = normalizeMouseSpeed(request.mouse_speed);
  const [minimumMS, maximumMS] = MOUSE_SPEED_DURATIONS[mouseSpeed];
  // 决策：用户与招聘平台均在中国大陆，语言与时区统一固定为 zh-CN / Asia/Shanghai，
  // 无需按代理 IP 动态匹配地理位置，因此不启用 Camoufox 的 geoip（协议字段保留但已停用）。
  const prepared = await camoufoxLaunchOptions({
    headless: request.headless ?? false,
    // 原生生成曲线，浏览器内部补丁按同一上下限安排完整轨迹，Worker 只发一次目标坐标。
    humanize: true,
    // 运行组件会修正浏览器资源，启动时刷新代码缓存，使已有 Profile 立即使用新资源。
    args: ["-purgecaches"],
    locale: request.locale ?? "zh-CN",
    proxy: request.proxy,
    // 暂停加载所有外部扩展，同时禁止 SDK 自行下载默认 UBO。
    // ...await offlineAddonOptions(request.extension_paths, actionContext),
    addons: [],
    exclude_addons: ["UBO"],
    // 不传 executable_path：macOS 下 camoufox-js 会到错误目录找 properties.json；
    // 通过 CAMOUFOX_INSTALL_DIR 环境变量（Go 注入）让 camoufox-js 按官方逻辑解析启动文件。
    config: {
      timezone: request.timezone ?? "Asia/Shanghai",
      "humanize:minTime": minimumMS / 1000,
      "humanize:maxTime": maximumMS / 1000,
    },
    // SDK 会合并默认 OS 字体；补入组件已有的中文回退字体，不改变原指纹或移除默认字体。
    ...(process.platform === "darwin" ? { fonts: ["Noto Sans SC"] } : {}),
    // 界面语言：Camoufox 只打包英文界面资源，中文界面依赖 Go 预装的 zh-CN 语言包；
    // 这里请求简体中文，语言包缺失时 Firefox 会自动回退英文，不影响启动。
    firefox_user_prefs: {
      "intl.locale.requested": "zh-CN",
      ...mouseSpeedPreferences(mouseSpeed),
      // Windows 使用系统标题栏绘制窗口按钮，避免字体伪装把按钮图标变成方块。
      ...(process.platform === "win32" ? { "browser.tabs.inTitlebar": 0 } : {}),
    },
    ...(fingerprint ? { fingerprint } : {}),
  });
  return useMacOSFontRendering(useBackgroundWindowInput(useAutomaticWindowSize(toPlaywrightLaunchOptions(prepared))));
}
