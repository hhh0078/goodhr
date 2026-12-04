/** 本文件复用 AI 余额流水的筛选、分页和桌面及手机展示。 */
"use client";
import { Alert, Button, DatePicker, Flex, Input, Pagination, Select, Table, Tag, Typography } from "antd";
import type { Dayjs } from "dayjs";
import { useEffect, useState } from "react";
import { EmptyState } from "@/components/admin/AdminUI";
import { cloudRequest, getToken } from "@/lib/admin-api";
import AIWalletChange from "./AIWalletChange";
import styles from "./AIWalletRecords.module.css";

const pageSize = 20;
const recordDateFormat = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", dateStyle: "short", timeStyle: "short",
});

type WalletRecord = {
  id?: string;
  category: string;
  balance_after?: string;
  model_id?: string;
  total_tokens?: number;
  reason?: string;
  related_order_no?: string;
  created_at: string;
};

const categoryLabels: Record<string, string> = {
  ai_usage: "AI调用",
  recharge: "充值",
  time_package_grant: "套餐发放",
  time_package_expiry: "到期回收",
  time_package_adjust: "套餐调额",
  refund: "退款",
  refund_release: "退款退回",
  signup_bonus: "注册赠送",
  admin_adjust: "后台调整",
};

const categoryOptions = Object.entries(categoryLabels).map(([value, label]) => ({ value, label }));

/** AIWalletRecords 查询当前用户的流水，管理员从专用页面进入时可传入已校验的目标邮箱。 */
export default function AIWalletRecords({ email }: { email?: string }) {
  const [records, setRecords] = useState<WalletRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [start, setStart] = useState<Dayjs | null>(null);
  const [end, setEnd] = useState<Dayjs | null>(null);
  const [category, setCategory] = useState("");
  const [model, setModel] = useState("");
  const startDate = start?.format("YYYY-MM-DD");
  const endDate = end?.format("YYYY-MM-DD");
  useEffect(() => {
    const controller = new AbortController();
    const owner = getToken();
    setLoading(true);
    setError("");
    const params = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
    if (email) params.set("email", email);
    if (category) params.set("category", category);
    if (model.trim()) params.set("model", model.trim());
    if (startDate) params.set("start_date", startDate);
    if (endDate) params.set("end_date", endDate);
    const wait = setTimeout(() => {
      void cloudRequest(`/api/ai-wallet/records?${params}`, { signal: controller.signal })
        .then(data => {
          if (controller.signal.aborted || owner !== getToken()) return;
          setRecords(Array.isArray(data?.records) ? data.records : []);
          setTotal(Number(data?.total) || 0);
        }).catch((cause: unknown) => {
          if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "账单没读到，稍后再试一次。");
        }).finally(() => {
          if (!controller.signal.aborted) setLoading(false);
        });
    }, 200);
    return () => { clearTimeout(wait); controller.abort(); };
  }, [category, email, endDate, model, page, retry, startDate]);

  return (
    <>
      <div className={`goodhr-compact-toolbar ${styles.filters}`}>
        <DatePicker aria-label="开始日期" placeholder="开始日期" value={start}
          disabledDate={date => Boolean(end && date.isAfter(end, "day"))}
          onChange={value => { setStart(value); setPage(1); }} />
        <DatePicker aria-label="结束日期" placeholder="结束日期" value={end}
          disabledDate={date => Boolean(start && date.isBefore(start, "day"))}
          onChange={value => { setEnd(value); setPage(1); }} />
        <Select aria-label="流水类型" placeholder="全部类型" showSearch allowClear value={category || undefined}
          optionFilterProp="label" options={categoryOptions} onChange={value => { setCategory(value || ""); setPage(1); }} />
        <Input aria-label="模型" placeholder="搜索模型" allowClear maxLength={100} value={model}
          onChange={event => { setModel(event.target.value); setPage(1); }} />
      </div>
        {error ? <Alert type="warning" showIcon title={error}
          action={<Button onClick={() => setRetry(value => value + 1)}>重试</Button>} /> : records.length ? (
          <>
            <div className={styles.desktop}>
              <Table
                rowKey={(record) =>
                  record.id || record.created_at + record.reason
                }
                dataSource={records}
                loading={loading}
                pagination={false}
                size="small"
                scroll={{ x: 740 }}
                columns={[
                  {
                    key: "category",
                    title: "类型",
                    render: (_, record) => (
                      <CategoryChip category={record.category} />
                    ),
                  },
                  {
                    key: "amount",
                    title: "余额变动",
                    render: (_, record) => (
                      <AIWalletChange record={record} />
                    ),
                  },
                  {
                    key: "balance",
                    title: "余额",
                    render: (_, record) =>
                      "￥" + (record.balance_after || "0.00"),
                  },
                  {
                    key: "token",
                    title: "模型 / Token",
                    render: (_, record) => <TokenInfo record={record} />,
                  },
                  {
                    key: "reason",
                    title: "说明",
                    render: (_, record) => <ReasonText record={record} />,
                  },
                  {
                    key: "date",
                    title: "时间（北京时间）",
                    render: (_, record) => formatRecordDate(record.created_at),
                  },
                ]}
              />
            </div>
            <Flex className={styles.mobile} vertical={true} gap={1.25 * 8}>
              {records.map((record) => (
                <RecordCard
                  key={record.id || `${record.created_at}-${record.reason}`}
                  record={record}
                />
              ))}
            </Flex>
            <Flex className="goodhr-table-pagination">
              <Pagination
                current={page}
                total={total}
                pageSize={pageSize}
                onChange={(value) => setPage(value)}
                showSizeChanger={false}
              />
            </Flex>
          </>
        ) : (
          <EmptyState
            text={
              loading ? "正在读取消费记录" : "这次没查到记录，可以换个筛选条件试试。"
            }
          />
        )}
    </>
  );
}
/** formatRecordDate 按和日期筛选一致的北京时间展示流水时间。 */
function formatRecordDate(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : recordDateFormat.format(date);
}

