// 本文件负责组装云端 HTTP 服务路由和公共响应工具。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
)

type updateAdminSystemConfigRequest struct {
	ConfigValue         string  `json:"config_value"`
	ExpectedConfigValue *string `json:"expected_config_value,omitempty"`
}

type Server struct {
	goodTalent            *GoodTalentService
	autoReply             *AutoReplyService
	auth                  *AuthService
	agent                 *AgentService
	userFlow              *UserFlowService
	agentWS               *AgentWSHub
	ai                    *AIConfigService
	attachmentParses      *AttachmentParseService
	attachmentImports     *AttachmentImportService
	aiWallet              *AIWalletService
	aiUsageRetention      *AIUsageRetentionService
	candidateRetention    *CandidateRetentionService
	assistant             *AssistantService
	resumeVectors         *ResumeVectorService
	headhunter            *HeadhunterService
	userPreferences       *UserPreferencesService
	notificationProfile   *NotificationProfileService
	platformAccounts      *PlatformAccountService
	positions             *PositionService
	positionExecution     *PositionExecutionService
	positionLogs          *PositionLogService
	screeningRecords      *ScreeningRecordService
	browserEvents         *BrowserEventService
	candidates            *CandidateService
	recruitment           *RecruitmentService
	recruitmentMail       *RecruitmentMailService
	candidateShares       *CandidateShareService
	messages              *MessageService
	resumeLibrarySettings *ResumeLibrarySettingsService
	subscriptions         *SubscriptionService
	payments              *PaymentService
	runtimeConfig         *RuntimeConfigService
	invitations           *InvitationService
	activationCodes       *ActivationCodeService
	adminUsers            *AdminUserService
	adminEmails           *AdminEmailService
	publicStats           *PublicStatsService
	articles              *ArticleService
	teamStats             *TeamStatsService
	systemStatistics      *SystemStatisticsService
	dailyStats            SystemDailyStatsStore
	help                  *HelpService
	systemConfigs         SystemConfigStore
	tenants               *TenantService
	cookies               *CookieService
	wechatOfficial        *WechatOfficialService
	workBuddyOAuth        *WorkBuddyOAuthService
	workBuddyMCP          *WorkBuddyMCPService
}

