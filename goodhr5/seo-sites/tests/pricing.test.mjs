/** 文件作用：用隔离的临时站点验证服务端改价、下架、异常和跨版本覆盖保护。 */
import test from "node:test";
import assert from "node:assert/strict";
import {cp,readFile,realpath,writeFile,mkdtemp,rm} from "node:fs/promises";
import {join,dirname} from "node:path";
import {tmpdir} from "node:os";
import {snapshot,refresh} from "../server-dist/refresh.mjs";
import {sites} from "../shared/catalog.mjs";
import {extractJsonLdScriptContents} from "@agentmarkup/core";

test("五站首次响应、报价和 AI 全文同时改价，关闭及断网无旧金额",async t=>{
  const parent=await realpath(tmpdir());
  const temp=await mkdtemp(join(parent,"goodhr-rates-"));
  t.after(async()=>{
    if(dirname(temp)===parent) await rm(temp,{recursive:true,force:true});
  });
  const dirs=sites.map(s=>join(temp,s.domain+".goodhr.58it.cn"));
  for(const [i,dir] of dirs.entries()) await cp(join("dist",sites[i].id),dir,{recursive:true});
  const plan={name:"年付<示例>",duration_days:365,price_cents:73000,id:"yearly"};
  let response={plans:[plan]};
  t.mock.method(globalThis,"fetch",async url=>{
    if(response===null) throw new Error("模拟网络断开");
    if(url.endsWith("/api/system/app-config")) return Response.json({config:{builtin_ai:{signup_bonus_cents:257}}});
    assert.equal(url,"https://goodhr.58it.cn/api/payment/time-plans");
    return Response.json(response);
  });
  const changed=await snapshot();
  assert.equal(changed.annual,2);
  assert.equal(await refresh(temp,changed),15);
  assert.equal(await refresh(temp,changed),0);
  for(const [i,dir] of dirs.entries()) {
    const full=await readFile(join(dir,"llms-full.txt"),"utf8");
    const home=await readFile(join(dir,"index.html"),"utf8");
    for(const guide of sites[i].featured) {
      assert.ok(home.includes(guide.entry[0]) && full.includes(guide.entry[1]));
      for(const [q,a] of guide.questions) assert.ok(full.includes(q) && full.includes(a));
    }
    for(const path of ["index.html","pricing/index.html"]) {
      const body=await readFile(join(dir,path),"utf8");
      assert.ok(body.includes("<strong>¥730.00</strong>") && body.includes("年付&lt;示例&gt;"));
      assert.ok(body.includes("2.57 元 AI 余额"));
      const data=extractJsonLdScriptContents(body).map(json=>JSON.parse(json));
      const offers=data.find(i=>i.offers)?.offers || data[0].mainEntity.itemListElement;
      assert.equal(offers[0].price,"730.00");
      assert.equal(offers[0].priceCurrency,"CNY");
    }
    assert.match(await readFile(join(dir,"llms-full.txt"),"utf8"),/¥730\.00/);
  }
  for (response of [{plans:[{...plan,enabled:false}]},{plans:[{...plan,price_cents:0}]},null]) {
    const pricing=await snapshot();
    assert.equal(pricing.annual,null);
    await refresh(temp,pricing);
    for(const dir of dirs) for(const file of ["index.html","pricing/index.html","llms-full.txt"]) {
      const text=await readFile(join(dir,file),"utf8");
      assert.doesNotMatch(text,/730\.00|年付每天约|priceCurrency|NaN/);
      assert.match(text,pricing.plans?/暂无在售/:/暂时没读到/);
      if(response===null) assert.doesNotMatch(text,/2\.57/);
    }
  }
  await writeFile(join(dirs.at(-1),"index.html"),"已发新版");
  await assert.rejects(refresh(temp,changed),/版本或域名不符/);
  assert.doesNotMatch(await readFile(join(dirs[0],"index.html"),"utf8"),/730\.00/);
});
