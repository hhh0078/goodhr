/** 本文件按后台配置展示注册赠送的体验套餐和当前在售的订阅套餐。 */
import ArrowRightOutlined from "@ant-design/icons/lib/icons/ArrowRightOutlined";
import GiftOutlined from "@ant-design/icons/lib/icons/GiftOutlined";
import FileSearchOutlined from "@ant-design/icons/lib/icons/FileSearchOutlined";
import RobotOutlined from "@ant-design/icons/lib/icons/RobotOutlined";
import ClockCircleOutlined from "@ant-design/icons/lib/icons/ClockCircleOutlined";
import type { Metadata } from "next";
import Link from "next/link";
import MarketingShell from "@/components/MarketingShell";
import StructuredData from "@/components/StructuredData";
import { getPublicPricing } from "@/lib/public-data";
import { timePlanRates } from "@/lib/ai-time-plan-pricing";
import { AUTO_REPLY_RELEASE_NOTICE } from "@/lib/recruitment-platforms";
import { absoluteURL, createPageMetadata } from "@/lib/seo";

export const metadata: Metadata = createPageMetadata({
  title: "GoodHR 价格与订阅套餐 - 注册免费试用",
  description: "查看 GoodHR 新用户注册赠送的体验套餐、在售套餐价格和有效期。先试用 AI 简历筛选，再按招聘周期选择套餐。",
  path: "/pricing",
  keywords: ["GoodHR价格", "招聘软件免费试用", "AI筛选简历费用", "GoodHR订阅套餐"],
});

/** PricingPage 使用本次读取的价格生成页面与搜索摘要，未读取到的赠礼不作承诺。 */
export default async function PricingPage() {
  const { plans, signupTrialDays, greetingLimit } = await getPublicPricing();
  const title = signupTrialDays ? `注册即送 ${signupTrialDays} 天体验套餐` : "注册免费试用";
  const freeMessage = greetingLimit ? `每天可打 ${greetingLimit} 个招呼` : "每天可免费打招呼";
  const description = signupTrialDays
    ? "体验期内打招呼不限次数。用得顺手，再按招聘周期选套餐。"
    : "先试试 AI 简历筛选，用得顺手再按招聘周期选套餐。";
  return <>
    <StructuredData data={{
      "@context": "https://schema.org", "@type": "WebPage", name: "GoodHR 价格与订阅套餐",
      url: absoluteURL("/pricing"), description: `免费版${freeMessage}。${title}。${description}`,
      ...(plans?.length ? { mainEntity: {
        "@type": "OfferCatalog", name: "GoodHR 订阅套餐",
        itemListElement: [{ "@type": "Offer", name: "免费版", price: "0", priceCurrency: "CNY", description: freeMessage, url: absoluteURL("/pricing") }, ...plans.map(plan => ({
          "@type": "Offer", name: `${plan.name}（${plan.duration_days} 天）`,
          price: (plan.price_cents / 100).toFixed(2), priceCurrency: "CNY", url: absoluteURL("/pricing"),
        }))],
      } } : {}),
    }} />
    <MarketingShell showIntro={false} eyebrow="免费试用 · 订阅套餐" title={title} description={description}>
      <section className="public-container public-pricing-copy" aria-labelledby="pricing-plans">
        <header className="public-pricing-heading">
          <h1 className="public-text" id="pricing-plans">订阅套餐</h1>
          <div className="public-pricing-gift">
            {signupTrialDays ? <span><GiftOutlined aria-hidden="true" /> 注册即送 <b>{signupTrialDays} 天</b> 体验套餐</span> : null}
            <Link href="/login">注册免费试用 <ArrowRightOutlined aria-hidden="true" /></Link>
          </div>
        </header>
          <ul className="public-time-plans">
            <li className="public-plan-free">
              <div className="public-plan-heading"><h2>免费版</h2></div>
              <div className="public-plan-duration">{greetingLimit ? <><strong>{greetingLimit}</strong> 个/天</> : "免费使用"}</div>
              <div className="public-plan-price"><strong><small>￥</small>0</strong><span>无需订阅</span></div>
              <Link className="public-plan-buy" href="/login">免费开始 <ArrowRightOutlined aria-hidden="true" /></Link>
              <div className="public-plan-features">
                <span><RobotOutlined aria-hidden="true" />{freeMessage}</span>
                <span><FileSearchOutlined aria-hidden="true" />关键词筛选与本地 OCR</span>
                <span><ClockCircleOutlined aria-hidden="true" />每天零点恢复额度</span>
              </div>
            </li>
            {plans?.map(plan => {
              const { daily, discount, bestValue } = timePlanRates(plan, plans);
              const next = `/admin/positions?time_plan=${encodeURIComponent(plan.id)}`;
              return (
                <li key={plan.id} className={bestValue ? "public-plan-featured" : undefined}>
                  <div className="public-plan-heading">
                    <h2>{plan.name}</h2>
                    {bestValue ? <span>日均最低</span> : null}
                  </div>
                  <div className="public-plan-duration"><strong>{plan.duration_days}</strong> 天</div>
                  <div className="public-plan-price">
                    <strong><small>￥</small>{(plan.price_cents / 100).toFixed(2)}</strong>
                    <span>{daily}</span>
                  </div>
                  <Link className="public-plan-buy" href={`/login?next=${encodeURIComponent(next)}`} prefetch={false}
                    aria-label={`订阅${plan.name}，${plan.duration_days} 天`}>
                    订阅 {plan.duration_days} 天 <ArrowRightOutlined aria-hidden="true" />
                  </Link>
                  <div className="public-plan-features">
                    <span><FileSearchOutlined aria-hidden="true" />AI 简历筛选与分析</span>
                    <span><RobotOutlined aria-hidden="true" />打招呼无每日上限</span>
                    <span><ClockCircleOutlined aria-hidden="true" />续费可延长有效期</span>
                  </div>
                  {discount ? <span className="public-plan-discount">{discount}</span> : null}
                </li>
              );
            })}
          </ul>
        {!plans?.length && (
          <p className="public-text" role="status">{plans
            ? "暂时没有在售套餐，可以先注册试用。"
            : <>套餐价格暂时没读到，<a href="/pricing">刷新再试</a>。</>}</p>
        )}
        <div className="public-pricing-details">
          <p>同一账号的所有岗位和平台共用次数。只在启动时检查，已开始的任务可以跑完。会员有效或 AI 余额超过 5 元，打招呼不限次数。</p>
          <p>套餐可按剩余整天申请退款，已使用不足一天按一天计算。</p>
          <Link href="/download">下载试用 <ArrowRightOutlined aria-hidden="true" /></Link>
        </div>
        <p className="public-release-notice">{AUTO_REPLY_RELEASE_NOTICE}</p>
      </section>
    </MarketingShell>
  </>;
}

