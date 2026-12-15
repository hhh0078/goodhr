/** 文件作用：在本机或已发布的五个域名上验收移动端、真实价格、工具、导航及异常恢复。 */
import {chromium} from "playwright";
import assert from "node:assert/strict";
import {preview} from "../preview.mjs";
import {sites,describeSite,pagesFor,goodhr} from "../shared/catalog.mjs";

const live=process.argv.includes("--live");
const browser=await chromium.launch(process.env.CHROME_BIN ? {executablePath:process.env.CHROME_BIN}:{channel:"chrome"});
const prices=await fetch(goodhr+"/api/payment/time-plans").then(r=>r.json());
const enabled=prices.plans.filter(p=>p.enabled!==false);

/** layout 使用浏览器元素边界核对视口内布局，保留首屏供人工检查。 */
async function layout(page,width) {
  for (const item of await page.locator("main, header, main img, .button, h1, .plans>div, .reading a, .tool>div").all()) {
    const box=await item.boundingBox();
    if (box) assert.ok(box.x>=-1 && box.x+box.width<=width+1,`${page.url()} ${width}px 溢出 ${JSON.stringify(box)}`);
  }
}

/** verifyPricing 检查公开 API 的价格与跳转目标，不登录和下单。 */
async function verifyPricing(page) {
  await page.locator("#plans strong").first().waitFor({timeout:10000});
  assert.deepEqual(await page.locator("#plans strong").allTextContents(),enabled.map(p=>"¥"+(p.price_cents/100).toFixed(2)));
  for (const [i,plan] of enabled.entries()) {
    const href=new URL(await page.locator("#plans a").nth(i).getAttribute("href"));
    assert.equal(href.origin+href.pathname,goodhr+"/login");
    assert.equal(href.searchParams.get("next"),"/admin/positions?time_plan="+encodeURIComponent(plan.id));
  }
}

/** verifyWithoutScripts 关闭脚本验证首页和价格页，并核对返回正文而非后续脚本更新。 */
async function verifyWithoutScripts(url,site) {
  const page=await browser.newPage({javaScriptEnabled:false});
  for(const path of ["/","/pricing/"]) {
    const response=await page.goto(url+path);
    const html=await response.text();
    assert.equal(response.status(),200);
    if(path==="/") assert.equal(await page.locator("h1").innerText(),site.name);
    for(const plan of enabled) assert.ok(html.includes("<strong>¥"+(plan.price_cents/100).toFixed(2)+"</strong>"));
    await verifyPricing(page);
  }
  await page.close();
}

/** check 检查每站两种常用布局和完整路由，线上只读取并操作无提交的本地模板。 */
async function check(entry) {
  const site=describeSite(entry);
  const {url,server}=live ? {url:site.origin}:await preview(site);
  const errors=[];
  try {
    await verifyWithoutScripts(url,site);
    for(const width of [1440,390]) {
      const page=await browser.newPage({viewport:{width,height:width>600?955:870},deviceScaleFactor:width>600?0.65:1});
      page.setDefaultTimeout(9000);
      page.on("pageerror",error=>errors.push(error.message));
      page.on("request",request=>{
        if(/\/api\/(payment\/time-plans|system\/app-config)/.test(request.url())) errors.push("网页仍在请求套餐或赠金");
      });
      for(const p of pagesFor(site)) {
        const result=await page.goto(url+p.path);
        assert.equal(result.status(),200,url+p.path);
        assert.equal(await page.locator('link[rel="canonical"]').getAttribute("href"),site.origin+p.path);
        assert.equal(await page.locator("a.admin").getAttribute("href"),goodhr+"/login");
        if(["home","pricing"].includes(p.kind)) await verifyPricing(page);
        await layout(page,width);
        if(!p.guide||p.guide===site.guides[0]||p.guide?.slug===site.featured[0].slug) {
          const section=p.guide?.questions ? "featured" : p.kind;
          await page.screenshot({path:`reports/${live?"public-":""}${site.domain}-${section}-${width}.png`});
        }
        if(p.kind==="guides") {
          assert.deepEqual(await page.locator(".by-role strong").allTextContents(),site.starts.map(start=>start.role));
          for(const [i,start] of site.starts.entries()) {
            assert.equal(await page.locator(".by-role a").nth(i).getAttribute("href"),start.href);
          }
        }
        if(p.kind==="home") {
          if(width<600) await page.locator("#menu").click();
          await page.getByRole("link",{name:"常见问题"}).click();
          await page.locator("summary").first().click();
          assert.equal(await page.locator("details[open]").count(),1);
          await page.locator(".features a").first().click();
          await page.waitForURL("**/guides/"+site.guides[0].slug+"/");
          await page.goto(url+"/#question-2");
          await page.locator("details#question-2[open] p").waitFor();
          await page.locator("#question-2 a").click();
          await page.waitForURL("**/guides/"+site.featured[1].slug+"/");
          await page.goto(url+"/guides/"+site.featured[1].slug+"/#question-1");
          assert.equal(await page.locator("h2#question-1").innerText(),site.featured[1].questions[0][0]);
        }
        if(p.kind==="tool") {
          const field=page.locator("input").first(),out=page.locator("textarea");
          const initial=await out.inputValue();
          await field.fill("演示岗位");
          assert.match(await out.inputValue(),/演示岗位/);
          await field.fill("");
          assert.match(await out.inputValue(),/待补充/);
          await page.locator("#reset").click();
          assert.equal(await out.inputValue(),initial);
          if(!live) {
            await page.locator("#copy").click();
            await page.getByText(/已复制|已选中/).waitFor();
          }
        }
      }

      await page.close();
    }
    assert.deepEqual(errors,[]);
    console.log(site.name,url,"双端及禁用脚本的价格已验证");
  } finally {server?.close();}
}
try {
  for(const site of sites) await check(site);
} finally {await browser.close();}
