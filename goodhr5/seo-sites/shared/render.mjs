/** 文件作用：将每个平台的招聘指南、模板和定价入口渲染为无需脚本也能阅读的独立 HTML。 */
import { generateJsonLdTags, generateLlmsTxtDiscoveryLink } from "@agentmarkup/core";
import { goodhr } from "./catalog.mjs";
import { icon } from "./icons.mjs";

/** escape 防止正文里的标点与引号破坏 HTML 属性或文字结构。 */
export function escape(text) {
  return String(text).replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll(">","&gt;").replaceAll('"',"&quot;");
}

/** brand 提供始终返回当前独立站的 GoodHR 品牌入口。 */
function brand(s) {
  return `<a class="brand" href="/"><img src="/img/goodhr.png" alt="" width="40" height="40">GoodHR<span>${s.label}</span></a>`;
}

/** header 提供桌面与移动端通用导航，登录由 GoodHR 处理。 */
function header(s,p) {
  const nav = [["/","首页"],["/#features","产品功能"],["/guides/","实战指南"],["/tool/","免费工具"],["/pricing/","价格"],["/#faq","常见问题"]];
  const current = p.guide ? "/guides/" : p.path;
  return `<header><div class="wrap bar">${brand(s)}
    <nav id="nav" aria-label="主导航">${nav.map(([path,text])=>`<a href="${path}"${path===current?' aria-current="page"':""}>${text}</a>`).join("")}</nav>
    <a class="button admin" href="${goodhr}/login">进入后台 ${icon("out")}</a>
    <button id="menu" aria-label="展开导航" aria-controls="nav" aria-expanded="false">${icon("menu")}${icon("close")}</button>
  </div></header>`;
}

/** footer 标明工具归属、平台关系和可直接使用的官方服务入口。 */
function footer(s) {
  return `<footer><div class="wrap"><div class="footer-nav">${brand(s)}
    <a href="/about/">关于本站</a><a href="${goodhr}/">GoodHR 官网</a><a href="${goodhr}/download">软件下载</a><a href="${goodhr}/videos">视频教程</a><a href="${goodhr}/contact">联系作者</a>
    </div><p>GoodHR 是独立的第三方招聘工具。本页提及${s.platform}仅用于说明适配场景，与平台无官方隶属关系。请在授权范围内使用。</p></div></footer>`;
}

/** trail 在内页提供真实可回退的层级链接。 */
function trail(s,p) {
  const list = [["/","首页"]];
  if (p.guide) list.push(["/guides/",s.focus]);
  list.push([p.path, p.guide?.name || ({about:"关于本站",tool:s.tool.name,pricing:"价格",guides:s.focus})[p.kind]]);
  return list;
}

/** crumbs 输出与搜索路径一致的面包屑。 */
function crumbs(s,p) {
  const items = trail(s,p);
  return `<nav class="crumbs" aria-label="当前位置">${items.map(([path,name],i)=>i===items.length-1 ? name : `<a href="${path}">${name}</a>`).join(" / ")}</nav>`;
}

/** schemas 让产品、问答和文章的结构化说明与对应的可见内容同源。 */
function schemas(s,p,pricing) {
  const url = s.origin+p.path;
  const publisher = {"@type":"Organization","@id":goodhr+"/#publisher",name:"GoodHR",url:goodhr,logo:goodhr+"/brand/goodhr-icon-192.png",contactPoint:{"@type":"ContactPoint",contactType:"customer support",url:goodhr+"/contact",availableLanguage:"zh-CN"}};
  const common = {url, name:p.title, description:p.description,inLanguage:"zh-CN",publisher};
  const offers = pricing?.plans?.map(plan=>({
    "@type":"Offer", name:plan.name+"（"+plan.duration_days+" 天）",
    price:plan.amount, priceCurrency:"CNY", url:s.origin+"/pricing/"
  }));
  const data = [{"@type": p.guide ? "Article" : p.kind==="guides" ? "CollectionPage" : "WebPage",...common,keywords:p.terms.join("、"),
    ...(p.kind==="pricing" && offers?.length ? {mainEntity:{"@type":"OfferCatalog",name:"GoodHR 订阅套餐",itemListElement:offers}} : {}),
    ...(p.guide ? {headline:p.title,datePublished:"2026-12-15",image:s.origin+"/img/hero.webp",author:publisher,articleBody:p.guide.steps.map(item=>item.join(" ")).join("\n")} : {})}];
  if (p.kind==="home") data.push(
    publisher,
    {"@type":"WebSite",url,name:s.name+" · GoodHR",publisher:{"@id":publisher["@id"]}},
    {"@type":"SoftwareApplication","@id":goodhr+"/#software",name:"GoodHR",url:goodhr,publisher:{"@id":publisher["@id"]},description:s.description,applicationCategory:"BusinessApplication",operatingSystem:"Windows, macOS",featureList:s.guides.slice(0,4).map(g=>g.name),downloadUrl:goodhr+"/download",...(offers?.length ? {offers} : {})}
  );
  else data.push({"@type":"BreadcrumbList",itemListElement:trail(s,p).map(([path,name],i)=>({"@type":"ListItem",position:i+1,name,item:s.origin+path}))});
  const questions=p.kind==="home" ? s.faq : p.guide?.questions;
  if (questions?.length) data.push({"@type":"FAQPage",mainEntity:questions.map(([name,text],i)=>({
    "@type":"Question",name,url:url+"#question-"+(i+1),acceptedAnswer:{"@type":"Answer",text}
  }))});
  return generateJsonLdTags(data.map(node=>({"@context":"https://schema.org",...node})));
}

