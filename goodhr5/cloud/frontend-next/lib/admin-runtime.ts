/** 本文件负责整理新版后台运行组件安装配置和状态。 */

export type RequiredRuntimeComponent = {
	key: "system_runtime" | "node_runtime" | "camoufox" | "ocr";
	name: string;
	installed: boolean;
};

const requiredRuntimeAssets: Record<string, string> = {
	node_runtime: "Node 运行环境",
	camoufox: "Camoufox 浏览器",
};

// 旧 mac 别名仅用于 Apple 芯片，Intel 必须使用独立配置，避免装错架构。
const runtimePlatformAliases: Record<string, string[]> = {
	"win-x64": ["win-x64", "windows-x64", "win", "windows"],
	"darwin-arm64": ["darwin-arm64", "mac-arm64", "macos-arm64", "mac", "macos", "darwin"],
	"darwin-x64": ["darwin-x64"],
};

/** missingRequiredRuntimeURLs 返回当前系统必需运行组件里缺少下载地址或校验值的项目。 */
export function missingRequiredRuntimeURLs(config: any, platform: string) {
	const source = config?.runtime_components || config?.runtimeComponents || config?.local_runtime_components || config?.runtime || {};
	return Object.entries(requiredRuntimeAssets)
		.filter(([key]) => {
			const item = source?.[key] || {};
			const asset = (runtimePlatformAliases[platform] || []).map((alias) => item?.[alias]).find((value) => value && typeof value === "object");
			return !String(asset?.url || "").trim() || !String(asset?.sha256 || "").trim();
		})
		.map(([, name]) => name);
}

/** buildRuntimeInstallPayload 将系统组件配置转换为本地程序安装接口参数。 */
export function buildRuntimeInstallPayload(config: any) {
	const source = config?.runtime_components || config?.runtimeComponents || config?.local_runtime_components || config?.runtime || {};
	const aliases: Record<string, string[]> = {
		node_runtime: ["node_runtime", "nodeRuntime", "node"],
		camoufox: ["camoufox", "camofox", "camou_fox", "camouFox"],
		// OCR 必装，但下载地址只由本地程序从已认证的云端清单读取。
	};
	const manifest: Record<string, any> = {};
	for (const [component, componentAliases] of Object.entries(aliases)) {
		const componentConfig = componentAliases.map((key) => source?.[key]).find((value) => value && typeof value === "object") || {};
		manifest[component] = {};
		for (const [platform, platformAliases] of Object.entries(runtimePlatformAliases)) {
			const asset = platformAliases.map((key) => componentConfig?.[key]).find((value) => value && typeof value === "object");
			if (asset?.url) manifest[component][platform] = { version: String(asset.version || ""), url: String(asset.url || ""), sha256: String(asset.sha256 || ""), note: String(asset.note || asset.changelog || asset.description || asset.release_note || "") };
		}
	}
	return { manifest };
}

/** requiredRuntimeComponents 返回必须安装的运行组件列表。 */
export function requiredRuntimeComponents(runtime: any): RequiredRuntimeComponent[] {
	const browserInstalled = Boolean(runtime?.camoufox_installed || runtime?.runtime?.camoufox_installed);
	const components: RequiredRuntimeComponent[] = [
		{ key: "node_runtime", name: "Node 运行环境", installed: Boolean(runtime?.node_installed || runtime?.runtime?.node_installed) },
		{ key: "camoufox", name: "Camoufox 浏览器", installed: browserInstalled },
		{ key: "ocr", name: "本地文字识别（OCR）", installed: (runtime?.ocr_installed ?? runtime?.runtime?.ocr_installed) === true },
	];
	const systemRuntime = runtime?.system_runtime || runtime?.runtime?.system_runtime;
	if (systemRuntime?.required) {
		components.unshift({
			key: "system_runtime",
			name: String(systemRuntime?.name || "Microsoft Visual C++ x64 运行库"),
			installed: Boolean(systemRuntime?.ready),
		});
	}
	return components;
}

/** hasMissingRequiredRuntime 判断是否缺少必要运行组件。 */
export function hasMissingRequiredRuntime(runtime: any) {
	return requiredRuntimeComponents(runtime).some((item) => !item.installed);
}

/** hasMissingDownloadableRuntime 判断 Node、浏览器或 OCR 是否还需要下载安装。 */
export function hasMissingDownloadableRuntime(runtime: any) {
	return requiredRuntimeComponents(runtime).some((item) => item.key !== "system_runtime" && !item.installed);
}