// NewServer 创建云端 HTTP 服务实例，并完成认证和各业务模块依赖注入。
func NewServer() (*Server, error) {
	config := LoadConfigFromEnv()
	// 调用 PostgreSQL 初始化逻辑，供岗位运行和平台账号映射在启用数据库时复用同一连接。
	db, err := config.PostgresDB()
	if err != nil {
		return nil, err
	}
	if db != nil {
		log.Print("PostgreSQL 连接检查成功")
	}
	mailer, exposeDebugCode := config.Mailer()
	tenantStore := config.TenantStore(db)
	systemConfigStore := config.SystemConfigStore(db)
	subscriptionStore := config.SubscriptionStore(db)
	var wechatFollowStore WechatFollowStore
	if db != nil {
		wechatFollowStore = NewPostgresWechatFollowStore(db)
	} else {
		wechatFollowStore = NewMemoryWechatFollowStore(subscriptionStore.(*MemorySubscriptionStore))
	}
	invitationStore := config.InvitationStore(db)
	activationCodeStore := config.ActivationCodeStore(db)
	authStore, err := config.AuthStore()
	if err != nil {
		return nil, err
	}
	if config.RedisAddr != "" {
		log.Print("Redis 连接检查成功")
	}
	dailyStatsStore := config.SystemDailyStatsStore(db)
	candidateStore := config.CandidateStore(db)
	agentStore := config.AgentStore(db)
	userFlowStore := config.UserFlowStore(db)
	cookieStore := config.CookieStore(db)
	platformAccountStore := config.PlatformAccountStore(db)
	positionStore := config.PositionStore(db)
	var screeningStore ScreeningRecordStore = NewMemoryScreeningRecordStore()
	if db != nil {
		screeningStore = NewPostgresScreeningRecordStore(db)
	}
	var recruitmentStore RecruitmentStore = NewMemoryRecruitmentStore()
	var recruitmentMailStore RecruitmentMailStore = NewMemoryRecruitmentMailStore()
	var articleStore ArticleStore = NewMemoryArticleStore()
	if db != nil {
		recruitmentStore = NewPostgresRecruitmentStore(db)
		recruitmentMailStore = NewPostgresRecruitmentMailStore(db)
		articleStore = NewPostgresArticleStore(db)
	}
	aiConfigStore := newModelRestrictedAIConfigStore(config.AIConfigStore(db), systemConfigStore)
	passwordStore := config.PasswordStore(db)
	aiWalletStore := config.AIWalletStore(db)
	if wallet, ok := aiWalletStore.(*MemoryAIWalletStore); ok {
		trial := NewMemoryAITimeStore(wallet)
		wallet.timePackages = trial
		passwordStore.(*MemoryPasswordStore).signupTrial = trial
		wechatFollowStore.(*MemoryWechatFollowStore).signupTrial = trial
	}
	if wallet, ok := aiWalletStore.(*PostgresAIWalletStore); ok {
		trial := NewPostgresAITimeStore(db)
		wallet.timePackages = trial
		passwordStore.(*PostgresPasswordStore).signupTrial = trial
		wechatFollowStore.(*PostgresWechatFollowStore).signupTrial = trial
		wallet.accountCache = newAIAccountCache(config)
	}
	if memory, ok := subscriptionStore.(*MemorySubscriptionStore); ok {
		memory.systemConfigs = systemConfigStore
	}
	aiWalletService := NewAIWalletService(nil, aiWalletStore, aiConfigStore, systemConfigStore)
	aiConfigStore.cooldown = &aiWalletService.primaryCooldown
	auth := NewAuthService(authStore, passwordStore, mailer, exposeDebugCode, tenantStore, invitationStore, subscriptionStore, systemConfigStore, config.UserActivityStore(db), aiWalletService, config.SuperAdmins, config.UniversalLoginCodeOffsetMin)
	auth.wechatFollowStore = wechatFollowStore
	aiWalletService.auth = auth
	agentWS := NewAgentWSHub(auth)
	userPreferencesStore := config.UserPreferencesStore(db)
	notificationProfileStore := config.NotificationProfileStore(db)
	emailCampaignStore := config.EmailCampaignStore(db)
	paymentStore := config.PaymentStore(db)
	adminUserStore := config.AdminUserStore(db, subscriptionStore, aiWalletStore, paymentStore, candidateStore)
	adminUserService := NewAdminUserService(auth, adminUserStore, subscriptionStore, systemConfigStore, mailer, agentStore, aiWalletStore)
	positionLogStore := config.PositionLogStore(db)
	positionLogs := NewPositionLogService(auth, positionStore, positionLogStore, tenantStore)
	paymentService := NewPaymentService(auth, paymentStore, subscriptionStore, systemConfigStore, invitationStore, mailer, aiWalletStore, NewWechatPayProvider(systemConfigStore))
	adminEmails := NewAdminEmailService(auth, emailCampaignStore, mailer, systemConfigStore)
	adminEmails.StartRecoveryScheduler()
	if db != nil {
		paymentService.StartRefundReconciliation(context.Background())
		startAITimeExpiry(context.Background(), timeStoreOf(aiWalletStore))
		NewWechatRewardNoticeService(NewPostgresWechatRewardNoticeStore(db), mailer, systemConfigStore).Start(context.Background())
	}
	candidates := NewCandidateService(auth, candidateStore, tenantStore, positionStore)
	autoReplyStore := config.AutoReplyStore(db)
	positionLogs.runtimeStore = autoReplyStore
	if db != nil {
		startReplyFilePurge(context.Background(), db, os.Getenv("GOODHR_AUTO_REPLY_FILES_DIR"))
	}
	autoReplyService := NewAutoReplyService(auth, autoReplyStore, tenantStore, positionStore, platformAccountStore, candidateStore, subscriptionStore, systemConfigStore, mailer)
	autoReplyService.aiWallet = aiWalletStore
	candidates.autoReply = autoReplyStore
	recruitment := NewRecruitmentService(auth, recruitmentStore, tenantStore, candidateStore, positionStore)
	recruitmentMail := NewRecruitmentMailService(auth, recruitmentMailStore, tenantStore, mailer, recruitment)
	messages := NewMessageService(auth, config.MessageStore(db))
	messages.StartCleanup(context.Background())
	aiService := NewAIConfigService(auth, aiConfigStore, systemConfigStore)
	autoReplyService.ai = aiService
	attachmentService := NewAttachmentParseService(auth, aiService)
	// 正式数据库环境必须有 Redis 付费回执；缺少持久幂等能力时只关闭附件解析，不冒险重复调用模型。
	if db != nil && config.RedisAddr == "" {
		attachmentService.store = nil
	}
	if guard, ok := candidateStore.(attachmentRevocationReader); ok && attachmentService.store != nil {
		raw := attachmentService.store
		if cache, ok := raw.(*redisAttachmentParseStore); ok && db != nil {
			startAttachmentPurge(context.Background(), db, cache)
		}
		if memory, ok := candidateStore.(*MemoryCandidateStore); ok {
			memory.purgeLinks.attachments, _ = raw.(*memoryAttachmentParseStore)
		}
		attachmentService.store = &guardedAttachmentStore{inner: raw, guard: guard}
	}
	attachmentImports := NewAttachmentImportService(attachmentService, candidates, messages)
	attachmentImports.StartRecovery(context.Background())
	// 客户业务岗位独立于平台自动招聘配置，复用当前团队与成员权限。
	var headhunterStore HeadhunterStore = NewMemoryHeadhunterStore()
	if db != nil {
		headhunterStore = NewPostgresHeadhunterStore(db)
	}
	headhunterService := NewHeadhunterService(auth, headhunterStore, tenantStore, positionStore)
	headhunterService.SetBusinessStores(candidateStore, recruitmentStore)
	searchIndex := newResumeSearch()
	startResumeSearchInvalidation(context.Background(), db, searchIndex)
	vectorStore := newResumeVectorStore(db, candidateStore)
	resumeVectors := NewResumeVectorService(candidates, aiWalletService, db, searchIndex, vectorStore)
	resumeVectors.StartRecovery(context.Background())
	assistant := NewAssistantService(candidates, aiWalletService, headhunterService, searchIndex, vectorStore)
	if db != nil && config.RedisAddr == "" {
		assistant.store = nil
	}
	shareStore := NewCandidateShareStore(db)
	// WorkBuddy 连接器 OAuth 数据：正式环境用 PostgreSQL，开发环境退回内存存储。
	var workBuddyOAuthStore WorkBuddyOAuthStore = NewMemoryWorkBuddyOAuthStore()
	if db != nil {
		workBuddyOAuthStore = NewPostgresWorkBuddyOAuthStore(db)
	}
	if memory, ok := candidateStore.(*MemoryCandidateStore); ok {
		memory.purgeLinks.recruitment, _ = recruitmentStore.(*MemoryRecruitmentStore)
		memory.purgeLinks.mail, _ = recruitmentMailStore.(*MemoryRecruitmentMailStore)
		memory.purgeLinks.shares, _ = shareStore.(*MemoryCandidateShareStore)
		memory.purgeLinks.screening, _ = screeningStore.(*MemoryScreeningRecordStore)
		memory.purgeLinks.vectors, _ = vectorStore.(*memoryResumeVectorStore)
	}
	return &Server{
		goodTalent:            NewGoodTalentService(db, auth),
		autoReply:             autoReplyService,
		auth:                  auth,
		agent:                 NewAgentService(auth, agentStore, systemConfigStore),
		userFlow:              NewUserFlowService(auth, userFlowStore, positionStore),
		agentWS:               agentWS,
		ai:                    aiService,
		attachmentParses:      attachmentService,
		attachmentImports:     attachmentImports,
		aiWallet:              aiWalletService,
		aiUsageRetention:      NewAIUsageRetentionService(aiWalletStore),
		candidateRetention:    NewCandidateRetentionService(candidateStore),
		assistant:             assistant,
		resumeVectors:         resumeVectors,
		headhunter:            headhunterService,
		userPreferences:       NewUserPreferencesService(auth, userPreferencesStore),
		notificationProfile:   NewNotificationProfileService(auth, notificationProfileStore),
		platformAccounts:      NewPlatformAccountService(auth, platformAccountStore, tenantStore),
		positions:             NewPositionService(auth, positionStore, subscriptionStore, systemConfigStore, aiConfigStore, userFlowStore),
		positionExecution:     NewPositionExecutionService(auth, positionStore, *positionLogs, tenantStore, platformAccountStore, candidateStore, subscriptionStore, systemConfigStore, aiWalletStore, mailer, dailyStatsStore, userFlowStore, aiConfigStore),
		positionLogs:          positionLogs,
		screeningRecords:      NewScreeningRecordService(auth, positionStore, tenantStore, screeningStore),
		browserEvents:         NewBrowserEventService(auth, db, positionLogStore),
		candidates:            candidates,
		recruitment:           recruitment,
		recruitmentMail:       recruitmentMail,
		candidateShares:       NewCandidateShareService(candidates, shareStore),
		messages:              messages,
		resumeLibrarySettings: NewResumeLibrarySettingsService(auth, config.ResumeLibrarySettingsStore(db)),
		subscriptions:         NewSubscriptionService(auth, subscriptionStore, systemConfigStore),
		payments:              paymentService,
		runtimeConfig:         NewRuntimeConfigService(auth, systemConfigStore),
		invitations:           NewInvitationService(auth, invitationStore, systemConfigStore),
		activationCodes:       NewActivationCodeService(auth, activationCodeStore, subscriptionStore, systemConfigStore, mailer),
		adminUsers:            adminUserService,
		systemStatistics:      NewSystemStatisticsService(adminUserService, db, positionLogStore),
		adminEmails:           adminEmails,
		publicStats:           NewPublicStatsService(adminUserStore, positionStore, agentStore, dailyStatsStore),
		articles:              NewArticleService(auth, articleStore),
		teamStats:             NewTeamStatsService(auth, db, tenantStore),
		dailyStats:            dailyStatsStore,
		help:                  NewHelpService(auth, systemConfigStore, aiConfigStore),
		systemConfigs:         systemConfigStore,
		tenants:               NewTenantService(auth, tenantStore, mailer),
		cookies:               NewCookieService(auth, cookieStore, tenantStore, agentStore, agentWS),
		wechatOfficial:        NewWechatOfficialService(auth, wechatFollowStore, systemConfigStore),
		workBuddyOAuth:        NewWorkBuddyOAuthService(auth, workBuddyOAuthStore, systemConfigStore),
		workBuddyMCP:          NewWorkBuddyMCPService(auth, positionStore, tenantStore, agentWS, candidateStore, positionLogStore, subscriptionStore, systemConfigStore),
	}, nil
}

