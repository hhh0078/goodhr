/** 本文件统一解析每日招呼配置、校验后台编辑内容并读取启动提示。 */
export const DEFAULT_GREETING_LIMIT = 50;

/** validGreetingLimit 防止非整数、空值或负数意外解锁免费额度。 */
export function validGreetingLimit(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value > 0 && value <= 2147483647;
}

/** greetingConfig 只接收配置对象，避免编辑时覆盖格式有误的原始草稿。 */
export function greetingConfig(draft: string): Record<string, unknown> | null {
  try {
    const value = JSON.parse(draft);
    return value && typeof value === "object" && !Array.isArray(value) ? value : null;
  } catch {
    return null;
  }
}

/** validateGreetingLimit 校验显式填入的上限，历史配置没有此字段时沿用服务端缺省值。 */
export function validateGreetingLimit(draft: string): string {
  const config = greetingConfig(draft);
  if (!config) return "公共配置需要是 JSON 对象";
  return config.free_daily_greet_limit === undefined || validGreetingLimit(config.free_daily_greet_limit)
    ? "" : "每日打招呼上限请填写正整数";
}

/** greetingNotice 仅展示当前账号的有效额度提醒，会员不显示免费版文案。 */
export function greetingNotice(value: unknown) {
  const quota = value as { ok?: boolean; unlimited?: boolean; remaining?: number; message?: string } | null;
  if (quota?.ok !== true || quota.unlimited === true || typeof quota.message !== "string" ||
      !Number.isInteger(quota.remaining) || (quota.remaining ?? -1) < 0) return null;
  return { exhausted: quota.remaining === 0, message: quota.message };
}
