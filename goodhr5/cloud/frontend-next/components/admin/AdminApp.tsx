/** 本文件负责新版后台身份、悬浮布局、分类菜单、顶部状态和全局消息。 */
"use client";
import { useReplySummary } from "./useReplySummary";
import { trackAdminArrival } from "@/lib/conversion-analytics";

import { reconcileResumeDrafts } from "@/lib/resume-draft-purge";
import {
  Alert,
  App,
  Badge,
  Button,
  Card,
  Drawer,
  Flex,
  Layout,
  Menu,
  Spin,
  Tooltip,
  Typography,
} from "antd";
import {
  CommentOutlined,
  SafetyOutlined as AdminPanelSettingsRoundedIcon,
  FileTextOutlined as ArticleRoundedIcon,
  // CreditCardOutlined as CreditCardRoundedIcon, // 订阅会员菜单恢复时一并启用。
  DashboardOutlined as DashboardRoundedIcon,
  DownloadOutlined as DownloadRoundedIcon,
  MailOutlined as EmailRoundedIcon,
  TeamOutlined as GroupRoundedIcon,
  QuestionCircleOutlined as HelpRoundedIcon,
  FileSearchOutlined as ManageSearchRoundedIcon,
  KeyOutlined as KeyRoundedIcon,
  LogoutOutlined as LogoutRoundedIcon,
  MenuOutlined as MenuRoundedIcon,
  DollarOutlined as PaidRoundedIcon,
  SkinOutlined as PaletteRoundedIcon,
  PlayCircleOutlined as PlayCircleRoundedIcon,
  UserOutlined as PersonRoundedIcon,
  SettingOutlined as SettingsRoundedIcon,
  ApiOutlined as SensorsRoundedIcon,
  SolutionOutlined as WorkRoundedIcon,
} from "@ant-design/icons";
import { usePathname, useRouter } from "next/navigation";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import BrowserOpenControl from "./BrowserOpenControl";
import MessageCenter from "./MessageCenter";
import AssistantDialog from "./assistant/AssistantDialog";
import { AI_SEARCH_ENABLED } from "@/lib/ai-search-feature";
import { AUTO_REPLY_ROLLOUT_MESSAGE } from "@/lib/auto-reply-rollout";
import BrandMark from "@/components/BrandMark";
import AIRechargeFlow from "@/components/payment/AIRechargeFlow";
import PasswordSetupDialog from "@/components/PasswordSetupDialog";
import { useUserTheme } from "@/app/providers";
import { normalizeThemePreset } from "@/app/theme";
import { TOKEN_KEY, SESSION_EMAIL_KEY } from "@/lib/api";
import {
  captureLocalAgentPortFromURL,
  cloudRequest,
  getToken,
  readRuntimeAfterSession,
  detectLocalAgent,
  formatDate,
  localRequest,
  logoutCloudSession,
  syncCloudSessionToLocalAgent,
} from "@/lib/admin-api";
import { requiredRuntimeComponents } from "@/lib/admin-runtime";
import {
  EMPTY_SUBSCRIPTION,
  normalizeSubscription,
  type SubscriptionStatus,
} from "@/lib/subscription";
import { reportUserFlow } from "@/lib/user-flow";
import { INSUFFICIENT_START_BALANCE_MESSAGE, MINIMUM_POSITION_BALANCE_YUAN, walletBalanceYuan } from "@/lib/position-start-guard";
import AdminDialog from "./AdminDialog";
import AdminSystemDialogs from "./AdminSystemDialogs";
import ChoiceCards from "./ChoiceCards";
import AgentConnectionDialog from "../AgentConnectionDialog";
import RequiredRuntimeInstaller from "./RequiredRuntimeInstaller";
import InteractiveOnboarding from "./onboarding/InteractiveOnboarding";
import type { OnboardingActivity } from "./onboarding/useInteractiveOnboarding";
import { publishOnboardingEvent } from "@/lib/onboarding-events";
import { AdminOverlayProvider, AdminOverlayActivity } from "./AdminOverlay";
import {
  normalizeWechatStatus,
  type WechatOfficialStatus,
} from "@/lib/wechat-official";

type AdminContextValue = {
  replySummary: ReturnType<typeof useReplySummary>;
  user: any;
  subscription: SubscriptionStatus;
  appConfig: any;
  onboardingConfig: any;
  agentBase: string;
  refreshAgent: () => Promise<boolean>;
  refreshSession: () => Promise<void>;
  ensureStartBalance: () => Promise<boolean>;
  showInsufficientBalance: () => void;
  openPlans: () => void;
  wechatOfficialStatus: WechatOfficialStatus | null;
  refreshWechatOfficialStatus: () => Promise<void>;
  openWechatOfficial: () => void;
  notify: (
    message: string,
    severity?: "success" | "error" | "warning" | "info",
  ) => void;
  confirm: (title: string, message: string) => Promise<boolean>;
};

type MenuItem = readonly [string, string, typeof DashboardRoundedIcon];
type MenuGroup = {
  label: string;
  items: readonly MenuItem[];
  superOnly?: boolean;
};

const AdminContext = createContext<AdminContextValue | null>(null);
const drawerWidth = 248;