// Routes 注册云端 HTTP 路由，并包装基础 CORS 中间件。
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(gtPrefix+"/", s.goodTalent)
	mux.HandleFunc("/api/positions-business/", s.goodTalent.positionBusiness)
	mux.HandleFunc("/api/headhunter/projects", s.goodTalent.projects)
	mux.HandleFunc("/api/auto-reply/workspace", s.autoReply.Workspace)
	mux.HandleFunc("/api/auto-reply/workspace/jd", s.replyJD)
	mux.HandleFunc("/api/auto-reply/workspace/assistant", s.autoReply.WorkspaceAssistant)
	mux.HandleFunc("/api/auto-reply/supplements", s.autoReply.Supplements)
	mux.HandleFunc("/api/auto-reply/mailbox", s.autoReply.Mailbox)
	mux.HandleFunc("/api/auto-reply/company-profiles", s.autoReply.CompanyProfiles)
	mux.HandleFunc("/api/auto-reply/company-profiles/", s.autoReply.CompanyProfile)
	mux.HandleFunc("/api/auto-reply/positions/", s.autoReply.Position)
	mux.HandleFunc("/api/auto-reply/questions/summary", s.autoReply.QuestionSummary)
	mux.HandleFunc("/api/auto-reply/questions", s.autoReply.QuestionsInbox)
	mux.HandleFunc("/api/auto-reply/logs", s.autoReply.AutoReplyLogs)
	mux.HandleFunc("/api/auto-reply/runtime/", s.autoReply.runtimeProxy)
	mux.HandleFunc("/internal/auto-reply/state/", s.autoReply.internalState)
	mux.HandleFunc("/api/auto-reply/agent/", s.autoReply.Agent)
	mux.HandleFunc("/api/auto-reply/recommendations/", s.autoReply.Recommendation)
	mux.HandleFunc("/api/public/recommendations/", s.autoReply.PublicRecommendation)
	mux.HandleFunc(questionMailPath, s.autoReply.publicQuestionSupplement)
	mux.HandleFunc(questionMailSubmitPath, s.autoReply.publicQuestionSupplement)
	mux.HandleFunc("GET "+questionMailSuccessPath, s.autoReply.publicQuestionSupplement)

	// 注册健康检查接口，用于部署和本地开发确认服务在线。
	mux.HandleFunc("/health", s.health)
	// 注册认证接口，用于邮箱验证码登录和登录态校验。
	mux.HandleFunc("/api/auth/send-code", s.auth.SendCode)
	mux.HandleFunc("/api/auth/login", s.auth.Login)
	mux.HandleFunc("/api/auth/password-login", s.auth.PasswordLogin)
	mux.HandleFunc("/api/auth/logout", s.auth.Logout)
	mux.HandleFunc("/api/auth/password/setup", s.auth.SetupPassword)
	mux.HandleFunc("/api/auth/password/change", s.auth.ChangePassword)
	mux.HandleFunc("/api/auth/password/reset-code", s.auth.SendPasswordResetCode)
	mux.HandleFunc("/api/auth/password/reset", s.auth.ResetPassword)
	mux.HandleFunc("/api/auth/me", s.auth.Me)
	mux.HandleFunc("/api/auth/extension-login", s.auth.ExtensionLogin)
	mux.HandleFunc("/api/auth/extension-send-code", s.auth.SendCode)
	mux.HandleFunc("/api/auth/extension-session", s.auth.ExtensionSession)
	mux.HandleFunc("/api/auth/extension-refresh", s.auth.ExtensionRefresh)
	mux.HandleFunc("/api/auth/extension-logout", s.auth.ExtensionLogout)
	mux.HandleFunc("/api/system/browser-extension", s.GetBrowserExtension)
	mux.HandleFunc("/api/auth/agreement-status", s.auth.AgreementStatus)
	mux.HandleFunc("/api/auth/trial-welcome/ack", s.auth.AckTrialWelcome)
	// 公众号绑定仅连接用户身份和会员，不影响本地程序任务执行。
	if s.wechatOfficial != nil {
		mux.HandleFunc("/api/auth/wechat/create", s.wechatOfficial.CreateLogin)
		mux.HandleFunc("/api/auth/wechat/poll", s.wechatOfficial.PollLogin)
		mux.HandleFunc("/api/wechat-official/status", s.wechatOfficial.Status)
		mux.HandleFunc("/api/wechat-official/binding", s.wechatOfficial.CreateBinding)
		mux.HandleFunc("/api/wechat-official/callback", s.wechatOfficial.Callback)
	}
	mux.HandleFunc("/api/public/stats/today", s.publicStats.Today)
	mux.HandleFunc("/api/public/position-log-shares/", s.positionLogs.PublicShare)
	if s.candidateShares != nil {
		mux.HandleFunc("/api/public/resume-shares/", s.candidateShares.PublicShare)
	}
	// 注册本地程序连接接口，用于云端记录当前账号对应的本地 Agent。
	mux.HandleFunc("/api/agents/bind", s.agent.Bind)
	mux.HandleFunc("/api/agents/current", s.agent.Current)
	mux.HandleFunc("/api/agents/ws", s.agentWS.ServeWS)
	mux.HandleFunc("/api/agents/ws-status", s.agentWS.Status)
	mux.HandleFunc("/api/user-flow", s.userFlow.Current)
	mux.HandleFunc("/api/statistics/download-click", s.systemStatistics.DownloadClick)
	mux.HandleFunc("/api/statistics/runtime-install", s.systemStatistics.RuntimeInstall)
	// 注册 AI 配置接口，用于读取用户自定义和最终生效配置。
	mux.HandleFunc("/api/config/user-ai", s.ai.User)
	mux.HandleFunc("/api/config/effective-ai", s.ai.Effective)
	mux.HandleFunc("/api/config/test-ai", s.ai.Test)
	if s.attachmentParses != nil {
		mux.Handle(attachmentParsePath, s.attachmentParses)
		mux.Handle(attachmentParsePath+"/", s.attachmentParses)
	}
	if s.attachmentImports != nil {
		mux.Handle(attachmentImportPath, s.attachmentImports)
		mux.Handle(attachmentImportPath+"/", s.attachmentImports)
	}
	mux.HandleFunc("/api/ai-wallet", s.aiWallet.Summary)
	mux.HandleFunc("/api/ai-wallet/records", s.aiWallet.Records)
	mux.HandleFunc("/api/ai-wallet/use-builtin", s.aiWallet.UseBuiltin)
	mux.HandleFunc("/api/ai-compatible/v1/chat/completions", s.aiWallet.CompatibleChat)
	mux.HandleFunc("/api/ai-compatible/v1/embeddings", s.aiWallet.Embeddings)
	if s.aiUsageRetention != nil {
		mux.HandleFunc("/api/internal/ai-usage/cleanup", s.aiUsageRetention.Cleanup)
	}
	if s.candidateRetention != nil {
		mux.HandleFunc("/api/internal/temporary-resumes/cleanup", s.candidateRetention.Cleanup)
	}
	if s.assistant != nil {
		mux.HandleFunc("/api/assistant/", s.assistant.Route)
	}
	if s.resumeVectors != nil {
		mux.HandleFunc("/api/resume-library/vectors", s.resumeVectors.Route)
	}
	if s.headhunter != nil {
		mux.HandleFunc("/api/headhunter/", s.headhunter.Route)
	}
	mux.HandleFunc("/api/config/user-preferences", s.userPreferences.User)
	mux.HandleFunc("/api/config/notification-profile", s.notificationProfile.User)
	if s.messages != nil {
		mux.HandleFunc("/api/messages/push", s.messages.PushCurrent)
		mux.HandleFunc("/api/messages/summary", s.messages.Summary)
		mux.HandleFunc("/api/messages", s.messages.Collection)
		mux.HandleFunc("/api/messages/", s.messages.Read)
	}
	if s.resumeLibrarySettings != nil {
		mux.HandleFunc("/api/resume-library/settings", s.resumeLibrarySettings.User)
	}
	mux.HandleFunc("/api/subscription/status", s.subscriptions.Status)
	mux.HandleFunc("/api/subscription/plans", s.subscriptions.Plans)
	mux.HandleFunc("/api/payment/orders", s.payments.Orders)
	mux.HandleFunc("/api/payment/ai-balance", s.payments.AIBalanceOrder)
	mux.HandleFunc("/api/payment/time-plans", s.payments.TimePlans)
	mux.HandleFunc("/api/payment/time-plan", s.payments.CreateTimeOrder)
	mux.HandleFunc("/api/payment/refund", s.payments.Refund)
	mux.HandleFunc("/api/payment/orders/", s.payments.OrderDetail)
	mux.HandleFunc("/api/payment/notify/wechat", s.payments.WechatNotify)
	mux.HandleFunc("/api/payment/refund-notify/wechat", s.payments.WechatRefundNotify)
	mux.HandleFunc("/api/admin/payment/orders", s.payments.ListAdminOrders)
	mux.HandleFunc("/api/runtime/config", s.runtimeConfig.Current)
	mux.HandleFunc("/api/invitations/summary", s.invitations.Summary)
	mux.HandleFunc("/api/team/stats", s.teamStats.Summary)
	mux.HandleFunc("/api/activation-codes/redeem", s.activationCodes.Redeem)
	mux.HandleFunc("/api/admin/activation-codes", s.activationCodes.AdminCollection)
	mux.HandleFunc("/api/admin/users", s.adminUsers.Collection)
	mux.HandleFunc("/api/admin/statistics", s.systemStatistics.Summary)
	mux.HandleFunc("/api/admin/logs", s.browserEvents.AdminLogs)
	mux.HandleFunc("/api/browser-events", s.browserEvents.Upload)
	mux.HandleFunc("/api/admin/users/adjust-ai-balance", s.adminUsers.AdjustAIBalance)
	mux.HandleFunc("/api/admin/users/batch-adjust", s.adminUsers.BatchAdjust)
	mux.HandleFunc("/api/admin/emails", s.adminEmails.Collection)
	mux.HandleFunc("/api/admin/emails/upload-image", s.adminEmails.UploadImage)
	mux.HandleFunc("/api/admin/emails/", s.adminEmails.Detail)
	mux.HandleFunc("/api/public/email-jobs/", s.adminEmails.PublicJob)
	mux.HandleFunc("/api/public/mail/open", s.adminEmails.OpenPixel)
	// 官网文章独立维护；公开端仅可读已发布且到期内容，links和catalog在UUID详情前精确匹配。
	if s.articles != nil {
		mux.HandleFunc("/api/admin/articles", s.articles.AdminCollection)
		mux.HandleFunc("/api/admin/articles/links", s.articles.AdminLinks)
		mux.HandleFunc("/api/admin/articles/", s.articles.AdminDetail)
		mux.HandleFunc("/api/public/articles", s.articles.PublicCollection)
		mux.HandleFunc("/api/public/articles/catalog", s.articles.PublicCatalog)
		mux.HandleFunc("/api/public/articles/", s.articles.PublicDetail)
	}
	mux.Handle("/uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir("uploads"))))
	mux.HandleFunc("/api/help/guide", s.help.Guide)
	mux.HandleFunc("/api/help/chat", s.help.Chat)
	// 注册平台账号信息接口，只保存名称和本地 profile 标识。
	mux.HandleFunc("/api/platform-accounts", s.platformAccounts.List)
	mux.HandleFunc("/api/platform-accounts/create", s.platformAccounts.Create)
	mux.HandleFunc("/api/platform-accounts/", s.platformAccounts.Delete)
	// 注册岗位配置接口，用于复用岗位关键词和问候语模板。
	mux.HandleFunc("/api/positions", s.positions.Collection)
	mux.HandleFunc("/api/positions/optimize-requirement", s.positions.OptimizeRequirement)
	mux.HandleFunc("/api/positions/greeting-quota", s.positionExecution.GreetingQuota)
	mux.HandleFunc("/api/positions/running", s.positionExecution.Running)
	mux.HandleFunc("/api/positions/", s.positionRoute)
	mux.HandleFunc("/api/fail-notice", s.positionExecution.FailNotice)
	// 注册简历库接口，用于查看当前团队或指定岗位运行下的候选人。
	mux.HandleFunc("/api/candidates", s.candidates.Collection)
	mux.HandleFunc("/api/candidates/", s.candidateRoute)
	mux.HandleFunc("/api/candidate-recommendations", s.candidates.RecommendationCollection)
	mux.HandleFunc("/api/candidate-recommendations/", s.candidates.RecommendationDetail)
	// 企业招聘流程独立于猎头推荐和本地招聘平台运行，候选人仅通过受限邀请链接回应。
	if s.recruitment != nil && s.recruitmentMail != nil {
		mux.HandleFunc("/api/recruitment/", s.recruitmentRoute)
		mux.HandleFunc("/api/public/recruitment/invitations/", s.recruitment.Invitation)
	}
	// 注册平台配置接口，用于读取平台选择器和行为配置供岗位运行执行使用。
	mux.HandleFunc("/api/platforms/config/", s.ListPlatformConfigs)
	mux.HandleFunc("/api/system/app-config", s.GetAppConfig)
	mux.HandleFunc("/api/system/local-agent-updates", s.GetLocalAgentUpdates)
	mux.HandleFunc("/api/system/local-agent-console-url", s.GetLocalAgentConsoleURL)
	mux.HandleFunc("/api/system/default-prompts", s.GetDefaultPrompts)
	mux.HandleFunc("/api/admin/system/configs/", s.adminSystemConfigs)
	mux.HandleFunc("/api/admin/system/ai-fallback", s.adminAIFallbackConfig)
	mux.HandleFunc("/api/admin/platforms/config/", s.adminPlatformConfigs)
	// 注册租户管理接口，用于管理员邀请成员和管理租户。
	mux.HandleFunc("/api/tenants/members", s.tenants.Members)
	mux.HandleFunc("/api/tenants/invite", s.tenants.Invite)
	mux.HandleFunc("/api/tenants/invitations/pending", s.tenants.PendingInvitations)
	mux.HandleFunc("/api/tenants/invitations/", s.tenants.InvitationAction)
	mux.HandleFunc("/api/tenants/cookie-sharing", s.tenants.ToggleCookieSharing)
	mux.HandleFunc("/api/tenants/members/", s.tenantMember)
	mux.HandleFunc("/api/cookies", s.cookies.List)
	mux.HandleFunc("/api/cookies/create", s.cookies.Create)
	mux.HandleFunc("/api/cookies/", s.cookieRoute)

	// WorkBuddy 连接器：OAuth 发现、注册、授权与令牌端点，以及 MCP streamableHttp 入口。
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.workBuddyOAuth.WellKnownProtectedResource)
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.workBuddyOAuth.WellKnownAuthorizationServer)
	mux.HandleFunc("/oauth/register", s.workBuddyOAuth.Register)
	mux.HandleFunc("/oauth/authorize", s.workBuddyOAuth.Authorize)
	mux.HandleFunc("/oauth/token", s.workBuddyOAuth.Token)
	mux.HandleFunc("/api/workbuddy/authorize", s.workBuddyOAuth.AuthorizeConsent)
	mux.HandleFunc("/mcp", s.workBuddyMCP.ServeMCP)
	// 正式站点仅将/api转发后端；公开OAuth地址经Next转发到这些等价入口，避免改动已有站点路由。
	mux.HandleFunc("/api/workbuddy/oauth/protected-resource", s.workBuddyOAuth.WellKnownProtectedResource)
	mux.HandleFunc("/api/workbuddy/oauth/authorization-server", s.workBuddyOAuth.WellKnownAuthorizationServer)
	mux.HandleFunc("/api/workbuddy/oauth/register", s.workBuddyOAuth.Register)
	mux.HandleFunc("/api/workbuddy/oauth/authorize", s.workBuddyOAuth.Authorize)
	mux.HandleFunc("/api/workbuddy/oauth/token", s.workBuddyOAuth.Token)
	mux.HandleFunc("/api/workbuddy/mcp", s.workBuddyMCP.ServeMCP)
	return cors(s.workBuddySessionGuard(s.extensionSessionGuard(mux)))
}