/** hero 根据平台独有工作场景呈现首屏，日均价取自本轮服务端快照。 */
function hero(s,pricing) {
  return `<section class="hero"><div class="wrap hero-inner">
    <div class="pitch">
      <div class="eyebrow"><img src="/img/${s.logo}" width="24" height="24" alt="">${s.audience}</div>
      <div class="headline"><h1>${s.name}</h1>${s.headline[0]}<em>${s.headline[1]}<svg viewBox="0 0 210 20" preserveAspectRatio="none" aria-hidden="true"><path d="M4 15Q84 -1 205 8M29 18Q105 8 184 14" fill="none" stroke="currentColor" stroke-width="5" stroke-linecap="round"/></svg></em></div>
      <p>${s.description}</p>
      <div class="actions"><a class="button primary" href="${goodhr}/login">免费试用 ${icon("arrow")}</a>
      <a class="button outline" href="${goodhr}/download">${icon("download")} 下载客户端</a></div>
      <a class="daily" href="/pricing/">${icon("spark")}<span>${pricing?.annual ? `<strong>年付每天约 ${pricing.annual} 元</strong>，${s.domain==="lietou"?"把时间留给好人选":"查看套餐详情"}`:"查看套餐与试用说明"}</span></a>
    </div>
    <img class="hero-art" src="/img/hero.webp" width="1448" height="1086" alt="${s.art}" fetchpriority="high">
  </div></section>`;
}

/** featureLinks 将四项主要功能直接连接到可操作的详细说明。 */
function featureLinks(s) {
  return `<section class="wrap features" id="features" aria-label="产品功能">${s.guides.slice(0,4).map(g=>`<a href="/guides/${g.slug}/">
    <i>${icon(g.icon)}</i><div><h2>${g.name}</h2><p>${g.note}</p></div>${icon("out")}</a>`).join("")}</section>`;
}

/** readingList 展示有明确主题的实操文章，文章末尾优先关联其他指南。 */
function readingList(s,items) {
  return `<div class="reading">${items.map(g=>`<a href="/guides/${g.slug}/"><span>${icon(g.icon)}${g.name}</span><h3>${g.title}</h3>
    <p>${g.intro}</p><b>阅读指南 ${icon("arrow")}</b></a>`).join("")}</div>`;
}

/** promo 推荐本站可匿名使用的本地文本模板。 */
function promo(s) {
  return `<aside class="promo"><div><small>免费工具</small><h2>${s.tool.name}</h2><p>${s.tool.lead}</p></div>
    <a class="button outline" href="/tool/">试用模板 ${icon("arrow")}</a></aside>`;
}

