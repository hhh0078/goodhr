// 文件作用说明：验证两档选择、启动参数，以及无合适档位时的明确提示。
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { withFixedWindowReport, waitForFixedWindow } from '../dist/browser/session/fixed-window.js';

globalThis.Services = {env: {get: () => 'test-report'}};
const {selectFixedWindow, fixedWindowFeatures, applyFixedWindow} = await import('../../internal/runtime/fixed_window.sys.mjs');

/** 验证小屏和不同宽高比使用同一紧凑档，两个方向分别贴合可用宽高。 */
test('大档完整放下时启用，其他屏幕使用紧凑档', () => {
  const examples = [
    [2304, 1296, 'large', 1920, 1080],
    [1920, 1080, 'large', 1920, 1080],
    [1920, 1032, 'compact', 1440, 810],
    [1440, 810, 'compact', 1440, 810],
    [1366, 728, 'compact', 1366, 728],
    [1179, 697, 'compact', 1179, 697],
    [1600, 720, 'compact', 1440, 720],
    [900, 1500, 'compact', 900, 810],
  ];
  for (const [availableWidth, availableHeight, tier, width, height] of examples) {
    assert.deepEqual(selectFixedWindow(availableWidth, availableHeight), {tier, width, height});
  }
  assert.equal(selectFixedWindow(1280, 0), undefined);
});

/** 窗口保持标题栏和浏览器工具栏，由 Gecko 创建不可拖边的原生边框。 */
test('关闭原生窗口大小调整', () => {
  const features = fixedWindowFeatures('chrome,dialog=no,all,non-private').split(',');
  assert.ok(features.includes('resizable=no'));
  assert.ok(features.includes('toolbar'));
  assert.ok(features.includes('non-private'));
  assert.ok(!features.includes('all'));
  const options = {env:{TEST:'yes'},firefoxUserPrefs:{existing:true}};
  assert.equal(withFixedWindowReport(options, ''), options);
  const locked = withFixedWindowReport(options, '/test/report');
  assert.equal(locked.env.TEST, 'yes');
  assert.equal(locked.firefoxUserPrefs.existing, true);
  assert.equal(locked.firefoxUserPrefs['full-screen-api.enabled'], false);
});

/** Windows 用显示器的真实桌面区域和 DPI 换算后，在较高分辨率时选大档。 */
test('Windows 125% 缩放下选档并核对原生边框', () => {
  globalThis.Services.appinfo = {OS:'WINNT'};
  globalThis.Ci = {nsIScreenManager:{},nsIInterfaceRequestor:{},nsIAppWindow:{},nsIBaseWindow:{},nsIWebBrowserChrome:{CHROME_WINDOW_RESIZE:1}};
  const screen = {
    GetAvailRectDisplayPix(x,y,w,h) { x.value = -2560; y.value = 0; w.value = 2560; h.value = 1392; },
    defaultCSSScaleFactor:1.25,
    contentsScaleFactor:1,
  };
  globalThis.Cc = {'@mozilla.org/gfx/screenmanager;1':{getService:()=>({
    screenForRect(x,y) { assert.equal(x,-500); assert.equal(y,0); return screen; },
  })}};
  let report, position;
  globalThis.IOUtils = {async writeJSON(_path,value) { report = value; }};
  globalThis.Cu = {reportError(error) { throw error; }};
  const win = {
    windowState:0, STATE_MAXIMIZED:1,
    docShell:{treeOwner:{QueryInterface:()=>({getInterface:()=>({chromeFlags:0,QueryInterface:()=>({
      devicePixelsPerDesktopPixel:1,
      getPositionAndSize(x,y,w,h) { x.value=-500; y.value=0; w.value=1000; h.value=800; },
      setPositionDesktopPix(x,y) { position=[x,y]; },
    })})})}},
    document:{documentElement:{removeAttribute(){}},getElementById:()=>null},
    resizeTo(width,height) { this.outerWidth=width; this.outerHeight=height; },
    setTimeout(callback) { callback(); },
  };
  assert.equal(applyFixedWindow(win), true);
  assert.deepEqual(report,{status:'locked',tier:'large',width:1920,height:1080,available:{width:2048,height:1113}});
  assert.deepEqual(position,[-2400,0]);
});

/** 失败原因经 Worker 类型保留，浏览器只有报告已锁定才能进入任务。 */
test('报告小屏和锁定失败', async (t) => {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), 'goodhr-window-test-'));
  t.after(() => fs.rm(directory,{recursive:true,force:true}));
  const report = path.join(directory, 'result.json');
  const ctx = {action:'browser.start',trace_id:'fixed-window',request_id:'test',started_at:Date.now()};
  await fs.writeFile(report, JSON.stringify({status:'too_small',available:{width:160,height:100}}));
  await assert.rejects(waitForFixedWindow(report,ctx), {code:'VIEWPORT_TOO_SMALL',step:'fixed_window'});
  await fs.writeFile(report, JSON.stringify({status:'unlocked'}));
  await assert.rejects(waitForFixedWindow(report,ctx), {code:'BROWSER_WINDOW_NOT_READY'});
  await fs.writeFile(report, JSON.stringify({status:'locked',tier:'compact',width:1280,height:720}));
  assert.deepEqual(await waitForFixedWindow(report,ctx), {tier:'compact',width:1280,height:720});
});
