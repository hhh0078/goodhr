/** 本文件验证 Mac 双架构资源选择及必要组件安装终态，避免装错架构或把单组件完成当成整套可用。 */

import assert from "node:assert/strict";
import test from "node:test";
import { browserStartupPhase, buildRuntimeInstallPayload, hasMissingRequiredRuntime, missingRequiredRuntimeURLs, requiredRuntimeComponents, runtimeDiskFull, runtimeMilestones, waitForRuntimeInstall } from "./admin-runtime.ts";

test("解压时仅对明确的磁盘空间错误给出清理建议", () => {
	for (const message of ["解压 Camoufox 失败：There is not enough space on the disk.", "磁盘空间不足。", "write: no space left on device"]) {
		assert.equal(runtimeDiskFull(message), true);
	}
	for (const message of ["", "Failed to fetch", "解压失败：Access is denied.", "The file is not on the disk."]) {
		assert.equal(runtimeDiskFull(message), false);
	}
});

const macArmAsset = { version: "arm", url: "https://example.test/mac-arm.zip", sha256: "a".repeat(64), note: "Apple 芯片" };
const macIntelAsset = { version: "intel", url: "https://example.test/mac-intel.zip", sha256: "b".repeat(64), note: "Intel 芯片" };
const macOCRAsset = { version: "ocr", url: "https://example.test/mac-universal.zip", sha256: "c".repeat(64), note: "Mac 通用" };

test("Intel Mac保留独立Node和Camoufox，必装OCR由本地程序从可信配置取包", () => {
	const config = {
		runtime_components: {
			node_runtime: { mac: macArmAsset, "darwin-x64": macIntelAsset },
			camoufox: { mac: macArmAsset, "darwin-x64": macIntelAsset },
			ocr: { mac: macOCRAsset, "darwin-x64": macOCRAsset },
		},
	};
	const { manifest } = buildRuntimeInstallPayload(config);

	assert.deepEqual(missingRequiredRuntimeURLs(config, "darwin-x64"), []);
	assert.deepEqual(manifest.node_runtime["darwin-x64"], macIntelAsset);
	assert.deepEqual(manifest.camoufox["darwin-x64"], macIntelAsset);
	assert.equal(manifest.ocr, undefined);
	assert.deepEqual(manifest.node_runtime["darwin-arm64"], macArmAsset);
});

test("只有 Apple 芯片资源时 Intel Mac 明确报告缺失", () => {
	const config = {
		runtime_components: {
			node_runtime: { mac: macArmAsset },
			camoufox: { mac: macArmAsset },
		},
	};
	const { manifest } = buildRuntimeInstallPayload(config);

	assert.deepEqual(missingRequiredRuntimeURLs(config, "darwin-x64"), ["Node 运行环境", "Camoufox 浏览器"]);
	assert.equal(manifest.node_runtime["darwin-x64"], undefined);
	assert.equal(manifest.camoufox["darwin-x64"], undefined);
});

test("浏览器补丁完成仍缺Node时立即提示继续安装，不等待三十分钟或误报成功", async () => {
	const status = { node_installed: false, camoufox_installed: true, install_progress: { component: "camoufox", stage: "installed", running: false, percent: 100 } };
	let reads = 0;
	await assert.rejects(waitForRuntimeInstall(async () => { reads++; return status; }, () => {}), /还差Node 运行环境.*重试安装/);
	assert.equal(reads, 1);
});

test("单组件installed但整轮仍running时继续等待，全部组件齐全后才完成", async () => {
	const pending = { node_installed: false, camoufox_installed: true, install_progress: { component: "camoufox", stage: "installed", running: true, percent: 100 } };
	const complete = { node_installed: true, camoufox_installed: true, ocr_installed: true, install_progress: { stage: "installed", running: false, percent: 100 } };
	const seen = [];
	let reads = 0;
	assert.equal(await waitForRuntimeInstall(async () => ++reads === 1 ? pending : complete, (status) => seen.push(status)), complete);
	assert.deepEqual(seen, [pending, complete]);
});

test("必要下载组件齐全但Windows运行库缺失时返回真实状态交由安装框继续引导", async () => {
	const status = { node_installed: true, camoufox_installed: true, ocr_installed: true, system_runtime: { required: true, ready: false }, install_progress: { stage: "installed", running: false } };
	assert.equal(await waitForRuntimeInstall(async () => status, () => {}), status);
});

