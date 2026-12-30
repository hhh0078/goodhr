/** 文件作用说明：选择简历入库日期和导出列，沿用已查询的筛选条件，下载可见简历的 Excel 文件。 */
"use client";

import { Button, Checkbox, Flex, Input, Typography } from "antd";
import { useEffect, useRef, useState } from "react";
import { useAdmin } from "@/components/admin/AdminApp";
import AdminDialog from "@/components/admin/AdminDialog";
import { cloudRequest } from "@/lib/admin-api";
import { shanghaiDate } from "@/lib/system-statistics";
import styles from "./ResumeExportDialog.module.css";

const columns = [
  ["candidate_name", "姓名"], ["phone", "手机号"], ["email", "邮箱"], ["wechat", "微信号"],
  ["gender", "性别"], ["age", "年龄"], ["education_level", "学历"], ["work_years", "工作年限"],
  ["current_region", "现居地"], ["current_position", "当前职位"], ["work_status", "求职状态"],
  ["expected_position", "期望职位"], ["expected_region", "期望地区"], ["expected_salary", "期望薪资"],
  ["created_at", "入库时间"],
];
const allFields = columns.map(([key]) => key);

type ExportProgress = { cursor: string; batch: number; total: number };

/** readProgress 核对当前文件的条数和下一批位置，避免漏掉后续简历或重复下载同一批。 */
function readProgress(headers: Headers, previous: ExportProgress | null): ExportProgress {
  const failure = "没收到完整的批次信息，请刷新页面后重新导出。";
  let data;
  try {
    data = JSON.parse(headers.get("X-GoodHR-Export") || "");
  } catch {
    throw new Error(failure);
  }
  if (!Number.isSafeInteger(data?.count) || data.count < 1 || data.count > 10000 ||
      typeof data.next_cursor !== "string" || data.next_cursor.length > 1024 || data.next_cursor === previous?.cursor) {
    throw new Error(failure);
  }
  return { cursor: data.next_cursor, batch: (previous?.batch || 0) + 1, total: (previous?.total || 0) + data.count };
}

/** rangeStart 以结束日为最后一天计算自然日范围，不受用户电脑时区或夏令时影响。 */
function rangeStart(end: string, days: number) {
  const date = new Date(end + "T00:00:00Z");
  if (!Number.isFinite(date.getTime())) return "";
  date.setUTCDate(date.getUTCDate() - days + 1);
  return date.toISOString().slice(0, 10);
}

/** downloadWorkbook 将已生成的表格交给浏览器下载，等浏览器开始读取后释放临时地址。 */
function downloadWorkbook(file: Blob, name: string) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(file);
  link.download = name;
  document.body.appendChild(link);
  try {
    link.click();
  } finally {
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(link.href), 30000);
  }
}

