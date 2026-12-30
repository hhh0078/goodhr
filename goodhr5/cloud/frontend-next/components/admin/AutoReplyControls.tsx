/** 文件作用说明：经设备通道控制服务器自动回复，展示云端运行状态与岗位配置入口。 */
"use client";
import { Alert, Badge, Button, Flex, Input, Switch, Tag, Tooltip, Typography } from "antd";
import { CommentOutlined, PlayCircleOutlined, SettingOutlined } from "@ant-design/icons";
import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useAdmin } from "./AdminApp";
import AutoReplyPositionDialog from "./AutoReplyPositionDialog";
import AutoReplyInbox from "./AutoReplyInbox";
import AutoReplyLogs from "./AutoReplyLogs";
import AdminDialog from "./AdminDialog";
import PositionFloatingStatus, { openPositionFloatingWindow, type PositionAnalysisStatus, type PositionFloatingStatusValue } from "./PositionFloatingStatus";
import { ensureLocalAgentReady, getToken, localRequest } from "@/lib/admin-api";
import ReplyWorkspace from "./ReplyWorkspace";
import ReplyMailbox from "./ReplyMailbox";
import {replyStatusText,verifyReplyPlan,platformLabels,answeredQuestions,type ReplyPlan} from "@/lib/reply-workspace";
import { canUseAutoReply } from "@/lib/subscription";
import { AUTO_REPLY_ROLLOUT_CLOSED, AUTO_REPLY_ROLLOUT_MESSAGE, isAutoReplyPlatformSupported } from "@/lib/auto-reply-rollout";

import { isInsufficientStartBalance } from "@/lib/position-start-guard";
import { clearAutoReplyLogs, loadPositionAutoReplyConfig, loadPositionAutoReplyStatus, savePositionAutoReplyConfig, type PositionAutoReplyStatus } from "@/lib/auto-reply";
import styles from "./reply-workspace.module.css";

type ReplyTask = {
  status: PositionFloatingStatusValue;
  current_step?: string;
  error_message?: string;
  scanned_count?: number;
  greeted_count?: number;
  skipped_count?: number;
  blocked_report_count?: number;
  blocked_resume_count?: number;
  analysis?: Record<string, unknown>;
};

/** taskStatus 只接受服务器明确定义的任务状态，缺失时安全回到停止状态。 */
function taskStatus(value: unknown): PositionFloatingStatusValue {
  return value === "running" || value === "completed" || value === "failed" ? value : "stopped";
}

/** replyAnalysis 将服务器的阶段摘要转换为共享小窗内容，不在网页缓存聊天正文。 */
function replyAnalysis(task: ReplyTask | null): PositionAnalysisStatus | null {
  const value = task?.analysis;
  if (!value) return null;
  return {
    kind: "auto_reply", phase: value.phase === "loading" || value.phase === "error" ? value.phase : "result",
    terminal: Boolean(value.terminal), candidate_name: String(value.candidate_name || ""),
    reason: String(value.reason || task?.current_step || ""), updated_at: String(value.updated_at || ""),
  };
}

