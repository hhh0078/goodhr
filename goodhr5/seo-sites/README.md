<!-- 文件作用：记录独立官网的人群研究、内容选题、价格来源、验证方式与发布边界。 -->
# GoodHR 招聘平台独立站

五个站分别提供可直接使用的工具和独立操作指南。共用 GoodHR 的账号、价格、支付和下载，不新建数据库、认证或运行服务。各站 site.mjs 和 hero.webp 维护平台内容与插画，shared/search-topics.mjs 按平台整理问答、文章和检索词，公共页面、交互和配色放在 shared 目录。

## 客户与搜索意图

2026-12-15 依据平台官方对招聘端的说明选择主题。下表是业务适配判断，未使用个人资料或搜索量估算。最适合 GoodHR 的是有招聘账号、持续找人或每天有重复沟通的人。纯求职、代投、查薪资等流量不列为目标。只偶尔招一个人的团队也可以先使用免费模板。

| 子域名与目录 | 优先服务的人和选择依据 | 搜索问题与独立工具 |
| --- | --- | --- |
| [lietou](https://lietou.goodhr.58it.cn/) · liepin-headhunter | 优先。参照[猎聘猎头协作业务](https://ir.liepin.com/product/)和[猎头顾问工作场景](https://m.liepin.com/a/78245083.shtml)，面向寻访员、做多个客户岗位的顾问、需要交接项目的猎企团队 | 猎头人才寻访、猎头人才库怎么查重、一人多岗如何跟进、猎头推荐报告怎么写。提供推荐报告草稿 |
| [boss](https://boss.goodhr.58it.cn/) · boss | [BOSS直聘的招聘方](https://ir.zhipin.com/about-us/company-profile)包含招聘专员与直接招人的老板。优先面向每天要从推荐列表发起多轮沟通的门店与企业 HR | BOSS直聘怎么自动回复、如何核实班次和底薪、怎么主动打招呼。提供招呼语生成器 |
| [liepin](https://liepin.goodhr.58it.cn/) · liepin | [猎聘企业版](https://ir.liepin.com/product/)服务 HR 和业务主管，优先面向有复杂岗位画像、需要多轮面试的企业 | 中高端简历怎么筛、自动回复如何分岗、面试评价怎么写。提供面试提纲 |
| [zhilian](https://zhilian.goodhr.58it.cn/) · zhilian | 参照[智联企业帮助中心](https://rd6.zhaopin.com/app/help)，重点面向需要搜索、联系不同城市与多个岗位人选的企业招聘专员 | 智联搜索与推荐怎么选、沟通岗位核对、跨城市咨询。提供初筛条件模板 |
| [51job](https://51job.goodhr.58it.cn/) · 51job | 参照[前程无忧企业招聘指南](https://zhinan.51job.com/qizhao/)，重点面向持续搜简历、邀投递、整理人才库的网才用户 | 人才搜索条件、邀投递与收到简历的区别、附件入库。提供邀投递模板 |

猎聘两站共用“猎聘助手”这个名称。企业站的搜索标题突出“企业招聘”，猎头站突出“猎头找人”。两站首页提供切换入口，账号选择和功能说明保留“猎聘企业端”和“猎聘猎头端”的区别。猎头站有 11 篇指南，其余每站 9 篇。每篇有场景、操作步骤和例子。每站另含首页、指南目录、工具、定价和关于本站。工具仅处理本页输入。按[搜索垃圾内容政策](https://developers.google.com/search/docs/essentials/spam-policies?hl=zh-cn)和[生成式搜索指南](https://developers.google.com/search/docs/fundamentals/ai-optimization-guide?hl=zh-cn)维护实际可用的内容，不批量替换平台名生产相似页面。

## HR 和猎头的搜索问题

优先把“工具叫什么”“怎么做”“遇到问题怎么办”放在同一条阅读路径。每站的 questions.mjs 提供三篇重点指南、首页短答和文内追问。普通指南和平台说明延用原有来源。五站合计 47 篇指南，61 条首页问答和 45 条文内问答。首份 HTML、FAQPage 和 llms-full.txt 使用同一份可见答案与定位链接，定价继续由主站提供。

| 网站 | HR 或猎头会怎么搜 | 具体回答 |
| --- | --- | --- |
| BOSS 直聘 | BOSS工具、BOSS自动化工具、有没有能筛简历和打招呼的软件 | [程序和插件怎么选](https://boss.goodhr.58it.cn/guides/automation/)、[打招呼没人回](https://boss.goodhr.58it.cn/guides/response-rate/)、[AI 回复后谁来接手](https://boss.goodhr.58it.cn/guides/chat-handoff/) |
| 猎聘猎头端 | 猎头工具、猎头找人软件、推荐过的人如何查重 | [人才地图](https://lietou.goodhr.58it.cn/guides/mapping/)、[避免撞单](https://lietou.goodhr.58it.cn/guides/duplicate-check/)、[客户迟迟不回复](https://lietou.goodhr.58it.cn/guides/client-feedback/) |
| 猎聘企业端 | 猎聘工具、企业招聘自动化、给主管的候选人推荐理由怎么写 | [选择工具](https://liepin.goodhr.58it.cn/guides/recruiting-tools/)、[候选人对比表](https://liepin.goodhr.58it.cn/guides/shortlist/)、[直招和猎头推荐重复](https://liepin.goodhr.58it.cn/guides/agency-intake/) |
| 智联招聘 | 智联招聘自动化工具、简历搜不到人、约好面试却不来 | [多岗工作安排](https://zhilian.goodhr.58it.cn/guides/automation/)、[换搜索词](https://zhilian.goodhr.58it.cn/guides/search-terms/)、[到面率与改期](https://zhilian.goodhr.58it.cn/guides/attendance/) |
| 前程无忧 | 51job工具、无忧网才助手、邀投递没效果、跨平台简历怎么整理 | [招聘自动化](https://51job.goodhr.58it.cn/guides/automation/)、[邀请与投递统计](https://51job.goodhr.58it.cn/guides/invite-metrics/)、[简历版本核对](https://51job.goodhr.58it.cn/guides/resume-versions/) |

选题时对照[招聘端工具的常见叫法](https://github.com/ggq-eng/boss-hr-desktop)、[简历寻访岗位的工作内容](https://www.zhaopin.com/jobdetail/CC000638920J40850924114.htm)、[猎头渠道查重与反馈](https://www.mokahr.com/solution/hunter)和[前程无忧企业使用手册](https://mkt.51job.com/pm/ehire/Ehire_help221107.pdf)。这些公开样本用于选题，未接入关键词流量数据。GoodHR 能力以本项目及已开放的平台为准。算例使用假设数据。后续用各站真实查询、点击及试用表现调整优先级。

## 数据与能力

- 构建时由 esbuild 引入现有 frontend-next/lib/public-data.ts 中的 getPublicPricing 和 ai-time-plan-pricing.ts 中的 timePlanRates。构建机和服务端定时任务访问主站公开的 /api/payment/time-plans 与 /api/system/app-config。仅展示在售项，赠金缺失时不承诺具体数额。年付日均价只有在 yearly 套餐存在、期限为 365 天且金额有效时展示。首页、定价页、JSON-LD 报价和 AI 全文读取同一份套餐。网页脚本没有读价请求。
- 右上角进入后台、免费试用均指向主站 /login。订阅沿用主站登录后选择对应 time_plan 的路径，所有支付在 GoodHR 内完成。未开启脚本也能查看正文、金额、天数、赠金和订阅链接。
- 按 cloud/backend/internal/httpapi/auto_reply_rollout.go 的开放名单，BOSS直聘、猎聘企业端、智联招聘支持自动回复测试。猎头端与前程无忧介绍主动沟通和人工跟进。若后台更新开放范围，同步核对 shared/catalog.mjs、各站指南及问答。
- 每站有规范地址、站点地图、robots.txt、静态 HTML、JSON-LD、llms.txt 和 llms-full.txt。指南开头给出明确答复，标明适用范围、平台说明和费用出处。首页的业务问答可以直接进入对应指南。全文包含规范链接、问答、操作步骤、示例及报价。使用 [AgentMarkup](https://github.com/agentmarkup/agentmarkup) 的 MIT 许可核心包生成阅读目录、序列化结构化数据并验收。llms.txt 是供支持该格式的工具发现内容的补充。收录、自然搜索点击、AI 引用、进入主站和试用转化需在发布后分别观察。可按五个子域名拆分站长平台和现有访问日志，避免引入跨站跟踪。

## 服务端价格刷新

构建时从 GoodHR 获取在售套餐，无法读取时终止构建。构建输出 server-dist/refresh.mjs 是自包含的 Node 程序，仅放在服务器的 /opt/goodhr-seo/refresh.mjs，禁止发布到公开目录。此程序与同次构建的 dist 五站配套更新。静态文件带渲染版本号，程序检查五站的版本和规范地址后才会写入。部署新版本时先验收静态文件，再切换刷新程序。

宝塔任务“GoodHR 五站价格同步”每分钟执行一次，使用 www 身份并加互斥锁。调用命令为 `/usr/bin/flock -n /opt/goodhr-seo/refresh.lock /usr/sbin/runuser -u www -- /usr/bin/node /opt/goodhr-seo/refresh.mjs --check`。仅内容变化时用临时文件原子替换各站的 index.html、pricing/index.html 和 llms-full.txt。同一轮五站共用两次公开读取。接口暂不可用或响应格式异常时不展示失效的金额，保留主站入口。恢复后下轮自动更新。定时任务停止时页面保留最后一次生成结果，可在宝塔查看运行日志。

## 开发与验收

从仓库 goodhr5/seo-sites 运行，使用 Node 22.14 或更高版本。先检查 npm 镜像。首次使用执行 `npm ci`。

- `npm test` 构建 dist 下五个独立目录，检查地图、阅读目录、唯一标题和描述、正文、问答与链接，另在临时目录模拟改价、下架、故障和版本冲突。
- `node search-report.mjs` 从同一套站点资料生成 `reports/goodhr-search-questions.csv`，可用 Excel 按平台和读者筛选。相同搜索词在单个站内只列一次，问答网址定位到原文。选题清单不随网站部署。
- `npm run preview` 在 127.0.0.1 的 4321 至 4325 端口依次预览猎头、BOSS、猎聘企业、智联、前程无忧。
- `npm run test:ui` 使用 Chrome 的桌面和手机视口校验所有页面，检查真实接口、禁用 JavaScript 的首屏价格、菜单和复制，截图写到 reports。可用 CHROME_BIN 指定 Chrome。测试不会登录、购买或给候选人发送消息。
- `node tests/geo.mjs` 检查预览版的阅读入口、站点地图及每篇指南的全文出处。`node tests/geo.mjs --live` 从 HTTPS 原始响应重新验收，结果存放在 reports。工具得分仅用于排查技术问题。
- `node tests/browser.mjs --live` 通过正式 HTTPS 逐站核查。另用 [Lighthouse](https://github.com/GoogleChrome/lighthouse) 手机模式检查首页，工具采用 Apache-2.0 许可。自动分数仅代表本次测试环境。
- 发布时仅将 dist 各站内的文件放入对应的宝塔静态项目，根目录为 /www/wwwroot/对应完整域名。启用独立 HTTPS，保留真实的 404。先核对域名、输出清单、证书及 Nginx 配置，再分别访问首页、定价、工具、全部指南和搜索目录。主站前后端、数据库及客户端不在本目录的发布范围。
- 插画提示与来源见 [ART.md](ART.md)。
