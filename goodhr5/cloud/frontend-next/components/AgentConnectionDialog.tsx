/** 本文件为登录页和后台提供本地程序连接帮助，按用户的安装情况展示下载、权限图和作者微信。 */
"use client";

import { AppleOutlined, DownOutlined, WindowsOutlined, WechatOutlined } from "@ant-design/icons";
import { Alert, Button, Flex, Spin, Typography } from "antd";
import Link from "next/link";
import { useEffect, useState } from "react";
import { apiRequest, TOKEN_KEY } from "@/lib/api";
import { detectLocalAgent } from "@/lib/admin-api";
import { AUTHOR_CONTACT } from "@/lib/author-contact";
import { latestLocalAgentRelease } from "@/lib/position-start-guard";
import AdminDialog from "./admin/AdminDialog";
import ChoiceCards from "./admin/ChoiceCards";
import ClickableImagePreview from "./admin/ClickableImagePreview";
import { trackInstallerClick, WindowsInstallPicture } from "./download/LocalAgentInstallGuide";
import styles from "./AgentConnectionDialog.module.css";

const choices = [
  { value: "installed", label: "已下载", description: "打开程序，检查权限" },
  { value: "download", label: "未下载", description: "选择系统，下载安装" },
];
const skipKey = "goodhr5_login_agent_notice_closed";

/** consumeAgentNoticeSkip 只在刚从登录页选择跳过时免去重复弹窗，主动重连仍能查看帮助。 */
export function consumeAgentNoticeSkip() {
  try {
    const until = Number(sessionStorage.getItem(skipKey));
    sessionStorage.removeItem(skipKey);
    return until > Date.now();
  } catch {
    return false;
  }
}

/** LoginAgentCheck 登录前只探测健康接口，连续两次未连接才提示，退出登录页即停止后续操作。 */
export function LoginAgentCheck({ paused }: { paused: boolean }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    let active = true;
    let timer: number;
    /** check 不复用两秒内的缓存结果，不发起会话绑定。 */
    async function check(second: boolean) {
      if (!active || localStorage.getItem(TOKEN_KEY)) return;
      const found = await detectLocalAgent("", true).catch(() => "");
      if (!active || found || localStorage.getItem(TOKEN_KEY)) return;
      if (second) setOpen(true);
      else timer = window.setTimeout(() => void check(true), 1200);
    }
    void check(false);
    return () => { active = false; window.clearTimeout(timer); };
  }, []);

  /** skip 允许先登录使用云端功能，关闭提示不会影响本机探测和新手引导。 */
  function skip() {
    setOpen(false);
    try { sessionStorage.setItem(skipKey, String(Date.now() + 5 * 60_000)); } catch { /* 存储不可用也能继续登录。 */ }
  }

  return open && !paused ? <AgentConnectionDialog login onClose={skip} onRetry={async () => {
    const connected = Boolean(await detectLocalAgent("", true));
    if (connected) setOpen(false);
    return connected;
  }} /> : null;
}

/** installerURL 只允许官网配置中的网络下载链接，缺失时保留前往下载中心的入口。 */
function installerURL(data: unknown, windows: boolean) {
  const { url } = latestLocalAgentRelease(data, windows);
  return /^https?:\/\//i.test(url) || /^\/(?!\/)/.test(url) ? url : "";
}