// recruitmentRoute 将企业招聘设置、流程操作和邮件接口分发给各自服务。
func (s *Server) recruitmentRoute(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/recruitment/")
	switch {
	case path == "company":
		s.recruitmentMail.Company(w, r)
	case path == "mail-templates":
		s.recruitmentMail.Templates(w, r)
	case strings.HasPrefix(path, "mail-templates/"):
		s.recruitmentMail.TemplateDetail(w, r)
	case path == "placeholders":
		s.recruitmentMail.Placeholders(w, r)
	case path == "mail-preview":
		s.recruitmentMail.Preview(w, r)
	case path == "mail-send":
		s.recruitmentMail.Send(w, r)
	case path == "mail-history":
		s.recruitmentMail.History(w, r)
	case path == "workflows":
		s.recruitment.Workflows(w, r)
	case strings.HasPrefix(path, "workflows/"):
		s.recruitment.WorkflowDetail(w, r)
	case path == "applications":
		s.recruitment.Applications(w, r)
	case strings.HasPrefix(path, "applications/") && strings.HasSuffix(path, "/actions"):
		s.recruitment.ApplicationAction(w, r)
	case strings.HasPrefix(path, "applications/"):
		s.recruitment.ApplicationDetail(w, r)
	default:
		writeError(w, http.StatusNotFound, "这个招聘入口暂时没找到")
	}
}

