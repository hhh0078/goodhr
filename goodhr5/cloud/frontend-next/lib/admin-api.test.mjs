/** 文件作用说明：验证实际Agent探测、端口与账号隔离及固定凭证同步，全程替换fetch避免请求真实程序。 */
import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import ts from "typescript";

const source = await readFile(new URL("./admin-api.ts", import.meta.url), "utf8");
const compiled = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext } }).outputText.replace('from "./api"', `from ${JSON.stringify(new URL("./api.ts", import.meta.url).href)}`).replace('from "./admin-runtime"', `from ${JSON.stringify(new URL("./admin-runtime.ts", import.meta.url).href)}`);
let moduleSequence = 0;
const detectCacheKey = "goodhr5_local_agent_detect_cache";
const portCacheKey = "goodhr5_local_agent_port";

/** withFakeAgent 隔离每次模块配置和浏览器缓存，记录实际探测地址，fetch永远不会接触网络。 */
async function withFakeAgent(port, options, run) {
  const original = { port: process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT, window: globalThis.window, storage: globalThis.localStorage, fetch: globalThis.fetch };
  if (port === undefined) delete process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT; else process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT = port;
  const values = new Map(Object.entries(options.storage || {}));
  const calls = [];
  globalThis.localStorage = { getItem: (key) => values.get(key) ?? null, setItem: (key, value) => values.set(key, value), removeItem: (key) => values.delete(key) };
  globalThis.window = { setTimeout, clearTimeout, location: { search: "" }, ...(options.memory || options.pending ? { __goodhrLocalAgentDetectState: { detecting: options.pending || null, cache: options.memory || { baseURL: "", checkedAt: 0 } } } : {}) };
  globalThis.fetch = async (url) => { calls.push(String(url)); if ((options.healthyPorts || []).includes(Number(new URL(url).port))) return { ok: true }; throw new Error("fake offline"); };
  try {
    const api = await import(`data:text/javascript;base64,${Buffer.from(compiled).toString("base64")}#${++moduleSequence}`);
    await run(api, calls, values);
  } finally {
    if (original.port === undefined) delete process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT; else process.env.NEXT_PUBLIC_LOCAL_AGENT_PORT = original.port;
    if (original.window === undefined) delete globalThis.window; else globalThis.window = original.window;
    if (original.storage === undefined) delete globalThis.localStorage; else globalThis.localStorage = original.storage;
    globalThis.fetch = original.fetch;
  }
}

test("固定测试端口离线时忽略preferred和正式缓存，绝不回退43129", async () => {
  for (const cacheKind of ["storage", "memory"]) {
    const cached = { baseURL: "http://127.0.0.1:43129", checkedAt: Date.now() };
    await withFakeAgent("43139", { healthyPorts: [43129], storage: { [portCacheKey]: "43129", ...(cacheKind === "storage" ? { [detectCacheKey]: JSON.stringify(cached) } : {}) }, ...(cacheKind === "memory" ? { memory: cached } : {}) }, async (api, calls) => {
      assert.equal(await api.detectLocalAgent("http://127.0.0.1:43129"), "");
      assert.deepEqual(calls, ["http://127.0.0.1:43139/health"]);
      assert.equal(await api.detectLocalAgent("http://127.0.0.1:43129"), "");
      assert.equal(calls.length, 1);
      assert.equal(api.captureLocalAgentPortFromURL("?local_port=43129"), 0);
    });
  }
});

