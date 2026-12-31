/** 本文件负责在必要运行组件缺失时展示强制安装弹框。 */
"use client";
import {
  AdminOverlayModal as Modal,
  useAdminOverlay,
} from "@/components/admin/AdminOverlay";

import { DownloadOutlined } from "@ant-design/icons";
import { Alert, Button, Card, Flex, Image, Progress, Tag, Typography } from "antd";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { cloudRequest, getToken, localRequest, startRuntimeInstall } from "@/lib/admin-api";
import { publishOnboardingEvent, subscribeOnboardingEvents } from "@/lib/onboarding-events";
import {
  type RequiredRuntimeComponent,
  browserStartupPhase,
  buildRuntimeInstallPayload,
  formatRuntimeBytes,
  hasMissingDownloadableRuntime,
  missingRequiredRuntimeURLs,
  requiredRuntimeComponents,
  runtimeDiskFull,
  waitForRuntimeInstall,
} from "@/lib/admin-runtime";
import { AUTHOR_CONTACT } from "@/lib/author-contact";
import { useBrowserCheckRecovery } from "./useBrowserCheckRecovery";
import { reportUserFlow } from "@/lib/user-flow";

type RequiredRuntimeInstallerProps = {
  /** 首次邀请和其他必要操作先处理，暂缓弹框但不跳过组件检查。 */
  deferred?: boolean;
  onInstallViewChange: (active: boolean) => void;
  agentBase: string;
  refreshAgent: (fresh: boolean, retryToken: string) => Promise<boolean>;
  onboardingConfig: any;
  notify: (
    message: string,
    severity?: "success" | "error" | "warning" | "info",
  ) => void;
};