// positionRoute 根据路径分发岗位详情、日志和本地程序同步请求。
func (s *Server) positionRoute(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/auto-reply/condition-suggestions") {
		s.suggestAutoReplyConditions(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/screening-records") {
		s.screeningRecords.Collection(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/logs/share") {
		s.positionLogs.Share(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/logs") {
		s.positionLogs.Collection(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/status") {
		s.positionExecution.SyncStatus(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/start") {
		s.positionExecution.Start(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/stop") {
		s.positionExecution.Stop(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/candidates") {
		s.positionExecution.SaveLocalCandidate(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/processed-resumes") {
		s.positionExecution.AddProcessedResumes(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/counts") {
		s.positionExecution.SyncPositionCounts(w, r)
		return
	}
	s.positions.Detail(w, r)
}

// SetAutoReplyRuntime 在HTTP服务开放前注册同进程编排模块，不增加公开路由或额外监听端口。
func (s *Server) SetAutoReplyRuntime(runtime http.Handler) { s.autoReply.runtime = runtime }

// health 返回云端 API 的健康状态。
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"name":    "GoodHR 5 Cloud API",
		"version": "0.1.0",
	})
}

// writeJSON 将响应对象序列化为 JSON。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Vary", "Authorization")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError 按统一格式返回 API 错误。
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": message,
	})
}

// GetAppConfig 返回前端公共系统配置。
func (s *Server) GetAppConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	cfg, err := s.systemConfigs.Get("system.app_config")
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			writeError(w, http.StatusNotFound, "system app config not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load system app config")
		return
	}

	var value any
	if err := json.Unmarshal([]byte(cfg.ConfigValue), &value); err != nil {
		writeError(w, http.StatusInternalServerError, "system app config is invalid")
		return
	}
	// 公开接口仅保留内置 AI 的展示字段，防止上游密钥或后续新增内部配置泄露。
	if appConfig, ok := value.(map[string]any); ok {
		appConfig["signup_trial_days"] = signupTrialDays
		if builtinAI, ok := appConfig["builtin_ai"].(map[string]any); ok {
			publicBuiltinAI := make(map[string]any)
			for _, key := range []string{"public_base_url", "default_model", "models"} {
				if field, exists := builtinAI[key]; exists {
					publicBuiltinAI[key] = field
				}
			}
			appConfig["builtin_ai"] = publicBuiltinAI
		} else {
			delete(appConfig, "builtin_ai")
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"config": value,
	})
}

