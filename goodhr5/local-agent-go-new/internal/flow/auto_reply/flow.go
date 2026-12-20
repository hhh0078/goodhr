// Package auto_reply 实现与主动打招呼完全独立的自动回复主流程。
package auto_reply

import (
	"context"
	"fmt"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/flow/shared"
	"goodhr5/local-agent-go-new/internal/integration/cloud"
	"goodhr5/local-agent-go-new/internal/platform/model"
	// "goodhr5/local-agent-go-new/internal/profile"
	"goodhr5/local-agent-go-new/internal/storage"
)

const (
	// 附件提取和答后目标复核包含多步 AI 调用，为单次 180 秒请求预留时间，停止仍由父任务立即取消。
	autoReplyAIStageTimeout             = 4 * time.Minute
	defaultCheckpointLimit              = 3
	defaultAutoReplyMessagePollInterval = 3 * time.Second
	maxAutoReplyMessageRefreshes        = 5
)

// Browser 定义自动回复主流程需要的浏览器会话和平台标准能力。
type Browser interface {
	model.Browser
	StartBrowser(context.Context, contract.BrowserStartRequest) (contract.BrowserStatus, error)
}

// Responder 定义阶段6实现的 AI 工具循环入口。
type Responder interface {
	Reply(context.Context, ReplyContext) (ReplyDecision, error)
}

// ResumeStructurer 定义生产 AI 处理器可选实现的简历结构化能力。
type ResumeStructurer interface {
	StructureResume(context.Context, ResumeStructureContext) (StructuredResume, error)
}

// ReplyContext 表示一次自动回复决策已经完成同步和身份校验的全部上下文。
type ReplyContext struct {
	KnownQuestions     []knownRecruitmentQuestion
	TaskID             string
	Credentials        cloud.AgentCredentials
	AIConfig           cloud.AIConfig
	EnableThinking     bool
	Position           cloud.AutoReplyPositionSnapshot
	Conversation       cloud.AutoReplyConversation
	CandidateState     cloud.AutoReplyCandidateState
	Messages           []cloud.AutoReplyMessage
	PendingMessages    []cloud.AutoReplyMessage
	ConfirmationItems  []cloud.CandidateConfirmationItem
	PageSnapshot       model.AutoReplyConversationSnapshot
	Resume             *model.AutoReplyResumeBundle
	BasedOnMessageKey  string
	PhoneContact       phoneContactState
	NativeInfoRequests bool // 平台声明原生资料索要能力时，AI只提议动作，不把索要混入普通答复。
	PrioritizeResume   bool // 平台配置要求先取得附件，AI 不再自行组合索要文案。
	InfoContact        map[string]infoContactState
	ConditionsOnly     bool // 简历待办恢复不补答历史，只复核目标。
	AllowGoalFollowup  bool // 新资料事件可准备一条尚未问过的目标追问，不启动定时催问。
	ReceiptFollowup    bool // 手机号由固定话术签收，模型只更新目标并提议一条独立追问。
	MessageFollowup    bool // 普通答复已实际送达，只检查本次新消息尚未规划的目标。
}

// ResumeStructureContext 表示结构化简历请求需要的会话、AI配置和页面原文。
type ResumeStructureContext struct {
	AIConfig          cloud.AIConfig
	TaskID            string
	Credentials       cloud.AgentCredentials
	Position          cloud.AutoReplyPositionSnapshot
	Conversation      cloud.AutoReplyConversation
	PageSnapshot      model.AutoReplyConversationSnapshot
	Resume            model.AutoReplyResumeBundle
	Attachments       []cloud.StoredResumeAttachment
	BasedOnMessageKey string
}

// StructuredResume 表示通过本地校验后可与页面字段合并的结构化简历。
type StructuredResume struct {
	Candidate        cloud.StructuredCandidate
	Gender           string
	BirthYMPrecision string
	Wechat           string
	RawText          string
}

// ReplyMessage 表示 AI 准备的一条回答或条件确认消息。
type ReplyMessage struct {
	GoalContentKey     string `json:"-"`                   // 服务器提议绑定的目标正文，删改后旧问题不能套用到新版本。
	PhraseID           string `json:"phrase_id,omitempty"` // 当前场景的话术编号；空正文或已删除场景不得换词补发。
	Type               string `json:"type"`
	Content            string `json:"content"`
	ConfirmationItemID string `json:"confirmation_item_id,omitempty"`
	RequestsResume     bool   `json:"requests_resume,omitempty"` // 这条已准备的正文是否明确索要简历，避免答案后重复索要。
}

