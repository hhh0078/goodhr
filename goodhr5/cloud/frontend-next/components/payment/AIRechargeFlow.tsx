/** 本文件复用充值、支付前确认和微信二维码流程，供顶部余额胶囊与控制台共同使用。 */
"use client";
import { Button, Checkbox, Flex, Typography } from "antd";
import { useEffect, useRef, useState } from "react";
import AdminDialog from "@/components/admin/AdminDialog";
import AIRechargeDialog from "./AIRechargeDialog";
import AIWalletRecords from "./AIWalletRecords";
import PaymentRefundDialog from "./PaymentRefundDialog";
import { WechatPayDialog, wechatPaymentFromResponse, type WechatPaymentState } from "./WechatPayDialog";
import { cloudRequest, getToken, requirePaymentLocalAgent } from "@/lib/admin-api";
import { publicTimePlans, type PublicTimePlan } from "@/lib/ai-time-plan-pricing";
import { AI_RECHARGE_POLICY, AI_RECHARGE_REFUND_POLICY, defaultAIRechargeAmount, rechargeAmountCents, MIN_AI_RECHARGE_CENTS, MAX_AI_RECHARGE_CENTS } from "@/lib/ai-recharge";

type PendingRecharge = {
  owner: string;
  agreement: string[];
  title: string;
} & ({ mode: "time"; planID: string } | { mode: "balance"; amount: string });

