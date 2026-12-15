/** 文件作用：仅在构建机和宝塔服务器读取公开价格，生成首屏、套餐及 AI 阅读内容，独立于浏览器。 */
import {randomUUID, createHash} from "node:crypto";
import {readFile, realpath, rename, unlink, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {pathToFileURL} from "node:url";
import {getPublicPricing} from "../../cloud/frontend-next/lib/public-data.ts";
import {timePlanRates} from "../../cloud/frontend-next/lib/ai-time-plan-pricing.ts";
import {sites, describeSite, pagesFor, goodhr} from "../shared/catalog.mjs";
import {render} from "../shared/render.mjs";

/** snapshot 一次读取五站共用的套餐与赠金，日均价来自与主站相同的计价逻辑。 */
export async function snapshot() {
  const {plans,signupBonus}=await getPublicPricing();
  const yearly=plans?.find(p=>p.id==="yearly" && p.duration_days===365);
  const annual=yearly && yearly.price_cents>=365 ? Number((yearly.price_cents/36500).toFixed(2)) : null;
  return {signupBonus,annual,plans:plans?.map(p=>({...p,amount:(p.price_cents/100).toFixed(2),...timePlanRates(p,plans)})) ?? null};
}

/** assets 用服务器渲染程序的摘要绑定对应版本，防止过期任务覆盖新站内容。 */
export async function assets() {
  const version=createHash("sha256").update(await readFile(new URL(import.meta.url))).digest("hex").slice(0,20);
  return {...SITE_ASSETS,version};
}

/** fullText 由页面原文生成带明确出处的纯文本，避免推测未开放能力和已下架价格。 */
export function fullText(site,pricing) {
  const lines=[
    "# GoodHR · "+site.name,site.description,
    "适用范围："+site.platform+"，"+site.audience+"。GoodHR 是独立的第三方招聘工具。",
    site.reply,"产品首页："+site.origin+"/","本站说明："+site.origin+"/about/","联系 GoodHR："+goodhr+"/contact","平台参考："+site.reference.join(" "),
    "## GoodHR 价格与试用",site.origin+"/pricing/","价格来源："+goodhr+"/pricing",
    "招聘平台的账号权益与沟通额度单独计算。"
  ];
  if(pricing.signupBonus) lines.push(`新用户注册即送 ${pricing.signupBonus} 元 AI 余额。`);
  if(pricing.plans?.length) {
    for(const p of pricing.plans) lines.push(`- ${p.name.replace(/\s+/g," ")}（${p.duration_days} 天）¥${p.amount}，${p.daily}`);
  } else lines.push(pricing.plans?"暂无在售套餐。":"暂时没读到价格，请查看主站。");
  lines.push("## 按招聘身份找指南");
  for (const {role,task,url} of site.starts) lines.push(`- ${role} · [${task}](${url})`);
  lines.push("## 常见问题");
  for(const [i,[question,answer,slug]] of site.faq.entries()) {
    lines.push("### "+question,answer,site.origin+"/#question-"+(i+1));
    if(slug) lines.push(site.origin+"/guides/"+slug+"/");
  }
  lines.push("## "+site.tool.name,site.tool.lead,site.origin+"/tool/",
    "## "+site.focus,site.origin+"/guides/");
  for(const g of site.guides) {
    lines.push("### "+g.title,site.origin+"/guides/"+g.slug+"/",g.intro);
    for(const [i,[title,body]] of g.steps.entries()) lines.push(`${i+1}. ${title}。${body}`);
    lines.push(g.sample);
    for(const [i,[question,answer]] of (g.questions??[]).entries()) {
      lines.push("#### "+question,answer,site.origin+"/guides/"+g.slug+"/#question-"+(i+1));
    }
  }
  return lines.join("\n\n")+"\n";
}

/** replaceChanged 先写入同目录临时文件后重命名，价格不变时保留原文件和修改时间。 */
async function replaceChanged(file,body) {
  if(await realpath(file)!==file) throw new Error("目标路径包含链接，停止刷新");
  if(await readFile(file,"utf8")===body) return 0;
  const tmp=file+"."+randomUUID()+".tmp";
  await writeFile(tmp,body,{flag:"wx",mode:0o644});
  try {
    await rename(tmp,file);
  } finally {
    await unlink(tmp).catch(error=>{if(error.code!=="ENOENT") throw error;});
  }
  return 1;
}

/** refresh 只在当前构建版本的五个站点更新首页、价格页和全文，不写主站或任何业务数据。 */
export async function refresh(root,pricing) {
  const files=await assets();
  const jobs=[];
  for (const entry of sites) {
    const site=describeSite(entry);
    const dir=join(root,new URL(site.origin).hostname);
    for(const p of pagesFor(site).filter(p=>p.kind==="home"||p.kind==="pricing")) {
      const path=join(dir,p.path,"index.html");
      const old=await readFile(path,"utf8");
      if (!old.includes(`name="goodhr-build" content="${files.version}"`) || !old.includes(`rel="canonical" href="${site.origin}${p.path}"`)) {
        throw new Error(site.domain+" 版本或域名不符，停止本轮更新");
      }
      jobs.push([path,render(site,p,files,pricing)]);
    }
    jobs.push([join(dir,"llms-full.txt"),fullText(site,pricing)]);
  }
  let changed=0;
  for(const [path,body] of jobs) changed+=await replaceChanged(path,body);
  return changed;
}

if(process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) {
  const pricing=await snapshot();
  const changed=await refresh("/www/wwwroot",pricing);
  if(changed || !pricing.plans || process.argv.includes("--check")) {
    console.log(JSON.stringify({pages:15,changed,plans:pricing.plans?.length??null,bonus:!!pricing.signupBonus}));
  }
  if(!pricing.plans) process.exitCode=1;
}