const menuGroups: MenuGroup[] = [
  {
    label: "招聘资源",
    items: [
      ["/admin/positions", "自动打招呼", WorkRoundedIcon],
      ["/admin/auto-reply", "自动回复", CommentOutlined],
      ["/admin/resumes", "简历库", ArticleRoundedIcon],
    ],
  },
  { label: "HR", items: [["/admin/recruitment", "企业招聘", WorkRoundedIcon]] },
  { label: "猎头", items: [
    ["/admin/headhunter/customers", "客户管理", PersonRoundedIcon],
    ["/admin/headhunter/projects", "项目资料", WorkRoundedIcon],
    ["/admin/recommendations", "猎头推荐", GroupRoundedIcon],
  ] },
  {
    label: "团队与账户",
    items: [
      ["/admin/team", "团队管理", GroupRoundedIcon],
      ["/admin/invitations", "邀请奖励", KeyRoundedIcon],
      ["/admin/personal-config", "个人配置", SettingsRoundedIcon],
      // ["/admin/subscription", "订阅会员", CreditCardRoundedIcon], // 暂时隐藏入口，保留订阅页面及功能。
    ],
  },
  {
    label: "本地与帮助",
    items: [
      ["/admin/agent-download", "组件信息", DownloadRoundedIcon],
      ["/admin/help", "常见问题", HelpRoundedIcon],
    ],
  },
  {
    label: "系统管理",
    superOnly: true,
    items: [
      ["/admin/statistics", "系统统计", DashboardRoundedIcon],
      ["/admin/users", "用户管理", PersonRoundedIcon],
      ["/admin/logs", "运行日志", ManageSearchRoundedIcon],
      ["/admin/articles", "文章管理", ArticleRoundedIcon],
      ["/admin/mail", "邮件群发", EmailRoundedIcon],
      ["/admin/activation-codes", "激活码管理", AdminPanelSettingsRoundedIcon],
      ["/admin/payment-records", "支付记录", PaidRoundedIcon],
      ["/admin/system-config", "系统配置", SettingsRoundedIcon],
    ],
  },
];

/** useAdmin 返回后台全局状态和统一交互方法。 */
export function useAdmin() {
  const value = useContext(AdminContext);
  if (!value) throw new Error("后台上下文尚未初始化");
  return value;
}

/** AdminBanners 将后台广告压成一行等宽文字，长文案只显示单行省略号。 */
function AdminBanners({ appConfig }: { appConfig: any }) {
  const source = Array.isArray(appConfig?.admin_banners)
    ? appConfig.admin_banners
    : [appConfig?.admin_banner];
  const banners = source
    .filter(
      (item: any) => item?.enabled !== false && String(item?.text || "").trim(),
    )
    .slice(0, 3);
  if (!banners.length) return null;
  return (
    <nav className="goodhr-admin-banners" aria-label="GoodHR 公告与推荐">
      {banners.map((banner: any, index: number) => {
        const text = String(banner.text || "").trim();
        const url = String(banner.url || "").trim();
        const common = {
          className: "goodhr-admin-banner-text",
          title: text,
          style: { color: banner.text_color || undefined },
        };
        return url ? (
          <a key={index} {...common} href={url} target="_blank" rel="noopener noreferrer">{text}</a>
        ) : (
          <span key={index} {...common}>{text}</span>
        );
      })}
    </nav>
  );
}

/** formatAIBalance 大于1元时仅显示整数部分，其余保留接口精度，不改变实际余额。 */
function formatAIBalance(wallet: any) {
  const balance = String(wallet?.balance || "0.00");
  return `￥${Number(balance) > 1 ? balance.split(".")[0] : balance}`;
}

