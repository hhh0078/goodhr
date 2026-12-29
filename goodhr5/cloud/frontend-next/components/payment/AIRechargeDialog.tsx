/** 本文件提供控制台和会员页共用的 AI 余额充值及活动选择弹框。 */
"use client";
import { Alert, Button, Flex, Form, InputNumber, Radio, Typography } from "antd";
import { useId, useState } from "react";
import RechargeAIModel from "./RechargeAIModel";
import AdminDialog from "@/components/admin/AdminDialog";
import ChoiceCards from "@/components/admin/ChoiceCards";
import { timePlanRates, type PublicTimePlan } from "@/lib/ai-time-plan-pricing";
import styles from "./AIRechargeDialog.module.css";
import {
  MIN_AI_RECHARGE_CENTS,
  MAX_AI_RECHARGE_CENTS,
  normalizeAIRechargePromotions,
  rechargeAmountCents,
  rechargeYuanLabel,
} from "@/lib/ai-recharge";

/** AIRechargeDialog 展示订阅套餐，选中套餐后可进入支付。 */
export default function AIRechargeDialog({
  open, notice, amount, promotions, loading, onAmountChange, onClose, onConfirm, onModelSaved, onRefund, onRecords,
  mode, customRecharge, timePlans, selectedPlan, onPlanChange, plansError, plansLoading, activePackage,
}: {
  mode: "balance" | "time";
  customRecharge: boolean;
  timePlans: PublicTimePlan[];
  selectedPlan: string;
  onPlanChange: (id: string) => void;
  plansError: string;
  plansLoading: boolean;
  activePackage: boolean;
  open: boolean;
  notice?: string;
  amount: string;
  promotions: unknown;
  loading: boolean;
  onAmountChange: (amount: string, custom: boolean) => void;
  onClose: () => void;
  onConfirm: () => void;
  onRefund: () => void;
  onRecords: () => void;
  onModelSaved?: (config: Record<string, unknown>) => void;
}) {
  const amountID = useId();
  const [modelSaving, setModelSaving] = useState(false);
  const activities = normalizeAIRechargePromotions(promotions);
  const cents = rechargeAmountCents(amount);
  const balanceSelected = mode === "balance";
  const customSelected = customRecharge || !activities.some(item => item.amount_cents === cents);
  return (
    <AdminDialog
      open={open}
      title="购买套餐 / 充值"
      maxWidth="xs"
      cancelText="先等等"
      confirmText="去支付"
      confirmClassName={styles.pay}
      loadingText="下单中"
      loading={loading || modelSaving}
      confirmDisabled={modelSaving || (mode === "time" ? plansLoading || !timePlans.some(plan => plan.id === selectedPlan) : cents === null || cents < MIN_AI_RECHARGE_CENTS || cents > MAX_AI_RECHARGE_CENTS)}
      onClose={onClose}
      onConfirm={onConfirm}
    >
      <Flex vertical gap={12}>
        {notice ? <Typography.Text role="alert" type="danger" strong>{notice}</Typography.Text> : null}
        {/* 暂停按量充值，保留固定档位和自定义金额，方便后续恢复。
        <div>
          <ChoiceCards
            label="按量充值"
            compact
            value={balanceSelected ? (customSelected ? "custom" : String(cents)) : ""}
            readOnly={loading}
            options={[
              ...activities.map((item) => ({
                value: String(item.amount_cents),
                label: `充值 ${rechargeYuanLabel(item.amount_cents)} 元`,
                description: `赠送 ${rechargeYuanLabel(item.bonus_cents)} 元`,
              })),
              { value: "custom", label: "自定义金额", description: "自由填写" },
            ]}
            onChange={(value) => {
              if (value === "custom") onAmountChange(customSelected ? amount : "", true);
              else onAmountChange((Number(value) / 100).toFixed(2), false);
            }}
          />
          {balanceSelected && customSelected ? (
            <Form.Item layout="vertical" htmlFor={amountID} label="充值金额（元）" style={{ margin: "8px 0 0" }}>
              <InputNumber
                id={amountID}
                value={amount ? Number(amount) : null}
                onChange={value => onAmountChange(value === null ? "" : String(value), true)}
                min={MIN_AI_RECHARGE_CENTS / 100}
                max={MAX_AI_RECHARGE_CENTS / 100}
                precision={2}
                step={1}
                prefix="￥"
                disabled={loading}
                style={{ width: "100%" }}
              />
            </Form.Item>
          ) : null}
          {balanceSelected && activePackage ? <Alert type="info" showIcon title="套餐有效期内优先使用套餐额度；按量充值余额会保留，套餐到期后使用。套餐额度不足请联系作者补充。" style={{ marginTop: 8 }} /> : null}
        </div>
        */}
        <div>
          <Flex justify="space-between" align="center" style={{ marginBottom: 8 }}>
            <Typography.Text>订阅套餐</Typography.Text>
            {timePlans.length > 0 && <span className={styles.allowance}>额度无限</span>}
          </Flex>
          {timePlans.length ? (
            <Radio.Group aria-label="订阅套餐" className="goodhr-choice-grid goodhr-choice-compact goodhr-time-plans"
              value={balanceSelected ? "" : selectedPlan} disabled={loading || plansLoading}
              onChange={event => onPlanChange(event.target.value)}>
              {timePlans.map(plan => {
                const { daily, discount, bestValue } = timePlanRates(plan, timePlans);
                const price = (plan.price_cents / 100).toFixed(2);
                return <Radio key={plan.id} value={plan.id} className={styles.plan}
                  aria-label={`${plan.duration_days} 天${plan.name} · ￥${price}，${daily} ${discount}`}>
                  <span className={styles.card}>
                    <span className={styles.duration}><strong>{plan.duration_days}</strong>天</span>
                    <span className={styles.summary}>
                      <span className={styles.row}>
                        <span className={styles.name}>{plan.name}{bestValue && <span className={styles.badge}>日均最低</span>}</span>
                        <strong className={styles.cost}><small>￥</small>{price}</strong>
                      </span>
                      <span className={styles.row}>
                        <span className={styles.daily}>{daily}</span>
                        {discount && <span className={styles.discount}>{discount}</span>}
                      </span>
                    </span>
                  </span>
                </Radio>;
              })}
            </Radio.Group>
          ) : (
            plansError
              ? <Alert type="error" showIcon title={plansError} />
              : <Typography.Text type="secondary" role="status">{plansLoading ? "正在读取套餐…" : "暂时没有可购买的套餐。"}</Typography.Text>
          )}
        </div>
        {open ? <RechargeAIModel onBusyChange={setModelSaving} onSaved={onModelSaved} /> : null}
      </Flex>
      <Flex align="center" justify="space-between" wrap gap={8} style={{ marginTop: 8 }}>
        {balanceSelected ? (
          <Typography.Text type="secondary">充值后随时可退。</Typography.Text>
        ) : (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            不好用，随时可按剩余时间退款。<br />
            可开发票，开票后无法退款。
          </Typography.Text>
        )}
        <Flex gap={12} style={{ marginInlineStart: "auto" }}>
          <Button type="link" style={{ paddingInline: 0 }} disabled={loading || modelSaving} onClick={onRefund}>退款</Button>
          <Button type="link" style={{ paddingInline: 0 }} disabled={loading || modelSaving} onClick={onRecords}>消费记录</Button>
        </Flex>
      </Flex>
    </AdminDialog>
  );
}
