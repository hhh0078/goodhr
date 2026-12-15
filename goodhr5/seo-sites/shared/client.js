/** 文件作用：复用现有官网的公开定价方法，处理菜单、模板预览与复制。 */
import { getPublicPricing } from "../../cloud/frontend-next/lib/public-data.ts";
import { timePlanRates } from "../../cloud/frontend-next/lib/ai-time-plan-pricing.ts";
import { goodhr } from "./catalog.mjs";

const menu = document.querySelector("#menu");
const nav = document.querySelector("#nav");

/** setMenu 在小屏幕同步控制导航可见性和辅助阅读状态。 */
function setMenu(open) {
  menu.setAttribute("aria-expanded",String(open));
  menu.setAttribute("aria-label",open?"收起导航":"展开导航");
  nav.classList.toggle("open",open);
}
menu.addEventListener("click",()=>setMenu(!nav.classList.contains("open")));
document.addEventListener("click",event=>{
  if (!menu.contains(event.target)) setMenu(false);
});
document.addEventListener("keydown",event=>{
  if (event.key==="Escape" && nav.classList.contains("open")) {
    setMenu(false);
    menu.focus();
  }
});

/** markLocation 在使用页内锚点及前进后退时更新选中项。 */
function markLocation() {
  const current=location.pathname.startsWith("/guides/") ? "/guides/" : location.pathname + location.hash;
  for (const a of nav.querySelectorAll("a")) {
    if (a.getAttribute("href")===current) a.setAttribute("aria-current","page");
    else a.removeAttribute("aria-current");
  }
}
markLocation();
window.addEventListener("hashchange",markLocation);

/** initTool 模板只读取当前页面中的输入，留空时明确提示待补充。 */
function initTool(output) {
  const inputs=Array.from(document.querySelectorAll(".tool input"));
  const status=document.querySelector("#status");
  /** refresh 按用户输入填充模板，纯文本输出避免解释为 HTML。 */
  function refresh() {
    output.value=output.dataset.format.replace(/\{(\d+)\}/g,(_,i)=>inputs[i].value.trim()||"【待补充】");
    status.textContent="";
  }
  inputs.forEach(input=>input.addEventListener("input",refresh));
  document.querySelector("#reset").addEventListener("click",()=>{
    inputs.forEach(input=>{input.value=input.defaultValue;});
    refresh();
  });
  document.querySelector("#copy").addEventListener("click",async()=>{
    if(!output.value.trim()) {status.textContent="草稿还是空的，可以先恢复示例。";return;}
    try {
      await navigator.clipboard.writeText(output.value);
      status.textContent="已复制，请核对内容后再使用。";
    } catch {
      output.select();
      status.textContent="草稿已选中，请用系统菜单复制。";
    }
  });
}
const output=document.querySelector("#output");
if (output) initTool(output);

/** element 以纯文本渲染接口数据，避免外部内容成为页面标记。 */
function element(tag,text) {
  const node=document.createElement(tag);
  node.textContent=text;
  return node;
}

/** planCard 将订阅请求交给同一个主站登录与支付流程，本站不收款。 */
function planCard(plan,plans) {
  const card=element("div","");
  const {daily,discount,bestValue}=timePlanRates(plan,plans);
  const link=element("a",`订阅 ${plan.duration_days} 天 →`);
  const next=`/admin/positions?time_plan=${encodeURIComponent(plan.id)}`;
  link.href=`${goodhr}/login?next=${encodeURIComponent(next)}`;
  link.className="button "+(bestValue?"primary":"outline");
  if (bestValue) card.className="best";
  card.append(element("h3",plan.name),element("strong",`¥${(plan.price_cents/100).toFixed(2)}`),
    element("p",daily),element("small",discount),link);
  return card;
}

/** loadPricing 使用主站在售套餐与注册赠金。读取失败时清空旧价并保留重试及主站入口。 */
async function loadPricing() {
  const list=document.querySelector("#plans");
  const rate=document.querySelector("[data-rate]");
  const bonus=document.querySelector("[data-bonus]");
  if (!list) return;
  list.replaceChildren(element("p","正在读取 GoodHR 套餐…"));
  if (rate) rate.textContent="查看套餐与试用说明";
  bonus.textContent="用已有的 GoodHR 账号即可登录，套餐和余额与主站共用。";
  const {plans,signupBonus}=await getPublicPricing();
  if(signupBonus) bonus.textContent=`新用户注册即送 ${signupBonus} 元 AI 余额，已有账号可以直接登录。`;
  if (!plans?.length) {
    const retry=element("button","重新读取");
    retry.className="text-link";
    retry.addEventListener("click",loadPricing);
    list.replaceChildren(element("p",plans?"暂无在售套餐，可以先登录试用。":"暂时没读到价格，可以稍后重试或查看主站。"),retry);
    return;
  }
  list.replaceChildren(...plans.map(plan=>planCard(plan,plans)));
  const yearly=plans.find(plan=>plan.duration_days===365 && plan.id==="yearly");
  if (rate && yearly) {
    const amount=yearly.price_cents/100/yearly.duration_days;
    if (amount < 0.01) return;
    const price=Number(amount.toFixed(2));
    const reason=document.body.classList.contains("lietou")
      ? "，把时间留给好人选" : "，查看套餐详情";
    rate.replaceChildren(element("strong",`年付每天约 ${price} 元`),reason);
  }
}
loadPricing();
window.addEventListener("pageshow",event=>{if (event.persisted) loadPricing();});