// 旧会员套餐展示暂时停用，原页面代码逐行注释留档，保留以后恢复时需要的套餐与对比逻辑。
// /** 本文件负责官网产品定价页及版本对比内容。 */
//
// import CheckRoundedIcon from "@ant-design/icons/lib/icons/CheckOutlined";
// import CloseRoundedIcon from "@ant-design/icons/lib/icons/CloseOutlined";
// import Button from "antd/es/button";
// import type { Metadata } from "next";
// import MarketingShell from "@/components/MarketingShell";
// import StructuredData from "@/components/StructuredData";
// import { getPublicPlans, type PublicPlanData } from "@/lib/public-data";
// import { AUTO_REPLY_RELEASE_NOTICE } from "@/lib/recruitment-platforms";
// import { absoluteURL, createPageMetadata } from "@/lib/seo";
//
// export const metadata: Metadata = createPageMetadata({
//   title: "GoodHR价格与免费版 - 招聘自动化和AI筛选套餐",
//   description:
//     "GoodHR 关键词筛选、基础招聘岗位运行和自动打招呼可免费使用，AI筛选与详情分析按方案订阅。招聘消息自动回复仍在开发验证，功能开放以正式版本为准。",
//   path: "/pricing",
//   keywords: [
//     "免费招聘自动化工具",
//     "免费自动打招呼软件",
//     "AI招聘软件价格",
//     "猎头软件价格",
//   ],
// });
//
// const comparisons = [
//   ["关键词筛选", true, true, true],
//   ["平台账号与本地程序", true, true, true],
//   ["基础岗位运行和打招呼", true, true, true],
//   ["AI 候选人筛选", false, true, true],
//   ["AI 详情分析", false, true, true],
//   ["自动回复（开发验证中）", false, false, true],
// ] as const;
//
// /** PricingPage 展示免费版、Plus 基础版和 Max 全能版。 */
// export default async function PricingPage() {
//   const remotePlans = await getPublicPlans();
//   const plans = [...remotePlans];
//   return (
//     <>
//       <StructuredData
//         data={{
//           "@context": "https://schema.org",
//           "@type": "Product",
//           name: "GoodHR AI招聘助手",
//           url: absoluteURL("/pricing"),
//           description: "多平台招聘自动筛选、自动打招呼、AI分析和简历管理工具。",
//           offers: plans.map((plan) => ({
//             "@type": "Offer",
//             name: plan.name,
//             price: finalPrice(plan),
//             priceCurrency: "CNY",
//             availability: "https://schema.org/InStock",
//             url: absoluteURL("/pricing"),
//           })),
//         }}
//       />
//       <MarketingShell
//         eyebrow="永久免费 + Plus + Max"
//         title="基础招聘免费用，按需选择 AI 能力"
//         description="关键词筛选和基础打招呼可以免费用，AI 筛选与详情分析按会员方案开放。先看当前能用的功能，再选适合自己的方案。"
//       >
//         <section className="public-pricing-3">
//           <div className="public-container">
//             <p className="public-release-notice">{AUTO_REPLY_RELEASE_NOTICE}</p>
//             <div className="public-pricing-5">
//               {plans.map((plan) => (
//                 <div
//                   key={plan.id}
//                   style={
//                     {
//                       "--public-pricing-6-0":
//                         plan.memberType === "max"
//                           ? "var(--goodhr-primary, #159a62)"
//                           : "var(--goodhr-border, #dce5e0)",
//                       "--public-pricing-6-1":
//                         plan.memberType === "max"
//                           ? "0 18px 48px rgba(21,154,98,.12)"
//                           : "none",
//                     } as import("react").CSSProperties
//                   }
//                   className="public-panel public-pricing-6"
//                 >
//                   <h2 className="public-text public-pricing-7">{plan.name}</h2>
//                   <div className="public-pricing-8">
//                     <p className="public-text public-pricing-9">
//                       ￥{finalPrice(plan)}
//                     </p>
//                     <p className="public-text public-pricing-10">
//                       {planUnit(plan)}
//                     </p>
//                   </div>
//                   {plan.discountAmount > 0 ? (
//                     <p className="public-text public-pricing-11">
//                       原价 ￥{plan.originalPrice}
//                     </p>
//                   ) : null}
//                   <p className="public-text public-pricing-12">
//                     {plan.description}
//                   </p>
//                   <div className="public-pricing-13">
//                     {plan.features.map((feature) => (
//                       <div key={feature} className="public-pricing-14">
//                         <CheckRoundedIcon
//                           className="public-pricing-15"
//                           aria-hidden="true"
//                         />
//                         <p className="public-text">{feature.includes("自动回复") ? `${feature}（开发验证中）` : feature}</p>
//                       </div>
//                     ))}
//                   </div>
//                   <Button
//                     href="/login"
//                     type={plan.memberType === "max" ? "primary" : "default"}
//                     block
//                     className="public-pricing-17"
//                   >
//                     立即使用
//                   </Button>
//                 </div>
//               ))}
//             </div>
//             <div className="public-pricing-18">
//               <h2 className="public-text public-pricing-19">版本功能对比</h2>
//               <div className="public-pricing-20">
//                 <div className="public-pricing-21">
//                   <p className="public-text">功能</p>
//                   <p className="public-text public-pricing-23">免费</p>
//                   <p className="public-text public-pricing-24">Plus</p>
//                   <p className="public-text public-pricing-25">Max</p>
//                 </div>
//                 {comparisons.map(([name, free, plus, max]) => (
//                   <div key={name} className="public-pricing-26">
//                     <p className="public-text">{name}</p>
//                     <div
//                       className="public-pricing-28"
//                       role="img"
//                       aria-label={free ? "包含" : "不包含"}
//                     >
//                       {free ? (
//                         <CheckRoundedIcon
//                           className="public-pricing-29"
//                           aria-hidden="true"
//                         />
//                       ) : (
//                         <CloseRoundedIcon
//                           className="public-pricing-30"
//                           aria-hidden="true"
//                         />
//                       )}
//                     </div>
//                     <div
//                       className="public-pricing-31"
//                       role="img"
//                       aria-label={plus ? "包含" : "不包含"}
//                     >
//                       {plus ? (
//                         <CheckRoundedIcon
//                           className="public-pricing-32"
//                           aria-hidden="true"
//                         />
//                       ) : (
//                         <CloseRoundedIcon
//                           className="public-pricing-33"
//                           aria-hidden="true"
//                         />
//                       )}
//                     </div>
//                     <div
//                       className="public-pricing-34"
//                       role="img"
//                       aria-label={max ? "包含" : "不包含"}
//                     >
//                       {max ? (
//                         <CheckRoundedIcon
//                           className="public-pricing-35"
//                           aria-hidden="true"
//                         />
//                       ) : (
//                         <CloseRoundedIcon
//                           className="public-pricing-36"
//                           aria-hidden="true"
//                         />
//                       )}
//                     </div>
//                   </div>
//                 ))}
//               </div>
//             </div>
//           </div>
//         </section>
//       </MarketingShell>
//     </>
//   );
// }
//
// /** freePlan 返回官网固定展示的免费版本。 */
// function freePlan(): PublicPlanData {
//   return {
//     id: "free",
//     name: "永久免费版",
//     memberType: "free",
//     durationDays: 0,
//     originalPrice: 0,
//     discountAmount: 0,
//     allowAutoReply: false,
//     description: "适合先用关键词规则跑通招聘流程。",
//     features: ["关键词筛选", "基础岗位运行", "平台账号管理", "自动打招呼"],
//   };
// }
//
// /** finalPrice 计算套餐优惠后的展示价格。 */
// function finalPrice(plan: PublicPlanData) {
//   return Math.max(0, plan.originalPrice - plan.discountAmount);
// }
//
// /** planUnit 根据套餐天数返回简短计价单位。 */
// function planUnit(plan: PublicPlanData) {
//   if (!plan.durationDays) return "长期免费";
//   if (plan.durationDays >= 365) return "元 / 年";
//   if (plan.durationDays >= 90) return "元 / 季";
//   return "元 / 月";
// }
