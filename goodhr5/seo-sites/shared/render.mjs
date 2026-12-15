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
    <a href="${goodhr}/">GoodHR 官网</a><a href="${goodhr}/download">软件下载</a><a href="${goodhr}/videos">视频教程</a><a href="${goodhr}/contact">联系作者</a>
    </div><p>GoodHR 是独立的第三方招聘工具。本页提及${s.platform}仅用于说明适配场景，与平台无官方隶属关系。请在授权范围内使用。</p></div></footer>`;
}

/** trail 在内页提供真实可回退的层级链接。 */
function trail(s,p) {
  const list = [["/","首页"]];
  if (p.guide) list.push(["/guides/",s.focus]);
  list.push([p.path, p.guide?.name || ({tool:s.tool.name,pricing:"价格",guides:s.focus})[p.kind]]);
  return list;
}

/** crumbs 输出与搜索路径一致的面包屑。 */
function crumbs(s,p) {
  const items = trail(s,p);
  return `<nav class="crumbs" aria-label="当前位置">${items.map(([path,name],i)=>i===items.length-1 ? name : `<a href="${path}">${name}</a>`).join(" / ")}</nav>`;
}

/** schemas 让产品、问答和文章的结构化说明与对应的可见内容同源。 */
function schemas(s,p) {
  const url = s.origin+p.path;
  const publisher = {"@type":"Organization",name:"GoodHR",url:goodhr};
  const common = {url, name:p.title, description:p.description,inLanguage:"zh-CN",publisher};
  const data = [{"@type": p.guide ? "Article" : p.kind==="guides" ? "CollectionPage" : "WebPage",...common,
    ...(p.guide ? {headline:p.title,datePublished:"2026-12-15",image:s.origin+"/img/hero.webp",author:publisher,articleBody:p.guide.steps.map(item=>item.join(" ")).join("\n")} : {})}];
  if (p.kind==="home") data.push(
    {"@type":"WebSite",url,name:s.name+" · GoodHR",publisher},
    {"@type":"SoftwareApplication",name:"GoodHR",url:goodhr,description:s.description,applicationCategory:"BusinessApplication",operatingSystem:"Windows, macOS",featureList:s.guides.slice(0,4).map(g=>g.name),downloadUrl:goodhr+"/download"},
    {"@type":"FAQPage",mainEntity:s.faq.map(([name,text])=>({"@type":"Question",name,acceptedAnswer:{"@type":"Answer",text}}))}
  );
  else data.push({"@type":"BreadcrumbList",itemListElement:trail(s,p).map(([path,name],i)=>({"@type":"ListItem",position:i+1,name,item:s.origin+path}))});
  return generateJsonLdTags(data.map(node=>({"@context":"https://schema.org",...node})));
}

/** hero 根据平台独有工作场景呈现首屏，日均价留给实时接口。 */
function hero(s) {
  return `<section class="hero"><div class="wrap hero-inner">
    <div class="pitch">
      <div class="eyebrow"><img src="/img/${s.logo}" width="24" height="24" alt="">${s.audience}</div>
      <h1>${s.name}<br>${s.headline[0]}<em>${s.headline[1]}<svg viewBox="0 0 210 20" preserveAspectRatio="none" aria-hidden="true"><path d="M4 15Q84 -1 205 8M29 18Q105 8 184 14" fill="none" stroke="currentColor" stroke-width="5" stroke-linecap="round"/></svg></em></h1>
      <p>${s.description}</p>
      <div class="actions"><a class="button primary" href="${goodhr}/login">免费试用 ${icon("arrow")}</a>
      <a class="button outline" href="${goodhr}/download">${icon("download")} 下载客户端</a></div>
      <a class="daily" href="/pricing/">${icon("spark")}<span data-rate>查看套餐与试用说明</span></a>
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