/** RecordCard 展示移动端单条 AI 记录。 */
function RecordCard({ record }: { record: WalletRecord }) {
  return (
    <div
      style={{
        padding: 12,
        border: "1px solid",
        borderColor: "var(--goodhr-border)",
        borderRadius: "8px",
        backgroundColor: "var(--goodhr-hover)",
      }}
    >
      <Flex style={{ justifyContent: "space-between", gap: 8 }}>
        <CategoryChip category={record.category} />
        <AIWalletChange record={record} />
      </Flex>
      <Typography.Text
        style={{
          display: "block",
          margin: 0,
          marginTop: 8,
          color: "var(--goodhr-text-secondary)",
          fontSize: 13,
        }}
      >
        <ReasonText record={record} />
      </Typography.Text>
      <Typography.Text
        style={{
          display: "block",
          margin: 0,
          marginTop: 6,
          color: "var(--goodhr-text-secondary)",
          fontSize: 12,
        }}
      >
        <TokenInfo record={record} />· 余额 ￥{record.balance_after || "0.00"} ·{" "}
        {formatRecordDate(record.created_at)}
      </Typography.Text>
    </div>
  );
}
/** CategoryChip 展示流水类别。 */
function CategoryChip({ category }: { category: string }) {
  const color =
    category === "ai_usage"
      ? "warning"
      : category === "admin_adjust"
        ? "processing"
        : "success";
  return (
    <Tag color={color}>{categoryLabels[category] || category || "记录"}</Tag>
  );
}
/** TokenInfo 展示模型和 token 用量。 */
function TokenInfo({ record }: { record: WalletRecord }) {
  const tokens = Number(record.total_tokens || 0);
  return (
    <>
      {record.model_id || "无模型"}
      {tokens ? ` / ${tokens} tokens` : ""}
    </>
  );
}
/** ReasonText 展示记录说明和关联订单号。 */
function ReasonText({ record }: { record: WalletRecord }) {
  return (
    <>
      {record.reason || "暂无说明"}
      {record.related_order_no ? `（订单 ${record.related_order_no}）` : ""}
    </>
  );
}