test("固定端口只复用同端口缓存，preferred不同也不会探测正式Agent", async () => {
  const cached = { baseURL: "http://127.0.0.1:43139", checkedAt: Date.now() };
  await withFakeAgent("43139", { storage: { [detectCacheKey]: JSON.stringify(cached), [portCacheKey]: "43129" } }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent("http://127.0.0.1:43129"), cached.baseURL);
    assert.deepEqual(calls, []);
    assert.equal(api.captureLocalAgentPortFromURL("?local_port=43139"), 43139);
  });
  await withFakeAgent("43139", { healthyPorts: [43129, 43139], storage: { [portCacheKey]: "43129" } }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent("http://127.0.0.1:43129"), cached.baseURL);
    assert.deepEqual(calls, ["http://127.0.0.1:43139/health"]);
  });
  await withFakeAgent("43139", { healthyPorts: [43139], pending: Promise.resolve("http://127.0.0.1:43129") }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent(), cached.baseURL);
    assert.deepEqual(calls, ["http://127.0.0.1:43139/health"]);
  });
});

test("非空无效固定端口禁止探测或复用正式缓存", async () => {
  for (const port of ["0", "65536", "43139.5", "http://127.0.0.1:43139"]) {
    await withFakeAgent(port, { healthyPorts: [43129], memory: { baseURL: "http://127.0.0.1:43129", checkedAt: Date.now() } }, async (api, calls) => {
      assert.equal(await api.detectLocalAgent("http://127.0.0.1:43129"), "");
      assert.deepEqual(calls, []);
    });
  }
});

test("未配置固定端口时保留原默认、preferred和端口缓存顺序", async () => {
  await withFakeAgent(undefined, { healthyPorts: [43129] }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent(), "http://127.0.0.1:43129");
    assert.deepEqual(calls, ["http://127.0.0.1:43129/health"]);
  });
  await withFakeAgent("", { healthyPorts: [43129], storage: { [portCacheKey]: "43140" } }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent("http://127.0.0.1:43139"), "http://127.0.0.1:43129");
    assert.deepEqual(calls, ["http://127.0.0.1:43139/health", "http://127.0.0.1:43140/health", "http://127.0.0.1:43129/health"]);
  });
  const cached = { baseURL: "http://127.0.0.1:43140", checkedAt: Date.now() };
  await withFakeAgent(undefined, { storage: { [detectCacheKey]: JSON.stringify(cached) } }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent(), cached.baseURL);
    assert.deepEqual(calls, []);
  });
});

test("授权页只同步固定的 A 会话，其他标签的 B 令牌保持不变", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "synthetic-account-b-token" } }, async (api, _calls, values) => {
    const payloads = [];
    globalThis.fetch = async (url, options) => {
      assert.equal(new URL(url).pathname, "/api/v1/cloud/session");
      payloads.push(JSON.parse(options.body));
      return { ok: true, status: 200, text: async () => '{"ok":true,"data":{}}' };
    };
    await api.syncCloudSessionToLocalAgent("http://127.0.0.1:43139", 8000, "synthetic-account-a-token");
    assert.deepEqual(payloads, [{ token: "synthetic-account-a-token" }]);
    assert.equal(values.get("goodhr5_access_token"), "synthetic-account-b-token");
  });
});

/** 验证退出只撤销点击时的凭证，暂时故障不提前清理浏览器状态。 */
test("云端退出固定本次凭证，401可结束退出但暂时故障必须保留浏览器账号", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "synthetic-new-account" } }, async (api, _calls, values) => {
    for (const status of [200, 401, 503]) {
      globalThis.fetch = async (url, options) => {
        assert.equal(new URL(url).pathname, "/api/auth/logout");
        assert.equal(options.method, "POST");
        assert.equal(options.headers.Authorization, "Bearer synthetic-logout-account");
        assert.ok(options.signal instanceof AbortSignal);
        return { ok: status === 200, status, text: async () => JSON.stringify(status === 200 ? { ok: true } : { error: "合成退出失败" }) };
      };
      if (status === 503) await assert.rejects(api.logoutCloudSession("synthetic-logout-account"));
      else await api.logoutCloudSession("synthetic-logout-account");
      assert.equal(values.get("goodhr5_access_token"), "synthetic-new-account");
    }
  });
});

