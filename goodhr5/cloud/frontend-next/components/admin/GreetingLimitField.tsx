/** 本文件负责在公共系统配置里单独调整未订阅账号的每日招呼上限。 */
"use client";
import { Flex, InputNumber, Typography } from "antd";
import { DEFAULT_GREETING_LIMIT, greetingConfig } from "@/lib/greeting-quota";

/** GreetingLimitField 只更新一个配置字段，保留注册赠送、AI 和所有其他配置。 */
export default function GreetingLimitField({ value, onChange, disabled }: {
  value: string;
  onChange: (draft: string) => void;
  disabled: boolean;
}) {
  const config = greetingConfig(value);
  const current = config?.free_daily_greet_limit;
  return (
    <Flex vertical gap={4} style={{ marginBottom: 12 }}>
      <Flex align="center" wrap gap={8}>
        <label htmlFor="free-daily-greet-limit">未订阅用户每日打招呼上限</label>
        <InputNumber id="free-daily-greet-limit" min={1} max={2147483647} step={1} suffix="个"
          style={{ width: 124 }} disabled={!config || disabled}
          value={current === undefined ? DEFAULT_GREETING_LIMIT : typeof current === "number" ? current : null}
          onChange={next => {
            if (config) onChange(JSON.stringify({ ...config, free_daily_greet_limit: next }, null, 2));
          }} />
      </Flex>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        同一账号的所有岗位和平台共用，每天北京时间零点重置。充值不解除上限，任意会员有效即可解除。
      </Typography.Text>
    </Flex>
  );
}
