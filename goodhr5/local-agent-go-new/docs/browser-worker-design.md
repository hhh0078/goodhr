<!-- 文件作用说明：定义 TypeScript Browser Worker 的原子能力、封装能力、通用选择器、错误和日志设计。 -->

# Browser Worker 设计

## 1. 目标

Worker 对 Go 提供稳定、强类型、与平台无关的浏览器能力。

公共点击、输入、滚动等能力只实现一次。任何平台需要改变点击方式时，应优先修改通用封装能力或通过参数控制，不能在平台目录复制一份点击代码。

## 2. 分层

```text
HTTP Router
  -> Request Validator
  -> Action Orchestrator
      -> FindAction
      -> MoveAction
      -> Primitive
  -> Response Mapper
```

### Router

- 创建或接收 `trace_id`。
- 校验请求。
- 调用一个 Action。
- 统一返回成功或错误。

### Action

- 对 Go 可见。
- 完成一个用户能理解的操作。
- 在同一个方法里按顺序列出主要步骤。
- 捕获并包装所有异常。
- 记录步骤日志。

### Primitive

- 对 Go 不可见。
- 对 Router 不可见。
- 只允许 Action 调用。
- 是最小的 Playwright/Camoufox 操作。

## 3. 通用选择器

建议的 TypeScript 概念类型：

```ts
interface SelectorSpec {
  alternatives?: SelectorSpec[];
  frames?: SelectorGroup[];
  parents?: SelectorGroup[];
  target: SelectorGroup;
  state?: "attached" | "visible" | "enabled";
  timeout_ms?: number;
  description: string;
}

interface SelectorGroup {
  selectors: SelectorCandidate[];
  index?: number;
  text?: string;
  exact_text?: boolean;
  attributes?: Record<string, string>;
}

interface SelectorCandidate {
  type: "css" | "role" | "text" | "test_id";
  value: string;
  name?: string;
}
```

这只是协议设计示意，正式实现前需要同时建立 Go 对应结构体和运行时校验。

### 查找顺序

1. 进入指定 iframe 层级。
2. 从外到内解析父级层级。
3. 每个层级按 `selectors` 顺序尝试。
4. 当前层匹配多个元素时使用 `index`。
5. 在最终父级作用域内查找目标。
6. 验证文本、属性和状态。
7. 生成本次操作使用的 `element_ref`。

单元素和列表查找都必须在 `timeout_ms` 内轮询。列表最终超时时只返回最后一轮完整尝试记录，避免诊断被重复轮询日志淹没。

选择器仍兼容原单对象。多页面元素结构不同时，可以配置完整对象数组；Go 和 Worker 在边界将其转换成主对象与 `alternatives`。每条完整路径独立检查，原有主路径优先，歧义仍停止。候选人身份、列表序号和卡片内操作作用域会应用到全部路径，不能只修改主对象。

本次扩展不包含系统调用差异，Windows 与 macOS 使用同一份 JSON 和 Worker 逻辑。已通过 Go 的选择器协议、公共平台和猎头平台回归测试，以及 Worker 编译、备用路径、原框架路径、相对定位和零脚本注入测试；实际招聘页面与双系统编译由平台适配验收另行记录。

### 序号规则

- 所有 `index` 从 0 开始。
- 未提供 `index` 时，只有一个匹配则使用该元素。
- 未提供 `index` 但匹配多个时，由 Action 参数决定取第一个还是返回 `ELEMENT_AMBIGUOUS`。
- 涉及点击、输入等写操作时，默认不允许悄悄取第一个，应返回歧义错误。

## 4. 查找能力

`FindAction` 返回：

- `element_ref`
- 实际命中的选择器。
- 每层匹配数量。
- 元素边界。
- 可见、启用和视口状态。
- 当前页面编号和 URL 摘要。

`ReadAction` 的文本、HTML 和属性读取使用内部 `state` 定位模式，复用列表读取的状态检查，不采集边界和视口截图。框架、父级、文本、属性、序号、状态筛选、取消检查及短期引用均保留；只读结果不返回几何信息，日志标记 `geometry_read: false`，不报告未测量的视口状态。普通查找、点击、输入和滚动仍默认使用完整几何模式。此优化不增加协议字段或系统分支，Windows x64、macOS arm64 与 amd64 共用相同 Worker 实现；合成回归见 `worker/test/read-without-geometry.test.mjs`，实际页面速度与各系统安装运行仍须分别验收。