/** RequiredRuntimeInstaller 在 Node、浏览器或 OCR 缺失时展示必要组件安装进度。 */
export default function RequiredRuntimeInstaller({
  agentBase,
  refreshAgent,
  onboardingConfig,
  notify,
  onInstallViewChange,
  deferred = false,
}: RequiredRuntimeInstallerProps) {
  const [runtime, setRuntime] = useState<any>({});
  const [loadedAgentBase, setLoadedAgentBase] = useState("");
  const [installing, setInstalling] = useState(false);
  const [checkingSystem, setCheckingSystem] = useState(false);
  const [installError, setError] = useState("");
  const reading = useRef<number | null>(null);
  const runtimeReadEpochRef = useRef(0);
  const autoInstallRef = useRef("");
  const pendingAgentRef = useRef("");
  const components = useMemo(
    () => requiredRuntimeComponents(runtime),
    [runtime],
  );
  const progress = runtime?.install_progress || {};
  const systemRuntime = runtime?.system_runtime || {};
  const systemRuntimeMissing = Boolean(
    systemRuntime?.required && !systemRuntime?.ready,
  );
  const missingDownloadable = hasMissingDownloadableRuntime(runtime);
  const missingComponentNames = components
    .filter((item) => item.key !== "system_runtime" && !item.installed)
    .map((item) => item.name)
    .join("、");
  const partialInstall = Boolean(
    missingDownloadable &&
      ["installed", "skipped"].includes(String(progress?.stage || "")),
  );
  const visible = Boolean(
    !deferred && agentBase &&
      loadedAgentBase === agentBase &&
      components.some((item) => !item.installed),
  );
  const phase = visible && missingDownloadable ? browserStartupPhase(runtime) : "";
  const recovery = useBrowserCheckRecovery(phase, refreshAgent);
  const browserCheck = Boolean(phase);
  const error = browserCheck ? (recovery.error && phase === "failed" && progress.message
    ? String(progress.message) : recovery.error) : installError;
  const checkingBrowser = browserCheck && !error;
  const running = browserCheck ? checkingBrowser : Boolean(installing || progress?.running);
  useAdminOverlay(visible || (!deferred && (running || checkingSystem)));
  // 自动安装和失败重试都要露出整个弹框；只缺 Windows 运行库时保留手动操作引导。
  const installView = visible && (missingDownloadable || running || progress.stage === "failed");
  useLayoutEffect(() => {
    if (!installView) return;
    onInstallViewChange(true);
    return () => onInstallViewChange(false);
  }, [installView, onInstallViewChange]);
  const percent = clampPercent(progress?.percent);
  const diskFull = runtimeDiskFull(error) && !error.includes("当前可用");
  const progressBytes = progress?.received
    ? progress.total > 0
      ? `${formatRuntimeBytes(Number(progress.received))} / ${formatRuntimeBytes(Number(progress.total))}`
      : `已下载 ${formatRuntimeBytes(Number(progress.received))}`
    : "";
  const systemDownloadURL = String(systemRuntime?.download_url || "");

  /** loadStatus 读取本地运行组件状态。 */
  const loadStatus = useCallback(async () => {
    const epoch = runtimeReadEpochRef.current;
    if (!agentBase) {
      setRuntime({});
      setLoadedAgentBase("");
      return;
    }
    if (reading.current === epoch) return;
    reading.current = epoch;
    try {
      const status =
        (await localRequest(agentBase, "/api/v1/runtime/status", { timeoutMS: 8000 })) || {};
      if (epoch !== runtimeReadEpochRef.current) return;
      setRuntime(status);
      setLoadedAgentBase(agentBase);
    } catch (loadError) {
      if (epoch !== runtimeReadEpochRef.current) return;
      setError(
        loadError instanceof Error ? loadError.message : "运行组件状态读取失败",
      );
    } finally {
      if (reading.current === epoch) reading.current = null;
    }
  }, [agentBase]);

  /** installRuntime 触发必要运行组件安装。 */
  async function installRuntime() {
    if (!agentBase || running || installing) return;
    const epoch = ++runtimeReadEpochRef.current;
    setInstalling(true);
    setError("");
    try {
      const token = getToken();
      let config = onboardingConfig;
      let missing = missingRequiredRuntimeURLs(config, runtime?.platform);
      if (missing.length) {
        const fresh = await cloudRequest("/api/runtime/config");
        config = fresh.config || {};
        missing = missingRequiredRuntimeURLs(config, runtime?.platform);
      }
      if (missing.length) {
        throw new Error(
          `运行组件下载地址没拿到：${missing.join("、")}。我重新拉了一次还是空，请检查系统配置。`,
        );
      }
      if (epoch !== runtimeReadEpochRef.current) return;
      await startRuntimeInstall(agentBase, buildRuntimeInstallPayload(config), token);
      const finalStatus = await waitForRuntimeInstall(
        () => {
          if (epoch !== runtimeReadEpochRef.current || getToken() !== token) throw new Error("组件检查已切换，请重试。");
          return localRequest(agentBase, "/api/v1/runtime/status", { timeoutMS: 8000 });
        },
        (status) => { if (epoch === runtimeReadEpochRef.current) setRuntime(status); },
        true,
      );
      if (epoch !== runtimeReadEpochRef.current || browserStartupPhase(finalStatus)) return;
      const finalSystem =
        finalStatus?.system_runtime &&
        typeof finalStatus.system_runtime === "object"
          ? (finalStatus.system_runtime as Record<string, unknown>)
          : {};
      if (finalSystem?.required && !finalSystem?.ready) {
        const message = String(
          finalSystem?.message || "Windows 运行库还没准备好",
        );
        setError(message);
        await reportUserFlow({
          step: "runtime_ready",
          status: "blocked",
          reason_code: "system_runtime_missing",
          message,
          source: "runtime_installer",
        });
        notify("组件装好了，还差 Windows 运行库", "warning");
      } else {
        await reportUserFlow({
          step: "runtime_ready",
          source: "runtime_installer",
        });
        notify("必要组件安装完成，可以继续搬砖了", "success");
      }
    } catch (installError) {
      if (epoch !== runtimeReadEpochRef.current) return;
      const message =
        installError instanceof Error
          ? installError.message
          : "必要组件安装失败";
      setError(message);
      await reportUserFlow({
        step: "runtime_ready",
        status: "blocked",
        reason_code: "runtime_install_failed",
        message,
        source: "runtime_installer",
      });
    } finally {
      setInstalling(false);
    }
  }

  /** refreshSystemRuntime 在用户安装或修复运行库后重新执行本机检查。 */
  async function refreshSystemRuntime() {
    if (!agentBase || checkingSystem) return;
    setCheckingSystem(true);
    setError("");
    try {
      const status =
        (await localRequest(agentBase, "/api/v1/runtime/system-check", {
          method: "POST",
          body: {},
        })) || {};
      setRuntime(status);
      const checked = status?.system_runtime || {};
      if (checked?.ready)
        notify("Windows 运行库已经能用了，继续搬砖", "success");
      else
        setError(
          String(checked?.message || "运行库还没准备好，请安装或修复后再检查"),
        );
    } catch (checkError) {
      setError(
        checkError instanceof Error
          ? checkError.message
          : "运行库重新检查没有完成",
      );
    } finally {
      setCheckingSystem(false);
    }
  }

  useEffect(() => {
    void loadStatus();
    return () => { runtimeReadEpochRef.current += 1; };
  }, [loadStatus, deferred]);
  useEffect(() => subscribeOnboardingEvents((event) => {
    if (event.type !== "runtime-status-changed" || !agentBase || event.agentBase !== agentBase || !event.runtimeStatus) return;
    // 教程已有检测读到的新事实优先，旧请求不能把组件缺失重新覆盖成“已就绪”。
    runtimeReadEpochRef.current += 1;
    setRuntime(event.runtimeStatus);
    setLoadedAgentBase(agentBase);
  }), [agentBase]);
  useEffect(() => {
    // 手动安装由 waitForRuntimeInstall 读取，其他阶段只保留一个在途请求。
    if (installing || (!visible && !progress.running)) return;
    const timer = window.setInterval(() => void loadStatus(), 1000);
    return () => window.clearInterval(timer);
  }, [visible, installing, progress.running, loadStatus]);
  useEffect(() => {
    if (!agentBase || loadedAgentBase !== agentBase) {
      pendingAgentRef.current = "";
    } else if (visible) {
      pendingAgentRef.current = agentBase;
    } else if (pendingAgentRef.current === agentBase && components.every((item) => item.installed)) {
      pendingAgentRef.current = "";
      publishOnboardingEvent({ type: "runtime-status-changed", agentBase, runtimeStatus: runtime });
    }
  }, [visible, runtime, components, agentBase, loadedAgentBase]);
  useEffect(() => {
    if (browserCheck) setError("");
    else if (progress?.stage === "failed")
      setError(String(progress?.message || "必要组件安装失败"));
    else if (progress.running) setError("");
  }, [browserCheck, progress?.stage, progress?.message, progress.running]);

  useEffect(() => {
    // 新程序会在账号连接后自行校验并补装。老程序完成浏览器检查后，可能还缺 Node 或 OCR。
    // 同一组缺失项只自动提交一次，安装失败留给手动重试，避免被轮询反复触发。
    if (!missingDownloadable || browserCheck) autoInstallRef.current = "";
    if (!visible || !missingDownloadable || installing || running || browserCheck || progress.stage === "failed" || !getToken()) return;
    const key = `${agentBase}/${missingComponentNames}`;
    if (autoInstallRef.current === key) return;
    autoInstallRef.current = key;
    void installRuntime();
  }, [visible, missingDownloadable, installing, running, browserCheck, progress.stage, agentBase, missingComponentNames]);

  return (
    <Modal
      open={visible}
      title="准备必要组件"
      width={600}
      centered
      closable={false}
      mask={{ closable: false }}
      keyboard={false}
      footer={null}
      styles={{
        body: { maxHeight: "calc(100dvh - 120px)", overflowY: "auto", padding: "0 3px 4px" },
      }}
    >
      <Flex vertical gap={8} style={{ marginTop: 12 }}>
        {components.map((item) => (
          <Card key={item.key} size="small" styles={{ body: { padding: "8px 12px" } }}>
            <Flex align="center" justify="space-between" gap={8}>
              <Typography.Text strong>{item.name}</Typography.Text>
              {componentStatusTag(item, runtime, browserCheck, error)}
            </Flex>
          </Card>
        ))}
      </Flex>
      {systemRuntimeMissing ? (
        <div data-onboarding="runtime-system-actions">
        <Alert
          type="warning"
          title={String(systemRuntime?.message || "Windows 运行库还没准备好")}
          description={
            <>
            {!systemDownloadURL ? <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>当前没拿到运行库下载地址。可以先到微软官网下载 Microsoft Visual C++ x64 运行库，或联系作者确认安装包；安装或修复后回来重新检查。</Typography.Paragraph> : <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>下载后打开安装包，选择安装；已经装过就选择修复，然后回来重新检查。</Typography.Paragraph>}
            <Flex gap={8} wrap style={{ marginTop: 12 }}>
              {systemDownloadURL ? (
                <Button
                  href={systemDownloadURL}
                  target="_blank"
                  rel="noreferrer"
                  type="primary"
                  icon={<DownloadOutlined />}
                >
                  下载微软运行库
                </Button>
              ) : null}
              <Button
                data-onboarding="runtime-system-check"
                loading={checkingSystem}
                onClick={() => void refreshSystemRuntime()}
              >
                {checkingSystem ? "正在检查..." : "安装或修复后重新检查"}
              </Button>
            </Flex>
            </>
          }
        />
        </div>
      ) : null}
      {browserCheck ? (
        checkingBrowser && <Typography.Paragraph role="status" type="secondary" style={{ margin: "16px 0 0" }}>
          {recovery.retrying ? "正在重新检查浏览器组件，缺少的组件会自动安装。" : "正在检查浏览器组件，缺少的组件会自动安装。"}
        </Typography.Paragraph>
      ) : partialInstall ? (
        <Alert
          type="info"
          showIcon
          title={`还差${missingComponentNames}`}
          description={running ? "已装好的组件会保留，我还在准备其余组件，全部装好后再放行。" : "已装好的组件会保留，我会自动接着安装。没装好可以点下方重试。"}
          style={{ marginTop: 16 }}
        />
      ) : running || (progress?.message && progress.stage !== "space" && !(progress.stage === "failed" && !percent)) ? (
        <Card size="small" style={{ marginTop: 16 }}>
          <Typography.Text strong>
            {runtimeProgressTitle(progress?.stage)}
          </Typography.Text>
          {percent > 0 && <Progress
            percent={percent}
            status={progress.stage === "failed" ? "exception" : undefined}
            format={() => `${percent}%`}
          />}
          {!error || progress.message !== error ? (
            <Typography.Paragraph type="secondary" style={{ overflowWrap: "anywhere" }}>
              {progress?.message || "正在准备安装"}
            </Typography.Paragraph>
          ) : null}
          {progressBytes ? (
            <Typography.Text type="secondary">{progressBytes}</Typography.Text>
          ) : null}
        </Card>
      ) : null}
      {error ? (
        <Flex vertical gap={8} style={{ marginTop: 16 }}>
          <Alert
            type="error"
            title={diskFull ? "磁盘空间不足，请清理 GoodHR 数据目录所在盘，再点「重试安装」。" : error}
            showIcon
            style={{ overflowWrap: "anywhere" }}
            description={diskFull ? error : null}
          />
          <Flex align="center" justify="center" wrap gap={8}>
            <Flex vertical gap={6} style={{ flex: "1 1 154px" }}>
              <Typography.Text strong>出现问题别慌</Typography.Text>
              {!browserCheck && <Typography.Text>
                如果确认是 360、电脑管家等杀毒软件拦截了 GoodHR 官网安装包，可临时关闭防护再试。重试后请立即恢复防护。
              </Typography.Text>}
              <Typography.Text strong>如果还不行，请添加作者微信，我来免费处理。</Typography.Text>
            </Flex>
            <Flex vertical align="center">
              {/* 缩略图聚焦名片中的二维码，点开仍能看到完整微信名片。 */}
              <Image
                src={AUTHOR_CONTACT.wechatQrCode}
                alt={AUTHOR_CONTACT.wechatQrCodeAlt}
                width={150}
                height={132}
                style={{ objectFit: "cover", objectPosition: "center 59%" }}
                preview={{ cover: false, zIndex: 1900 }}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>点图放大，微信扫码</Typography.Text>
            </Flex>
          </Flex>
        </Flex>
      ) : null}
      {missingDownloadable ? (
        <Button
          data-onboarding="runtime-install"
          block
          type="primary"
          icon={browserCheck ? undefined : <DownloadOutlined />}
          loading={running}
          onClick={browserCheck ? recovery.retry : () => void installRuntime()}
          style={{ marginTop: error ? 8 : 20 }}
        >
          {browserCheck ? (error ? "重新检查" : "正在检查...") : running ? "正在安装..." : error ? "重试安装" : "安装必要组件"}
        </Button>
      ) : null}
    </Modal>
  );
}