/** InstallerLinks 分别读取两端最新可用包，点击直接下载并沿用官网点击统计。 */
function InstallerLinks() {
  const [links, setLinks] = useState<{ windows: string; mac: string } | null>(null);
  const [preferWindows, setWindows] = useState(() => typeof navigator === "undefined" || !/Macintosh|iPhone|iPad/i.test(navigator.userAgent));
  useEffect(() => {
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), 8000);
    let active = true;
    void apiRequest("/api/system/local-agent-updates", { signal: controller.signal })
      .then(data => {
        if (active) setLinks({ windows: installerURL(data, true), mac: installerURL(data, false) });
      })
      .catch(() => { if (active) setLinks({ windows: "", mac: "" }); })
      .finally(() => window.clearTimeout(timer));
    return () => { active = false; controller.abort(); window.clearTimeout(timer); };
  }, []);
  if (!links) return <div role="status"><Spin size="small" /> 正在获取安装包…</div>;
  const windows = links.windows && (preferWindows || !links.mac);
  return <div className={styles.steps}>
    <Flex gap={8} wrap>
      {links.windows && <Button href={links.windows} type={windows ? "primary" : "default"} icon={<WindowsOutlined />}
        onClick={() => { setWindows(true); void trackInstallerClick(); }}>下载 Windows 版</Button>}
      {links.mac && <Button href={links.mac} type={windows ? "default" : "primary"} icon={<AppleOutlined />}
        onClick={() => { setWindows(false); void trackInstallerClick(); }}>下载 macOS 版</Button>}
    </Flex>
    {(!links.windows || !links.mac) && <div>部分安装包暂时没加载出来，<Link href="/download">前往下载中心</Link>查看。</div>}
    {windows ? <>
      <div>打开下载的压缩包，双击里面的安装程序。装好后启动 GoodHR，再点“重新检测”。</div>
      <WindowsInstallPicture />
    </> : links.mac && <div>双击安装包完成安装，在“应用程序”里打开 GoodHR，再点“重新检测”。</div>}
  </div>;
}

/** AgentConnectionDialog 按选择展开对应方案，允许用户主动重试或展开作者二维码。 */
export default function AgentConnectionDialog({ login = false, onClose, onRetry }: {
  login?: boolean; onClose: () => void; onRetry: () => Promise<boolean>;
}) {
  const [choice, setChoice] = useState("");
  const [checking, setChecking] = useState(false);
  const [failed, setFailed] = useState(false);
  const help = choice === "help";
  /** retry 使用当前页的连接流程，失败时保持已展开的解决办法。 */
  async function retry() {
    if (checking) return;
    setChecking(true);
    setFailed(false);
    try { setFailed(!await onRetry()); }
    catch { setFailed(true); }
    finally { setChecking(false); }
  }
  return <AdminDialog open title={login ? "未检测到本地程序启动" : "本地程序未连接"}
    cancelText={login ? "先登录" : "稍后处理"} confirmText="重新检测" confirmLoading={checking}
    onClose={onClose} onConfirm={() => void retry()}>
    <div className={styles.content}>
      {login && <div>运行招聘任务需要本地程序。已安装请双击打开，未安装请点“未下载”前往安装。</div>}
      <ChoiceCards compact label="您已经下载并安装 GoodHR 本地程序了吗？" value={choice} options={choices}
        onChange={value => { setChoice(String(value)); setFailed(false); }} />
      {choice === "installed" && <div className={styles.steps}>
        <div>如果只下载了安装包，请先完成安装。双击打开 GoodHR，保持程序运行，再点“重新检测”。</div>
        <div><Typography.Text strong>程序开着，还是连不上？</Typography.Text><br />
          点击浏览器地址栏左侧的网站设置，允许“设备上的应用”，再重新检测。</div>
        <div className={styles.permission}><ClickableImagePreview src="/assets/help/local-agent-device-app-permission.png"
          alt="Chrome 设备上的应用权限开关位置" /></div>
      </div>}
      {choice === "download" && <InstallerLinks />}
      {failed && <Alert showIcon type="warning" title="这次还没连上。请确认程序已打开，或联系作者帮你看看。" />}
      <div className={styles.help}>
        <button type="button" className={styles.trigger} aria-expanded={help} onClick={() => setChoice(help ? "" : "help")}>
          <WechatOutlined aria-hidden="true" />还是无法解决？联系作者免费处理<DownOutlined rotate={help ? 180 : 0} aria-hidden="true" />
        </button>
        {help && <div className={styles.qr}><ClickableImagePreview src={AUTHOR_CONTACT.wechatQrCode}
          alt={AUTHOR_CONTACT.wechatQrCodeAlt} hint="微信扫码添加作者，点击图片可放大" /></div>}
      </div>
    </div>
  </AdminDialog>;
}
