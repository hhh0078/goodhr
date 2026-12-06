// 文件作用说明：在 Camoufox 自身的主窗口中按显示器可用区选档并确认原生尺寸。

const reportPath = Services.env.get("GOODHR_FIXED_WINDOW_REPORT");
let reported = false;

/** 固定窗口使用 Gecko 原生不可缩放边框，保留普通浏览器工具栏和关闭按钮。 */
export function fixedWindowFeatures(features) {
  if (!reportPath) return features;
  return features.replace(/(^|,)all(?=,|$)/, "$1menubar,toolbar,location,personalbar,status,scrollbars,extrachrome") + ",resizable=no";
}

/** 大档需要完整放下。紧凑档按可用区分别限制宽高，启动后锁定本次尺寸。 */
export function selectFixedWindow(width, height) {
  if (width < 1 || height < 1) return undefined;
  if (width >= 1920 && height >= 1080) return { tier: "large", width: 1920, height: 1080 };
  return { tier: "compact", width: Math.min(width, 1440), height: Math.min(height, 810) };
}

/** 读取窗口所在显示器的原生可用区，统一换算为 resizeTo 使用的逻辑单位。 */
function availableSize(baseWindow) {
  const manager = Cc["@mozilla.org/gfx/screenmanager;1"].getService(Ci.nsIScreenManager);
  const x = {}, y = {}, windowWidth = {}, windowHeight = {};
  baseWindow.getPositionAndSize(x, y, windowWidth, windowHeight);
  const desktopScale = baseWindow.devicePixelsPerDesktopPixel;
  const windowX = Math.round(x.value / desktopScale);
  const windowY = Math.round(y.value / desktopScale);
  const screen = manager.screenForRect(windowX, windowY,
    Math.round(windowWidth.value / desktopScale), Math.round(windowHeight.value / desktopScale));
  const left = {}, top = {}, width = {}, height = {};
  screen.GetAvailRectDisplayPix(left, top, width, height);
  const scale = screen.contentsScaleFactor / screen.defaultCSSScaleFactor;
  if (!(scale > 0 && Number.isFinite(scale) && width.value > 0 && height.value > 0)) {
    throw new Error("无法读取浏览器窗口的屏幕可用区");
  }
  return { windowX, windowY, scale, left: left.value, top: top.value, right: left.value + width.value,
    bottom: top.value + height.value, available: { width: Math.floor(width.value * scale), height: Math.floor(height.value * scale) } };
}

/** 仅向当前启动请求报告一次，结果在 Worker 导航到任务页面前读取。 */
function report(result) {
  if (reported) return;
  reported = true;
  IOUtils.writeJSON(reportPath, result, { tmpPath: reportPath + ".tmp" }).catch(Cu.reportError);
}

