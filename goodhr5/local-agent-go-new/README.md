<!-- 文件作用说明：向开发者介绍 local-agent-go-new 的重构目标、技术组成和文档阅读顺序。 -->

# GoodHR 新本地程序

本机联调、Windows/macOS 安装包、测试与正式环境发布的完整步骤，统一见 [运行、打包与部署说明](../DEPLOYMENT.md)。打包参数 `dev` 连接测试服务器，`build` 连接正式服务器；本机 localhost 联调使用源码启动方式。

`local-agent-go-new` 是按清晰边界重构后的 GoodHR 本地程序。它保留 Camoufox 及其反检测增强，由严格 TypeScript Worker 调用浏览器，Go 负责任务流程和平台适配。

本地程序会分别打包为 **Windows x64 版** 和 **macOS 版（Apple Silicon 与 Intel）**。修改公共流程、运行组件或系统能力时必须同时适配三个目标；平台规则见 [开发规范](AGENTS.md#双平台适配与验证)，Node、Camoufox 和 OCR 安装与平台差异见 [本地程序流程](docs/runtime-flow.md#支持的平台与运行组件安装)。Windows 测试通过不能代表 Mac 已验证。

从 6.3.6.2 起，GoodHR 打开的浏览器暂停加载简历助手、书签助手、uBlock Origin 和自定义扩展。更新前请退出本地程序和招聘浏览器。已有书签、账号资料、扩展文件及单独安装在其他浏览器里的插件保持原样。此前的扩展准备流程见 [临时插件更新说明](docs/firefox-temporary-extension.md)。

## 技术组成

### BOSS 自动回复的未读巡查和送达核对

右侧联系人列表会滚动加载。一屏没有红点时，本地程序读取消息入口的未读总数，在联系人列表内滚动，等待 BOSS 更新后按会话编号识别新行。服务器沿用每个账号的消息处理记录。岗位未匹配时，简历邀请和同批来信按人工处理，下一轮继续找其他会话。

发送文字后，BOSS 可能把联系人排到列表顶端。回读会检查原页面、聊天姓名、三个原生候选人编号、岗位，以及原来信之后正文一致的己方气泡。只有回读可以在列表选中行卸载时继续。发送和索要资料仍要求原会话身份核验，送达不确定时保留防重记录。

Windows x64、macOS arm64 和 macOS amd64 共用 `internal/platform/boss` 的真实滚轮和聊天读取实现。启动未读、虚拟行复用、到边界后重新巡查和错人保护可用 `go test ./internal/platform/boss` 验证，岗位跳过及防重用 `go test ./internal/flow/auto_reply ./internal/replybridge` 验证。

### 自动回复启动与 BOSS 窗口恢复（6.3.4.22）

招聘浏览器尚未打开、没有标签页或停在空白页时，启动接口会提示先打开招聘平台。已恢复的窗口仅有一个招聘标签时，即使当前页标记丢失，也可识别平台。多个标签且没有明确当前页时，界面会提示先选择平台。

BOSS 自动回复在当前标签页检查消息悬浮按钮、未读角标或已展开的消息栏。没有未读数也可启动。首次没找到时原地等 3 秒再查一次，不打开、切换或刷新页面。两次都找不到时，在运行日志「检查候选人消息入口」展开查看两次的页面类别、标签数量、各项检查结果和耗时。只记录分类，不保存网址、标题、聊天内容或候选人信息。核对候选人及实际发送时仍严格校验当前会话。列表在读取中换位、旧行消失时，会丢弃该次结果再读一次。再次失败会记录原因。

Windows x64、macOS Apple Silicon 和 Intel 共用 `internal/platform/boss/reply_inbox_entry.go`，直接复用浏览器只读查询，无系统专属调用。运行 `go test ./internal/platform/boss ./internal/cloudserver` 检查等待、取消、换页保护和日志，再分别编译三种客户端。真机验收时检查启动前已登录、非推荐页、未读数为零和入口延迟出现等情形。

Windows x64、macOS Apple Silicon 和 Intel 共用 `internal/api/local_auto_reply.go` 的启动判断和 `internal/platform/boss` 的名单读取，三种目标均已编译。Apple Silicon 已通过真实登录页面验证，读到 43 个联系人和 22 个未读。在隔离测试库确认这批记录后，第二轮相同名单新增待办为 0。Windows 和 Intel Mac 的安装运行待对应设备验证。

### BOSS 启动前未读与等待状态修复（2026-11-27）

BOSS 全部联系人快照复用现有可见未读数字选择器，每轮读取编号、姓名和未读，不再沿用缓存里的红点。明确未读进入服务器待核对队列时，不受本次开始监听时间限制；已建立旧基线的未读也能在升级后重新核对。没有未读的旧联系人仍只建立基线。红点只负责发现会话，实际回复继续核对聊天里的候选人消息、最后一条人工回复、消息编号、发送账本及删除边界；打开后红点消失不清除已经保存的采集待办，发送结果不明也不重发。

云端新增实时中文扫描和等待进度，初始化阶段显示中文。内部错误阶段继续单独保留，发生操作错误时不以正常等待文案覆盖；空闲扫描不重复写运行审计。这两处修复需服务器自动回复程序与新版客户端配套更新。

Windows x64、macOS arm64、macOS amd64 共用本次 Go 流程和 BOSS 适配，没有新增系统专属调用、页面脚本或数据库迁移。回归覆盖首次未读、旧基线升级、未读计数缓存刷新、人工已回复的历史消息、重启后的消息与发送去重、发送结果不明及删除保护，并通过相关包的 race 检查和三个客户端目标、Linux 服务器编译。Mac arm64 真实页面只读验证可识别 40 行中的 1 条未读，约 2.5 秒；真实发送验收以及 Windows、Intel Mac 安装运行仍需对应设备验证。

- Go：本地 HTTP 服务、任务流程、平台适配、本地数据、AI/OCR、运行组件和系统能力。
- TypeScript：Browser Worker 和强类型浏览器封装能力。
- Camoufox：浏览器运行和反检测增强。
- SQLite：保存本地任务状态、统一步骤日志、候选人动作摘要、自动回复去重摘要和下载结果。

## 唯一正式链路

```text
Go 主流程
  -> Go 平台适配
  -> Go Browser Client
  -> TypeScript 封装能力
  -> TypeScript 原子能力
  -> Camoufox
```

## 开发前阅读顺序

1. `AGENTS.md`
2. `docs/architecture.md`
3. `docs/directory-rules.md`
4. `docs/browser-worker-design.md`
5. `docs/runtime-flow.md`
6. `docs/migration-plan.md`
7. `docs/legacy-capability-matrix.md`

## 已实现主流程

```text
StartTask
  -> RunPreflightChecks
  -> 获取任务和 Profile 锁
  -> DispatchTaskFlow
      -> GreetingFlow
      -> AutoReplyFlow
  -> 保存最终状态并同步云端摘要
```

启动前检查按顺序覆盖请求、本地目录、登录、岗位、按任务需要检查会员、个人运行配置、本地平台配置、Profile、冲突、Node、Worker、Camoufox、SQLite、AI/OCR 和系统防睡眠。任务运行期间每批候选人和每轮自动回复还会重新检查登录态。

会员权限由云端统一返回：免费版可以运行关键词或 OCR 的基础打招呼任务；Plus 基础版和 Max 全能版都可以运行 AI 筛选与 AI 打招呼；只有 Max 全能版可以启动自动回复。本地程序必须同时校验 `active`、`allow_ai` 和 `allow_auto_reply`，不能只看会员名称或到期时间。

## 按下鼠标前的悬停诊断

Windows x64、macOS arm64 和 macOS amd64 共用 Worker 的 `browser/actions/stable-position.ts` 和 `hover-diagnostic.ts`。点击和输入沿用原有连续三次稳定、1 像素容差、最多两轮移动及唯一悬停命中规则，不新增点击或发送。失败时通过 `logging/logger.ts` 的 `output.hover_checks` 随原岗位日志上传，各轮分别记录阶段、样本数、移动指令的落点与边界、核验时边界和原因。未执行命中检查时数量为 null，实际未命中为 0。异常只记类别，不保存页面文字、属性或截图。

未命中时在同一文档内限时复查最内层悬停元素，区分目标数量变化、复查时已命中、无悬停、上层容器、其他元素区域与落点重叠、区域偏离，以及读取失败。复查样本不代表原生光标坐标，区域重叠不能单独证明浮层遮挡。剩余时间不足时跳过复查，结果不用于放行操作。取消、原生鼠标故障继续按原错误处理。

验证方式为 Worker 的 `npm test`（含本机 Firefox 合成页面和两种文档模式）、Go 的 `TestHoverChecksReachSharedLog` 及三目标编译。Mac 另以打包脚本核对双架构程序与原生依赖。模拟页面不能代替 Windows 和两种 Mac 在真实招聘平台上的复现。

## BOSS 详情入口悬停适配（2026-11-11）

BOSS 部分页面的基础信息 `.base-info.join-text-wrap` 使用 `pointer-events: none`，直接定位摘要会被真实悬停检查拦住，出现移动却没有按下鼠标。`internal/platform/boss/config.json` 的 `candidate.open_target` 使用完整对象数组：先尝试接收事件的 `.row:has(> .base-info.join-text-wrap)`，再尝试旧页面的 `.base-info.join-text-wrap`。

共用 Go 详情流程展开数组，保留每条入口的候选人身份、父级和框架约束，相同完整定位去重。每条入口只发起一次点击请求，详情打开后停止；结果不确定时先检查详情，弹窗已出现时只等正文，不继续点击背后卡片。旧的单对象配置和独立备用入口仍兼容。Worker 的元素等待轮询保留，不额外重发点击请求。

Windows x64、macOS arm64 和 macOS amd64 共用这一份配置和流程。配置通过 `internal/platform/config.go` 的 `go:embed` 随 Go 程序发布，后台修改不会覆盖已安装客户端；Windows 必须从包含本次改动的源码重新打包。

验证：macOS arm64 已登录 BOSS 页面确认样式并实际打开详情；隔离 Camoufox 的 `TestHotSearchWholeCardBrowser` 同时覆盖摘要穿透的新卡片和没有外层 row 的旧卡片，两种详情均打开，相邻姓名、招呼按钮及热搜入口点击均为零。单元测试覆盖逐条一次、成功停止、重复配置、旧单对象、取消及断线停止；三个目标的 Go 编译通过。Windows 与 Intel Mac 的真实运行尚未验证。

## macOS 重复打开与正常退出（6.3.2）

Mac 的 `.app` 入口改为 `packaging/macos/launcher.m` 原生 AppKit 启动器，响应 Finder 重复打开事件，并在菜单栏显示 HR。菜单可打开控制台或退出本地程序；退出先通知 Go 正常收尾，等待任务、浏览器和数据处理结束，不强杀进程。Go 更新流程正常退出后，启动器也随之退出。

安装器升级前核对当前用户、命令行和实际可执行文件，正常退出 `/Applications` 下的旧程序；默认端口被项目 release 中同 bundle ID 的 GoodHR 占用时也会处理，避免安装新版本后网页仍连接旧版本。身份不符的进程不停止。登录资料保留；安装过程等待旧版退出后再替换文件。

Windows 保持原有启动和安装方式，不编译 AppKit 文件。Mac 打包脚本分别验证 Go 与原生启动器的 arm64、x86_64 两个架构，并打入两套 Worker 原生依赖。`GOODHR_MAC_LAUNCHER_TEST=1 go test ./cmd/goodhr-local-agent -run '^TestMac'` 在 Mac arm64 桌面通过独立应用验证重复打开回执、等待业务收尾和安装器身份核对，不连接用户的浏览器或登录资料；Intel 真机安装、Windows 真机运行仍需对应设备验收。

## 候选人断点与智联选岗（2026-11-11）

所有平台支持保存最后连续处理完成的位置，再次开始先核对断点，找不到或名单顺序变化则从头。前程无忧候选人每批20人，联系人上限不变；智联选岗等待搜索加载和稳定，并按完整标题匹配。实现、跨系统规则、真实验收及未完成范围见 [断点续跑与智联选岗](docs/candidate-resume-and-zhaopin-job.md)。新流程随 Go 程序发布，需要重新打包才能用于正在安装的客户端。

## 连接超时与闪退日志

运行日志不再写入用户目录中的 `goodhr.jsonl` 或 `crash.log`。Go、Browser Worker 和 OCR 的诊断统一自动上传到云端“全部日志”，包含错误原因、动作、步骤、耗时、调用栈及原生输入诊断；读取和输入错误不再被替换成“详细内容保存在本机”。登录前的启动记录仅在内存短暂等待，登录成功后上传。普通日志每秒批量上传，错误立即唤醒上传，正常退出前再限时提交最后记录。

只使用有上限的内存在途缓冲，不创建离线日志文件或 SQLite 离线日志队列。上传失败、待上传数量和缓冲溢出数量通过 `/health` 的 `log_upload` 返回，不把失败显示为成功。云端普通记录和错误记录分别保留最近一千条，避免正常字段读取淹没关键故障。已存在的历史日志不在本次升级中删除。

Cookie、Token、密码、聊天和简历正文不会通过通用运行日志上传；排障错误码、步骤和耗时保留。原有岗位任务记录仍供本地控制台使用，其排障摘要自动同步到云端，不要求用户查看数据库。主动打招呼流程已经授权的 AI 失败诊断继续走其原有专用上传接口。

Windows x64 与 macOS arm64/amd64 使用同一 Go 上传链路，没有系统专属文件路径。直接强制杀进程、断电、Go 运行时致命退出会终止上传，纯在线模式不能保证收到进程死亡后的最后堆栈；已上传记录仍在云端。可捕获 panic、Worker 与浏览器退出诊断走正常上传通道。

### 错误正文与详细诊断（2026-11-26）

错误正文只显示实际失败原因，不再自动追加暂停、保留窗口或重试话术。`internal/browser/contract/error.go` 与 `internal/flow/lifecycle/worker_log.go` 保留目标和实际尝试次数；Worker 按超时、连接中断、请求取消、鼠标输入超时或窗口未就绪分别报错。错误码、原始异常、调用栈、请求编号、阶段、耗时和入参出参仍走原来的记录与上传链路，后台和分享页可展开查看；精简正文不清理历史数据。

Windows x64、macOS arm64 和 macOS amd64 共用这些 Go 与 TypeScript 实现，没有新增系统分支。暂停、队列隔离、输入停止和恢复判定仍按原有错误码及结构化字段执行。验证包含错误正文与完整诊断的保存、上传回归，Worker 超时和取消保护测试，以及三个 Go 目标编译；后台与分享页另做桌面和手机展示检查。编译和合成页面验证不能代替 Windows、Intel Mac 真机或实际招聘账号验收。

### 正式名单读取时限与批次统计（2026-11-26）

BOSS 的 `candidate_read_timeout_ms` 设为 120000：一次正式名单读取（含姓名缺失后的补读）总计约两分钟；单次 Worker 请求在 Go 截止前预留两秒返回诊断。其他平台继续使用原来的请求预算。加载探测、名单头部比对、视口起点定位、滚动、点击和发送不借用这项延长；任务停止和更早的上级截止时间仍然优先。

所有平台通过正式任务的 `loggedRuntime.FindCandidates` 为每批保存一条 `platform/find_candidates` 岗位日志，并沿现有上传链路进入后台和分享页。摘要包含计划人数、末次实际读完整卡人数、整批耗时、最终可用人数、请求次数和成功/失败/超时/取消结果；只有成功且非空的批次计算平均每人耗时。多次读取取末次请求人数，平均耗时包含整批补读开销，不把重读人数相加。详情保留每次请求的编号、次数、耗时与人数，以及原来的错误码、原始异常、调用栈和故障诊断。

人数以 Worker 真正读完整张卡片为准，不用正在读取的列表序号推算；同一卡片内部补读不重复计数。实际观察到空名单记零，定位前失败或旧组件未提供统计记“未确认”。超时或取消后冻结计数，没有把半批数据交给任务时最终可用数为零。统计只保存数字和请求编号，不包含候选人的字段正文。

Windows x64、macOS arm64、macOS amd64 共用 Go 收集与日志、Worker 计数实现，没有系统专属路径。验证包含三目标编译、真实本机 HTTP 的成功/部分超时/取消、旧协议与坏元数据兼容、所有平台正式入口及 SQLite 保存到上传的计数一致性。安装器和双架构命令行另在 Mac 验证；Windows、Intel Mac 真机及招聘账号中的读取速度仍需实际运行日志确认。

### AI 字段兼容、逐次请求日志与备用接口（2026-11-26）

候选人评分先独立读取 `score/reason`，兼容有限数值字符串；只评分时不解析多余简历字段。开启生成简历时，只解析实际选中的顶层或 `resume` 对象：未知薪资的空白字符串记为 `null`，数值字符串保持原数值，数字型文字保留原始字面值以免号码丢精度；集合支持 `null`、空白字符串和空数组，数组内 `null` 不生成虚构经历。对象冒充数组、非数值薪资、布尔值冒充文字等继续报具体字段与原文字节位置，不猜测金额单位、不补日期。原始 AI 返回和诊断继续保留；完整响应后的处理错误与真正中断分别提示。

每轮分析有 `analysis_group_id`，每个真实 HTTP 请求有独立 `client_request_id`。本地和服务器分别记录开始、结束、实际模型、主用/备用、次数、耗时、HTTP 状态、失败原因、退避和是否继续重试；平台提供安全请求编号时一并记录。失败后最终成功仍保留前次失败。固定任务/岗位归属随上下文传递，后台尾流不能借用当前岗位；本地记录经 SQLite 和原有上传接口进入岗位日志和分享页，云端自动回复经 `runtime_events` 权威账本安全投影读取。本地日志重新上传不覆盖云端请求记录；清空以可见性截止标记处理，权威账本不删除。模型输入、简历/聊天正文和密钥不加入这些请求元数据。服务端扩展回执只在可信内置接口及诊断协商时接收，旧服务端没有回执保持未知。

服务器仍统一执行原有最多四次上游请求；本地不为业务字段错误新增模型重发，已取得评分后中断不重新请求。超管在“系统配置 → 公共系统配置 → 备用AI”配置接口、密钥、模型并启用后，可重试失败的后续上游请求完整切换备用三项；未启用时沿用原路径。原独立菜单已移除，旧链接跳转到公共配置对应页签，复用当前配置的保存按钮。零售计费仍按用户当前所选模型规则，真实调用的备用模型另记日志。配置默认关闭，密钥读取不回显、留空保留；公共及充值配置保存均比较原始配置，冲突保留草稿，避免旧页面覆盖新备用配置。

每次失败另记实际服务错误说明、错误码、已接收字节数和截断标记。标准JSON错误只读取错误字段，HTML只提取错误标题，JSON校验失败保留具体语法原因；不复制成功模型正文或请求回显。安全错误详情最多4KiB，协商响应头仍限制整头8KiB、每次最多1KiB并明确标记短摘；最终失败HTTP正文保留四次的更详细说明，原HTTP错误诊断沿原链保留。最终正文优先显示实际终止原因，不再只有“重试耗尽”。支持新错误详情能力头的客户端收到422；旧版收到同样不可重试的424，防旧400/422关键词规则把model/额度误当成新增致命错误；401/402等原终止规则、重试次数和扣费规则不变。取消与结算中止按真实终止原因报告，先前失败后成功不会把任务标记失败。

以上为 Windows x64、Mac arm64/amd64 共用 Go 实现，没有系统专属路径；云端主备重试随后端发布，本地字段兼容与岗位请求日志需更新本地程序。验证覆盖三目标编译、HTTP 失败到成功/耗尽/取消/提前评分保护、真实日志保存上传到公开分享，以及备用配置权限和桌面/手机页面。真实平台耗时、收费和 Windows/Intel Mac 安装仍需实际设备与用户配置后确认。

## 本地接口

- `POST /api/v1/tasks/start`：启动主动打招呼或自动回复。
- `POST /api/v1/tasks/stop`：安全停止任务。
- `GET /api/v1/tasks/{task_id}`：读取任务状态。
- `GET /api/v1/runtime/status`：查看 Node 和 Worker 状态。
- `POST /api/v1/runtime/ensure`：启动 Worker。
- `POST /api/v1/runtime/install`：按云端清单异步安装 Node 22+、Camoufox 和可选 OCR，支持 SHA256、安全解压和失败回滚。
- `GET /api/v1/diagnostics`：检查目录、端口、运行组件和 Profile 锁。
- `GET|POST /api/v1/app-update/*`：读取程序更新进度并启动安装包更新。
- `POST /api/v1/page/open`：唯一浏览器打开入口，统一启动或复用 Profile、打开页面，并支持 `new_tab=true` 新增标签页和旧版 `new_page=true` 兼容字段。
- `GET /api/v1/browser/status`、`POST /api/v1/browser/stop`：读取或关闭当前浏览器，不提供第二个启动入口。
- `GET /api/v1/downloads`：查看 Worker 监听到的下载成功、失败和处理中记录。
- `GET /api/v1/downloads/history`：查看 SQLite 中已结束的下载历史；旧版 `/api/v1/local/downloads` 路径继续可用。
- `POST /api/v1/downloads/configure`：切换后续下载目录。
- `POST /api/v1/downloads/clear`：清空下载记录，不删除文件。
- `POST /api/v1/files/open|reveal`：打开下载文件或在 Finder 中定位，路径必须是绝对路径，并位于默认目录或 Worker 已成功使用过的下载目录。

Worker 的完整协议见 `contracts/browser-api.md`。

页面打开会优先复用同域名、同目标路径的已有标签页，避免刷新掉用户手动设置的筛选条件；传入 `new_tab=true` 时会始终新增并切换到一个标签页，登录页即使带有回跳参数也不会被误复用。真实滚轮使用元素位置或截图变化验证结果，不读取页面内部滚动状态，也不向招聘页面注入或执行 JavaScript。

Camoufox（Firefox 反检测内核）负责指纹伪装：同一个持久化 Profile 会在 Profile 目录维护一份稳定指纹文件（`goodhr-fingerprint.json`），同一账号指纹不漂移。原生拟人鼠标由浏览器生成曲线，个人配置的 `mouse_speed` 决定整段移动的计划耗时；Worker 只发送一次目标坐标，继续保留随机安全落点、点击停顿、输入焦点检查和异常松键。

| 鼠标档位 | 协议值 | 整段移动计划耗时 |
| --- | --- | --- |
| 超快 | `ultra_fast` | 90–210 毫秒 |
| 快速（默认） | `fast` | 180–360 毫秒 |
| 标准 | `standard` | 350–650 毫秒 |
| 舒缓 | `relaxed` | 650–1100 毫秒 |
| 慢速 | `slow` | 1100–1800 毫秒 |

设置由 Go 读取云端个人配置，随浏览器启动请求传给 Worker；手动打开浏览器的统一入口也会补齐当前登录用户的档位。旧云端缺失该字段时默认快速；没有登录信息的打开请求保留现有窗口档位。运行中的窗口遇到新档位会提示先关闭并重新打开，避免显示保存成功但继续使用旧速度。

Windows 和 macOS 共用 `worker/src/browser/session/mouse-speed.ts`、`launch-options.ts` 与 `internal/runtime/mouse_safety.js`。启动时同时设置原生 `humanize:minTime` / `humanize:maxTime` 和 Firefox 内部时长偏好；v12 原生输入补丁按整段截止时刻发送轨迹，并在回执较慢时跳过迟到中间点，保留最终落点。资源路径继续按实际组件根目录解析，包括 macOS `.app/Contents/Resources`。这些代码只操作浏览器内部输入通道，不向招聘页面注入脚本。

表中区间是轨迹计划时长，最终原生回执、系统调度和窗口恢复可能增加少量耗时，不能当成任何机器上严格的墙钟上限。2026-10-18 Windows 当前旧版 `humanize: 0.8` / v11 样本中，1–1000 像素移动共 30 次实测为 189–911 毫秒；v12 的五档完整轨迹与短距离下限已通过虚拟时钟测试。本次先发 Windows；Mac 运行效果仍需真机补测，交叉编译不代表 Mac 运行验收。

语言与时区固定为 zh-CN 和 Asia/Shanghai：用户与招聘平台均在中国大陆，指纹身份保持一致即可，不启用 Camoufox 的 geoip（按代理 IP 动态匹配时区、语言和经纬度），因此也不需要 GeoLite2 数据库、不产生额外的联网探测；启动参数中的 `geoip` 字段为旧版兼容保留，传入后不生效。

Windows x64 和 macOS 两种架构共用以下设置。手动打开、打招呼和自动回复不再传扩展路径。`internal/bootstrap/browser_extension.go` 仍检查浏览器占用，跳过简历插件下载。`internal/runtime/manager.go` 暂停 UBO 修复，`worker/src/browser/session/launch-options.ts` 提交空扩展列表并排除 SDK 默认 UBO。macOS 在 `browser-session.ts` 同时跳过历史签名包安装。浏览器中文语言包仍正常初始化。

验证时运行 `go test ./...` 和 Worker 的 `npm test`。使用独立配置启动浏览器，核对旧客户端传入扩展路径时仍返回空列表，关闭重开后原登录资料和书签保留。旧版扩展加载调用以注释保留。UBO 许可证和 [对应源码](https://github.com/gorhill/uBlock/tree/1.75.0) 不变。

书签栏偏好与书签资源仍由 `internal/profile` 准备。暂停书签扩展期间，新配置不会自动添加默认招聘网站入口。

书签栏兼容修正：程序会覆盖 Camoufox 主题的强制隐藏规则、把组件策略中的 `DisplayBookmarksToolbar` 改为 `always`，并将浏览器布局资源里的书签组件固定在书签栏。修改 `browser/omni.ja` 前保留 `omni.ja.goodhr-original` 原始备份，其他压缩资源原样保留；旧 Profile 的其他工具栏布局不变，只恢复误放到地址栏的书签组件，恢复保存后清除临时布局覆盖。用户仍可通过浏览器菜单显示或隐藏书签栏。

浏览器使用 Firefox 原生下载管理，已有标签页、新标签页和用户手动下载都正常进入浏览器自己的下载面板及“我的足迹 → 下载”。浏览器负责真实文件名、保存位置、重名处理、历史记录与文件打开/定位；Worker 不再调用 `download.saveAs`，只读取浏览器的本机会话状态快照。Go 每秒同步一次成功或失败终态，保存 SQLite 记录；首次成功时继续显示十秒下载提示。文件接口会检查真实路径并阻止软链接越过下载目录；切换目录必须等待浏览器确认，只影响后续下载。GoodHR 的清空记录不删除文件，也不清除浏览器原生历史。Worker 不反向调用 Go 业务接口。

运行组件会在首次启动和组件安装完成后修正 Camoufox 自身的下载通道，并保留 `omni.ja.goodhr-original` 原始备份；启动参数 `-purgecaches` 刷新浏览器代码缓存，让已有 Profile 立即使用新资源，不清除登录状态、书签或下载历史。下载观察模块不访问网页 DOM，不向招聘页面注入脚本。组件版本不匹配时明确报错，不强行修改未知资源。安装新包后先退出本地程序和浏览器，再启动生效；旧版由 GoodHR 保存的文件仍保留在原目录，其历史仍可在 GoodHR 中查看，不会补写成 Firefox 原生下载历史。

四个平台都按 `entry.go`、`position.go`、`candidate.go`、`detail.go`、`greet.go`、`followup.go`、`reply.go` 和 `runtime.go` 分责。每个平台目录中的 `config.json` 是带中文属性说明的本地运行配置和能力核对表，通过 `go:embed` 随 Go 程序一起编译，也是平台 URL、行为和选择器的唯一来源；本地程序不会向云端读取或合并平台配置。配置中的 `pending_selectors` 表示旧版也没有可确认的配置，自动回复缺少真实页面地址或选择器时会在启动前明确拦截。

本地程序启动后会打开前端控制台并附加实际 `local_port`。源码开发默认打开 `http://localhost:5173/admin/`，`build` 包打开 `https://goodhr.58it.cn/admin/`，`dev` 包打开 `https://goodhr-test.ai.58it.cn/admin/`；云端 API 地址和前端地址互不混用。新版不托管、不下载第二份本地静态控制台。
如果固定端口上已经是一个健康的 GoodHR 本地程序，新进程只会复用该实例、打开现有控制台后退出；不会结束不明端口占用者。
本地 Go 服务默认监听 `127.0.0.1:43129`，启动参数传入其他端口时，控制台仍以 URL 中的实际 `local_port` 为准；前端没有收到端口时也默认探测 `43129`。内部 Browser Worker 继续使用 `39881`。

AI 客户端支持普通 JSON 和 SSE 流式响应，遇到 429、5xx 或临时网络错误最多重试三次；`detail_mode=ai` 会把真实滚轮生成的分段截图交给多模态模型。OCR 使用常驻 JSON 行协议，运行组件压缩包多一层目录时也会递归找到可执行文件。

Go 与 Worker 步骤日志统一写入岗位日志，每个岗位只保留最近 1000 条。主程序、Worker 和 OCR 运行诊断统一在线上传，不再写本地日志文件。本地任务、候选人、会话、下载和步骤摘要保留 90 天；OCR/AI 临时截图读取后立即删除，启动时还会清理崩溃遗留截图、组件压缩包和旧更新包。

程序启动时会把上次异常退出遗留的 `running` 任务改成明确失败状态。任务运行期间每 30 秒检测一次时间断层，电脑休眠后恢复且断层超过 2 分钟时会停止当前任务，避免在页面状态已经变化后继续点击。

## 构建与运行

依赖镜像确认后执行：

```bash
./scripts/prepare-runtime.sh
./scripts/build.sh
./bin/goodhr-local-agent
```

`prepare-runtime.sh` 会安装锁定的 Worker 依赖，并通过官方 `npx camoufox-js fetch` 下载 Camoufox 反检测浏览器（开发环境走 GitHub Releases；生产环境由 Go 安装器按云端清单从自建 OSS 下载并做 SHA256 校验）。Go 不会改为普通浏览器，也不会绕过 Camoufox。

开发环境可以执行：

```bash
./scripts/run-dev.sh
```

本地程序版本号默认是 `6`。需要临时覆盖时执行：

```bash
./scripts/run-dev.sh --version 6.1
```

下载同步在 Browser Worker 第一次启动前会安静等待，不会把正常的未启动状态打印成错误；Worker 曾经连接成功后如果意外断开，仍会记录提醒。

Windows、Mac 打包入口和中文用法统一放在 [`package-tools/`](package-tools/README.md)。Windows 分发 ZIP 包含安装程序和 `安装教程图片.jpg`；Mac 包不放图片。旧脚本路径继续可用。

macOS 正式包只在 Mac 上生成：

```bash
./scripts/package-release.sh 6 build
```

Windows x64 正式包在 Windows 上生成，不能和 macOS 包混用：

```powershell
cd D:\work\good-hr-ai-js\goodhr5\local-agent-go-new
.\scripts\package-windows.ps1 -Version 6 build
```

该脚本使用带 BOM 的 UTF-8 编码，兼容 Windows 自带的 Windows PowerShell 5.1。命令行也可以使用 `scripts\package-windows.bat 6 build`。版本号换成实际发布版本即可。打包机需要 Go、Node.js 22+ 和 Inno Setup 6；脚本默认使用 npm 国内镜像 `https://registry.npmmirror.com` 和 Go 国内镜像 `https://goproxy.cn,direct`。

中文界面首次启动：程序内置匹配 Firefox 152 的中文语言包。新建浏览器配置会先隐藏启动并正常关闭一次，保存语言包注册结果后才显示窗口；已有配置已启用中文时跳过这一步。初始化不打开招聘网站，也不会循环启动。首次启动会多等待几秒。

浏览器窗口交互：本地程序启动和组件下载完成后，自动在 Camoufox 的 `chrome.css` 末尾补齐标签点击修正，避免标签栏被当成窗口拖动区。Windows 浏览器使用原生标题栏（`browser.tabs.inTitlebar=0`），绕过字体伪装导致的窗口按钮方块；网页字体白名单和已有账号指纹保持原样。安装新包后退出并重新启动本地程序及浏览器，修正才会生效。

浏览器宽高自动管理：页面始终使用 `viewport: null`，旧接口传入的 `viewport_width`、`viewport_height` 不再生效。启动时只清除 Camoufox 配置中的窗口和页面尺寸覆盖，账号原始指纹文件不改写，其他指纹与插件保留。浏览器自行决定窗口大小，已有配置可沿用浏览器保存的窗口状态，手动调整窗口时页面随之变化。

Windows 脚本会独立编译 `windows/amd64` GUI 主程序，打包 Worker 生产依赖，同时生成以下文件：

- `release\goodhr-local-agent-v6-windows-x64.zip`（安装程序和安装说明图片，发给用户用这个）
- `release\GoodHR-Local-Agent-Setup-v6-windows-x64.exe`

每次构建会先删除本版本的旧安装器，避免遗留文件与 Windows 图标缓存混淆。安装器首次安装默认按 `D → B → E → C` 选择存在的磁盘，优先安装到 `D:\GoodHRLocalAgent`；C 盘兜底使用当前用户的 `%LOCALAPPDATA%\Programs\GoodHRLocalAgent`。升级时保留用户上一次选定的目录。

升级前安装器会结束旧主程序，以及命令行指向当前安装目录的残留 Node Worker，避免 `better-sqlite3` 原生文件被占用导致安装回滚；不会结束其他项目的 Node 进程。

Logo 源文件统一保存在 `assets\goodhr-logo-transparent-512.png`。打包脚本会自动调用 `scripts\generate-windows-icon.ps1`，从这个 PNG 生成 `assets\goodhr-logo.ico`，用于安装器文件图标、卸载项和快捷方式；安装向导直接使用源 PNG。以后修改 Logo，只需替换该 PNG 再执行打包命令。

Windows 运行时使用各平台对应的 Node、Camoufox、PowerShell 提示音、资源管理器和 `SetThreadExecutionState` 防睡眠；macOS 则使用对应的 Node、Camoufox、`afplay`、Finder 和 `caffeinate`。

两种发布包都会包含带版本号的 Go 主程序、Worker 编译产物和 Worker 生产依赖，输出到已忽略提交的 `release/` 目录。运行组件和本地程序更新只接受 HTTPS 地址与完整 SHA256，校验不通过不会安装。

## 猎聘开聊弹层恢复

### 猎聘猎头端当前屏幕起点（2026-11-23）

找人页每次开始任务只读定位当前屏幕首位完整显示的候选人，不恢复旧断点或先滚动找人；当前屏幕没有完整可见候选人时，从当前页第一位开始作为备用，读取失败仍保留错误。候选人按原行号定位后，只在原行核对页面已有的简历编号；姓名和年龄的显示变化不参与动作定位，原行换人或缺编号时不点击、不跨行追找。后续翻页清空旧行号，从新页开头继续。

分页栏在表格外，定位下一页时使用独立页面滚动区域和已有长列表追赶预算，每轮根据真实位置调整滚轮并核对进展，不依赖Windows与Mac含义不同的页尾快捷键。贴底分页按钮的定位与点击统一保留8px安全边距，避免24px按钮永远达不到24px留白。普通平台仍用原滚动预算与配置。

实现位于 `internal/platform/common/candidate_viewport.go`、`candidate_field_identity.go`、`candidate_list.go` 和 `internal/platform/hliepin/config.json`。Windows x64、macOS arm64/amd64 共用 Go 平台层和 Worker 标准读取、真实滚轮，不新增系统专属调用。单元测试覆盖旧断点忽略、原行编号、缺编号拒绝、翻页归零和末页；`TestCandidateViewportIsolatedBrowser` 在独立Worker与本机无脚本合成页验证30行长列表、姓名年龄变化、换人拒绝、24px贴底按钮及空视口备用，不连接招聘账号。

猎聘会保留已经隐藏的推广弹框节点。推广识别限定当前可见弹框，并兼容 IM 推广层的实际结构，避免隐藏旧节点导致漏检或匹配多个关闭按钮。

点击“立即沟通”后没有出现职位弹框时，程序会留出两秒观察延迟推广层，依次清理推广弹框、职位弹框、候选人聊天框及右侧联系人列表，再重新定位同一候选人，最多重试一次。重试前出现“继续沟通”则直接停止重复点击；发送确认按钮不在重试范围内。发送成功后同样观察两秒，推广层优先按 Esc，验证仍未关闭时再尝试关闭按钮。失败清理使用独立限时上下文，停止任务后也会尝试关闭遗留弹层。

此修复的 Windows 安装包构建命令：

```powershell
cd D:\work\good-hr-ai-js\goodhr5\local-agent-go-new
.\scripts\package-windows.ps1 -Version 6-hliepin-dialog build
```

产物为 `release\GoodHR-Local-Agent-Setup-v6-hliepin-dialog-windows-x64.exe`。平台配置编译在 Go 程序中，需安装新包并重新启动本地程序后生效。

## 窄窗口滚动与点击验证修复

浏览器继续自动管理窗口宽高，不强制放大窗口。公共滚动每一步重新读取目标位置，先调整纵向、再用真实横向滚轮把右侧按钮带入窗口；已经到位的方向不再滚动。部分可见的候选人卡片按相交区域计算距离；点击只要求有安全落点，避免贴边联系人行无法完整进入窗口时一直滚动。最后一步缩短距离以避免过冲。连续三次无进展或达到次数上限会明确停止，不把“执行过滚轮”当成“已到位”。

点击后的隐藏验证同时接受“元素已移除”和“元素仍在 DOM 中但已隐藏”，避免职位弹框正常关闭后反而报发送失败。

猎聘索要电话、微信、简历会等待可见确认按钮，并验证确认框消失；确认失败时停止后续索要和消息输入，清理确认弹框再收尾。Worker 的页面操作串行执行，点击和输入使用 `finally` 松开鼠标，定位移动前只释放本程序已按下的遗留左键，避免无效松键造成浏览器等待。点击和输入前等待目标连续三次位置稳定；输入前使用标准 `:focus` 查询确认焦点，未聚焦时禁止发送全选和输入按键。全程不向招聘页面注入脚本。

```powershell
cd D:\work\good-hr-ai-js\goodhr5\local-agent-go-new
.\scripts\package-windows.ps1 -Version 6-natural-speed build
```

对应安装器：`release\GoodHR-Local-Agent-Setup-v6-natural-speed-windows-x64.exe`。本版本启用原生拟人鼠标轨迹，更新后必须重新启动浏览器会话才能生效；不固定窗口宽高。原生轨迹最长时间调整为约 0.8 秒；输入使用 Playwright 标准键盘能力，默认字符间隔随机 50～100 毫秒，词间保留额外 50～120 毫秒短暂停顿。轨迹和用时会随距离及随机路径变化。

## 稳定性诊断版本打包

```powershell
cd D:\work\good-hr-ai-js\goodhr5\local-agent-go-new
.\scripts\package-windows.ps1 -Version 6-stability build
```

安装器输出到 `release\GoodHR-Local-Agent-Setup-v6-stability-windows-x64.exe`。打包会重新安装 Worker 依赖，请先结束本机正在执行的招聘任务。安装后重新启动本地程序和浏览器，才能加载新的 Go 流程、Worker 与浏览器原生鼠标修正。

已发送的招呼会在后续索要资料、发送补充消息和关闭弹层之前记账，避免收尾失败导致成功次数丢失。聊天弹层清理有独立的 45 秒预算；浏览器会话失效时立即结束本次任务，不自动重放发送操作。原生鼠标事件回执最多等待 5 秒，超时会记录 `GOODHR_MOUSE_ACK_TIMEOUT`，便于区分原生鼠标异常和整个 Worker 无响应。

原生鼠标移动回执超时后，在预算足够且请求未取消时，只重新读取目标并补试一次移动，不重放点击或发送。部分可见的元素至少露出 8 像素（小元素需完整露出），窗口底部只有一条边的目标会继续用真实滚轮移入安全区域。

## 核心原则

- 不整体复制旧目录。
- 先固定边界和协议，再迁移能力。
- Node 原子能力不对外暴露。
- Go 只调用 TypeScript 封装能力。
- TypeScript Worker 不包含任何招聘平台逻辑。
- 招聘页面完全禁止 JavaScript 注入，只使用标准 Locator、鼠标、键盘、真实滚轮和截图。
- 所有选择器操作使用统一选择器类型。
- 主流程使用平铺步骤，不隐藏深层调用链。

## 正式和测试环境打包（6.1.1 起）

打包命令必须以 `build`（正式）或 `dev`（测试）指定环境，不再使用旧的无环境命令。

```powershell
.\scripts\package-windows.ps1 -Version 6.1.1 build
.\scripts\package-windows.ps1 -Version 6.1.1 dev
.\scripts\package-windows.bat 6.1.1 build
```

正式域名为 `https://goodhr.58it.cn`，测试域名为 `https://goodhr-test.ai.58it.cn`。测试包文件名额外包含 `-test`，包内 `build-info.json` 可核对环境。macOS 使用 `zsh scripts/package-release.sh 6.1.1 build`，测试版末尾改为 `dev`。

前后端 Docker 部署、数据库备份及 OSS 发布说明见 [分环境部署文档](../DEPLOYMENT.md)。

## 浏览器引用与请求取消复现

`worker/test/browser-read-retention-repro.mjs` 使用独立静态页面和全新临时 Profile，不访问招聘账号、不注入页面脚本；运行前先编译 Worker，再设置 `CAMOUFOX_BINARY_PATH`，执行 `node --expose-gc test/browser-read-retention-repro.mjs`。

2026-11-07 在 Apple Silicon Mac 使用真实 Camoufox、Playwright 1.60.0 和 Node 22.19.0 验证：十万个真实 Locator 令 Node 堆增加约 80 MiB，真实等待 31 秒后仍全部保留，清理页面引用并 GC 后回到基线；浏览器依然可读，本轮没有复现断开。正式 Worker HTTP 路由中，读取请求在 150ms 取消后继续工作，新请求叠加后总读取峰值从 4 增至 8，旧请求取消后又开始 200 次读取，健康检查仍返回正常。本例为每次标准读取人为增加 30ms，证明取消与叠加缺陷，不冒充用户 Windows 现场复现。上述为修复前基线；后续修复与验证结果见下方。

本次日志改动验证 Windows amd64、macOS arm64 与 amd64 编译；原生浏览器复现只在 Mac arm64 完成，不替代 Windows 或 Intel 真机验证。云端接收端与新版本地程序须配套发布，旧云端会拒绝新增的 `runtime.log` 类型。

日志上传还完成了 Mac arm64 本机可执行程序隔离冒烟：在临时数据目录启动，绑定模拟云端，正常退出，共接收 19 条运行诊断，数据目录没有生成 `.log`、`.jsonl` 或运行日志标记文件。该结果验证真实客户端到 HTTP 接收端的上传链路，不代表线上已经部署。上传器、日志脱敏和账号隔离通过 Go race 检查；云端保留 SQL 在本机 PostgreSQL 的临时表事务中验证并回滚，确认旧错误与其他账号记录不会被普通日志挤掉。

### 元素引用与取消读取修复验证（2026-11-07）

Worker 现会在最长 30 秒后自动回收元素引用，即使此时没有新请求；突发查找最多保留最近 10000 条，页面清理或浏览器关闭时同步清理定时器。查找和读取接入已有串行操作队列，字段读取、重试与备用选择器查询均检查取消和截止时间。只读请求取消后，先等已发出的读取结束，再解除只读隔离；不重复发送历史输入或消息。

用上面的脚本加 `--assert-fixed`，在相同 Mac arm64 环境、真实 Camoufox 和相同 30ms 读取延迟下重测：10 万次引用生成过程中引用数保持 10000，堆内存增加约 9–10 MiB；真实等待 31 秒后自动变为 0，GC 后堆内存回到基线。纯截止时间超时与真实 HTTP 连接取消两个场景，取消后新增读取均为 0，新请求正常完成，读取峰值均保持 4，旧请求已经排空，没有出现修复前的 8 路叠加。浏览器保持连接且可继续读取。

测试使用独立浏览器应用副本、全新临时 Profile、随机端口及独立编译目录，没有连接、停止、重启或覆盖其他对话使用的 Agent、Worker、招聘浏览器和登录资料。Windows x64、Mac arm64 与 Mac amd64 共用同一份 TypeScript 实现，并验证三个 Go 主程序目标编译；本轮真实浏览器验证只在 Mac arm64 上执行，Windows 与 Intel 真机仍未验证。源码合并不代表客户端已发布或运行中的 Worker 已更新。
