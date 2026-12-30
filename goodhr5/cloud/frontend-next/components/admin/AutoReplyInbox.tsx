/** 文件作用说明：在同一列表处理当前账号所有岗位的待补充消息，包括已关闭岗位。 */
"use client";

import { Alert, Button, Empty, Radio, Spin, Typography } from "antd";
import { useState } from "react";
import type { ReplyInboxSummary, ReplyInboxView } from "@/lib/auto-reply-inbox";
import PositionReplyQuestions from "./PositionReplyQuestions";
import styles from "./auto-reply-inbox.module.css";

/** AutoReplyInbox 只在面板打开时加载问题，切换状态时保留未提交的草稿。 */
export default function AutoReplyInbox({ summary, loading, error, active, onRetry, onApplied }: {
  summary: ReplyInboxSummary | null; loading: boolean; error: string; active: boolean; onRetry: () => void; onApplied: () => void;
}) {
  const [view, setView] = useState<ReplyInboxView>("pending");
  const hasQuestions = Boolean(summary?.positions.length);
  return <section>
    <div className={`${styles.heading} ${styles.inboxHeading}`}>
      <h3>待确认补充</h3>
      <span className={styles.count}>{error ? "数量暂未读到" : summary ? `${summary.pending_count} 项待处理` : "正在核对数量"}</span>
      {hasQuestions && <Radio.Group aria-label="待确认记录范围" value={view} onChange={event => setView(event.target.value as ReplyInboxView)}
        optionType="button" options={[{ label: "待补充", value: "pending" }, { label: "全部记录", value: "all" }]} />}
    </div>
    {error && <Alert type="warning" showIcon title={error} action={<Button loading={loading} onClick={onRetry}>重试</Button>} style={{ marginBottom: 12 }} />}
    {!summary && !error && <div role="status"><Spin size="small" /> <Typography.Text type="secondary">正在读取待确认问题…</Typography.Text></div>}
    {summary && !hasQuestions && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂时没有待确认记录，遇到需要你补充的信息时，我会放在这里。" />}
    {hasQuestions&&<Typography.Paragraph type="secondary">答复只补到提问的岗位。其他岗位也适用时，到「已补充」里选择复用。</Typography.Paragraph>}
    {hasQuestions && <PositionReplyQuestions view={view} active={active} onApplied={onApplied} />}
  </section>;
}