/** macOS 的系统绿钮独立于 Gecko 窗口标志；在当前浏览器主窗口禁用绿钮、全屏与平铺。 */
function lockMacWindow(win, baseWindow, width, height) {
  if (Services.appinfo.OS !== "Darwin") return;
  const { ctypes } = ChromeUtils.importESModule("resource://gre/modules/ctypes.sys.mjs");
  const nativeWindow = ctypes.voidptr_t(ctypes.UInt64(baseWindow.nativeHandle));
  if (nativeWindow.isNull()) throw new Error("无法定位 macOS 主窗口");
  const objc = ctypes.open("/usr/lib/libobjc.A.dylib");
  try {
    const selector = objc.declare("sel_registerName", ctypes.default_abi, ctypes.voidptr_t, ctypes.char.ptr);
    const NSInteger = ctypes.long;
    const NSUInteger = ctypes.unsigned_long;
    const Size = ctypes.StructType("GoodHRNSSize", [{width: ctypes.double}, {height: ctypes.double}]);
    const getFlags = objc.declare("objc_msgSend", ctypes.default_abi, NSUInteger, ctypes.voidptr_t, ctypes.voidptr_t);
    const setFlags = objc.declare("objc_msgSend", ctypes.default_abi, ctypes.void_t, ctypes.voidptr_t, ctypes.voidptr_t, NSUInteger);
    const getButton = objc.declare("objc_msgSend", ctypes.default_abi, ctypes.voidptr_t, ctypes.voidptr_t, ctypes.voidptr_t, NSInteger);
    const enable = objc.declare("objc_msgSend", ctypes.default_abi, ctypes.void_t, ctypes.voidptr_t, ctypes.voidptr_t, ctypes.bool);
    const setSize = objc.declare("objc_msgSend", ctypes.default_abi, ctypes.void_t, ctypes.voidptr_t, ctypes.voidptr_t, Size);
    const flags = Number(getFlags(nativeWindow, selector("collectionBehavior")).toString());
    // NSWindowCollectionBehavior：清除全屏主/辅窗口及允许平铺，开启禁止全屏与平铺。
    setFlags(nativeWindow, selector("setCollectionBehavior:"), (flags & ~((1 << 7) | (1 << 8) | (1 << 11))) | (1 << 9) | (1 << 12));
    // NSWindowZoomButton 为 2。原生边框仍保留最小化、关闭和移动。
    const zoom = getButton(nativeWindow, selector("standardWindowButton:"), 2);
    if (!zoom.isNull()) enable(zoom, selector("setEnabled:"), false);
    const desktopScale = win.screenCssToDesktopScale;
    const size = Size(width * desktopScale, height * desktopScale);
    setSize(nativeWindow, selector("setMinSize:"), size);
    setSize(nativeWindow, selector("setMaxSize:"), size);
  } finally {
    objc.close();
  }
}

/** 在浏览器界面初始化时定尺寸，阻止浏览器快捷键和菜单触发全屏。 */
export function applyFixedWindow(win) {
  if (!reportPath) return false;
  try {
    if (win.fullScreen) win.fullScreen = false;
    if (win.windowState === win.STATE_MAXIMIZED) win.restore();
    const appWindow = win.docShell.treeOwner.QueryInterface(Ci.nsIInterfaceRequestor).getInterface(Ci.nsIAppWindow);
    const baseWindow = appWindow.QueryInterface(Ci.nsIBaseWindow);
    const workArea = availableSize(baseWindow);
    const { available } = workArea;
    const size = selectFixedWindow(available.width, available.height);
    if (!size) {
      report({ status: "too_small", available });
      return true;
    }
    const { tier, width, height } = size;
    if (appWindow.chromeFlags & Ci.nsIWebBrowserChrome.CHROME_WINDOW_RESIZE) {
      report({ status: "unlocked", available });
      return true;
    }
    win.document.documentElement.removeAttribute("macnativefullscreen");
    win.document.getElementById("View:FullScreen")?.setAttribute("disabled", "true");
    for (const id of ["key_enterFullScreen", "key_enterFullScreen_old", "key_enterFullScreen_compat"]) {
      win.document.getElementById(id)?.remove();
    }
    const left = Math.max(workArea.left, Math.min(workArea.windowX, workArea.right - Math.ceil(width / workArea.scale)));
    const top = Math.max(workArea.top, Math.min(workArea.windowY, workArea.bottom - Math.ceil(height / workArea.scale)));
    if (left !== workArea.windowX || top !== workArea.windowY) baseWindow.setPositionDesktopPix(left, top);
    win.resizeTo(width, height);
    const deadline = Date.now() + 2000;
    /** 等待窗口管理器完成尺寸调整，再确认窗口实际长宽。 */
    function verify() {
      if (win.outerWidth === width && win.outerHeight === height) {
        try {
          lockMacWindow(win, baseWindow, width, height);
          report({ status: "locked", tier, width, height, available });
        } catch (error) {
          Cu.reportError(error);
          report({ status: "unlocked", available });
        }
      } else if (Date.now() < deadline) {
        win.setTimeout(verify, 50);
      } else {
        // 系统拒绝收小到可用区内时，避免用被裁切的窗口开始任务。
        const clipped = win.outerWidth > available.width || win.outerHeight > available.height;
        report({ status: clipped ? "too_small" : "mismatch", available });
      }
    }
    win.setTimeout(verify, 100);
  } catch (error) {
    Cu.reportError(error);
    report({ status: "unavailable" });
  }
  return true;
}