/** AutoReplyGlobalControl 串行读取服务器全局任务，刷新页面后仍能停止已在运行的自动回复。 */
export function AutoReplyGlobalControl({standalone=false,onConfigured}:{standalone?:boolean;onConfigured?:()=>void}) {
  const {replySummary:{summary,summaryError,summaryLoading,refreshInbox}}=useAdmin();
  const [plan,setPlan]=useState<ReplyPlan|null>(null);
  const [revision,setRevision]=useState(0);
  const [dirty,setDirty]=useState(false);
  const { agentBase, subscription, notify, confirm, user, ensureStartBalance, showInsufficientBalance } = useAdmin();
  const router = useRouter();
  const [task, setTask] = useState<ReplyTask | null>(null);
  const [busy, setBusy] = useState(false);
  const [logClearing, setLogClearing] = useState(false);
  const [logsRevision, setLogsRevision] = useState(0);
  const [statusError, setStatusError] = useState("");
  const [accountOpen, setAccountOpen] = useState(false);
  const [replyAccount, setReplyAccount] = useState("");
  const [inboxOpen, setInboxOpen] = useState(false);
  const [questionsOpen, setQuestionsOpen] = useState(false);
  const autoOpenQuestions = useRef(false);
  const owner = user?.email || "";
  const operation = useRef(false);
  const currentAgent = useRef(agentBase);
  currentAgent.current = agentBase;
  const [pipWindow, setPipWindow] = useState<Window | null>(null);
  const running = task?.status === "running";
  const blockedCount = (task?.blocked_report_count || 0) + (task?.blocked_resume_count || 0);
  const failureReason = replyStatusText(task?.error_message?.trim() || (task?.current_step !== "finished" ? task?.current_step?.trim() : "")) || "这次没跑顺，请检查本地程序和招聘页面。";
  const currentStep = task?.status === "failed" ? failureReason : replyStatusText(task?.current_step);

  useEffect(() => {
    if (inboxOpen && autoOpenQuestions.current && summary && !summaryError && !summaryLoading) {
      autoOpenQuestions.current = false;
      if (summary.pending_count > 0) setQuestionsOpen(true);
    }
  }, [inboxOpen, summary, summaryError, summaryLoading]);

  useEffect(()=>{setInboxOpen(false);setQuestionsOpen(false);setDirty(false);setPlan(null);setAccountOpen(false);setReplyAccount("");autoOpenQuestions.current=false},[owner]);
  useEffect(() => {
    setTask(null); setStatusError(""); setAccountOpen(false); setReplyAccount("");
    if (!agentBase) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    /** poll 仅在上次读取完成后安排下一次，操作期间不以旧状态覆盖启停结果。 */
    async function poll() {
      try {
        if (!operation.current) {
          const response = await localRequest(agentBase, "/api/v1/local/auto-reply/status");
          if (!disposed && !operation.current) { setTask({ ...response, status: taskStatus(response?.status) }); setStatusError(""); }
        }
      } catch (cause) { if (!disposed) setStatusError(cause instanceof Error ? cause.message : "自动回复状态暂时没读到，请稍后重试。"); }
      finally { if (!disposed) timer = setTimeout(() => void poll(), 3000); }
    }
    void poll();
    return () => { disposed = true; clearTimeout(timer); };
  }, [agentBase]);

  /** changeRunning 经设备请求服务器启动或安全停止，失败时保留当前状态并给出重试提示。 */
  async function changeRunning(account?: string,review?:ReplyPlan) {
    if (running && (account||review) || !running && !account && !review) return;
    // 灰度提示先于套餐、本机连接和账号确认；既有运行仍可安全停止。
    if (AUTO_REPLY_ROLLOUT_CLOSED && !running) { notify(AUTO_REPLY_ROLLOUT_MESSAGE, "info"); return; }
    if (!agentBase || operation.current) return;
    if (!running && !canUseAutoReply(subscription)) {
      if (await confirm("自动回复需要 Max", "Max 或全功能体验会员可以自动回复。现在去看看套餐吗？")) router.push("/admin/subscription");
      return;
    }
    const base = agentBase;
    const token = getToken();
    const stopping = running;
    operation.current = true; setBusy(true);
    let floating: Promise<Window | null> = Promise.resolve(null);
    try {
      if (!stopping) {
        if (!await ensureStartBalance()) { setAccountOpen(false); return; }
        if (review) { setPlan(review);setAccountOpen(true); return; }
        if(!plan||!account?.trim())return;
        floating = openPositionFloatingWindow();
        await ensureLocalAgentReady(base);
        if (base !== currentAgent.current) throw new Error("本地连接已变化，请重新开始");
        if (!token || token !== getToken()) throw new Error("账号已变化，请重新打开自动回复。");
        await verifyReplyPlan(base,plan);
        if(token!==getToken()||base!==currentAgent.current)throw new Error("连接或账号已变化，请重新开始。");
        await clearAutoReplyLogs(true);
        if (token !== getToken() || base !== currentAgent.current) throw new Error("连接或账号已变化，请重新开始。");
        setLogsRevision(value => value + 1);
      }
      const result = await localRequest(base, `/api/v1/local/auto-reply/${stopping ? "stop" : "start"}`, {
        method: "POST", ...(stopping ? {} : { body: { token, platform_account_id: account!.trim() } }), timeoutMS: stopping ? 220000 : 60000,
      });
      if (base !== currentAgent.current) return;
      setTask({ ...result, status: stopping ? taskStatus(result?.status) : "running" });
      setAccountOpen(false);
      const window = await floating;
      if (window) setPipWindow(window);
      notify(stopping ? "收到，处理完当前会话就停。" : "自动回复已开始，我会盯着当前平台已开启岗位的消息。", "success");
    } catch (cause) {
      const window = await floating;
      if (window) window.close();
      if (base === currentAgent.current) {
        if (isInsufficientStartBalance(cause)) { setAccountOpen(false); showInsufficientBalance(); }
        else notify(cause instanceof Error ? cause.message : "这次没跑顺，可以再试一次。", "error");
      }
    } finally { operation.current = false; setBusy(false); }
  }
  /** clearLogsManually 在确认后只清理本人展示日志，串行处理并重建分页，防止旧轮询回填已清空内容。 */
  async function clearLogsManually() {
    if (operation.current) return;
    const token = getToken();
    operation.current = true; setBusy(true);
    try {
      if (!await confirm("清空运行日志", "确认清空当前账号的自动回复运行日志吗？聊天记录会保留。")) return;
      if (!token || token !== getToken()) return;
      setLogClearing(true);
      await clearAutoReplyLogs();
      if (token !== getToken()) return;
      setLogsRevision(value => value + 1);
      notify("运行日志已清空，后续记录会继续显示。", "success");
    } catch (cause) {
      if (token === getToken()) notify(cause instanceof Error ? cause.message : "日志没清空成功，请重试。", "error");
    } finally { operation.current = false; setBusy(false); setLogClearing(false); }
  }
  /** retryReports 由HR确认后重试报告和简历待办，复用当前账号；不重新发送已处理的聊天。 */
  async function retryReports() {
    if (AUTO_REPLY_ROLLOUT_CLOSED) { notify(AUTO_REPLY_ROLLOUT_MESSAGE, "info"); return; }
    if (!agentBase || operation.current) return;
    if (!await confirm("重试待办", "重新整理简历或生成报告会使用 AI 余额，不会重发已回复的消息。简历待办会在自动回复运行时继续处理。确认后，我再试一次。")) return;
    const base = agentBase;
    operation.current = true; setBusy(true);
    try {
      const result = await localRequest(base, "/api/v1/local/auto-reply/retry-reports", { method: "POST", body: { token: getToken() }, timeoutMS: 15000 });
      if (base !== currentAgent.current) return;
      const count = Math.max(0, Number(result?.retried_count) || 0);
      const resumeCount = Math.max(0, Number(result?.resume_count) || 0);
      const reportCount = Math.max(0, Number(result?.report_count ?? count) || 0);
      setTask((current) => current ? { ...current, blocked_report_count: Math.max(0, (current.blocked_report_count || 0) - reportCount), blocked_resume_count: Math.max(0, (current.blocked_resume_count || 0) - resumeCount) } : current);
      notify(count ? `已重新安排 ${count} 项待办，简历处理需保持自动回复运行。` : "暂未安排新的重试，待办可能仍在处理中，请稍后再试。", "success");
    } catch (cause) {
      if (base === currentAgent.current) notify(cause instanceof Error ? cause.message : "这次没安排成功，可以稍后再试。", "error");
    } finally { operation.current = false; setBusy(false); }
  }
  const workspace=<ReplyWorkspace key={owner} onConfigured={onConfigured} standalone={standalone} busy={busy} running={running} ready={task!==null&&!statusError}
    error={statusError||(task?.status==="failed"?failureReason:"")} onDirty={setDirty} revision={revision}
    retry={blockedCount>0?<Button disabled={busy} onClick={()=>void retryReports()}>重试待办（{blockedCount}）</Button>:null}
    onInbox={()=>{setQuestionsOpen(true);refreshInbox()}} onStop={()=>void changeRunning()} onReview={value=>void changeRunning(undefined,value)}
    logs={<AutoReplyLogs key={owner+logsRevision} active={standalone||inboxOpen} onClear={()=>void clearLogsManually()} clearing={logClearing} disabled={busy}/>}/>;
  return <>
    {standalone?workspace:<>
    <Flex vertical gap={8} style={{ minWidth: 0, maxWidth: "min(320px, 55vw)" }}>
    <Flex align="center" gap={8} wrap>
    <Tooltip title={summaryError || "打开自动回复，查看运行状态和待确认补充"}>
      <span style={{ paddingInlineEnd: 8 }}><Badge showZero size="small" offset={[0, 7]} color={!summaryError && summary?.pending_count === 0 ? "var(--goodhr-text-secondary)" : undefined}
        count={summaryError ? "?" : summary ? summary.pending_count : "…"} overflowCount={99} title={summaryError || (summary ? `${summary.pending_count} 项待确认补充` : "正在核对待确认数量")}>
        <Button type="primary" data-testid="auto-reply-global" aria-label="自动回复工作台" icon={running ? <CommentOutlined aria-hidden="true" /> : <PlayCircleOutlined aria-hidden="true" />}
          loading={busy} onClick={() => { autoOpenQuestions.current = true; setInboxOpen(true); refreshInbox(); if (AUTO_REPLY_ROLLOUT_CLOSED && !running) notify(AUTO_REPLY_ROLLOUT_MESSAGE, "info"); }}>
          {running ? "自动回复运行中" : "自动回复"}
        </Button>
      </Badge></span>
    </Tooltip>
    </Flex>
    {task?.status === "failed" && <Alert type="error" showIcon role="alert" data-testid="auto-reply-failure"
      title="自动回复已停止" description={<>{failureReason}<br />{AUTO_REPLY_ROLLOUT_CLOSED ? "打开自动回复工作台，仍可查看待确认问题和配置。" : "处理后点击“开始自动回复”重试。"}</>}
      style={{ overflowWrap: "anywhere" }} />}
    </Flex>
    <AdminDialog open={inboxOpen} title="自动回复" cancelText="关闭" maxWidth="lg" loading={busy}
      onClose={async()=>{if(!dirty||await confirm("关闭自动回复？","还有未保存的修改。关闭后将放弃本次修改。")){setInboxOpen(false);setDirty(false)}}}>
      {inboxOpen&&workspace}
    </AdminDialog></>}
    <AdminDialog open={(standalone || inboxOpen) && questionsOpen} title="待补充消息" cancelText="关闭" maxWidth="md" onClose={() => setQuestionsOpen(false)}>
      <AutoReplyInbox key={owner} summary={summary} loading={summaryLoading} error={summaryError} active={(standalone || inboxOpen) && questionsOpen} onRetry={refreshInbox} onApplied={()=>{refreshInbox();setRevision(n=>n+1)}} />
    </AdminDialog>
    <AdminDialog open={accountOpen} title="确认当前招聘账号" confirmText="清空日志并开始" loading={busy}
      confirmDisabled={!replyAccount.trim()||!plan||running||!agentBase||!!statusError} onClose={() => setAccountOpen(false)} onConfirm={() => void changeRunning(replyAccount)}>
      {plan&&<div className={styles.review}>
       <strong>{platformLabels[plan.platform]} · 本次将回复 {plan.jobs.length} 个岗位</strong>
       {plan.jobs.map(j=><div className={styles.reviewJob} key={j.id}><b>{j.name} · {plan.companies[j.company_profile_id]}</b>
         {answeredQuestions(j.faq_answers).length?<details><summary>已填 {answeredQuestions(j.faq_answers).length} 项 · 核对答案</summary>
          {answeredQuestions(j.faq_answers).map(([key,title])=><div key={key}>{title} {j.faq_answers[key]}</div>)}</details>:<span>未填常见问答</span>}</div>)}
       <Typography.Text type="secondary">先在招聘浏览器中登录这个平台。开始后会处理已有未读和新消息，也可能向候选人发送回复。</Typography.Text>
      </div>}
      <Alert type="warning" showIcon title="开始时将会清空日志。" style={{marginBottom:12}} />
      <label htmlFor="auto-reply-account">当前招聘账号</label>
      <Input id="auto-reply-account" value={replyAccount} maxLength={200} autoComplete="off" placeholder="招聘页面当前登录的账号名或手机号"
        onChange={(event) => setReplyAccount(event.target.value)} style={{ marginBlock: 8 }} />
      <Typography.Text type="secondary">聊天记录按这个账号分开保存。换账号前先停止，再修改这里。</Typography.Text>
      {accountOpen&&<ReplyMailbox optional/>}
    </AdminDialog>
    <PositionFloatingStatus autoReply pipWindow={pipWindow} status={task?.status || "stopped"} currentStep={currentStep || "正在等待候选人消息"}
      analysis={replyAnalysis(task)} scannedCount={Number(task?.scanned_count) || 0} greetedCount={Number(task?.greeted_count) || 0}
      skippedCount={Number(task?.skipped_count) || 0} onClosed={() => setPipWindow(null)} />
  </>;
}

