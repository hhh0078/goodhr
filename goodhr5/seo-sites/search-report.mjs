/** 文件作用：导出可用 Excel 筛选的招聘搜索选题和问答原文，保存在非公开的 reports 目录。 */
import {mkdir,writeFile} from "node:fs/promises";
import {sites,describeSite,pagesFor} from "./shared/catalog.mjs";

/** audience 按页面所属的招聘场景标注主要读者，具体访问权限仍由平台账号决定。 */
function audience(site,slug) {
  if (site.domain==="lietou") return "猎头";
  if (site.domain==="liepin") return "HR";
  if (site.domain==="51job") return slug==="resume-versions" ? "HR、猎头" : "HR";
  if (site.domain==="zhilian" && ["branch","automation","attendance"].includes(slug)) return "HR";
  return "HR、猎头";
}

/** cell 保护 CSV 中的换行、引号和表格公式前缀，链接使用纯文本。 */
function cell(value) {
  const text=String(value??"").replace(/[\r\n]+/g," ");
  return '"'+(/^[\s]*[=+@-]/.test(text)?"'":"")+text.replaceAll('"','""')+'"';
}

const rows=[["招聘平台","主要读者","类型","建议搜索词或提问（无搜索量排名）","网页标题","简要回答","对应网址"]];
for(const entry of sites) {
  const site=describeSite(entry),pages=pagesFor(site),terms=new Map();
  for(const page of pages) {
    // 同站相同搜索词优先指向能回答问题的具体文章。
    for(const term of page.terms) if (!terms.has(term)||page.guide) terms.set(term,page);
  }
  for(const [term,page] of terms) {
    rows.push([site.platform,audience(site,page.guide?.slug),"搜索词",term,page.title,page.description,site.origin+page.path]);
  }
  for(const page of pages) {
    const questions=page.kind==="home"?site.faq:page.guide?.questions;
    for(const [i,[question,answer,slug]] of (questions??[]).entries()) {
      rows.push([site.platform,audience(site,slug??page.guide?.slug),"问答",question,page.title,answer,site.origin+page.path+"#question-"+(i+1)]);
    }
  }
}
await mkdir("reports",{recursive:true});
await writeFile("reports/goodhr-search-questions.csv","\uFEFF"+rows.map(row=>row.map(cell).join(",")).join("\r\n")+"\r\n");
console.log("已生成",rows.length-1,"条搜索选题与问答");