/** 验证切换账号后才返回的旧请求不会把新账号退出，教程等待期间也保持身份隔离。 */
test("旧账号延迟返回401不会清掉新账号Token或跳转登录页", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "old-local-test-token" } }, async (api, _calls, values) => {
    let respond;
    const redirected = [];
    Object.assign(globalThis.window.location, { pathname: "/admin", replace: (url) => redirected.push(url) });
    globalThis.fetch = () => new Promise((resolve) => { respond = resolve; });
    const request = api.cloudRequest("/api/user-flow");
    values.set("goodhr5_access_token", "new-local-test-token");
    respond({ ok: false, status: 401, text: async () => JSON.stringify({ error: "session is invalid or expired" }) });
    await assert.rejects(request, (error) => error.status === 401);
    assert.equal(values.get("goodhr5_access_token"), "new-local-test-token");
    assert.deepEqual(redirected, []);
  });
});

/** 验证当前账号真正失效时仍清理凭证并引导重新登录，不能因修复竞态丢掉原行为。 */
test("当前账号返回401仍清理自身Token并保留原来的返回地址", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "current-local-test-token" } }, async (api, _calls, values) => {
    const redirected = [];
    Object.assign(globalThis.window.location, { pathname: "/admin/positions", search: "?local_port=43139", replace: (url) => redirected.push(url) });
    globalThis.fetch = async () => ({ ok: false, status: 401, text: async () => JSON.stringify({ error: "session is invalid or expired" }) });
    await assert.rejects(api.cloudRequest("/api/user-flow"), (error) => error.status === 401);
    assert.equal(values.has("goodhr5_access_token"), false);
    assert.deepEqual(redirected, ["/login?next=%2Fadmin%2Fpositions%3Flocal_port%3D43139"]);
  });
});

const waitingForAccount = {
  agent_version: "6.3.4.6", platform: "win-x64", node_installed: true, camoufox_installed: false,
  install_progress: { component: "camoufox", stage: "queued", running: false, percent: 0 },
};

test("6.3.4.6 首次检查和安装时重启都只确认一次当前账号，不重复安装", async () => {
  const base = "http://127.0.0.1:43139";
  const token = "synthetic-legacy";
  for (const restart of [false, true]) {
    await withFakeAgent("43139", { storage: { goodhr5_access_token: token } }, async (api, calls, values) => {
      let confirmed = false;
      globalThis.fetch = async (url, options) => {
        const path = new URL(url).pathname;
        calls.push(path);
        if (path.endsWith("/install")) {
          return Response.json({ ok: false, error: { code: "SESSION_BIND_REQUIRED", message: "请刷新后台重新连接账号" } }, { status: 401 });
        }
        if (path.endsWith("/session") || path.endsWith("/bind")) {
          assert.equal(options.method, "POST");
          assert.deepEqual(JSON.parse(options.body), { token });
          if (path.endsWith("/bind")) confirmed = true;
          return Response.json({ ok: true });
        }
        return Response.json({ ok: true, data: confirmed
          ? { camoufox_installed: true, install_progress: { stage: "installed", running: false } }
          : waitingForAccount });
      };
      if (restart) await api.startRuntimeInstall(base, {}, token);
      else await api.ensureLocalAgentReady(base);
      assert.deepEqual(calls, [
        ...(restart ? ["/api/v1/runtime/install"] : []),
        "/api/v1/cloud/session", "/api/v1/runtime/status", "/api/v1/session/bind", "/api/v1/runtime/status",
      ]);
      assert.equal(values.get("goodhr5_access_token"), token);
    });
  }
});