点击的 `ensureVisible` 将可见区域读取方法交给 `MoveAction`，目标连续稳定后以及原生移动恢复重试时，标准 Locator 重新读取已有 `wheel_anchor` 容器边界。落点必须同时处于目标、窗口和容器交集内；容器隐藏或交集为空时不按鼠标。普通行和超大目标仍可使用安全的部分可见区域，不要求全部露出。输入复用相同动态视口边界，但其现有协议没有容器选择器，本次不新增；实现无平台名、系统分支或页面脚本，回归见 `worker/test/click-container-intersection.test.mjs`。

`element_ref` 规则：

- 只在当前 Page 和短时间操作内有效。
- 页面跳转、刷新、关闭、DOM 大幅变化后失效。
- 点击和输入封装能力内部可以复用。
- Go 不应长期保存后跨步骤复用。

## 5. 点击能力

`ClickAction` 必须平铺执行：

1. 校验请求。
2. 调用 `FindAction`。
3. 判断元素是否可见和可点击。
4. 如不在视口，调用封装好的真实滚轮能力使其进入视口。
5. 调用 `MoveAction` 移动到元素安全随机点。
6. 调用原子鼠标按下。
7. 按随机范围等待。
8. 调用原子鼠标松开。
9. 按配置验证 URL、元素状态、页面变化或目标消失。

`MoveAction` 接收查找结果，不得重新执行查找。

## 6. 输入能力

`InputAction` 必须平铺执行：

1. 校验请求和文本。
2. 调用 `FindAction`。
3. 必要时真实滚轮进入视口。
4. 调用 `MoveAction`。
5. 调用原子点击获取焦点。
6. 根据配置执行全选和删除。
7. 调用原子键盘输入，支持字符间随机延迟。
8. 读取输入框值并验证。

禁止直接通过 JavaScript 设置 `value`。

## 7. 滚动能力

滚动必须：

- 使用鼠标移动和滚轮事件。
- 在滚动前读取目标位置或保存当前视口截图摘要。
- 把鼠标移动到安全的滚动区域。
- 分段滚动，允许随机距离和停顿。
- 滚动后比较目标位置或视口截图摘要，验证真实滚轮确实产生变化。
- 提供 `wheel_anchor` 时，只用它确定真实鼠标落点，不读取页面内部滚动属性。

禁止：

- `window.scrollBy`
- `element.scrollBy`
- `scrollIntoView`
- 任何 `evaluate`、`$eval`、脚本标签、初始化脚本或事件注入

## 8. 错误结构

```ts
interface WorkerError {
  code: string;
  message: string;
  action: string;
  step: string;
  trace_id: string;
  retryable: boolean;
  details?: Record<string, unknown>;
}
```

基础错误码：

- `INVALID_REQUEST`
- `BROWSER_NOT_RUNNING`
- `PAGE_NOT_AVAILABLE`
- `PAGE_CLOSED`
- `ELEMENT_NOT_FOUND`
- `ELEMENT_AMBIGUOUS`
- `ELEMENT_NOT_VISIBLE`
- `ELEMENT_NOT_ENABLED`
- `ELEMENT_REF_EXPIRED`
- `MOVE_FAILED`
- `CLICK_FAILED`
- `INPUT_FAILED`
- `SCROLL_FAILED`
- `SCREENSHOT_FAILED`
- `DOWNLOAD_FAILED`
- `ACTION_TIMEOUT`
- `ACTION_CANCELLED`
- `INTERNAL_ERROR`

错误码稳定，中文提示可以优化但不能随意改变错误码含义。

## 9. 统一错误处理

- Router 有最后一道错误中间件。
- 每个 Action 使用 `try/catch` 增加 action 和 step。
- Primitive 把 Playwright 异常转成内部类型后继续抛出，不能吞掉。
- 超时和取消必须区分。
- 失败时可以按安全策略截图，但截图路径不能包含敏感内容。

## 10. 日志示例

