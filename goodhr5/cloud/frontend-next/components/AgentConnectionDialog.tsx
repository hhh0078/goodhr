/** 本文件为后台提供本地程序连接帮助，按用户的安装情况展示下载、权限图和作者微信。 */
"use client";

import { DownOutlined, DownloadOutlined, WechatOutlined } from "@ant-design/icons";
import { Alert, Button, Typography } from "antd";
import { useState } from "react";
import { AUTHOR_CONTACT } from "@/lib/author-contact";
import AdminDialog from "./admin/AdminDialog";
import ChoiceCards from "./admin/ChoiceCards";
import ClickableImagePreview from "./admin/ClickableImagePreview";
import styles from "./AgentConnectionDialog.module.css";

const choices = [
  { value: "installed", label: "已下载", description: "打开程序，检查权限" },
  { value: "download", label: "未下载", description: "前往官网下载" },
];

/** AgentConnectionDialog 按选择展开对应方案，允许用户主动重试或展开作者二维码。 */
export default function AgentConnectionDialog({ onClose, onRetry }: {
  onClose: () => void; onRetry: () => Promise<boolean>;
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
  return <AdminDialog open title="本地程序未连接"
    cancelText="稍后处理" confirmText="重新检测" confirmLoading={checking}
    onClose={onClose} onConfirm={() => void retry()}>
    <div className={styles.content}>
      <ChoiceCards compact label="您已经下载并安装 GoodHR 本地程序了吗？" value={choice} options={choices}
        onChange={value => { setChoice(String(value)); setFailed(false); }} />
      {choice === "installed" && <div className={styles.steps}>
        <div>如果只下载了安装包，请先完成安装。双击打开 GoodHR，保持程序运行，再点“重新检测”。</div>
        <div><Typography.Text strong>程序开着，还是连不上？</Typography.Text><br />
          点击浏览器地址栏左侧的网站设置，允许“设备上的应用”，再重新检测。</div>
        <div className={styles.permission}><ClickableImagePreview src="/assets/help/local-agent-device-app-permission.png"
          alt="Chrome 设备上的应用权限开关位置" /></div>
      </div>}
      {choice === "download" && <div className={styles.steps}>
        <div>下载页会在新标签页打开。安装并启动 GoodHR 后，回到这里点“重新检测”。</div>
        <Button className={styles.downloadAction} type="primary" icon={<DownloadOutlined />}
          href="/download" target="_blank" rel="noopener noreferrer">前往下载页</Button>
      </div>}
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
