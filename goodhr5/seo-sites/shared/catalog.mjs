/** 文件作用：统一五站的发布域名、导航路由以及与 GoodHR 的功能边界。 */
import { topics } from "./search-topics.mjs";
import hunter from "../liepin-headhunter/site.mjs";
import boss from "../boss/site.mjs";
import liepin from "../liepin/site.mjs";
import zhilian from "../zhilian/site.mjs";
import job51 from "../51job/site.mjs";

export const goodhr = "https://goodhr.58it.cn";
export const sites = [hunter, boss, liepin, zhilian, job51];
export const replySites = new Set(["boss","liepin","zhilian"]);

// 每个站点按 HR 和猎头手头的任务推荐入口。猎聘两类账号分别指向自己的专题。
const startingPoints = {
  boss: [["HR","想把每天筛简历和回复消息的时间省下来","automation"],["猎头","联系了不少人，愿意继续聊的却很少","response-rate"]],
  liepin: [["HR","给业务部门整理候选人对比表","shortlist"],["猎头","按客户要求查目标公司和人才地图","mapping","liepin-headhunter"]],
  "liepin-headhunter": [["猎头","推荐给客户前，先查有没有撞单","duplicate-check"],["HR","核实直招和猎头推荐的重复简历","agency-intake","liepin"]],
  zhilian: [["HR","同时招多个岗位，别把地址和班次发错","automation"],["猎头","换一组搜索词，找到职称不同的合适人选","search-terms"]],
  "51job": [["HR","看看邀投递后，哪一步流失的人最多","invite-metrics"],["猎头","不同渠道收到两份简历，确认推荐用哪一份","resume-versions"]]
};

/** describeSite 补充真实平台限制与通用的产品使用说明，供正文与搜索数据共同引用。 */
export function describeSite(site) {
  const reply = replySites.has(site.id)
    ? `${site.platform}已开放 AI 自动回复测试。请先核实公司和岗位资料，在 GoodHR 工作台启用。遇到不确定的问题，查看待确认列表，必要时人工接手。`
    : `${site.platform}可以筛选后主动打招呼，收到消息后请人工跟进。AI 自动回复目前在 BOSS直聘、猎聘企业端和智联招聘开放测试。`;
  const topic = topics[site.id];
  const guides = [...site.guides,...topic.guides,...site.featured].map(guide=>({...guide,terms:guide.terms ?? topic.terms[guide.slug]}));
  const keywords = [...new Set([...site.keywords,...site.featured[0].terms.slice(0,3)])];
  const faq = [...site.featured.map(g=>[...g.entry,g.slug]),...topic.questions,...site.faq,
    ["第一次使用 GoodHR 需要做什么？", `用 GoodHR 账号登录后台，安装 Windows 或 macOS 本地程序。新建${site.platform}岗位，在招聘浏览器里登录自己的账号、核对筛选条件后启动。运行时请保持设备和浏览器在线。`],
    ["使用时有哪些限制？", "请遵守平台规则，在账号权限和资料授权范围内操作。GoodHR 不增加平台额度，无法保证账号不受限制。遇到异常请先暂停，通过 GoodHR 联系作者。"]
  ];
  const counterpart = site===hunter ? liepin : site===liepin ? hunter : null;
  const starts=startingPoints[site.id].map(([role,task,slug,id=site.id])=>{
    const destination=sites.find(entry=>entry.id===id);
    if(!destination?.featured.some(g=>g.slug===slug)) throw new Error("缺少指南："+id+"/"+slug);
    const path="/guides/"+slug+"/";
    const url=`https://${destination.domain}.goodhr.58it.cn`+path;
    return {role,task,url,href:id===site.id?path:url};
  });
  return {...site, starts, keywords, guides, reference:topic.reference, counterpart, origin:`https://${site.domain}.goodhr.58it.cn`, reply, faq};
}

/** pagesFor 生成唯一可访问路径，所有目录、地图和页面共用本清单。 */
export function pagesFor(site) {
  const {name, platform, tool} = site;
  return [
    {path:"/", kind:"home", terms:site.keywords, title:site.title, description:site.description},
    {path:"/guides/",kind:"guides",terms:[site.focus,name+"使用教程",platform+"招聘技巧"],title:`${site.focus}｜${name}使用教程`,description:site.guideIntro + site.guides.map(g => g.name).join("、") + "，附操作步骤和具体示例。"},
    {path:"/about/",kind:"about",terms:[name+"是什么",name+"怎么用",platform+"第三方工具"],title:site.aboutTitle ?? `${name}是什么？适用人群与使用说明`,description:`${site.audience}的 GoodHR 第三方工具，介绍${site.guides[0].name}、${site.guides[1].name}和${site.tool.name}的使用边界。`},
    {path:"/tool/",kind:"tool",terms:[tool.name,platform+"免费工具",name+"模板"],title:`${tool.name}｜${platform}实用工具`,description:tool.lead + "在线编辑，复制后自行使用，内容仅在当前页面处理。"},
    {path:"/pricing/",kind:"pricing",terms:[name+"价格",name+"多少钱",name+"免费试用"],title:site.pricingTitle ?? `${name}多少钱？GoodHR 试用与套餐价格`,description:`查看${name}当前在售套餐、有效天数、日均费用与注册赠送。${site.reply}`},
    ...site.guides.map(guide=>({path:`/guides/${guide.slug}/`,kind:"article",terms:guide.terms,title:guide.title,description:guide.intro,guide}))
  ];
}