/** plans 在生成 HTML 时写入套餐、订阅入口和赠金，接口无数据时不显示过期金额。 */
function plans(s,pricing) {
  const bonus = pricing?.signupBonus ? `新用户注册即送 ${pricing.signupBonus} 元 AI 余额，已有账号可以直接登录。` : "用已有的 GoodHR 账号即可登录，套餐和余额与主站共用。";
  const cards = pricing?.plans?.map(plan=>{
    const next = "/admin/positions?time_plan="+encodeURIComponent(plan.id);
    return `<div${plan.bestValue?' class="best"':""}><h3>${escape(plan.name)}</h3>
      <strong>¥${plan.amount}</strong><p>${plan.daily}</p><small>${plan.discount}</small>
      <a class="button ${plan.bestValue?"primary":"outline"}" href="${goodhr}/login?next=${encodeURIComponent(next)}">订阅 ${plan.duration_days} 天 →</a></div>`;
  }).join("");
  const fallback = pricing?.plans ? "暂无在售套餐，可以先登录试用。" : "暂时没读到价格，请稍后刷新或去主站查看。";
  return `<div class="price-info"><p data-bonus>${bonus}</p>
    <div class="plans" id="plans">${cards || `<p>${fallback}</p>`}</div>
    <p>${s.reply} 套餐为 GoodHR 服务费用，招聘平台的账号权益与沟通额度单独计算。</p>
    <a class="text-link" href="${goodhr}/pricing">查看 GoodHR 计费与退款说明 ${icon("out")}</a></div>`;
}

/** home 组合招聘场景、实用内容、价格与问题解答。 */
function home(s,pricing) {
  return `${hero(s,pricing)}${featureLinks(s)}
    <div class="wrap"><section class="block">
      <div class="heading"><h2>${s.focus}</h2><a class="text-link" href="/guides/">全部指南 ${icon("arrow")}</a></div>
      <p>${s.guideIntro}</p>${s.counterpart?`<a class="text-link switch-site" href="https://${s.counterpart.domain}.goodhr.58it.cn/">${s.domain==="lietou"?"给自己公司招人？看猎聘助手的企业招聘指南":"替客户找人？看猎聘助手的猎头指南"} ${icon("arrow")}</a>`:""}${readingList(s,s.featured)}
    </section>${promo(s)}
    <section class="block"><div class="heading"><h2>GoodHR 套餐价格</h2><a class="text-link" href="/pricing/">价格详情 ${icon("arrow")}</a></div>${plans(s,pricing)}</section>
    <section class="block faq" id="faq"><h2>常见问题</h2>${s.faq.map(([q,a,slug],i)=>`<details id="question-${i+1}"><summary>${q}${icon("plus")}</summary><p>${a}${slug?` <a class="text-link" href="/guides/${slug}/">查看具体做法 →</a>`:""}</p></details>`).join("")}</section></div>`;
}

/** toolPage 输出可编辑的示例，不包含任何提交地址或候选人数据。 */
function toolPage(s) {
  const {name,lead,fields,format}=s.tool;
  const sample=format.replace(/\{(\d+)\}/g,(_,i)=>fields[i][1]);
  return `<h1>${name}</h1><p>${lead}</p>
    <div class="tool"><div><h2>填写内容</h2>${fields.map(([title,value])=>`<label>${title}<input type="text" maxlength="160" autocomplete="off" value="${escape(value)}"></label>`).join("")}
      <button class="text-link" id="reset">恢复示例</button></div>
    <div><h2>草稿预览</h2><textarea id="output" aria-label="可编辑的草稿" data-format="${escape(format)}">${escape(sample)}</textarea>
      <button class="button primary" id="copy">${icon("copy")} 复制草稿</button><p id="status" role="status"></p></div></div>
    <p>内容只在当前页面处理，刷新后恢复示例。请勿填写真实姓名或联系方式。修改输入项会重新生成草稿。</p>`;
}

/** article 输出每篇指南对应的独立正文、可复制示例与相关推荐。 */
function article(s,p) {
  const g = p.guide;
  const related = s.guides.filter(item=>item.slug===g.related || item.related===g.slug);
  const next = [...new Set([...related,...s.guides.filter(item=>item.questions),...s.guides])].filter(item=>item!==g).slice(0,3);
  return `<article><h1>${g.title}</h1><p>GoodHR · <time datetime="2026-12-15">2026 年 12 月 15 日</time></p><p class="intro">${g.intro}</p>
    ${g.steps.map(([title,text],i)=>`<h2><span>0${i+1}</span>${title}</h2><p>${text}</p>`).join("")}
    <blockquote>${g.sample}</blockquote>
    ${(g.questions??[]).map(([q,a],i)=>`<h2 id="question-${i+1}">${q}</h2><p>${a}</p>`).join("")}
    <p class="references">${s.reply}</p>
    <p class="references">适用平台 · ${s.platform}　<a href="${s.reference[1]}">${s.reference[0]}</a>　<a href="/pricing/">GoodHR 套餐价格</a></p>
    <div class="actions"><a class="button primary" href="${goodhr}/login">进入 GoodHR ${icon("out")}</a><a class="text-link" href="${goodhr}/videos">查看视频教程 ${icon("out")}</a></div>
    </article>${promo(s)}<h2>继续阅读</h2>${readingList(s,next)}`;
}

