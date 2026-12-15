/** 文件作用：逐站校验静态内容、搜索信息、平台能力和链接，防止站点互串或复制空页。 */
import test from "node:test";
import assert from "node:assert/strict";
import {readFile,stat} from "node:fs/promises";
import {join} from "node:path";
import {extractJsonLdScriptContents,validateLlmsTxt,validateExistingJsonLd} from "@agentmarkup/core";
import {sites,describeSite,pagesFor,goodhr,replySites} from "../shared/catalog.mjs";

const titles=new Set(), descriptions=new Set(), paragraphs=new Set();
for(const entry of sites) {
  const site=describeSite(entry), dir=join("dist",site.id), pages=pagesFor(site);
  test(site.platform+" 的地图、索引、正文和购买入口",async()=>{
    const sitemap=await readFile(join(dir,"sitemap.xml"),"utf8");
    const robots=await readFile(join(dir,"robots.txt"),"utf8");
    const llms=await readFile(join(dir,"llms.txt"),"utf8");
    const full=await readFile(join(dir,"llms-full.txt"),"utf8");
    assert.ok(llms.includes(site.origin+"/llms-full.txt"));
    assert.ok(full.includes(site.reply));
    assert.deepEqual(validateLlmsTxt(llms),[]);
    assert.ok(robots.includes("Sitemap: "+site.origin+"/sitemap.xml"));
    assert.equal(sitemap.match(/<loc>/g).length,pages.length);
    assert.equal(site.guides.some(g=>g.slug==="auto-reply"),replySites.has(site.id));
    assert.equal(site.featured.length,3);
    assert.equal(new Set(site.guides.map(g=>g.slug)).size,site.guides.length);
    assert.deepEqual(site.starts.map(start=>start.role).sort(),["HR","猎头"]);
    assert.ok(site.keywords.some(term=>term.includes("工具")));
    for(const p of pages) {
      const url=site.origin+p.path;
      const html=await readFile(join(dir,p.path,"index.html"),"utf8");
      assert.ok(sitemap.includes(`<loc>${url}</loc>`));
      assert.ok(llms.includes(`](${url})`));
      assert.ok(new Set(p.terms).size>=3,p.title);
      assert.ok(html.includes(p.terms.join(",")));
      assert.ok(full.includes(url),url);
      assert.ok(html.includes(`rel="canonical" href="${url}"`));
      assert.equal(html.match(/<h1>/g)?.length,1);
      assert.ok(html.includes(`href="${goodhr}/login">进入后台`));
      assert.ok(!html.includes("undefined")&&!html.includes("NaN"));
      assert.ok(!titles.has(p.title)&&!descriptions.has(p.description));
      titles.add(p.title);descriptions.add(p.description);
      assert.deepEqual(validateExistingJsonLd(html,p.path),[]);
      if(p.guide) for(const [,paragraph] of p.guide.steps) {
        assert.ok(full.includes(paragraph)&&html.includes(paragraph)&&!paragraphs.has(paragraph));
        paragraphs.add(paragraph);
      }
      if (p.kind==="home") {
        assert.ok(html.includes("<h1>"+site.name+"</h1>"));
        assert.ok(site.keywords.length>=8);
        if(site.domain==="lietou" || site.domain==="liepin") {
          assert.equal(site.name,"猎聘助手");
          assert.equal(site.label,site.name);
          assert.equal(site.keywords[0],site.name);
          assert.ok(site.title.startsWith(site.name+"｜"+(site.domain==="liepin"?"企业招聘":"猎头找人")));
          assert.ok(html.includes(`href="https://${site.counterpart.domain}.goodhr.58it.cn/"`));
          for(const text of [llms,full]) assert.ok(text.startsWith("# GoodHR · 猎聘助手\n"));
          const schema=extractJsonLdScriptContents(html).map(item=>JSON.parse(item)).find(data=>data["@type"]==="WebSite");
          assert.equal(schema.name,"猎聘助手 · GoodHR");
        }
        const script=await readFile(join(dir,html.match(/src="\/(client-[^"]+\.js)"/)[1]),"utf8");
        assert.doesNotMatch(script,/fetch\(|time-plans|app-config/);
        for(const g of site.featured) {
          assert.ok(llms.includes(g.entry[0])&&html.includes(g.title));
          assert.ok(site.guides.some(other=>other.slug===g.related));
          assert.equal(g.questions.length,3);
        }
        if(site.id==="boss") for(const term of ["BOSS工具","BOSS自动化工具"]) {
          assert.ok(html.split("<body")[1].includes(term));
        }
      }
      if(p.kind==="guides") for (const {task,href,url} of site.starts) {
        assert.ok(html.includes(`href="${href}"`)&&html.includes(task)&&full.includes(url));
      }
      const questions=p.kind==="home"?site.faq:p.guide?.questions;
      if(questions) {
        const faq=extractJsonLdScriptContents(html).map(item=>JSON.parse(item)).find(data=>data["@type"]==="FAQPage");
        assert.equal(faq.mainEntity.length,questions.length);
        const visible=html.split("<body")[1];
        for(const [i,[q,a]] of questions.entries()) {
          const item=faq.mainEntity[i],id="question-"+(i+1);
          assert.deepEqual([item.name,item.acceptedAnswer.text,item.url],[q,a,url+"#"+id]);
          assert.ok(visible.includes(`id="${id}"`)&&visible.includes(q)&&visible.includes(a));
          assert.ok(full.includes(q)&&full.includes(a)&&full.includes(item.url));
        }
      }
      for(const [,target] of html.matchAll(/(?:src|href)="(\/[^"]*)"/g)) {
        const path=target.split("#")[0];
        assert.ok((await stat(join(dir,path,path.endsWith("/")?"index.html":""))).isFile(),target);
      }
    }
  });
}
