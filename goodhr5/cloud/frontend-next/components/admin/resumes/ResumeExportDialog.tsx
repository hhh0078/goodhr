/** 文件作用说明：选择简历入库日期和导出列，沿用已查询的筛选条件，下载可见简历的 Excel 文件。 */
"use client";

import { Button, Checkbox, Flex, Input, Typography } from "antd";
import { useEffect, useRef, useState } from "react";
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

  /** exportFile 固定表头顺序，仅发送已生效的非空条件和弹窗中选定的日期，不发送分页或身份信息。 */
  async function exportFile() {
    if (pending.current || invalid) return;
    const controller = new AbortController();
    pending.current = controller;
    setLoading(true);
    setError("");
    try {
      const applied = Object.fromEntries(Object.entries(filters).filter(([, value]) => value.trim()));
      const file: Blob = await cloudRequest("/api/candidates/export", {
        method: "POST", responseType: "xlsx", redirect: "error", signal: controller.signal,
        body: {
          filters: { ...applied, created_from: start, created_to: end },
          fields: allFields.filter((key) => fields.includes(key)),
        },
      });
      if (controller.signal.aborted) return;
      downloadWorkbook(file, "GoodHR-简历库-" + start + "_" + end + ".xlsx");
      onClose();
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "表格没生成成功，请稍后重试。");
    } finally {
      pending.current = null;
      if (!controller.signal.aborted) setLoading(false);
    }
  }

  return <AdminDialog open title="导出简历" confirmText="确认导出" loadingText="正在导出"
    onClose={onClose} onConfirm={exportFile} loading={loading} confirmDisabled={invalid}>
    <Flex vertical gap={12}>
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
      {error && <Typography.Text type="danger" role="alert">{error}</Typography.Text>}
    </Flex>
  </AdminDialog>;
}