// ReplyDecision 表示 AI 工具循环最终决定发送最多两条消息或转人工。
type ReplyDecision struct {
	TextSuppressed      bool                              `json:"text_suppressed,omitempty"` // 场景明确静默是正常完成，不触发模型补答或重新处理同一来信。
	HandoffFollowup     *ReplyMessage                     `json:"handoff_followup,omitempty"`
	HandoffQuestions    []handoffQuestion                 `json:"handoff_questions,omitempty"`
	Messages            []ReplyMessage                    `json:"messages"`
	KnownAnswer         string                            `json:"known_answer,omitempty"`
	ManualReason        string                            `json:"manual_reason,omitempty"`
	ReasonKey           string                            `json:"reason_key,omitempty"`
	ConfirmationUpdates []cloud.CandidateConfirmationItem `json:"confirmation_updates,omitempty"`
	Suggestions         []cloud.AutoReplyConfigSuggestion `json:"suggestions,omitempty"`
	InfoRequests        model.CandidateInfoRequest        `json:"info_requests,omitempty"`
}

// Flow 组装自动回复主流程依赖。
type Flow struct {
	closedContacts      map[[3]string]bool // 本次任务中平台明确提示注销的账号，按平台、招聘账号和会话隔离。
	serverAnswers       map[string][]cloud.AutoReplyAnswer
	Browser             Browser
	Store               *storage.Store
	Cloud               *cloud.Client
	Responder           Responder
	Logger              shared.Logger
	DownloadsDir        string
	ExtensionPaths      func() []string
	messagePollInterval time.Duration
}

type flowStep struct {
	name  string
	label string
	run   func(context.Context) error
}

// Run 按平铺步骤复用浏览器、确认当前平台、初始化页面并持续处理未读会话。
func (f *Flow) Run(ctx context.Context, prepared shared.PreparedTask, runtime model.Runtime) (shared.Stats, error) {
	stats := shared.Stats{}
	replyRuntime, err := prepareReplyRuntime(&prepared, runtime, false)
	if err != nil {
		return stats, err
	}
	if binder, ok := f.Logger.(interface{ SetTaskPosition(string, string) }); ok {
		defer binder.SetTaskPosition(prepared.Request.TaskID, "")
	}
	if err := f.validateDependencies(); err != nil {
		return stats, err
	}
	steps := []flowStep{
		{name: "start_browser", label: "启动增强浏览器", run: func(ctx context.Context) error {
			return f.startBrowser(ctx, prepared)
		}},
		{name: "select_current_platform_page", label: "确认当前招聘页面", run: func(ctx context.Context) error {
			return f.selectCurrentPlatformPage(ctx, prepared.Platform)
		}},
		{name: "initialize_auto_reply_page", label: "整理自动回复页面", run: func(ctx context.Context) error {
			return replyRuntime.InitializeAutoReplyPage(ctx, f.Browser, prepared.Platform, nil)
		}},
		{name: "process_auto_reply_loop", label: "处理候选人新消息", run: func(ctx context.Context) error {
			return f.runLoop(ctx, prepared, runtime, replyRuntime, &stats)
		}},
	}
	for _, step := range steps {
		if shared.GracefulStopRequested(ctx) {
			return stats, nil
		}
		startedAt := time.Now()
		f.log(prepared.Request.TaskID, step.name, "start", startedAt, nil)
		if err := step.run(ctx); err != nil {
			f.log(prepared.Request.TaskID, step.name, "failed", startedAt, err)
			return stats, fmt.Errorf("%s没处理成功：%w", step.label, err)
		}
		f.log(prepared.Request.TaskID, step.name, "success", startedAt, nil)
	}
	return stats, nil
}

// validateDependencies 在流程开始前确认必需依赖已经组装。
func (f *Flow) validateDependencies() error {
	if f.Browser == nil || f.Store == nil || f.Cloud == nil {
		return fmt.Errorf("自动回复运行组件没有准备完整")
	}
	if !f.Cloud.LocalAutoReplyEnabled() {
		return fmt.Errorf("自动回复存储还没准备好")
	}
	if f.Responder == nil {
		return fmt.Errorf("自动回复 AI 处理器没有准备完整")
	}
	return nil
}