test("新版、未知版本、安装中、检查失败或切换账号时不调用旧版确认接口", async () => {
  const token = "synthetic-current";
  await withFakeAgent("43139", { storage: { goodhr5_access_token: token } }, async (api, _calls, values) => {
    for (const changes of [
      { agent_version: "6.3.4.18" }, { agent_version: "6.3.4.27" }, { agent_version: "" },
      { camoufox_installed: true }, { install_progress: { ...waitingForAccount.install_progress, running: true } },
      { install_progress: { ...waitingForAccount.install_progress, stage: "failed" } }, { install_progress: null },
      { install_progress: { ...waitingForAccount.install_progress, component: "node_runtime" } }, {},
    ]) {
      const switched = !Object.keys(changes).length;
      globalThis.fetch = async (url) => {
        assert.equal(new URL(url).pathname, "/api/v1/runtime/status");
        if (switched) values.set("goodhr5_access_token", "other-account");
        return Response.json({ ...waitingForAccount, ...changes });
      };
      const request = api.readRuntimeAfterSession("http://127.0.0.1:43139", token);
      if (switched) await assert.rejects(request, /登录账号已变化/);
      else await request;
    }
  });
});

test("普通安装错误原样返回，重新连接后仍未启动检查时立即给出升级建议", async () => {
  const token = "synthetic-current";
  await withFakeAgent("43139", { storage: { goodhr5_access_token: token } }, async (api) => {
    for (const code of ["AUTH_EXPIRED", "SESSION_BIND_REQUIRED"]) {
      const paths = [];
      globalThis.fetch = async (url) => {
        const path = new URL(url).pathname;
        paths.push(path);
        if (path.endsWith("/install")) return Response.json({ ok: false, error: { code, message: "原始错误" } }, { status: 401 });
        return Response.json(path.endsWith("/status") ? waitingForAccount : { ok: true });
      };
      const request = api.startRuntimeInstall("http://127.0.0.1:43139", {}, token);
      await assert.rejects(request, code === "AUTH_EXPIRED" ? /原始错误/ : /更新 GoodHR 本地程序/);
      assert.equal(paths.length, code === "AUTH_EXPIRED" ? 1 : 5);
    }
  });
});

test("同端口重启后每次打开先同步会话，检查完成后才请求打开", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "synthetic-rebind" } }, async (api) => {
    const paths = [];
    let waiting = true;
    globalThis.fetch = async (url) => {
      const path = new URL(url).pathname;
      paths.push(path);
      let data = {};
      if (path.endsWith("/status")) {
        data = { camoufox_ready: false, worker_ready: false, camoufox_installed: !waiting, camoufox_version: "", install_progress: { running: waiting, stage: waiting ? "queued" : "installed", message: "浏览器修补包已就绪，可以继续搬砖了" }, native_input_safety: { ready: true } };
        waiting = false;
      }
      return { ok: true, text: async () => JSON.stringify({ ok: true, data }) };
    };
    const base = "http://127.0.0.1:43139";
    await api.openLocalPage(base, { url: "https://example.invalid" });
    waiting = true; // 模拟同一端口、同一版本的进程重新启动。
    await api.openLocalPage(base, { url: "https://example.invalid" });
    assert.deepEqual(paths, Array(2).fill(["/api/v1/cloud/session", "/api/v1/runtime/status", "/api/v1/runtime/status", "/api/v1/page/open"]).flat());
  });
});

test("会话同步失败或启动检查未完成时禁止继续打开，在线旧Worker不能覆盖安装门闩", async () => {
  for (const mode of ["unauthorized", "failed", "not-ready"]) {
    await withFakeAgent("43139", { storage: { goodhr5_access_token: "synthetic-rebind" } }, async (api) => {
      const paths = [];
      globalThis.fetch = async (url) => {
        const path = new URL(url).pathname; paths.push(path);
        if (mode === "unauthorized") return { ok: false, status: 401, text: async () => JSON.stringify({ error: "请重新登录", code: "AUTH_EXPIRED" }) };
        const data = path.endsWith("/status") ? { camoufox_ready: false, worker_ready: true, camoufox_installed: false, install_progress: { running: false, stage: mode === "failed" ? "failed" : "queued", message: "合成检查失败" } } : {};
        return { ok: true, text: async () => JSON.stringify({ ok: true, data }) };
      };
      await assert.rejects(api.openLocalPage("http://127.0.0.1:43139", {}));
      assert.equal(paths.includes("/api/v1/page/open"), false);
      const runtimeReports = paths.filter((path) => path === "/api/statistics/runtime-install");
      assert.equal(runtimeReports.length, mode === "failed" ? 1 : 0);
      assert.equal(paths.length - runtimeReports.length, mode === "unauthorized" ? 1 : 2);
    });
  }
});