```text
trace_id=abc action=click step=find status=start target=打招呼按钮
trace_id=abc action=click step=find status=success matches=1 duration_ms=82
trace_id=abc action=click step=move status=success duration_ms=146
trace_id=abc action=click step=mouse_click status=success duration_ms=91
trace_id=abc action=click status=success duration_ms=337
```

选择器找不到：

```text
trace_id=abc action=click step=find status=failed
error_code=ELEMENT_NOT_FOUND
target=打招呼按钮
parent_level=2
attempted_selectors=3
timeout_ms=5000
```

日志不得输出完整页面 HTML、Cookie、Token、代理密码或候选人完整简历。

## 11. 对外封装能力初始清单

会话：

- `browser.start`
- `browser.stop`
- `browser.status`
- `page.open`
- `page.list`
- `page.use`
- `page.close`
- `page.save_current_document`

页面归属由明确动作决定：新标签页事件只登记页面和诊断，不自动改变当前操作页。`page.open`、`page.use` 和设置了 `wait_for_new_page` 的点击，须在页面激活成功、仍属于当前会话且请求未取消后才提交操作页。因此下载完成后延迟打开的 PDF 不会抢走已恢复的聊天页；需要读取新标签页的详情或附件流程必须声明等待新页。显式关闭后的剩余页选择、当前页已关闭时的既有回退行为保持不变。此规则共用于 Windows x64、macOS arm64 和 macOS amd64，不增加平台名、系统分支或页面脚本；回归通过合成标准页面事件验证晚到新页、点击等待后的读取、取消、关闭和窗口临时页恢复，真实平台打开详情仍需现场验收。

元素：

- `element.find`
- `element.find_all`
- `element.read`
- `element.ensure_visible`

交互：

- `element.click`
- `element.input`
- `keyboard.press`
- `page.scroll`
- `element.scroll`

文件和页面：

- `page.screenshot`
- `element.screenshot`
- `element.screenshot_long`
- `cookie.list`
- `cookie.set`
- `download.configure`
- `download.list`
- `download.clear`

清单之外的能力必须先判断：

1. 是否可由已有封装能力组合。
2. 是否为通用浏览器能力。
3. 是否夹带平台业务。

平台专用能力不得加入 Worker。

长截图仍属于通用浏览器能力：它只接收 `SelectorSpec`，通过鼠标移动和真实滚轮分段截图，不知道候选人或招聘平台名称。Go 负责决定何时调用以及如何把分段交给 OCR。

## 可见浏览器窗口的固定档位

- 浏览器启动时读原生窗口所在显示器的可用区域，用显示缩放换算为逻辑单位。可用宽高均满足 `1920 × 1080` 时使用大档，否则使用紧凑档。紧凑档最大 `1440 × 810`，宽高分别缩到能放下的尺寸，之后锁定本次窗口。旧位置有裁切时，把窗口移回该显示器的可用区内。只有系统实际无法把窗口缩进可用区时，Worker 才提示调整显示缩放或换屏，任务页仍在确认窗口后打开。
- `internal/runtime/fixed_window.go` 给现有 Camoufox 的浏览器界面资源接上窗口规则。`fixed_window.sys.mjs` 用 Gecko 原生不可缩放边框创建窗口，并关掉浏览器全屏入口。Windows x64 使用 Gecko 原生边框。macOS Apple Silicon 和 Intel 额外通过同一个 AppKit 调用禁用系统绿钮、全屏和分屏缩放，并锁定原生最小及最大尺寸。只操作浏览器外部窗口，网页继续使用现有真实可见区。
- `worker/src/browser/session/fixed-window.ts` 在进入任务页面前等待本次启动的尺寸确认。报告只保留到本次启动结束。已确认的会话可以复用，无窗口模式和中文包初始化不选档。
- macOS Apple Silicon 使用隔离的 Camoufox 152 和正式 Worker 验证内置屏及外接屏两档，并实际操作拖边、系统绿钮和全屏快捷键。隔离浏览器用可控的小屏可用区验证紧凑档能按可用宽高打开，窗口确认后才导航。Windows x64 和 macOS Intel 完成交叉编译。Windows 另有 125% 显示缩放的选档测试，Windows 和 Intel 设备现场行为仍需验证。