// GetLocalAgentUpdates 返回官网可展示的本地程序更新记录。
func (s *Server) GetLocalAgentUpdates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	cfg, err := s.systemConfigs.Get("system.onboarding_config")
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "local_agent": []any{}})
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load local agent updates")
		return
	}

	var value struct {
		LocalAgent []map[string]any `json:"local_agent"`
	}
	if err := json.Unmarshal([]byte(cfg.ConfigValue), &value); err != nil {
		writeError(w, http.StatusInternalServerError, "local agent updates invalid")
		return
	}
	if value.LocalAgent == nil {
		value.LocalAgent = []map[string]any{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"local_agent": value.LocalAgent,
	})
}

// GetLocalAgentConsoleURL 返回本地程序启动后需要打开的控制台地址。
// w 为响应对象，r 为请求对象。
func (s *Server) GetLocalAgentConsoleURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	cfg, err := s.systemConfigs.Get("system.onboarding_config")
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": ""})
			return
		}
		writeError(w, http.StatusInternalServerError, "failed load local agent console url")
		return
	}

	var value struct {
		LocalAgentConsoleURL string `json:"local_agent_console_url"`
	}
	if err := json.Unmarshal([]byte(cfg.ConfigValue), &value); err != nil {
		writeError(w, http.StatusInternalServerError, "local agent console url invalid")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"url": environmentPublicURL(strings.TrimSpace(value.LocalAgentConsoleURL)),
	})
}