/** componentStatusTag 展示单个组件状态，浏览器通过校验不等于所有组件已就绪。 */
function componentStatusTag(item: RequiredRuntimeComponent, runtime: any, browserCheck: boolean, error: string) {
  if (item.installed) return <Tag color="success">已可用</Tag>;
  if (item.key === "system_runtime") return <Tag color="warning">需安装或修复</Tag>;
  if (item.key === "camoufox" && runtime?.camoufox_verified) return <Tag color="success">已安装</Tag>;
  if (item.key === "camoufox" && browserCheck) {
    return error ? <Tag color="error">检查未完成</Tag> : <Tag color="processing">检查中</Tag>;
  }
  const progress = runtime?.install_progress;
  if (item.key === progress?.component) {
    if (progress.stage === "failed") return <Tag color="error">安装失败</Tag>;
    if (progress.running) return <Tag color="processing">{runtimeProgressTitle(progress.stage)}</Tag>;
    if (progress.stage === "queued") return <Tag color="warning">待安装</Tag>;
  }
  return <Tag color="warning">未安装</Tag>;
}

/** clampPercent 将进度限制在 0 到 100。 */
function clampPercent(value: unknown) {
  const parsed = Number(value || 0);
  return Number.isFinite(parsed)
    ? Math.max(0, Math.min(100, Math.round(parsed)))
    : 0;
}

/** runtimeProgressTitle 返回安装阶段中文名。 */
function runtimeProgressTitle(stage: unknown) {
  const names: Record<string, string> = {
    queued: "准备安装",
    space: "检查磁盘空间",
    check: "检查中",
    download: "正在下载",
    verify: "正在校验",
    extract: "正在解压",
    installed: "安装完成",
    skipped: "已跳过",
    failed: "失败",
    idle: "空闲",
  };
  return names[String(stage || "")] || "安装进度";
}
