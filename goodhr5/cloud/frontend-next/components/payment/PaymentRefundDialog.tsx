/** 本文件提供充值入口和订阅页共用的时间套餐、余额与会员退款弹框。 */
"use client";
import { Alert, Button, Form, InputNumber, Select, Typography } from "antd";
import { useEffect, useId, useRef, useState } from "react";
import AdminDialog from "@/components/admin/AdminDialog";
import { cloudRequest, formatDate, getToken } from "@/lib/admin-api";
import { AI_RECHARGE_REFUND_POLICY, rechargeAmountCents } from "@/lib/ai-recharge";

type RefundType = "membership" | "ai_balance" | "ai_time";
type RefundAmount = {
  available: boolean;
  max_amount_cents: number;
  max_amount: string;
  message?: string;
};
type TimeRefundOrder = RefundAmount & {
  order_no: string;
  plan_name: string;
  duration_days: number;
  paid_at: string;
  paid_amount: string;
  deducted_days: number;
};
type RefundQuote = Partial<Record<RefundType, RefundAmount>> & {
  ai_time?: RefundAmount & { orders?: TimeRefundOrder[] };
};
const refundTypes = [
  { value: "ai_time", label: "套餐退款" },
  { value: "membership", label: "会员退款" },
  { value: "ai_balance", label: "AI 余额退款" },
];

/** PaymentRefundDialog 查询实时可退额度，并把确认的金额交给已有原路退款接口。 */
export default function PaymentRefundDialog({ initialType, onClose, onRefunded, notify }: {
  initialType?: RefundType;
  onClose: () => void;
  onRefunded: () => Promise<void>;
  notify: (message: string, severity?: "success" | "error" | "warning" | "info") => void;
}) {
  const id = useId();
  const [type, setType] = useState<RefundType>(initialType ?? "membership");
  const [amount, setAmount] = useState("");
  const [quote, setQuote] = useState<RefundQuote>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const submitInFlight = useRef(false);
  const owner = useRef(getToken());
  const [orderNo, setOrderNo] = useState("");
  const timeOrders = quote.ai_time?.orders || [];
  const timeOrder = timeOrders.find(order => order.order_no === orderNo);
  const isTime = type === "ai_time";
  const selected = isTime ? timeOrder || quote.ai_time : quote[type];
  const refundAmount = isTime ? timeOrder?.max_amount || "" : amount;
  const cents = rechargeAmountCents(refundAmount);
  const valid = Boolean(!loading && !error && selected?.available && cents !== null &&
    (isTime ? timeOrder?.order_no && cents === timeOrder.max_amount_cents : cents <= selected.max_amount_cents));

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    void cloudRequest("/api/payment/refund", { signal: controller.signal })
      .then((data: RefundQuote) => {
        if (controller.signal.aborted || owner.current !== getToken()) return;
        setQuote(data ?? {});
        setOrderNo(data?.ai_time?.orders?.[0]?.order_no || "");
        const preferred = data?.ai_time?.available ? "ai_time" :
          initialType ?? (data?.membership?.available ? "membership" : "ai_balance");
        setType(preferred);
        setAmount(data?.[preferred]?.max_amount || "");
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "可退金额暂时没查清楚。");
      })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [initialType, retry]);

  /** changeType 切换退款类型并填入对应的实时可退金额。 */
  function changeType(value: RefundType) {
    setType(value);
    setAmount(quote[value]?.max_amount || "");
  }

  /** submitRefund 阻止重复提交和账号变化后提交旧的退款金额。 */
  async function submitRefund() {
    if (!valid || submitInFlight.current) return;
    if (!owner.current || owner.current !== getToken()) {
      notify("账号已变化，请重新打开退款弹框。", "warning");
      return;
    }
    submitInFlight.current = true;
    setSubmitting(true);
    try {
      const data = await cloudRequest("/api/payment/refund", {
        method: "POST", body: { refund_type: type, amount_yuan: refundAmount, ...(isTime ? { order_no: orderNo } : {}) },
      });
      onClose();
      const needsAttention = ["closed", "failed", "unknown", "action_required"].includes(data.refund?.status);
      notify(data.message || "退款已提交，请留意微信到账通知。", needsAttention ? "warning" : "success");
      await onRefunded();
    } catch (cause) {
      notify(cause instanceof Error ? cause.message : "退款没处理成功，我们再来一次。", "error");
    } finally {
      submitInFlight.current = false;
      setSubmitting(false);
    }
  }

  return <AdminDialog open title="申请退款" maxWidth="xs" cancelText="先不退" confirmText="确认退款"
    loading={submitting} loadingText="退款处理中" confirmDisabled={loading || !valid}
    onClose={onClose} onConfirm={() => void submitRefund()}>
    <Form.Item layout="vertical" htmlFor={id + "-type"} label="退款类型" style={{ marginBottom: 12 }}>
      <Select id={id + "-type"} value={type} onChange={changeType} disabled={loading || submitting}
        showSearch optionFilterProp="label" options={refundTypes} />
    </Form.Item>
    {isTime && timeOrders.length > 1 ? (
      <Form.Item layout="vertical" htmlFor={id + "-order"} label="套餐订单" style={{ marginBottom: 12 }}>
        <Select id={id + "-order"} value={orderNo} onChange={setOrderNo} disabled={loading || submitting}
          options={timeOrders.map(order => ({ value: order.order_no, label: `${order.plan_name} · ${formatDate(order.paid_at)} · 尾号 ${order.order_no.slice(-6)}` }))} />
      </Form.Item>
    ) : null}
    {isTime && timeOrder ? (
      <Typography.Paragraph>
        {timeOrder.plan_name} · {timeOrder.duration_days} 天，实付 ￥{timeOrder.paid_amount}。<br />
        已用 {timeOrder.duration_days - timeOrder.deducted_days} 天，可退 {timeOrder.deducted_days} 天。
      </Typography.Paragraph>
    ) : null}
    <Form.Item layout="vertical" htmlFor={id + "-amount"} label="退款金额（元）" style={{ marginBottom: 8 }}>
      <InputNumber id={id + "-amount"} value={refundAmount ? Number(refundAmount) : null} readOnly={isTime} controls={!isTime}
        onChange={(value) => setAmount(value === null ? "" : String(value))}
        min={selected?.available ? 0.01 : 0} max={selected?.available ? selected.max_amount_cents / 100 : undefined}
        precision={2} prefix="￥" disabled={loading || submitting || !selected?.available} style={{ width: "100%" }} />
    </Form.Item>
    {error ? <Alert type="warning" showIcon title={error}
      action={<Button onClick={() => setRetry((value) => value + 1)}>重试</Button>} /> :
      <Typography.Paragraph>
        {loading ? "我正在核对成功支付订单和剩余权益。" : isTime && timeOrder ?
          `从支付时起，不足一天按一天算。确认后扣减 ${timeOrder.deducted_days} 天，￥${timeOrder.max_amount} 将原路退回微信。` : selected?.available ?
          `当前最多可退 ￥${selected.max_amount}。确认后会自动原路退回，并同步扣减对应权益。` :
          selected?.message || "当前没有可退金额。"}
      </Typography.Paragraph>}
    {type === "ai_balance" ? <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
      赠送的余额不可退款。{AI_RECHARGE_REFUND_POLICY}
    </Typography.Paragraph> : null}
  </AdminDialog>;
}