// ListPlatformConfigs 返回业务流程可读取的已启用平台配置。
func (s *Server) ListPlatformConfigs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// 调用 system_configs 存储读取平台配置，用于云端前端和岗位运行执行。
	configs, err := s.systemConfigs.List("platform.")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load platform configs")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"configs": configs,
	})
}

// ListAdminPlatformConfigs 返回管理员可查看的原始系统配置 JSON。
func (s *Server) ListAdminPlatformConfigs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "super admin access required")
		return
	}

	configs, err := s.systemConfigs.List("platform.")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load system configs")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"configs": configs,
	})
}

func (s *Server) adminPlatformConfigs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.ListAdminPlatformConfigs(w, r)
	case http.MethodPut:
		s.UpdateAdminPlatformConfig(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) adminSystemConfigs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.ListAdminSystemConfigs(w, r)
	case http.MethodPut:
		s.UpdateAdminPlatformConfig(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// ListAdminSystemConfigs 返回管理员可查看的全部系统配置 JSON。
func (s *Server) ListAdminSystemConfigs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "super admin access required")
		return
	}

	configs, err := s.systemConfigs.List("")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load system configs")
		return
	}
	rewardDays, _ := loadWechatFollowRewardDays(s.systemConfigs)
	for i := range configs {
		configs[i] = redactWechatOfficialRecord(configs[i], rewardDays)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"configs": configs,
	})
}