/** AdminApp 输出后台悬浮三卡布局并完成用户身份校验。 */
export default function AdminApp({ children }: { children: ReactNode }) {
  const { notification } = App.useApp();
  const pathname = usePathname();
  const router = useRouter();
  const { themePreset, setThemePreset, setThemeAccount } = useUserTheme();
  const sessionActiveRef = useRef(true);
  const logoutPendingRef = useRef(false);
  const [logoutPending, setLogoutPending] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [themeOpen, setThemeOpen] = useState(false);
  const [loading, setLoading] = useState(true);
  const [user, setUser] = useState<any>(null);
  const [subscription, setSubscription] =
    useState<SubscriptionStatus>(EMPTY_SUBSCRIPTION);
  const [aiWallet, setAIWallet] = useState<any>({});
  const [packageDays, setPackageDays] = useState(0);
  const [pricingPlan, setPricingPlan] = useState("");
  const [rechargeEntry, setRechargeEntry] = useState<"balance" | "insufficient" | null>(null);
  const startBalanceRequest = useRef<Promise<boolean> | null>(null);
  const startBalanceController = useRef<AbortController | null>(null);
  const [appConfig, setAppConfig] = useState<any>({});
  const [onboardingConfig, setOnboardingConfig] = useState<any>({});
  const [wechatOfficialStatus, setWechatOfficialStatus] =
    useState<WechatOfficialStatus | null>(null);
  const [wechatOpenSignal, setWechatOpenSignal] = useState(0);
  const wechatStatusRequestRef = useRef<AbortController | null>(null);
  const [agentBase, setAgentBase] = useState("");
  const [agentVersion, setAgentVersion] = useState("");
  const [agentDetected, setAgentDetected] = useState(false);
  const agentBaseRef = useRef("");
  const initialPath = useRef(pathname);
  const agentChecking = useRef<Promise<boolean> | null>(null);
  const [notice, setNotice] = useState({
    open: false,
    message: "",
    severity: "info" as "success" | "error" | "warning" | "info",
  });
  const [confirmState, setConfirmState] = useState<{
    open: boolean;
    title: string;
    message: string;
    resolve?: (value: boolean) => void;
  }>({ open: false, title: "", message: "" });
  const [trialWelcomeOpen, setTrialWelcomeOpen] = useState(false);
  const [passwordSetupRequired, setPasswordSetupRequired] = useState(false);
  const [teamInvitations, setTeamInvitations] = useState<any[]>([]);
  const [teamInvitationLoading, setTeamInvitationLoading] = useState(false);
  const [localAgentInstallNoticeClosed, setLocalAgentInstallNoticeClosed] =
    useState(false);
  const [onboardingActivity, setOnboardingActivity] = useState<OnboardingActivity>({ engaged: true, awaitingChoice: true });
  const [criticalUpdateOpen, setCriticalUpdateOpen] = useState(false);
  const [runtimeInstallerActive, setRuntimeInstallerActive] = useState(false);
  /** handleOnboardingActivity 统一协调教程与非必要弹框，邀请读取期间也避免抢先弹出公告。 */
  const handleOnboardingActivity = useCallback((activity: OnboardingActivity) => {
    setOnboardingActivity((current) => current.engaged === activity.engaged && current.awaitingChoice === activity.awaitingChoice ? current : activity);
  }, []);
  const localAgentInstallNoticeOpen = Boolean(
    user &&
      !loading &&
      teamInvitations.length === 0 &&
      !trialWelcomeOpen &&
      !onboardingActivity.engaged &&
      agentDetected &&
      !agentBase &&
      !localAgentInstallNoticeClosed,
  );

  // 网页登录、回到前台或重新联网时复核本账号草稿；同一批只发一次，失败留到下次恢复重查。
  useEffect(() => {
    if (!user?.email) return;
    const sessionToken = localStorage.getItem(TOKEN_KEY);
    let active = true, busy = false;
    /** checkDrafts 仅在窗口可见时启动对账，卸载或切换账号后不应用旧结果。 */
    function checkDrafts() {
      if (!active || busy || !sessionToken || sessionToken !== localStorage.getItem(TOKEN_KEY) || document.visibilityState === "hidden") return;
      busy = true;
      void reconcileResumeDrafts(user, () => active).catch(() => {}).finally(() => { busy = false; });
    }
    checkDrafts();
    window.addEventListener("pageshow", checkDrafts);
    window.addEventListener("online", checkDrafts);
    document.addEventListener("visibilitychange", checkDrafts);
    return () => {
      active = false;
      window.removeEventListener("pageshow", checkDrafts);
      window.removeEventListener("online", checkDrafts);
      document.removeEventListener("visibilitychange", checkDrafts);
    };
  }, [user]);

  /** refreshAgent 合并正在进行的探测。组件检查重试只允许使用发起检查时的账号，短暂断线时保留重试入口。 */
  const refreshAgent = useCallback((fresh = false, retryToken?: string) => {
    if (agentChecking.current) return agentChecking.current;
    const request = (async () => {
      try {
        const nextBase = await detectLocalAgent(agentBaseRef.current, fresh);
        const timeoutMS = retryToken ? 10000 : 45000;
        if (retryToken && retryToken !== getToken()) throw new Error("登录状态已变化，请刷新页面后再试。");
        if (!nextBase) {
          if (retryToken) throw new Error("没收到本地程序的回应，请确认 GoodHR 已打开，再点「重新检查」。");
          agentBaseRef.current = "";
          setAgentBase("");
          setAgentVersion("");
          return false;
        }
        agentBaseRef.current = nextBase;
        setAgentBase(nextBase);
        setAgentVersion("");
        const token = getToken();
        await syncCloudSessionToLocalAgent(nextBase, timeoutMS, token);
        void reportUserFlow({
          step: "agent_detected",
          source: "frontend_agent_probe",
        });
        const [runtimeResult, healthResult] = await Promise.allSettled([
          readRuntimeAfterSession(nextBase, token, timeoutMS),
          localRequest(nextBase, "/health", { timeoutMS }),
        ]);
        const health =
          healthResult.status === "fulfilled" ? healthResult.value : {};
        const runtime =
          runtimeResult.status === "fulfilled" ? runtimeResult.value : {};
        const detectedVersion = String(
          health?.version ||
            health?.agent_version ||
            runtime?.version ||
            runtime?.agent_version ||
            runtime?.runtime?.version ||
            "",
        );
        if (!detectedVersion)
          throw new Error("本地程序版本暂时没读到，请稍后重试");
        setAgentVersion(detectedVersion);
        if (runtimeResult.status === "fulfilled") {
          const missing = requiredRuntimeComponents(runtime).filter(
            (item) => !item.installed,
          );
          void reportUserFlow(
            missing.length
              ? {
                  step: "runtime_ready",
                  status: "blocked",
                  reason_code: "runtime_missing",
                  message: `缺少运行组件：${missing.map((item) => item.name).join("、")}`,
                  source: "frontend_agent_probe",
                }
              : { step: "runtime_ready", source: "frontend_agent_probe" },
          );
        } else {
          void reportUserFlow({
            step: "runtime_ready",
            status: "blocked",
            reason_code: "runtime_status_unavailable",
            message: "运行组件状态读取失败",
            source: "frontend_agent_probe",
          });
          if (retryToken) throw runtimeResult.reason;
        }
        return true;
      } finally {
        setAgentDetected(true);
        agentChecking.current = null;
      }
    })();
    agentChecking.current = request;
    return request;
  }, []);

  /** refreshAgentAfterUpdate 确认安装后的本地连接、绑定和版本均已恢复，避免断线瞬间提前解除更新锁。 */
  const refreshAgentAfterUpdate = useCallback(async () => {
    await refreshAgent();
    if (!agentBaseRef.current) throw new Error("本地程序还没重新连上，请稍等");
  }, [refreshAgent]);

  /** notify 显示统一轻提示，灰度提示由展示层去重并避开右侧操作。 */
  const notify = useCallback(
    (
      message: string,
      severity: "success" | "error" | "warning" | "info" = "info",
    ) => {
      setNotice({ open: true, message, severity });
    },
    [],
  );

  /** openPlans 从免费额度提示打开现有订阅弹框，不显示余额不足。 */
  const openPlans = useCallback(() => { setPricingPlan(""); setRechargeEntry("balance"); }, []);
  /** showInsufficientBalance 直接打开购买弹框，并标记这次打开是因为启动余额不足。 */
  const showInsufficientBalance = useCallback(() => setRechargeEntry("insufficient"), []);

  useEffect(() => {
    const expiry = Date.parse(String(aiWallet.time_package?.expires_at || ""));
    if (!aiWallet.time_package?.active || !Number.isFinite(expiry)) {
      setPackageDays(0);
      return;
    }
    const owner = getToken();
    let active = true;
    let timer = 0;
    /** refreshExpiry 在到期时刷新真实按量余额；网络失败后继续检查，不显示旧套餐余额。 */
    async function refreshExpiry() {
      try {
        const data = await cloudRequest("/api/ai-wallet");
        if (active && owner && owner === getToken()) setAIWallet(data.wallet || data);
      } catch {
        if (active && owner === getToken()) timer = window.setTimeout(() => void refreshExpiry(), 30000);
      }
    }
    /** updatePackageDays 不足一天按一天显示，只在剩余天数变化时更新，到期后重新读取真实余额。 */
    function updatePackageDays() {
      const day = 86_400_000;
      const remaining = expiry - Date.now();
      const days = Math.max(0, Math.ceil(remaining / day));
      setPackageDays(days);
      if (!days) {
        timer = window.setTimeout(() => void refreshExpiry(), 1000);
        return;
      }
      timer = window.setTimeout(updatePackageDays, remaining - (days - 1) * day + 100);
    }
    updatePackageDays();
    return () => { active = false; window.clearTimeout(timer); };
  }, [aiWallet]);

  /** ensureStartBalance 在任何启动操作前读取云端最新余额；合并慢请求，换账号或离开页面后丢弃旧结果。 */
  const ensureStartBalance = useCallback((): Promise<boolean> => {
    if (startBalanceRequest.current) return startBalanceRequest.current;
    const token = localStorage.getItem(TOKEN_KEY) || "";
    if (!token || logoutPendingRef.current) return Promise.resolve(false);
    const controller = new AbortController();
    startBalanceController.current = controller;
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    const request = (async () => {
      try {
        const payload = await cloudRequest("/api/ai-wallet", { signal: controller.signal });
        if (controller.signal.aborted || token !== localStorage.getItem(TOKEN_KEY) || logoutPendingRef.current) return false;
        const wallet = payload?.wallet || payload;
        const balance = walletBalanceYuan(wallet);
        if (balance === null) throw new Error("余额暂时没读到，请稍后再试。");
        setAIWallet(wallet);
        if (balance < MINIMUM_POSITION_BALANCE_YUAN) { showInsufficientBalance(); return false; }
        return true;
      } catch (cause) {
        if (token === localStorage.getItem(TOKEN_KEY) && !logoutPendingRef.current && startBalanceController.current === controller)
          notify(controller.signal.aborted ? "余额检查超时了，请稍后再试。" : cause instanceof Error ? cause.message : "余额暂时没读到，请稍后再试。", "error");
        return false;
      } finally { window.clearTimeout(timeout); }
    })();
    startBalanceRequest.current = request;
    void request.finally(() => { if (startBalanceRequest.current === request) startBalanceRequest.current = null; });
    return request;
  }, [notify, showInsufficientBalance]);

  useEffect(() => {
    // 登录确认后再读取官网套餐编号，切换账号时清除旧的选择。价格仍由购买弹框重新查询。
    const pricingURL = new URL(window.location.href);
    const plan = (user?.id || user?.email) && pricingURL.searchParams.get("time_plan");
    if (plan && plan.length <= 60) {
      setPricingPlan(plan);
      setRechargeEntry("balance");
      pricingURL.searchParams.delete("time_plan");
      window.history.replaceState(window.history.state, "", pricingURL);
    } else {
      setPricingPlan("");
      setRechargeEntry(null);
    }
    return () => { const controller = startBalanceController.current; startBalanceController.current = null; controller?.abort(); };
  }, [user?.id, user?.email]);

  /** confirm 显示需要用户确认的中间弹框。 */
  const confirm = useCallback(
    (title: string, message: string) =>
      new Promise<boolean>((resolve) =>
        setConfirmState({ open: true, title, message, resolve }),
      ),
    [],
  );

  /** closeConfirm 关闭确认弹框并返回选择结果。 */
  function closeConfirm(value: boolean) {
    confirmState.resolve?.(value);
    setConfirmState({ open: false, title: "", message: "" });
  }

  /** ackTrialWelcome 确认新用户试用会员到账提醒。 */
  async function ackTrialWelcome() {
    const welcomeKey = `goodhr_trial_welcome_${user?.email || ""}`;
    localStorage.setItem(welcomeKey, "1");
    setTrialWelcomeOpen(false);
    try {
      await cloudRequest("/api/auth/trial-welcome/ack", { method: "POST" });
    } catch {
      notify("体验提醒已关闭，确认状态稍后会再同步。", "info");
    }
  }

  /** acceptTeamInvitation 接受当前团队邀请并刷新账号所属团队。 */
  async function acceptTeamInvitation() {
    const invitation = teamInvitations[0];
    if (!invitation || teamInvitationLoading) return;
    setTeamInvitationLoading(true);
    try {
      await cloudRequest(
        `/api/tenants/invitations/${encodeURIComponent(invitation.id)}/accept`,
        { method: "POST" },
      );
      setTeamInvitations((items) => items.slice(1));
      await refreshSession();
      router.refresh();
      notify("已经加入团队，岗位和简历也搬好了。我这次没敢偷懒。", "success");
    } catch (error) {
      notify(
        error instanceof Error
          ? error.message
          : "团队暂时没加入成功，请稍后再试",
        "error",
      );
    } finally {
      setTeamInvitationLoading(false);
    }
  }

  /** rejectTeamInvitation 拒绝当前邀请，拒绝后管理员仍可重新邀请。 */
  async function rejectTeamInvitation() {
    const invitation = teamInvitations[0];
    if (!invitation || teamInvitationLoading) return;
    setTeamInvitationLoading(true);
    try {
      await cloudRequest(
        `/api/tenants/invitations/${encodeURIComponent(invitation.id)}/reject`,
        { method: "POST" },
      );
      setTeamInvitations((items) => items.slice(1));
      notify("这次先不加入也没关系，我已经替你婉拒了。", "info");
    } catch (error) {
      notify(
        error instanceof Error
          ? error.message
          : "邀请暂时没处理成功，请稍后再试",
        "error",
      );
    } finally {
      setTeamInvitationLoading(false);
    }
  }

  /** refreshWechatOfficialStatus 读取本人公众号状态，失败时不凭空提示关注或奖励。 */
  const refreshWechatOfficialStatus = useCallback(async () => {
    const token = localStorage.getItem(TOKEN_KEY) || "";
    wechatStatusRequestRef.current?.abort();
    const controller = new AbortController();
    wechatStatusRequestRef.current = controller;
    const timeout = window.setTimeout(() => controller.abort(), 5000);
    try {
      const status = await cloudRequest("/api/wechat-official/status", {
        signal: controller.signal,
      });
      if (
        controller.signal.aborted ||
        wechatStatusRequestRef.current !== controller ||
        token !== localStorage.getItem(TOKEN_KEY)
      )
        return;
      setWechatOfficialStatus(normalizeWechatStatus(status));
    } catch (error) {
      if (
        wechatStatusRequestRef.current !== controller ||
        token !== localStorage.getItem(TOKEN_KEY)
      )
        return;
      setWechatOfficialStatus(null);
      throw error;
    } finally {
      window.clearTimeout(timeout);
      if (wechatStatusRequestRef.current === controller)
        wechatStatusRequestRef.current = null;
    }
  }, []);
  useEffect(
    () => () => {
      wechatStatusRequestRef.current?.abort();
      wechatStatusRequestRef.current = null;
    },
    [],
  );

  /** openWechatOfficial 主动打开关注入口，取消自动提醒后仍可重新领取或绑定。 */
  const openWechatOfficial = useCallback(
    () => setWechatOpenSignal((value) => value + 1),
    [],
  );

  /** refreshSession 刷新用户、会员和系统公共配置。 */
  const refreshSession = useCallback(async () => {
    const requestToken = localStorage.getItem(TOKEN_KEY) || "";
    // 关注状态独立查询，慢接口不拖住账号和岗位；失败时保持无提醒状态。
    void refreshWechatOfficialStatus().catch(() => undefined);
    const results = await Promise.allSettled([
      cloudRequest("/api/auth/me"),
      cloudRequest("/api/subscription/status"),
      cloudRequest("/api/system/app-config", { auth: false }),
      cloudRequest("/api/runtime/config"),
      cloudRequest("/api/ai-wallet"),
      cloudRequest("/api/tenants/invitations/pending"),
    ]);
    // 退出或换号后的旧响应不能重新加载旧账号主题或身份。
    if (!sessionActiveRef.current || requestToken !== (localStorage.getItem(TOKEN_KEY) || "")) return;
    const authResult = results[0];
    if (authResult.status === "rejected") throw authResult.reason;
    const authPayload = authResult.value;
    const nextUser = authPayload.user || authPayload;
    try { localStorage.setItem(SESSION_EMAIL_KEY, String(nextUser?.email || "").trim().toLowerCase()); } catch { /* 邮箱缓存不可写时，流程记录仍会请求云端，不使用旧身份去重。 */ }
    setThemeAccount(String(nextUser?.email || nextUser?.id || ""));
    setUser(nextUser);
    if (nextUser?.email || nextUser?.id) trackAdminArrival();
    const nextPasswordSetupRequired = Boolean(
      authPayload.requires_password_setup,
    );
    setPasswordSetupRequired(nextPasswordSetupRequired);
    const welcomeKey = `goodhr_trial_welcome_${nextUser?.email || ""}`;
    /* 会员限制暂停，试用会员到账弹框保留供以后恢复。
    setTrialWelcomeOpen(
      !nextPasswordSetupRequired &&
        Boolean(authPayload.show_trial_welcome) &&
        !localStorage.getItem(welcomeKey),
    );
    */
    setTrialWelcomeOpen(false);
    if (results[1].status === "fulfilled") {
      const nextSubscription = normalizeSubscription(
        results[1].value.subscription || {},
      );
      setSubscription(nextSubscription);
    }
    if (results[4].status === "fulfilled")
      setAIWallet(results[4].value.wallet || results[4].value || {});
    if (results[5].status === "fulfilled")
      setTeamInvitations(
        Array.isArray(results[5].value.invitations)
          ? results[5].value.invitations
          : [],
      );
    if (results[2].status === "fulfilled") {
      const payload = results[2].value;
      setAppConfig(payload.config || payload.app_config || payload || {});
    }
    if (results[3].status === "fulfilled") {
      setOnboardingConfig(results[3].value.config || {});
    }
  }, [refreshWechatOfficialStatus, setThemeAccount]);

  useEffect(() => {
    sessionActiveRef.current = true;
    return () => {
      sessionActiveRef.current = false;
      setThemeAccount("");
    };
  }, [setThemeAccount]);

  useEffect(() => {
    let active = true;
    captureLocalAgentPortFromURL();
    const token = localStorage.getItem(TOKEN_KEY) || "";
    if (!token) {
      router.replace(`/login?next=${encodeURIComponent(initialPath.current)}`);
      return () => {
        active = false;
      };
    }
    Promise.all([refreshSession(), refreshAgent()])
      .catch((error) => {
        if (!localStorage.getItem(TOKEN_KEY)) {
          router.replace("/login");
          return;
        }
        notify(
          error instanceof Error ? error.message : "后台初始化失败，请稍后重试",
          "error",
        );
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [notify, refreshAgent, refreshSession, router]);

  const replySummary = useReplySummary(user?.email || "");
  const contextValue = useMemo(
    () => ({
      replySummary,
      user,
      subscription,
      appConfig,
      onboardingConfig,
      agentBase,
      refreshAgent,
      refreshSession,
      ensureStartBalance,
      showInsufficientBalance,
      openPlans,
      wechatOfficialStatus,
      refreshWechatOfficialStatus,
      openWechatOfficial,
      notify,
      confirm,
    }),
    [
      replySummary,
      user,
      subscription,
      appConfig,
      onboardingConfig,
      agentBase,
      refreshAgent,
      refreshSession,
      ensureStartBalance,
      showInsufficientBalance,
      openPlans,
      wechatOfficialStatus,
      refreshWechatOfficialStatus,
      openWechatOfficial,
      notify,
      confirm,
    ],
  );
  const visibleGroups = menuGroups.filter(
    (group) => !group.superOnly || user?.role === "super_admin",
  );

  /** logout 先撤销云端凭证再通知本地退出；本地离线也不能在重启后恢复已退出账号。 */
  async function logout() {
    if (logoutPendingRef.current) return;
    logoutPendingRef.current = true;
    setLogoutPending(true);
    const token = localStorage.getItem(TOKEN_KEY);
    try {
      await logoutCloudSession(token || "");
      // 等待期间其他标签页若已切号，不通知或清除新账号。
      if (localStorage.getItem(TOKEN_KEY) !== token) return;
      if (agentBase && token) {
        try { await localRequest(agentBase, "/api/v1/session/unbind", { method: "POST", body: { token }, timeoutMS: 3000 }); }
        catch { notify("云端已退出。本地程序暂未收到通知，如需立即停止，请关闭本地程序。", "warning"); }
      }
      if (localStorage.getItem(TOKEN_KEY) !== token) return;
      wechatStatusRequestRef.current?.abort();
      wechatStatusRequestRef.current = null;
      setWechatOfficialStatus(null);
      localStorage.removeItem(TOKEN_KEY);
      localStorage.removeItem(SESSION_EMAIL_KEY);
      setThemeAccount("");
      router.replace("/login");
    } catch {
      notify("云端退出还没确认好，账号先保留着，请再点一次退出。", "error");
    } finally {
      logoutPendingRef.current = false;
      setLogoutPending(false);
    }
  }

  useEffect(() => {
    if (!notice.open) return;
    const rolloutNotice = notice.message === AUTO_REPLY_ROLLOUT_MESSAGE;
    notification[notice.severity]({
      key: rolloutNotice ? "auto-reply-rollout" : undefined,
      title: notice.message,
      duration: 3,
      placement: rolloutNotice ? "bottomLeft" : "topRight",
    });
    setNotice((current) => ({ ...current, open: false }));
  }, [notice, notification]);

  const selectedMenu = visibleGroups
    .flatMap((group) => group.items).sort(([first], [second]) => second.length - first.length)
    .find(([href]) =>
      pathname === href || pathname.startsWith(`${href}/`),
    )?.[0];
  const drawer = (
    <Flex vertical style={{ height: "100%" }}>
      <div style={{ padding: 18 }}>
        <BrandMark />
      </div>
      <Menu
        mode="inline"
        selectedKeys={selectedMenu ? [selectedMenu] : []}
        style={{ flex: 1, overflowY: "auto", border: 0 }}
        items={visibleGroups.map((group) => ({
          type: "group" as const,
          label: group.label,
          key: group.label,
          children: group.items.map(([href, label, Icon]) => ({
            key: href,
            icon: <Icon aria-hidden="true" />,
            label: <span data-onboarding={href === "/admin/positions" ? "menu-positions" : href === "/admin/agent-download" ? "menu-agent-download" : undefined}>{label}{href === "/admin/auto-reply" && <Badge style={{marginInlineStart:8}} size="small" count={replySummary.summaryError ? "?" : replySummary.summary?.pending_count} />}</span>,
          })),
        }))}
        onClick={({ key }) => {
          router.push(key);
          setMobileOpen(false);
        }}
      />
      <Button
        type="text"
        icon={<LogoutRoundedIcon aria-hidden="true" />}
        onClick={logout}
        loading={logoutPending}
        block
        style={{ marginBlock: 12 }}
      >
        退出登录
      </Button>
    </Flex>
  );

  if (loading)
    return (
      <Flex justify="center" align="center" style={{ minHeight: "100vh" }}>
        <Spin size="large" aria-label="正在读取账号" />
      </Flex>
    );
  return (
    <AdminContext.Provider value={contextValue}>
      <AdminOverlayProvider>
        <Layout data-admin-root data-clarity-mask="true" data-short-id={Boolean(user?.short_id)} className="goodhr-admin-layout">
          <AdminOverlayActivity open={mobileOpen} />
          <aside className="goodhr-admin-sidebar">{drawer}</aside>
          <Drawer
            title="GoodHR 菜单"
            placement="left"
            open={mobileOpen}
            onClose={() => setMobileOpen(false)}
            size={drawerWidth}
            styles={{ body: { padding: 0 } }}
          >
            {drawer}
          </Drawer>
          <header className="goodhr-admin-toolbar">
            <Flex className="goodhr-toolbar-row" gap={10} align="center" style={{ minWidth: 0 }}>
              <Flex className="goodhr-toolbar-account" gap={10} align="center">
                <Button
                  className="goodhr-mobile-menu"
                  type="text"
                  icon={<MenuRoundedIcon aria-hidden="true" />}
                  aria-label="打开菜单"
                  data-onboarding="mobile-menu"
                  onClick={() => setMobileOpen(true)}
                />
                <div className="goodhr-toolbar-identity">
                  <Typography.Text
                    strong
                    ellipsis={!user?.short_id}
                    copyable={user?.short_id ? {
                      text: user.short_id,
                      tooltips: ["复制账号 ID", "账号 ID 已复制"],
                    } : false}
                  >
                    {user?.short_id || user?.display_name || user?.email || "GoodHR 控制台"}
                  </Typography.Text>
                  <Typography.Text
                    type="secondary"
                    ellipsis
                    style={{ display: "block", fontSize: 12 }}
                  >
                    {user?.role_label ||
                      (user?.role === "super_admin" ? "超级管理员" : "用户")}
                  </Typography.Text>
                </div>
                <Button type="text" onClick={() => publishOnboardingEvent({ type: "guide-requested" })}>新手引导</Button>
              </Flex>
              <BrowserOpenControl
                agentBase={agentBase}
                notify={notify}
                onAgentDetected={(base) => {
                  agentBaseRef.current = base;
                  setAgentBase(base);
                }}
              />
              <Button
                className="goodhr-desktop-sm"
                href="/videos"
                type="primary"
                icon={<PlayCircleRoundedIcon aria-hidden="true" />}
              >
                视频教程
              </Button>
              <Tooltip title="视频教程">
                <Button
                  className="goodhr-mobile-sm"
                  href="/videos"
                  type="text"
                  icon={<PlayCircleRoundedIcon aria-hidden="true" />}
                  aria-label="视频教程"
                />
              </Tooltip>
              <Button
                aria-label={aiWallet.time_package?.active ? "查看套餐或充值" : "AI余额充值"}
                onClick={() => setRechargeEntry("balance")}
              >
                {/* 会员限制暂停，天数展示保留以便恢复：subscription.active
                  ? `剩${subscription.remaining_days}天 · AI余额 ${formatAIBalance(aiWallet)}`
                  : `${subscription.expires_at ? `已过期 ${formatDate(subscription.expires_at)}` : "未开通"} · AI余额 ${formatAIBalance(aiWallet)}` */}
                {aiWallet.time_package?.active
                  ? (packageDays > 0 ? `剩余 ${packageDays} 天` : "余额 —")
                  : `余额 ${formatAIBalance(aiWallet)}`}
              </Button>
              <Button
                data-testid="local-agent-status"
                className="goodhr-desktop-sm"
                icon={<SensorsRoundedIcon aria-hidden="true" />}
                onClick={() =>
                  void refreshAgent(true).then(connected => {
                    if (!connected) setLocalAgentInstallNoticeClosed(false);
                  }).catch((error) =>
                    notify(
                      error instanceof Error
                        ? error.message
                        : "本地程序没连上，请稍后重试",
                      "error",
                    ),
                  )
                }
                style={{ color: agentBase ? "#238653" : "#c83f49" }}
              >
                {agentBase
                  ? agentVersion || "--"
                  : "本地程序未连接"}
              </Button>
              <div style={{ marginLeft: "auto", display: "flex", gap: 4 }}>{AI_SEARCH_ENABLED ? <AssistantDialog key={`${user?.tenant_id || ""}:${user?.id || ""}`} user={user} /> : null}<MessageCenter userKey={user?.id || user?.email || ""} /></div>
              <Tooltip title="切换主题">
                <Button
                  type="text"
                  icon={<PaletteRoundedIcon aria-hidden="true" />}
                  aria-label="切换主题"
                  onClick={() => setThemeOpen(true)}
                />
              </Tooltip>
            </Flex>
          </header>
          <Layout.Content className="goodhr-admin-main">
            {!onboardingActivity.engaged ? <AdminBanners appConfig={appConfig} /> : null}
            <Card
              className="goodhr-admin-content"
              styles={{ body: { padding: "clamp(16px, 2vw, 24px)" } }}
            >
              {children}
            </Card>
          </Layout.Content>
          <AIRechargeFlow key={`recharge:${user?.id || user?.email || ""}:${pricingPlan}`} open={rechargeEntry !== null}
            notice={rechargeEntry === "insufficient"
              ? (aiWallet.time_package?.active ? "套餐可用额度不足，请联系作者补充额度，或续费后再试。" : INSUFFICIENT_START_BALANCE_MESSAGE)
              : undefined}
            initialPlan={pricingPlan} wallet={aiWallet} agentBase={agentBase} onClose={() => setRechargeEntry(null)} onPaid={refreshSession} notify={notify} />
          <AdminDialog
            open={trialWelcomeOpen && teamInvitations.length === 0 && !onboardingActivity.engaged}
            title={`${subscription.member_name || "Max 全能体验版"}已到账`}
            confirmText="我知道了"
            showCancel={false}
            onClose={() => void ackTrialWelcome()}
            onConfirm={() => void ackTrialWelcome()}
          >
            <Typography.Paragraph type="secondary">
              赠送的 {subscription.remaining_days || 3} 天{" "}
              {subscription.member_name || "Max 全能版"} 已到账。支持：
              {subscription.features.length
                ? subscription.features.join("、")
                : "AI 筛选、自动打招呼和自动回复"}
              。
            </Typography.Paragraph>
            <Typography.Text type="secondary">
              到期时间：{formatDate(subscription.expires_at) || "--"}
              。到期后可以续费，也可以继续使用免费版。
            </Typography.Text>
          </AdminDialog>
          <AdminDialog
            open={teamInvitations.length > 0}
            title="有人想拉你进团队"
            description="这次得你亲自点头，我不敢擅自替你答应。"
            confirmText="同意加入"
            showCancel={false}
            hideClose
            loading={teamInvitationLoading}
            loadingText="正在搬家"
            onClose={() => undefined}
            onConfirm={() => void acceptTeamInvitation()}
            extraActions={
              <Button
                disabled={teamInvitationLoading}
                onClick={() => void rejectTeamInvitation()}
              >
                拒绝邀请
              </Button>
            }
          >
            <Card size="small" style={{ marginBottom: 12 }}>
              <Typography.Paragraph strong>
                {teamInvitations[0]?.tenant_name ||
                  `${teamInvitations[0]?.tenant_owner || "对方"} 的团队`}
              </Typography.Paragraph>
              <Typography.Text type="secondary">
                邀请人：{teamInvitations[0]?.invited_by_email || "团队管理员"} ·
                加入后身份：
                {teamInvitations[0]?.role === "admin"
                  ? "团队管理员"
                  : "普通成员"}
              </Typography.Text>
            </Card>
            <Alert
              type="warning"
              showIcon
              title="同意后，你现在的岗位、简历和平台账号会一起搬进这个团队，简历也会进入团队统一管理范围。如果你当前还有岗位在运行，我会先拦一下，请停掉后再加入。"
            />
          </AdminDialog>
          {localAgentInstallNoticeOpen && <AgentConnectionDialog
            onClose={() => setLocalAgentInstallNoticeClosed(true)}
            onRetry={() => refreshAgent(true)}
          />}
          <RequiredRuntimeInstaller
            key={JSON.stringify([agentBase, user?.id || user?.email])}
            refreshAgent={refreshAgent}
            agentBase={agentBase}
            onInstallViewChange={setRuntimeInstallerActive}
            onboardingConfig={onboardingConfig}
            notify={notify}
            deferred={onboardingActivity.awaitingChoice || passwordSetupRequired || teamInvitations.length > 0 || criticalUpdateOpen}
          />
          <AdminSystemDialogs
            appConfig={appConfig}
            onboardingConfig={onboardingConfig}
            agentBase={agentBase}
            refreshAgent={refreshAgentAfterUpdate}
            user={user}
            wechatStatus={wechatOfficialStatus}
            wechatOpenSignal={wechatOpenSignal}
            onWechatStatus={setWechatOfficialStatus}
            refreshSession={refreshSession}
            notify={notify}
            tutorialActive={onboardingActivity.engaged}
            tutorialAwaitingChoice={onboardingActivity.awaitingChoice}
            onCriticalUpdateChange={setCriticalUpdateOpen}
            promotionBlocked={
              passwordSetupRequired ||
              trialWelcomeOpen ||
              teamInvitations.length > 0 ||
              localAgentInstallNoticeOpen
            }
          />
          {user ? <InteractiveOnboarding
            key={String(user.id || user.email)}
            identity={String(user.id || user.email)}
            agentBase={agentBase}
            agentDetected={agentDetected}
            refreshAgent={refreshAgent}
            installerActive={runtimeInstallerActive}
            blocked={passwordSetupRequired || teamInvitations.length > 0 || confirmState.open || themeOpen || criticalUpdateOpen}
            onActivityChange={handleOnboardingActivity}
          /> : null}
          <AdminDialog
            open={confirmState.open}
            title={confirmState.title}
            confirmText="确认"
            onClose={() => closeConfirm(false)}
            onConfirm={() => closeConfirm(true)}
          >
            <Typography.Paragraph type="secondary">
              {confirmState.message}
            </Typography.Paragraph>
          </AdminDialog>
          <AdminDialog
            open={themeOpen}
            title="切换主题"
            description="选你喜欢的颜色，点一下就换好。这个浏览器会记住你的选择。"
            confirmText="完成"
            showCancel={false}
            onClose={() => setThemeOpen(false)}
            onConfirm={() => setThemeOpen(false)}
          >
            <ChoiceCards
              label="主题颜色"
              value={themePreset}
              columns={3}
              onChange={(value) => {
                if (!setThemePreset(normalizeThemePreset(value))) {
                  notify("颜色换好了，但浏览器暂时没记住；下次打开可以再选一次。", "warning");
                }
              }}
              options={[
                {
                  value: "green",
                  label: "松绿色（默认）",
                  description: "默认主题，安静清晰，久看也不累。",
                },
                {
                  value: "ink",
                  label: "深墨黑",
                  description: "克制稳重，用黑色标记重点内容。",
                },
                {
                  value: "gold",
                  label: "黑金色",
                  description: "低调黑金，只在重点位置使用金色。",
                },
              ]}
            />
          </AdminDialog>
          <PasswordSetupDialog
            open={passwordSetupRequired}
            email={user?.email}
            onSubmit={async (password) => {
              await cloudRequest("/api/auth/password/setup", {
                method: "POST",
                body: { password },
              });
              setPasswordSetupRequired(false);
              notify("密码设置好了，这次记住它就行。", "success");
            }}
          />
        </Layout>
      </AdminOverlayProvider>
    </AdminContext.Provider>
  );
}