test("只缺 OCR 时安装和教学都不能提前完成，失败原因按原样显示", async () => {
	const status = { node_installed: true, camoufox_installed: true, ocr_installed: false, install_progress: { stage: "installed", running: false } };
	assert.deepEqual(requiredRuntimeComponents(status).filter(c => !c.installed).map(c => c.key), ["ocr"]);
	assert.equal(hasMissingRequiredRuntime(status), true);
	await assert.rejects(waitForRuntimeInstall(async () => status, () => {}), /本地文字识别.*重试安装/);
	const failure = { ...status, install_progress: { stage: "failed", component: "ocr", message: "D 盘空间不足，请清理 100 MB" } };
	await assert.rejects(waitForRuntimeInstall(async () => failure, () => {}), /D 盘空间不足，请清理 100 MB/);
	assert.equal(hasMissingRequiredRuntime({ ...status, ocr_installed: true }), false);
});

// 组件轮询可能跨过下载阶段，校验、解压和即时下载失败也能证明已开始。
test("组件下载统计识别自动安装和失败进度，排除检查、跳过、跨日旧状态", () => {
	const now = Date.parse("2026-12-28T16:00:01.000Z");
	const at = new Date(now).toISOString();
	const before = "2026-12-28T15:59:59.000Z";
	const empty = { download_at: undefined, failure_at: undefined };
	for (const stage of ["queued", "idle", "skipped", "check", "space", "installed"]) {
		assert.deepEqual(runtimeMilestones({ install_progress: { stage, percent: 1 } }, now), empty);
	}
	for (const stage of ["download", "verify", "extract", "register"]) {
		assert.deepEqual(runtimeMilestones({ install_progress: { stage, running: true } }, now), { ...empty, download_at: at });
	}
	assert.deepEqual(runtimeMilestones({ install_progress: { stage: "failed", percent: 0 } }, now), { ...empty, failure_at: at });
	for (const percent of [5, 76]) {
		assert.deepEqual(runtimeMilestones({ install_progress: { stage: "failed", percent } }, now), { download_at: at, failure_at: at });
	}
	assert.deepEqual(runtimeMilestones({ install_progress: { stage: "failed", updated_at: before, percent: 5 } }, now), empty);
	assert.deepEqual(runtimeMilestones({ installed_versions: { ocr: { installed_at: before } } }, now), empty);
	assert.deepEqual(runtimeMilestones({
		install_progress: { stage: "installed", running: false }, node_installed: false,
		installed_versions: { camoufox: { installed_at: at } },
	}, now), { ...empty, download_at: at });
	assert.deepEqual(runtimeMilestones({ installed_versions: { node_runtime: { installed_at: at } } }, now), { ...empty, download_at: at });
});

test("只恢复下载前停滞的浏览器检查，已校验、解压、下载及明确的安装错误保持原流程", () => {
	const queued = { component: "camoufox", stage: "queued", running: false, percent: 0 };
	assert.equal(browserStartupPhase(null), "");
	assert.equal(browserStartupPhase({ install_progress: queued }), "waiting");
	assert.equal(browserStartupPhase({ install_progress: { ...queued, running: true, percent: 1, stage: "check" } }), "checking");
	assert.equal(browserStartupPhase({ install_progress: { ...queued, stage: "failed", percent: 1, message: "清单没读到" } }), "failed");
	for (const change of [
		{ component: "ocr" }, { component: "node_runtime" }, { stage: "download" }, { stage: "extract" },
		{ received: 128 }, { percent: 95, stage: "check" }, { stage: "failed", message: "磁盘空间不足" },
		{ stage: "failed", message: "Access is denied." }, { stage: "failed", message: "解压失败" },
	]) {
		assert.equal(browserStartupPhase({ install_progress: { ...queued, ...change } }), "");
	}
	for (const status of [{ camoufox_verified: true }, { camoufox_installed: true }, { runtime: { camoufox_installed: true } }]) {
		assert.equal(browserStartupPhase({ ...status, install_progress: queued }), "");
	}
});

test("安装期间本地程序重启时交还检查，安装进度轮询立即结束", async () => {
	const waiting = { install_progress: { component: "camoufox", stage: "queued", percent: 0, running: false } };
	const seen = [];
	const status = await waitForRuntimeInstall(async () => {
		assert.equal(seen.length, 0);
		return waiting;
	}, value => seen.push(value), true);
	assert.equal(status, waiting);
	assert.deepEqual(seen, [waiting]);
});
