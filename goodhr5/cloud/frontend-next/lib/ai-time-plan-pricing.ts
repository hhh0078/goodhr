/** 文件作用：按后台真实套餐价格和天数计算日均价及相对包月优惠，不修改AI额度与扣费。 */
export type AITimePlanPrice = { id: string; price_cents: number; duration_days: number };
export type PublicTimePlan = AITimePlanPrice & { name: string };

/** validPrice 排除空值、非法价格及零天数，避免套餐展示NaN或误报优惠。 */
function validPrice(plan: AITimePlanPrice | null | undefined): plan is AITimePlanPrice {
  return Boolean(plan && Number.isSafeInteger(plan.price_cents) && plan.price_cents > 0
    && Number.isSafeInteger(plan.duration_days) && plan.duration_days > 0);
}

/** publicTimePlans 只保留可展示的套餐字段，区分读取异常与暂未上架，沿用后台顺序。 */
export function publicTimePlans(value: unknown): PublicTimePlan[] | null {
  if (!Array.isArray(value)) return null;
  const plans: PublicTimePlan[] = [];
  for (const plan of value) {
    if (plan?.enabled === false) continue;
    if (typeof plan?.id !== "string" || !plan.id.trim() || typeof plan.name !== "string" || !plan.name.trim()) return null;
    const name = plan.name.trim();
    if (!validPrice(plan)) return null;
    plans.push({ id: plan.id, name, price_cents: plan.price_cents, duration_days: plan.duration_days });
  }
  return plans;
}

/** timePlanRates 为官网和充值弹框统一计算日均价、相对包月优惠及最低日均价。 */
export function timePlanRates(plan: AITimePlanPrice, plans: AITimePlanPrice[]) {
  if (!validPrice(plan)) return { daily: "", discount: "", bestValue: false };
  const valid = (Array.isArray(plans) ? plans : []).filter(validPrice);
  const monthly = valid.find(item => item.id === "monthly") || valid.find(item => item.duration_days === 30);
  const dailyPrice = plan.price_cents / plan.duration_days;
  const saving = monthly && plan.duration_days > monthly.duration_days
    ? 100 * (1 - plan.price_cents * monthly.duration_days / (monthly.price_cents * plan.duration_days)) : 0;
  const bestValue = saving > 0 && valid.every(item => dailyPrice <= item.price_cents / item.duration_days);
  const daily = `约￥${(dailyPrice / 100).toFixed(2)}/天`;
  const discount = saving >= 0.1 ? `比包月省约${saving.toFixed(1).replace(/\.0$/, "")}%` : "";
  return { daily, discount, bestValue };
}

/** timePlanPricing 保持充值弹框原有的额度和价格说明。 */
export function timePlanPricing(plan: AITimePlanPrice, plans: AITimePlanPrice[]) {
  const { daily, discount, bestValue } = timePlanRates(plan, plans);
  return { description: ["额度无限", daily, discount].filter(Boolean).join(" · "), bestValue };
}