/** about 说明独立站、GoodHR 和招聘平台各自承担的功能，给出实际使用顺序与联系方式。 */
function about(s) {
  return `<article><h1>${s.name}是什么？</h1>
    <p class="intro">${s.name}是 GoodHR ${s.audience}的第三方招聘工具。本站讲解如何在${s.platform}开展招聘，平台账号和沟通额度由原平台管理。</p>
    <h2>哪些工作可以交给助手？</h2>
    <p>${s.description} ${s.reply}</p>
    <h2>第一次用，从哪里开始？</h2>
    <p>先试试<a href="/tool/">${s.tool.name}</a>。${s.tool.lead} 模板在当前浏览器生成草稿，本站不会把表单内容上传给 GoodHR。请用示例资料试填。</p>
    <p>准备启动招聘任务时，到 <a href="${goodhr}/download">GoodHR 下载页</a>安装本地程序，再从右上角进入后台。账户、套餐与主站共用，登录前可以查看使用说明与隐私协议。</p>
    <h2>如何核实功能和费用？</h2>
    <p>浏览<a href="${s.reference[1]}">${s.reference[0]}</a>了解平台服务。本站的<a href="/pricing/">套餐价格</a>来自 GoodHR，付款前请核对主站显示的方案。咨询时说明平台、岗位和卡住的步骤，截图请遮住候选人的私人信息。</p>
    <div class="actions"><a class="button primary" href="${goodhr}/contact">联系 GoodHR 作者 ${icon("out")}</a><a class="text-link" href="/guides/">查看${s.focus} ${icon("arrow")}</a></div>
    </article>`;
}

/** innerPage 渲染独立的指南目录、详情、工具与价格页面。 */
function innerPage(s,p,pricing) {
  let content;
  switch (p.kind) {
    case "about": content=about(s);break;
    case "guides": content=`<h1>${s.focus}</h1><p>${s.guideIntro}</p>
      <nav class="by-role" aria-label="按招聘身份找指南">${s.starts.map(({role,task,href})=>`<a href="${href}"><strong>${role}</strong><span>${task}</span>${icon("arrow")}</a>`).join("")}</nav>
      ${readingList(s,s.guides)}${promo(s)}`; break;
    case "tool": content=toolPage(s); break;
    case "pricing": content=`<h1>${s.name}怎么收费？</h1>${plans(s,pricing)}<a class="button primary" href="${goodhr}/login">免费试用 ${icon("arrow")}</a>`; break;
    case "article": content=article(s,p); break;
    default: throw new Error("页面不存在");
  }
  return `<div class="wrap inner">${crumbs(s,p)}${content}</div>`;
}

/** render 按正式域名生成可直接抓取的正文、规范链接和分享信息。 */
export function render(s,p,assets,pricing) {
  const title=escape(p.title+" - GoodHR"), desc=escape(p.description), url=s.origin+p.path;
  return `<!doctype html>
<html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="goodhr-build" content="${assets.version}"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title}</title><meta name="description" content="${desc}">
<meta name="keywords" content="${escape(p.terms.join(","))}">
<link rel="canonical" href="${url}"><link rel="icon" href="/img/goodhr.png">
<meta property="og:title" content="${title}"><meta property="og:description" content="${desc}">
<meta property="og:type" content="${p.guide?"article":"website"}"><meta property="og:locale" content="zh_CN"><meta property="og:url" content="${url}"><meta property="og:image" content="${s.origin}/img/hero.webp">
<link rel="stylesheet" href="/${assets.css}">${generateLlmsTxtDiscoveryLink()}
${schemas(s,p,pricing)}<script defer src="/${assets.js}"></script></head>
<body class="${s.domain==='51job'?'job51':s.domain}">${header(s,p)}<main>${p.kind==="home"?home(s,pricing):innerPage(s,p,pricing)}</main>${footer(s)}</body></html>`;
}