// UpdateAdminPlatformConfig 允许超管直接保存系统原始 JSON。
func (s *Server) UpdateAdminPlatformConfig(w http.ResponseWriter, r *http.Request) {
	session, err := s.auth.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if !s.auth.IsSuperAdmin(session.Email) {
		writeError(w, http.StatusForbidden, "super admin access required")
		return
	}

	configKey := strings.TrimPrefix(r.URL.Path, "/api/admin/system/configs/")
	if configKey == r.URL.Path {
		configKey = strings.TrimPrefix(r.URL.Path, "/api/admin/platforms/config/")
	}
	configKey = strings.TrimSpace(strings.Trim(configKey, "/"))
	if configKey == "" {
		writeError(w, http.StatusBadRequest, "config key is required")
		return
	}

	existing, err := s.systemConfigs.Get(configKey)
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			writeError(w, http.StatusNotFound, "system config not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load system config")
		return
	}

	var req updateAdminSystemConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	saveExpected := req.ExpectedConfigValue
	appOriginal := existing.ConfigValue
	raw := strings.TrimSpace(req.ConfigValue)
	if raw == "" {
		writeError(w, http.StatusBadRequest, "config_value is required")
		return
	}
	if !json.Valid([]byte(raw)) {
		writeError(w, http.StatusBadRequest, "config_value must be valid json")
		return
	}
	if configKey == autoReplyLibraryKey {
		if _, err := parseAutoReplyLibrary(raw); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.ExpectedConfigValue == nil {
			writeError(w, http.StatusConflict, "请重新打开默认话术后再保存")
			return
		}
		raw, err = preserveDeletedDefaultPhrases(existing.ConfigValue, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if configKey == defaultPromptsConfigKey {
		if err := validateDefaultPromptsConfig(raw); err != nil {
			writeError(w, http.StatusBadRequest, "AI 默认提示词没保存："+err.Error())
			return
		}
	}
	if configKey == "system.subscription_plans" {
		if _, err := parseSubscriptionPlans(raw); err != nil {
			writeError(w, http.StatusBadRequest, "会员套餐配置没保存："+err.Error())
			return
		}
	}
	if configKey == "system.app_config" {
		if saveExpected != nil {
			if !json.Valid([]byte(*saveExpected)) {
				writeError(w, http.StatusBadRequest, "原始配置格式不正确，请重新打开")
				return
			}
			if *saveExpected != appOriginal {
				writeError(w, http.StatusConflict, "公共配置刚有更新，请保留草稿并重新读取后保存")
				return
			}
		}
		merged, changed, mergeErr := preserveAppConfigFallback(appOriginal, raw)
		if saveExpected == nil && changed {
			writeError(w, http.StatusConflict, "备用AI配置有变化，请重新打开公共配置后再保存")
			return
		}
		if mergeErr != nil {
			writeError(w, http.StatusBadRequest, mergeErr.Error())
			return
		}
		raw = merged
		if saveExpected == nil {
			saveExpected = &appOriginal
		}
		if _, err := parseGreetingLimit(raw); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := parseAIRechargePromotions(raw); err != nil {
			writeError(w, http.StatusBadRequest, "充值活动配置没保存："+err.Error())
			return
		}
	}
	if configKey == wechatPayConfigKey {
		var settings wechatPaySettings
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			writeError(w, http.StatusBadRequest, "微信支付配置没保存："+err.Error())
			return
		}
	}
	if configKey == wechatOfficialConfigKey {
		var err error
		raw, err = mergeWechatOfficialConfig(existing.ConfigValue, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "公众号配置没保存："+err.Error())
			return
		}
	}
	if configKey == aiTimePlansKey {
		if _, err := parseAITimePlans(string(raw)); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if configKey == "system.onboarding_config" {
		if _, err := parseWechatFollowRewardDays(raw); err != nil {
			writeError(w, http.StatusBadRequest, "关注赠送配置没保存："+err.Error())
			return
		}
	}

	existing.ConfigValue = raw
	if configKey == "system.app_config" || (configKey == autoReplyLibraryKey || configKey == defaultPromptsConfigKey) && saveExpected != nil {
		if !json.Valid([]byte(*saveExpected)) {
			writeError(w, http.StatusBadRequest, "原始配置格式不正确，请重新打开")
			return
		}
		var saved bool
		saved, err = s.systemConfigs.SaveIfUnchanged(existing, *saveExpected)
		if err == nil && !saved {
			if configKey == "system.app_config" {
				writeError(w, http.StatusConflict, "公共配置刚有更新，请保留草稿并重新读取后保存")
				return
			}
			writeError(w, http.StatusConflict, errAutoReplyLibraryConflict.Error())
			return
		}
	} else {
		err = s.systemConfigs.Save(existing)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save system config")
		return
	}

	rewardDays, _ := loadWechatFollowRewardDays(s.systemConfigs)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"config": redactWechatOfficialRecord(existing, rewardDays),
	})
}

// candidateRoute 优先分派经过权限验证的简历分享，其他操作继续复用简历库路由。
func (s *Server) candidateRoute(w http.ResponseWriter, r *http.Request) {
	if candidate, attachment, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/candidates/"), "/auto-reply/attachments/"); ok {
		if candidate == "" || attachment == "" || strings.ContainsAny(candidate+attachment, "/\\") {
			http.NotFound(w, r)
			return
		}
		s.candidates.autoReplyAttachment(w, r, candidate, attachment)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/auto-reply") {
		s.candidates.AutoReplyDetail(w, r)
		return
	}

	if strings.HasSuffix(r.URL.Path, "/share") && s.candidateShares != nil {
		s.candidateShares.PrivateShare(w, r)
		return
	}
	s.candidates.Route(w, r)
}

func (s *Server) tenantMember(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut:
		s.tenants.UpdateMember(w, r)
	case http.MethodDelete:
		s.tenants.DeleteMember(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) cookieRoute(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/claim") {
		s.cookies.Claim(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/release") {
		s.cookies.Release(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/status") {
		s.cookies.Status(w, r)
		return
	}
	if r.Method == http.MethodPut {
		s.cookies.Update(w, r)
		return
	}
	s.cookies.Delete(w, r)
}

// cors 为云端接口提供跨域预检响应，允许简历差异更新使用 PATCH。
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-GoodHR-Agent-BaseURL")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