// startBrowser 使用当前 Profile 启动或复用 Camoufox，并保留 Firefox 书签扩展。
func (f *Flow) startBrowser(ctx context.Context, prepared shared.PreparedTask) error {
	headless := prepared.Request.Headless
	humanize := true
	_, err := f.Browser.StartBrowser(ctx, contract.BrowserStartRequest{
		UserDataDir: prepared.ProfilePath, DownloadsPath: f.DownloadsDir,
		Headless: &headless, Humanize: &humanize, Locale: "zh-CN", Timezone: "Asia/Shanghai",
		MouseSpeed: contract.NormalizeMouseSpeed(prepared.Preferences.MouseSpeed),
		// 暂停加载自定义扩展及书签助手，保留原有入口。
		// ExtensionPaths: profile.WithBookmarkExtension(prepared.ProfilePath, f.extensionPaths()),
	})
	return err
}

// extensionPaths 返回本次启动浏览器时发现的有效扩展目录。
func (f *Flow) extensionPaths() []string {
	if f.ExtensionPaths == nil {
		return nil
	}
	return f.ExtensionPaths()
}

// credentials 返回本次任务访问自动回复敏感接口所需的登录和设备凭证。
func credentials(prepared shared.PreparedTask) cloud.AgentCredentials {
	return cloud.AgentCredentials{
		Token:     strings.TrimSpace(prepared.Request.Token),
		MachineID: strings.TrimSpace(prepared.MachineID),
	}
}

// log 输出自动回复步骤日志。
func (f *Flow) log(taskID string, step string, status string, startedAt time.Time, err error) {
	if f.Logger != nil {
		f.Logger.Step(taskID, "auto_reply", step, status, startedAt, err)
	}
}

// RunServer 在服务器执行完整自动回复循环，设备端初始化已绑定的浏览器及平台页面。
func (f *Flow) RunServer(ctx context.Context, prepared shared.PreparedTask, runtime model.Runtime) (stats shared.Stats, err error) {
	if f.Store == nil || f.Cloud == nil || f.Responder == nil || !f.Cloud.LocalAutoReplyEnabled() {
		return stats, fmt.Errorf("服务器自动回复组件没有准备好")
	}
	adapter, err := prepareReplyRuntime(&prepared, runtime, true)
	if err != nil {
		return stats, err
	}
	started := time.Now()
	f.log(prepared.Request.TaskID, "initialize_auto_reply_page", "start", started, nil)
	if err = adapter.InitializeAutoReplyPage(ctx, nil, prepared.Platform, nil); err != nil {
		err = scopedFailure(err, prepared.Request.PositionID, "")
		if ctx.Err() == nil {
			f.log(prepared.Request.TaskID, "initialize_auto_reply_page", "failed", started, err)
		}
		return stats, err
	}
	f.log(prepared.Request.TaskID, "initialize_auto_reply_page", "success", started, nil)
	f.serverAnswers = map[string][]cloud.AutoReplyAnswer{}
	err = f.runLoop(ctx, prepared, runtime, adapter, &stats)
	return stats, err
}

// prepareReplyRuntime 统一两种入口的账号、平台能力与单候选限制，远程执行另保留经核实的出站回执。
func prepareReplyRuntime(prepared *shared.PreparedTask, runtime model.Runtime, server bool) (model.AutoReplyRuntime, error) {
	if strings.TrimSpace(prepared.Request.PlatformAccountID) == "" {
		return nil, fmt.Errorf("开始前请确认当前招聘账号")
	}
	target, err := shared.ResolveAutoReplyTarget("auto_reply", prepared.Request.AutoReplyTarget)
	if err != nil {
		return nil, err
	}
	prepared.Request.AutoReplyTarget = target
	adapter, ok := runtime.(model.AutoReplyRuntime)
	if !ok {
		return nil, fmt.Errorf("%s 自动回复页面能力还没有准备完整", prepared.Platform.Name)
	}
	guarded, err := restrictAutoReplyRuntime(adapter, target)
	if err != nil {
		return nil, err
	}
	if !server || target == nil {
		return guarded, nil
	}
	typed, ok := guarded.(*targetedAutoReplyRuntime)
	remote, capable := adapter.(interface {
		SendAutoReplyWithReceipt(context.Context, model.Browser, model.Config, model.AutoReplyConversationSnapshot, string) (model.ConversationMessage, error)
		ReadAutoReplyAvatar(context.Context, model.Browser, model.Config, model.AutoReplyConversationSnapshot) ([]byte, error)
	})
	if !ok || !capable {
		return nil, fmt.Errorf("指定人选的云任务需要完整的身份复核和发送回执")
	}
	return &targetedServerPlatform{targetedAutoReplyRuntime: typed, remote: remote}, nil
}