test("组件等待期间退出或切换账号不会继续打开浏览器", async () => {
  for (const replacement of ["", "synthetic-new-account"]) {
    await withFakeAgent("43139", { storage: { goodhr5_access_token: "synthetic-old-account" } }, async (api, _calls, values) => {
      const paths = [];
      globalThis.fetch = async (url) => {
        const path = new URL(url).pathname; paths.push(path);
        if (path.endsWith("/status")) values.set("goodhr5_access_token", replacement);
        return { ok: true, text: async () => JSON.stringify({ ok: true, data: { camoufox_ready: false, camoufox_installed: true } }) };
      };
      await assert.rejects(api.openLocalPage("http://127.0.0.1:43139", {}), /登录账号已变化/);
      assert.deepEqual(paths, ["/api/v1/cloud/session", "/api/v1/runtime/status"]);
    });
  }
});

// 高并发进度读取不重复上报，不泄漏安装信息，也不等待云端统计响应。
test("自动下载和手动重试都按账号上报，统计失败不影响本地请求，切换账号时丢弃旧响应", async () => {
  await withFakeAgent("43139", { storage: { goodhr5_access_token: "first" } }, async (api, _calls, values) => {
    let progress = { stage: "download", running: true, percent: 30 };
    const reports = [];
    let switchUser = false;
    globalThis.fetch = async (url, options) => {
      if (new URL(url).pathname === "/api/statistics/runtime-install") {
        reports.push({ token: options.headers.Authorization, keys: Object.keys(JSON.parse(options.body)) });
        if (reports.length === 1) return new Promise(() => {});
        throw new Error("synthetic offline");
      }
      if (switchUser) values.set("goodhr5_access_token", "second");
      return Response.json({ ok: true, data: { install_progress: { ...progress, message: "private path" } } });
    };
    const base = "http://127.0.0.1:43139";
    const endpoint = "/api/v1/runtime/status";
    await Promise.all(Array.from({ length: 8 }, () => api.localRequest(base, endpoint)));
    progress = { stage: "failed", running: false, percent: 76 };
    await api.localRequest(base, endpoint);
    await api.localRequest(base, endpoint);
    switchUser = true;
    await api.localRequest(base, endpoint);
    assert.deepEqual(reports, [
      { token: "Bearer first", keys: ["download_at"] },
      { token: "Bearer first", keys: ["failure_at"] },
    ]);
    switchUser = false;
    progress = { stage: "download", running: true, percent: 10 };
    await api.localRequest(base, "/api/v1/runtime/install", { method: "POST" });
    assert.deepEqual(reports.at(-1), { token: "Bearer second", keys: ["download_at"] });
  });
});

test("登录和重新检测跳过正负缓存，同一轮并行调用只发一次探测", async () => {
  const healthyPorts = [];
  await withFakeAgent("43139", { healthyPorts }, async (api, calls) => {
    assert.equal(await api.detectLocalAgent("", true), "");
    healthyPorts.push(43139);
    assert.deepEqual(await Promise.all([api.detectLocalAgent("", true), api.detectLocalAgent("", true)]),
      ["http://127.0.0.1:43139", "http://127.0.0.1:43139"]);
    healthyPorts.pop();
    assert.equal(await api.detectLocalAgent("", true), "");
    assert.equal(calls.length, 3);
  });
});