/** AIRechargeFlow 保留现有支付校验和退款说明，重复点击不会创建多笔订单。 */
export default function AIRechargeFlow({ open, notice, initialPlan, wallet, agentBase, onClose, onPaid, notify, onModelSaved }: {
  open: boolean;
  notice?: string;
  initialPlan?: string;
  wallet: { recharge_promotions?: unknown; time_package?: { active?: boolean } };
  agentBase: string;
  onClose: () => void;
  onPaid: () => Promise<void>;
  notify: (message: string, severity?: "success" | "error" | "warning" | "info") => void;
  onModelSaved?: (config: Record<string, unknown>) => void;
}) {
  const [draft, setDraft] = useState<{ amount: string; custom: boolean } | null>(null);
  const [loading, setLoading] = useState(false);
  const [payment, setPayment] = useState<WechatPaymentState | null>(null);
  const [pending, setPending] = useState<PendingRecharge | null>(null);
  const [readingAgreement, setReadingAgreement] = useState(false);
  const [agreed, setAgreed] = useState(false);
  const [auxiliary, setAuxiliary] = useState<"refund" | "records" | null>(null);
  // 按量充值入口已隐藏，未选套餐时不能用默认余额金额下单。
  const [mode, setMode] = useState<"balance" | "time">("time");
  const [plans, setPlans] = useState<PublicTimePlan[]>([]);
  const [chosenPlan, setChosenPlan] = useState(initialPlan || "");
  // 官网预选或用户点过的套餐优先，避免返回弹框时替用户换单。
  const selectedPlan = chosenPlan || plans[1]?.id || plans[0]?.id || "";
  const [plansError, setPlansError] = useState("");
  const [plansLoading, setPlansLoading] = useState(true);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const owner = getToken();
    setPlansLoading(true); setPlansError(""); setPlans([]);
    void cloudRequest("/api/payment/time-plans", { signal: controller.signal }).then(data => {
      if (controller.signal.aborted || owner !== getToken()) return;
      const available = publicTimePlans(data?.plans);
      if (!available) throw new Error("套餐信息没读完整，请稍后再试。");
      setPlans(available);
    }).catch(cause => { if (!controller.signal.aborted && owner === getToken()) setPlansError(cause instanceof Error ? cause.message : "套餐暂时没读到。"); })
      .finally(() => { if (!controller.signal.aborted) setPlansLoading(false); });
    return () => controller.abort();
  }, [open]);
  const busy = useRef(false);
  const amount = draft?.amount ?? defaultAIRechargeAmount(wallet.recharge_promotions);
  /** requestPayment 核对充值选项和连接，打开本次订单独立的支付协议。 */
  async function requestPayment() {
    if (busy.current) return;
    const ownerToken = getToken();
    const cents = rechargeAmountCents(amount);
    if (mode === "balance" && (cents === null || cents < MIN_AI_RECHARGE_CENTS || cents > MAX_AI_RECHARGE_CENTS)) return notify("充值金额需在 1–1000 元之间，最多保留两位小数。", "warning");
    const plan = plans.find(item => item.id === selectedPlan);
    if (mode === "time" && !plan) return notify("请先选择一个可购买的套餐。", "warning");
    busy.current = true;
    setLoading(true);
    try {
      await requirePaymentLocalAgent(agentBase);
      if (!ownerToken || ownerToken !== getToken()) throw new Error("账号已变化，请重新打开充值弹框。");
      setReadingAgreement(false);
      setAgreed(false);
      if (mode === "time" && plan) {
        setPending({
          mode, owner: ownerToken, title: plan.name, planID: plan.id,
          agreement: [
            `${plan.name}，实付 ￥${(plan.price_cents / 100).toFixed(2)}，有效 ${plan.duration_days} 天。`,
            "套餐额度无限，AI 调用照常记账。可用额度不足时需联系作者补充后继续使用。",
            "续费延长有效期。套餐到期额度清零，按量充值余额保留。",
            "退款按本单实付金额和剩余整天折算。从支付时起，使用不足一天按一天算。每笔订单一次退完可退天数，退款后扣减对应天数。",
            "需要发票请联系作者处理。",
          ],
        });
      } else {
        setPending({
          mode: "balance", owner: ownerToken, title: "AI 余额充值", amount,
          agreement: [`本次实付 ￥${((cents ?? 0) / 100).toFixed(2)}。`, "AI 余额仅用于 GoodHR 内置 AI 调用。", AI_RECHARGE_POLICY, AI_RECHARGE_REFUND_POLICY, "需要开发票请联系作者处理，发票开出后该笔订单不支持退费。"],
        });
      }
    } catch (cause) { notify(cause instanceof Error ? cause.message : "支付准备失败，我们再试一次。", "error"); }
    finally { busy.current = false; setLoading(false); }
  }

  /** submitPayment 仅在本次协议已勾选时向服务器创建订单。 */
  async function submitPayment() {
    if (!pending || !agreed || busy.current) return;
    busy.current = true;
    setLoading(true);
    try {
      await requirePaymentLocalAgent(agentBase);
      if (pending.owner !== getToken()) throw new Error("账号已变化，请重新打开充值弹框。");
      const timePlan = pending.mode === "time";
      const data = await cloudRequest(timePlan ? "/api/payment/time-plan" : "/api/payment/ai-balance", {
        method: "POST", body: timePlan ? { plan_id: pending.planID } : { amount_yuan: pending.amount },
      });
      setPayment(wechatPaymentFromResponse(data, pending.title));
      setPending(null);
      onClose();
      notify("微信支付二维码准备好了，扫一下就行。", "success");
    } catch (cause) { notify(cause instanceof Error ? cause.message : "充值订单没创建成功，我们再试一次。", "error"); }
    finally { busy.current = false; setLoading(false); }
  }
  return <>
    <AIRechargeDialog notice={notice} mode={mode} customRecharge={draft?.custom ?? false} timePlans={plans} selectedPlan={selectedPlan}
      onPlanChange={id => { setChosenPlan(id); setMode("time"); }} plansError={plansError} plansLoading={plansLoading}
      activePackage={Boolean(wallet.time_package?.active)} open={open && !pending && !auxiliary}
      amount={amount} promotions={wallet.recharge_promotions} loading={loading}
      onAmountChange={(value, custom) => { setDraft({ amount: value, custom }); setMode("balance"); }}
      onClose={onClose} onConfirm={() => void requestPayment()} onModelSaved={onModelSaved}
      onRefund={() => setAuxiliary("refund")} onRecords={() => setAuxiliary("records")} />
    <AdminDialog open={open && pending !== null} title={readingAgreement ? "支付协议" : "支付前请确认"} maxWidth="xs"
      cancelText={readingAgreement ? "返回确认" : "我再想想"} confirmText="继续支付" confirmDisabled={!agreed} loading={loading}
      loadingText="正在创建订单" onClose={() => readingAgreement ? setReadingAgreement(false) : setPending(null)}
      onConfirm={readingAgreement ? undefined : () => void submitPayment()}>
      {readingAgreement ? pending?.agreement.map((paragraph, index) => (
        <Typography.Paragraph key={index}>{paragraph}</Typography.Paragraph>
      )) : <>
        <Typography.Paragraph strong>{pending?.agreement[0]}</Typography.Paragraph>
        <Typography.Paragraph>{pending?.agreement.slice(1).join("")}</Typography.Paragraph>
        <Flex align="center" wrap>
          <Checkbox aria-label="我已阅读并同意《支付协议》" checked={agreed} disabled={loading}
            onChange={(event) => setAgreed(event.target.checked)}>我已阅读并同意</Checkbox>
          <Button type="link" style={{ paddingInline: 0, textDecoration: "underline" }} disabled={loading}
            onClick={() => setReadingAgreement(true)}>《支付协议》</Button>
        </Flex>
      </>}
    </AdminDialog>
    {open && auxiliary === "refund" ? <PaymentRefundDialog initialType={wallet.time_package?.active ? "ai_time" : "ai_balance"}
      onClose={() => setAuxiliary(null)} onRefunded={onPaid} notify={notify} /> : null}
    {open && auxiliary === "records" ? <AdminDialog open title="消费记录" maxWidth="md" showCancel={false}
      onClose={() => setAuxiliary(null)}>
      <AIWalletRecords />
    </AdminDialog> : null}
    <WechatPayDialog payment={payment} onClose={() => setPayment(null)} onPaid={async () => { setPayment(null); notify("支付成功，额度和有效期已更新。", "success"); await onPaid(); }} />
  </>;
}