/** plans 套餐只由 GoodHR 的公开接口填充，无脚本时可直接查看主站定价。 */
function plans(s) {
  return `<div class="price-info"><p data-bonus>用已有的 GoodHR 账号即可登录，套餐和余额与主站共用。</p>
    <div class="plans" id="plans" aria-live="polite"><a href="${goodhr}/pricing">前往 GoodHR 查看当前价格 →</a></div>
    <p>${s.reply} 套餐为 GoodHR 服务费用，招聘平台的账号权益与沟通额度单独计算。</p>
    <a class="text-link" href="${goodhr}/pricing">查看 GoodHR 计费与退款说明 ${icon("out")}</a></div>`;
}

/** home 组合招聘场景、实用内容、价格与问题解答。 */
function home(s) {
  return `${hero(s)}${featureLinks(s)}
    <div class="wrap"><section class="block">
      <div class="heading"><h2>${s.focus}</h2><a class="text-link" href="/guides/">全部指南 ${icon("arrow")}</a></div>
      <p>${s.guideIntro}</p>${readingList(s,s.guides.slice(0,3))}
    </section>${promo(s)}
    <section class="block"><div class="heading"><h2>GoodHR 套餐价格</h2><a class="text-link" href="/pricing/">价格详情 ${icon("arrow")}</a></div>${plans(s)}</section>
    <section class="block faq" id="faq"><h2>常见问题</h2>${s.faq.map(([q,a])=>`<details><summary>${q}${icon("plus")}</summary><p>${a}</p></details>`).join("")}</section></div>`;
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
  return `<article><h1>${g.title}</h1><p>GoodHR · <time datetime="2026-12-15">2026 年 12 月 15 日</time></p><p class="intro">${g.intro}</p>
    ${g.steps.map(([title,text],i)=>`<h2><span>0${i+1}</span>${title}</h2><p>${text}</p>`).join("")}
    <blockquote>${g.sample}</blockquote><p>${s.reply}</p>
    <div class="actions"><a class="button primary" href="${goodhr}/login">进入 GoodHR ${icon("out")}</a><a class="text-link" href="${goodhr}/videos">查看视频教程 ${icon("out")}</a></div>
    </article>${promo(s)}<h2>继续阅读</h2>${readingList(s,s.guides.filter(i=>i!==g).slice(0,3))}`;
}

/** innerPage 渲染独立的指南目录、详情、工具与价格页面。 */
function innerPage(s,p) {
  let content;
  switch (p.kind) {
    case "guides": content=`<h1>${s.focus}</h1><p>${s.guideIntro}</p>${readingList(s,s.guides)}${promo(s)}`; break;
    case "tool": content=toolPage(s); break;
    case "pricing": content=`<h1>${s.name}怎么收费？</h1>${plans(s)}<a class="button primary" href="${goodhr}/login">免费试用 ${icon("arrow")}</a>`; break;
    case "article": content=article(s,p); break;
    default: throw new Error("页面不存在");
  }
  return `<div class="wrap inner">${crumbs(s,p)}${content}</div>`;
}

/** render 按正式域名生成可直接抓取的正文、规范链接和分享信息。 */
export function render(s,p,assets) {
  const title=escape(p.title+" - GoodHR"), desc=escape(p.description), url=s.origin+p.path;
  return `<!doctype html>
<html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title}</title><meta name="description" content="${desc}">
<meta name="keywords" content="${escape((p.guide?[s.platform+p.guide.name,p.title]:p.kind==="home"?s.keywords:[p.title,s.name]).join(","))}">
<link rel="canonical" href="${url}"><link rel="icon" href="/img/goodhr.png">
<meta property="og:title" content="${title}"><meta property="og:description" content="${desc}">
<meta property="og:type" content="${p.guide?"article":"website"}"><meta property="og:locale" content="zh_CN"><meta property="og:url" content="${url}"><meta property="og:image" content="${s.origin}/img/hero.webp">
<link rel="stylesheet" href="/${assets.css}">${generateLlmsTxtDiscoveryLink()}
${schemas(s,p)}<script defer src="/${assets.js}"></script></head>
<body class="${s.domain==='51job'?'job51':s.domain}">${header(s,p)}<main>${p.kind==="home"?home(s):innerPage(s,p)}</main>${footer(s)}</body></html>`;
}