/** ResumeExportDialog 只在确认后请求文件，失败保留日期和勾选项，离开简历库时取消下载。 */
export default function ResumeExportDialog({ filters, onClose }: {
  filters: Record<string, string>;
  onClose: () => void;
}) {
  const { notify } = useAdmin();
  const [progress, setProgress] = useState<ExportProgress | null>(null);
  const today = shanghaiDate();
  const [end, setEnd] = useState(filters.created_to || today);
  const [start, setStart] = useState(filters.created_from || rangeStart(end, 7));
  const [fields, setFields] = useState(allFields.slice(0, 3));
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const pending = useRef<AbortController | null>(null);
  const reversed = Boolean(start && end && start > end);
  const invalid = !start || !end || reversed || !fields.length;
  useEffect(() => () => pending.current?.abort(), []);

  /** selectDays 同步修改起止日期，不改变简历库列表上的搜索范围。 */
  function selectDays(days: number) {
    setStart(rangeStart(today, days));
    setEnd(today);
    setError("");
  }

  /** closeOrStop 生成时只停止当前请求，保留前面已经下载的批次和筛选条件。 */
  function closeOrStop() {
    if (!pending.current) return onClose();
    pending.current.abort();
    pending.current = null;
    setLoading(false);
    setError("本批已停止，可以重新下载。");
  }

  /** exportFile 每次点击只请求一批，交给浏览器下载后才更新进度，失败可在原位置重试。 */
  async function exportFile() {
    if (pending.current || invalid) return;
    const controller = new AbortController();
    pending.current = controller;
    const timer = window.setTimeout(() => {
      if (pending.current !== controller) return;
      closeOrStop();
      setError("这批简历导出超时，请重试或缩小日期范围。");
    }, 60000);
    setLoading(true);
    setError("");
    try {
      const applied = Object.fromEntries(Object.entries(filters).filter(([, value]) => value.trim()));
      const { file, headers } = await cloudRequest("/api/candidates/export", {
        method: "POST", responseType: "xlsx", redirect: "error", signal: controller.signal,
        body: {
          batch: true, cursor: progress?.cursor || "",
          filters: { ...applied, created_from: start, created_to: end },
          fields: allFields.filter((key) => fields.includes(key)),
        },
      });
      if (controller.signal.aborted) return;
      const next = readProgress(headers, progress);
      const suffix = progress || next.cursor ? "_第" + next.batch + "批" : "";
      downloadWorkbook(file, "GoodHR-简历库-" + start + "_" + end + suffix + ".xlsx");
      if (next.cursor) {
        setProgress(next);
      } else {
        notify("已生成 " + next.batch + " 份表格，共 " + next.total + " 份简历。", "success");
        onClose();
      }
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "表格没生成成功，请稍后重试。");
    } finally {
      window.clearTimeout(timer);
      if (pending.current === controller) {
        pending.current = null;
        setLoading(false);
      }
    }
  }

  return <AdminDialog open title="导出简历"
    confirmText={loading ? "正在生成" : progress ? "下载下一批" : "确认导出"}
    cancelText={loading ? "停止导出" : progress ? "关闭" : "取消"}
    onClose={closeOrStop} onConfirm={exportFile} confirmLoading={loading} confirmDisabled={invalid}>
    {progress ? <Flex vertical gap={8} aria-live="polite">
      <Typography.Text strong>第 {progress.batch} 批已生成，累计导出 {progress.total.toLocaleString("zh-CN")} 份简历</Typography.Text>
      <span className={styles.hint}>{start} 至 {end} · 已选 {fields.length} 项</span>
      <Typography.Text>还有简历未导出。请点击「下载下一批」继续，关闭后需从第一批重新开始。</Typography.Text>
    </Flex> : <Flex vertical gap={12}>
      <Flex align="center" justify="space-between" wrap gap={8}>
        <Typography.Text strong>入库日期</Typography.Text>
        <Flex gap={8}>
          {[1, 7, 30].map((days) => {
            const active = end === today && start === rangeStart(today, days);
            return <Button key={days} size="small" aria-pressed={active} disabled={loading}
              type={active ? "primary" : "default"} onClick={() => selectDays(days)}>
              {days === 1 ? "今天" : "近 " + days + " 天"}
            </Button>;
          })}
        </Flex>
      </Flex>
      <Flex vertical gap={6}>
        <div className={styles.dates}>
          <Input aria-label="导出开始日期" type="date" value={start} disabled={loading}
            onChange={(event) => { setStart(event.target.value); setError(""); }} />
          <span>至</span>
          <Input aria-label="导出结束日期" type="date" value={end} disabled={loading}
            onChange={(event) => { setEnd(event.target.value); setError(""); }} />
        </div>
        {reversed ? <Typography.Text role="alert" type="danger">结束日期不能早于开始日期。</Typography.Text> :
          <span className={styles.hint}>按北京时间，含首尾两天。导出符合当前筛选的全部简历，示例除外。</span>}
      </Flex>
      <Flex className={styles.heading} align="center" justify="space-between">
        <Flex align="center" gap={8}><Typography.Text strong>导出信息</Typography.Text><span className={styles.hint}>已选 {fields.length} 项</span></Flex>
        <Checkbox disabled={loading} checked={fields.length === allFields.length}
          indeterminate={fields.length > 0 && fields.length < allFields.length}
          onChange={(event) => { setFields(event.target.checked ? allFields : []); setError(""); }}>全选</Checkbox>
      </Flex>
      <Checkbox.Group className={styles.fields} value={fields} disabled={loading}
        onChange={(values) => { setFields(values); setError(""); }}>
        {columns.map(([key, label]) => <Checkbox key={key} value={key}>{label}</Checkbox>)}
      </Checkbox.Group>
      <span className={styles.hint}>每份 Excel 最多 1 万条。数据较多时，点击「下载下一批」继续。</span>
    </Flex>}
    {error && <Typography.Paragraph style={{ margin: "8px 0 0" }} type="danger" role="alert">{error}</Typography.Paragraph>}
  </AdminDialog>;
}