/** PositionAutoReplyControl 展示本人岗位的开关和配置，失败时保留配置入口供修正。 */
export function PositionAutoReplyControl({ position, revision }: { revision?: number; position: { id: string; name: string; requirement?: string; platform_id?: string } }) {
  const { subscription, notify, confirm } = useAdmin();
  const router = useRouter();
  const [status, setStatus] = useState<PositionAutoReplyStatus | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const operation = useRef(false);
  const platformSupported = isAutoReplyPlatformSupported(position.platform_id);
  const allowAutoReply = canUseAutoReply(subscription);
  useEffect(() => {
    let disposed = false;
    setStatus(null); setError("");
    void loadPositionAutoReplyStatus(position.id).then((value) => { if (!disposed) setStatus(value); })
      .catch((cause) => { if (!disposed) setError(cause instanceof Error ? cause.message : "自动回复状态没读出来"); });
    return () => { disposed = true; };
  }, [position.id, revision]);
  /** requireMembership 说明开启门槛并由用户选择是否查看套餐。 */
  async function requireMembership() {
    if (await confirm("自动回复需要 Max", "Max 或全功能体验会员可以自动回复。现在去看看套餐吗？")) router.push("/admin/subscription");
  }
  /** toggle 先读完整配置再切换，缺少公司资料时打开配置表单。 */
  async function toggle(enabled: boolean) {
    if (operation.current) return;
    if (!platformSupported && enabled) { notify(AUTO_REPLY_ROLLOUT_MESSAGE, "info"); return; }
    if (enabled && !allowAutoReply) { await requireMembership(); return; }
    operation.current = true; setBusy(true);
    try {
      const config = await loadPositionAutoReplyConfig(position.id);
      if (enabled && !config.company_profile_id) { setOpen(true); return; }
      await savePositionAutoReplyConfig({ ...config, enabled });
      setStatus(await loadPositionAutoReplyStatus(position.id)); setError("");
      notify(enabled ? "已选中这个岗位，去「自动回复」里确认启动。" : "这个岗位的自动回复已关闭。", "success");
    } catch (cause) { notify(cause instanceof Error ? cause.message : "开关没改成功，请再试一次。", "error"); }
    finally { operation.current = false; setBusy(false); }
  }
  return <>
    <Flex align="center" gap={8} wrap style={{ marginTop: 8 }} data-testid="position-auto-reply">
      <Tooltip title={error || (!platformSupported ? AUTO_REPLY_ROLLOUT_MESSAGE : "也可以在「自动回复」里批量选岗位和填答案")}>
        <Switch aria-label={`${position.name}自动回复开关`} checked={Boolean(status?.configured_enabled)} loading={busy}
          disabled={!status || (!platformSupported && !status.configured_enabled)} onChange={(enabled) => void toggle(enabled)} />
      </Tooltip>
      <Typography.Text type="secondary"><CommentOutlined aria-hidden="true" /> {platformSupported ? status?.configured_enabled ? "已加入自动回复" : "自动回复" : "自动回复暂未开放"}</Typography.Text>
      <Button type="text" icon={<SettingOutlined aria-hidden="true" />} onClick={() => setOpen(true)} aria-label={`${position.name}自动回复设置`}>高级设置</Button>
    </Flex>
    <AutoReplyPositionDialog open={open} position={position} allowAutoReply={allowAutoReply} notify={notify} confirm={confirm}
      onRequireMax={() => void requireMembership()} onClose={() => setOpen(false)} onSaved={(enabled) => {
        setStatus({ configured_enabled: enabled, enabled: enabled && allowAutoReply && platformSupported, allow_auto_reply: allowAutoReply, version: 0 }); setError("");
      }} />
  </>;
}