/** browserStartupPhase 只识别下载前的浏览器检查。首次校验未过时，即使安装过，客户端也会暂时报未安装。 */
export function browserStartupPhase(status: any) {
	const progress = status?.install_progress;
	if (status?.camoufox_installed || status?.runtime?.camoufox_installed || status?.camoufox_verified || progress?.component !== "camoufox" ||
		Number(progress.received) > 0 || Number(progress.percent) > 1) return "";
	if (progress.stage === "queued" || progress.stage === "check") return progress.running ? "checking" : "waiting";
	if (progress.stage === "failed" && !progress.running && !runtimeDiskFull(String(progress.message || "")) &&
		!/解压|磁盘|空间不足|权限|拒绝访问|access is denied|permission denied/i.test(progress.message || "")) return "failed";
	return "";
}

/** waitForRuntimeInstall 等待本地异步安装真正完成，并把进度交给页面展示。 */
export async function waitForRuntimeInstall(
	readStatus: () => Promise<unknown>,
	onStatus: (status: Record<string, unknown>) => void,
	// 本地程序在安装途中重启时，允许强制安装弹窗接手启动检查，避免两个轮询同时等待。
	handoffStartup = false,
) {
	const deadline = Date.now() + 30 * 60 * 1000;
	while (Date.now() < deadline) {
		const response = await readStatus();
		if (!response || typeof response !== "object") throw new Error("组件状态没拿到，请重试一次");
		const status = response as Record<string, unknown>;
		onStatus(status);
		if (handoffStartup && browserStartupPhase(status)) return status;
		const progress = status.install_progress && typeof status.install_progress === "object"
			? status.install_progress as Record<string, unknown> : {};
		if (!progress.running) {
			if (progress.stage === "failed") throw new Error(String(progress.message || "组件安装没成功，请重试一次"));
			if (progress.stage === "installed" || progress.stage === "skipped") {
				const missing = requiredRuntimeComponents(status).filter((item) => item.key !== "system_runtime" && !item.installed);
				if (missing.length) throw new Error(`还差${missing.map((item) => item.name).join("、")}，请重试安装。`);
				return status;
			}
		}
		await new Promise<void>((resolve) => setTimeout(resolve, 1000));
	}
	throw new Error("组件安装等太久了，请查看本地程序日志后重试");
}

/** runtimeDiskFull 只在系统明确报告空间不足时提示清理磁盘，其他解压错误保留原文。 */
export function runtimeDiskFull(message: string) {
	return /there is not enough space on the disk|no space left on device|磁盘空间不足|磁盘已满/i.test(message);
}

/** formatRuntimeBytes 格式化运行组件下载进度字节数。 */
export function formatRuntimeBytes(bytes: number) {
	if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
	const units = ["B", "KB", "MB", "GB"];
	let value = bytes;
	let index = 0;
	while (value >= 1024 && index < units.length - 1) {
		value /= 1024;
		index += 1;
	}
	return `${value.toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
}

/** runtimeMilestones 只提取真实下载和失败的时间，不把启动检查、跳过或旧安装误计为新下载。 */
export function runtimeMilestones(status: any, now = Date.now()) {
	const progress = status?.install_progress;
	const stage = progress?.stage;
	const percent = Number(progress?.percent || 0);
	const updated = progress?.updated_at ? Date.parse(progress.updated_at) : now;
	// 下载从 5% 开始。失败会覆盖阶段名，但保留原进度，能识别两次轮询间立即失败的下载。
	const failed = stage === "failed" && !progress.running;
	const downloading = ["download", "verify", "extract", "register"].includes(stage)
		|| (stage === "check" && percent >= 95)
		|| (failed && (percent >= 5 || Number(progress.received) > 0));
	// 文件在两次轮询之间装好时，使用本地程序写入的安装时间，不能把每次启动的 installed 当成下载。
	const installed = Math.max(0, ...["node_runtime", "camoufox", "ocr"].map((key) =>
		Date.parse(status?.installed_versions?.[key]?.installed_at || "") || 0));
	const downloadAt = downloading ? updated : installed;
	// 旧版可能刚装完浏览器、尚未开始补装 Node，缺组件本身不能证明安装失败。
	const day = Math.floor((now + 8 * 3600000) / 86400000);
	/** currentStamp 忽略跨北京日的旧进度，服务端还会核对注册和上线时间。 */
	function currentStamp(value: number) {
		return value > 0 && Math.floor((value + 8 * 3600000) / 86400000) === day
			? new Date(value).toISOString() : undefined;
	}
	return { download_at: currentStamp(downloadAt), failure_at: failed ? currentStamp(updated) : undefined };
}
