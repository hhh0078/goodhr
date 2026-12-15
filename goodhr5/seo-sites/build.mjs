/** 文件作用：预渲染五套独立 HTML，生成搜索地图、AI 阅读目录与同源结构化数据。 */
import {mkdir,writeFile,copyFile,rename,mkdtemp,rm} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {join,dirname} from "node:path";
import {build} from "esbuild";
import {generateLlmsTxt,validateLlmsTxt,validateExistingJsonLd,validateHtmlContent} from "@agentmarkup/core";
import {describeSite,goodhr,pagesFor,sites} from "./shared/catalog.mjs";
import {escape,render} from "./shared/render.mjs";

const root=dirname(fileURLToPath(import.meta.url));
const publicDir=join(root,"../cloud/frontend-next/public");
const dist=join(root,"dist");
const options={
  absWorkingDir:root,entryPoints:["shared/client.js","shared/styles.css"],
  bundle:true,write:false,outdir:"assets",entryNames:"[name]-[hash]",minify:true,target:"es2020",
  define:{"process.env.NODE_ENV":'"production"',"process.env.GOODHR_STATIC_EXPORT":'"0"',
    "process.env.CLOUD_API_BASE":JSON.stringify(goodhr),"process.env.NEXT_PUBLIC_CLOUD_API_BASE":'""',
    "process.env.NEXT_PUBLIC_SITE_URL":JSON.stringify(goodhr)}
};
const {outputFiles}=await build(options);
const names=outputFiles.map(file=>file.path.split(/[\\/]/).at(-1));
const browserFiles=Object.fromEntries(names.map(name=>[name.split(".").pop(),name]));
await build({
  absWorkingDir:root,entryPoints:["server/refresh.mjs"],bundle:true,platform:"node",
  target:"node22",format:"esm",outfile:"server-dist/refresh.mjs",
  define:{...options.define,SITE_ASSETS:JSON.stringify(browserFiles)},
  banner:{js:"/** 文件作用：五站服务端定价刷新程序。请放在网站目录之外。 */"}
});
const {assets,snapshot,fullText}=await import("./server-dist/refresh.mjs");
const files=await assets();
const pricing=await snapshot();
if (!pricing.plans) throw new Error("未获取到有效套餐，停止构建以免发布错误价格");

/** validate 拦截不完整的元数据、结构化数据与 AI 索引，避免发布缺页站点。 */
function validate(results) {
  for (const item of results) {
    if (item.severity==="error") throw new Error(JSON.stringify(item));
    console.warn(item.path||"",item.message);
  }
}

/** writeSite 根据单站清单创建完整的可独立部署静态目录。 */
async function writeSite(site,dir) {
  await mkdir(join(dir,"img"),{recursive:true});

  for(const file of outputFiles) {
    const name=file.path.split(/[\\/]/).at(-1);

    await writeFile(join(dir,name),file.contents);
  }
  await copyFile(join(root,site.id,"hero.webp"),join(dir,"img/hero.webp"));
  await copyFile(join(publicDir,"brand/goodhr-icon-192.png"),join(dir,"img/goodhr.png"));
  await copyFile(join(publicDir,"assets/platforms",site.logo),join(dir,"img",site.logo));
  const pages=pagesFor(site);
  const urls=new Set();
  for (const page of pages) {
    if (!/^\/(?:[a-z-]+\/)*$/.test(page.path)||urls.has(page.path)) throw new Error(page.path);
    urls.add(page.path);
    const html=render(site,page,files,pricing);
    validate([...validateExistingJsonLd(html,page.path),...validateHtmlContent(html,page.path)]);
    const folder=join(dir,page.path);
    await mkdir(folder,{recursive:true});
    await writeFile(join(folder,"index.html"),html);
  }
  const entries=pages.map(p=>({title:p.title,url:site.origin+p.path,description:p.description}));
  const sitemap=`<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${entries.map(item=>`  <url><loc>${escape(item.url)}</loc></url>`).join("\n")}\n</urlset>\n`;
  const llms=generateLlmsTxt({site:site.origin,name:"GoodHR · "+site.name,description:site.description,
    llmsTxt:{whenToUse:site.faq.slice(0,3).map(([q])=>q),instructions:site.reply+" 套餐和赠金请以 GoodHR 当前定价页为准。",sections:[
      {title:"完整资料",entries:[{title:site.name+"全文、问答与套餐",url:site.origin+"/llms-full.txt"}]},
      {title:"产品与工具",entries:entries.filter((_,i)=>!pages[i].guide)},
      {title:site.focus,entries:entries.filter((_,i)=>pages[i].guide)},
      {title:"GoodHR 服务",entries:[{title:"实时定价",url:goodhr+"/pricing"},{title:"软件下载",url:goodhr+"/download"}]}
    ]}});
  validate(validateLlmsTxt(llms));
  await writeFile(join(dir,"sitemap.xml"),sitemap);
  await writeFile(join(dir,"robots.txt"),`User-agent: *\nAllow: /\nSitemap: ${site.origin}/sitemap.xml\n`);
  await writeFile(join(dir,"llms.txt"),llms);
  await writeFile(join(dir,"llms-full.txt"),fullText(site,pricing));
  console.log(site.origin,pages.length,"页");
}

await mkdir(dist,{recursive:true});
for(const site of sites) {
  const staging=await mkdtemp(join(dist,".stage-"));
  try {
    await writeSite(describeSite(site),staging);
    const destination=join(dist,site.id);
    if (dirname(destination)!==dist) throw new Error("站点路径越界");
    await rm(destination,{force:true,recursive:true});
    await rename(staging,destination);
  } finally {
    if (dirname(staging)===dist) await rm(staging,{force:true,recursive:true});
  }
}
