/** 文件作用：从五站的原始 HTTP 响应检查 AI 阅读入口、全文出处、规范地址及公开抓取信号。 */
import {evaluateSiteChecks, scoreChecks, extractJsonLdScriptContents} from "@agentmarkup/core";
import assert from "node:assert/strict";
import {mkdir,writeFile} from "node:fs/promises";
import {sites,describeSite,pagesFor} from "../shared/catalog.mjs";
import {preview} from "../preview.mjs";

const live=process.argv.includes("--live");

/** read 读取站内已知公开资源，在本地用预览内容核对预期正式地址。 */
async function read(site,url,path,expected=200) {
  const response=await fetch(url+path,{redirect:"manual",signal:AbortSignal.timeout(9000)});
  assert.equal(response.status,expected,url+path);
  const address=site.origin+path;
  const body=await response.text();
  return {requestedUrl:address,finalUrl:address,ok:response.ok,status:response.status,
    contentType:response.headers.get("content-type"),xRobotsTag:response.headers.get("x-robots-tag"),body};
}

/** audit 对比 HTML 和纯文本的每篇指南，并输出可追溯的技术检查报告。 */
async function audit(entry) {
  const site=describeSite(entry);
  const {server,url}=live?{url:site.origin}:await preview(site);
  try {
    const [homepage,llmsTxt,robotsTxt,sitemap,full,samplePage,notFoundProbe]=await Promise.all([
      read(site,url,"/"),read(site,url,"/llms.txt"),read(site,url,"/robots.txt"),read(site,url,"/sitemap.xml"),
      read(site,url,"/llms-full.txt"),read(site,url,"/guides/"+site.guides[0].slug+"/"),read(site,url,"/guides/unknown-goodhr-article/",404)
    ]);
    let answers=0;
    for (const p of pagesFor(site)) {
      const link=site.origin+p.path;
      assert.ok(sitemap.body.includes("<loc>"+link+"</loc>") && llmsTxt.body.includes(link) && full.body.includes(link),link);
      if (p.guide) assert.ok(full.body.includes(p.guide.intro),link);
      const questions=p.kind==="home"?site.faq:p.guide?.questions;
      if (!questions) continue;
      const {body}=p.kind==="home"?homepage:await read(site,url,p.path);
      const faq=extractJsonLdScriptContents(body).map(json=>JSON.parse(json)).find(item=>item["@type"]==="FAQPage");
      const visible=body.split("<body")[1];
      assert.equal(faq?.mainEntity.length,questions.length,link);
      for (const [index,[q,a]] of questions.entries()) {
        const item=faq.mainEntity[index],id="question-"+(index+1);
        assert.deepEqual([item.name,item.acceptedAnswer.text,item.url],[q,a,link+"#"+id]);
        assert.ok(visible.includes(`id="${id}"`) && visible.includes(q) && visible.includes(a),link);
        assert.ok(full.body.includes(item.url) && full.body.includes(q) && full.body.includes(a),item.url);
        answers++;
      }
    }
    const evaluation=evaluateSiteChecks({
      origin:site.origin,targetUrl:site.origin+"/",fetchedAt:new Date().toISOString(),homepage,llmsTxt,robotsTxt,sitemap,
      sitemapUrl:sitemap.finalUrl,sitemapSource:"robots",samplePage,notFoundProbe,homepageMarkdown:null,samplePageMarkdown:null
    });
    const report=scoreChecks(evaluation);
    await mkdir("reports",{recursive:true});
    await writeFile(`reports/geo-${live?"live":"preview"}-${site.domain}.json`,JSON.stringify(report,null,2));
    console.log(site.platform,answers+" 条问答",report.score,report.required,report.topFixes.map(f=>f.id));
    assert.equal(evaluation.blocked,false);
    assert.equal(report.required.passing,report.required.total);
  } finally {server?.close();}
}
for(const site of sites) await audit(site);
