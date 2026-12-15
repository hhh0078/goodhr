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
  test(site.name+" 的地图、索引、正文和购买入口",async()=>{
    const sitemap=await readFile(join(dir,"sitemap.xml"),"utf8");
    const robots=await readFile(join(dir,"robots.txt"),"utf8");
    const llms=await readFile(join(dir,"llms.txt"),"utf8");
    assert.deepEqual(validateLlmsTxt(llms),[]);
    assert.ok(robots.includes("Sitemap: "+site.origin+"/sitemap.xml"));
    assert.equal(sitemap.match(/<loc>/g).length,pages.length);
    assert.equal(site.guides.some(g=>g.slug==="auto-reply"),replySites.has(site.id));
    for(const p of pages) {
      const url=site.origin+p.path;
      const html=await readFile(join(dir,p.path,"index.html"),"utf8");
      assert.ok(sitemap.includes(`<loc>${url}</loc>`));
      assert.ok(llms.includes(`](${url})`));
      assert.ok(html.includes(`rel="canonical" href="${url}"`));
      assert.equal(html.match(/<h1>/g)?.length,1);
      assert.ok(html.includes(`href="${goodhr}/login">进入后台`));
      assert.ok(!html.includes("undefined")&&!html.includes("NaN"));
      assert.ok(!titles.has(p.title)&&!descriptions.has(p.description));
      titles.add(p.title);descriptions.add(p.description);
      assert.deepEqual(validateExistingJsonLd(html,p.path),[]);
      if(p.guide) for(const [,paragraph] of p.guide.steps) {
        assert.ok(html.includes(paragraph)&&!paragraphs.has(paragraph));
        paragraphs.add(paragraph);
      }
      if (p.kind==="home") {
        const faq=extractJsonLdScriptContents(html).map(item=>JSON.parse(item)).find(data=>data["@type"]==="FAQPage");
        assert.equal(faq.mainEntity.length,site.faq.length);
        for(const item of faq.mainEntity) {
          assert.ok(html.includes(item.name)&&html.includes(item.acceptedAnswer.text));
        }
      }
      for(const [,target] of html.matchAll(/(?:src|href)="(\/[^"]*)"/g)) {
        const path=target.split("#")[0];
        assert.ok((await stat(join(dir,path,path.endsWith("/")?"index.html":""))).isFile(),target);
      }
    }
  });
}
