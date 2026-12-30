/** 本文件集中选择自动回复岗位和公司、维护批量草稿、复用答案，最终启停由原控制器负责。 */
"use client";
import { Alert, Button, Empty, Input, Select, Skeleton, Tooltip } from "antd";
import {
  ExperimentOutlined,
  SearchOutlined,
  CheckCircleFilled,
  PlusOutlined,
  SettingOutlined,
  MailOutlined,
  MessageOutlined,
  PlayCircleOutlined,
  StopOutlined,
  CommentOutlined,
} from "@ant-design/icons";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useRouter } from "next/navigation";
import { cloudRequest, getToken } from "@/lib/admin-api";
import {
  emptyCompanyProfile,
  saveCompanyProfile,
  loadCompanyProfiles,
  type CompanyProfile,
} from "@/lib/auto-reply";
import {
  answeredQuestions,
  jobChanges,
  loadReplyDesk,
  companyChanges,
  type ReplyLibrary,
  platformLabels,
  type ReplyJob,
  type ReplyPlan,
} from "@/lib/reply-workspace";
import { canUseAutoReply } from "@/lib/subscription";
import { useAdmin } from "./AdminApp";
import AutoReplyTestNotice from "./AutoReplyTestNotice";
import AutoReplyPositionDialog from "./AutoReplyPositionDialog";
import AdminDialog from "./AdminDialog";
import PositionReplyCompanies from "./PositionReplyCompanies";
import ReplyJDDialog from "./ReplyJDDialog";
import ReplyPreviewDialog from "./ReplyPreviewDialog";
import { ReplyLogo } from "./ReplyLogo";
import ReplyMailbox from "./ReplyMailbox";
import ReplySupplements from "./ReplySupplements";
import { ReplyQuestionsEditor } from "./ReplyQuestionsEditor";
import { ReplyCompanyFields, ReplyJobFields } from "./ReplyDraftFields";
import ReplyAssistant, { type DraftView } from "./ReplyAssistant";
import desk from "./reply-desk.module.css";
import styles from "./reply-workspace.module.css";

type Props = {
  standalone: boolean;
  running: boolean;
  busy: boolean;
  ready: boolean;
  error: string;
  retry: ReactNode;
  onReview: (plan: ReplyPlan) => void;
  onStop: () => void;
  onInbox: () => void;
  logs: ReactNode;
  revision: number;
};

/** ReplyWorkspace 先核对同平台全量参与范围，再在当前公司内批量编辑，可独立保存或进入启动确认。 */
export default function ReplyWorkspace({
  standalone,
  running,
  busy,
  ready,
  error,
  retry,
  onReview,
  onStop,
  onInbox,
  logs,
  revision,
}: Props) {
  const {
    agentBase,
    subscription,
    notify,
    confirm,
    replySummary: { summary, summaryError },
  } = useAdmin();
  const router = useRouter();
  const [jobs, setJobs] = useState<ReplyJob[]>([]);
  const [saved, setSaved] = useState<ReplyJob[]>([]);
  const [companies, setCompanies] = useState<CompanyProfile[]>([]);
  const [savedCompanies, setSavedCompanies] = useState<CompanyProfile[]>([]);
  const [library, setLibrary] = useState<ReplyLibrary>();
  const [admin, setAdmin] = useState(false);
  const [importID, setImportID] = useState<string>();
  const prompted = useRef(new Set<string>());
  const [trial, setTrial] = useState<string>();
  const [panel, setPanel] = useState("faq");
  const [chat, setChat] = useState(true);
  const [search, setSearch] = useState("");
  const scroll = useRef<HTMLDivElement>(null);
  const [firstName, setFirstName] = useState("");
  const [company, setCompany] = useState("");
  const [platform, setPlatform] = useState("");
  const [legacyJobs, setLegacyJobs] = useState<ReplyJob[]>([]);
  const [advanced, setAdvanced] = useState<ReplyJob | null>(null);
  const [phraseJob, setPhraseJob] = useState<ReplyJob | null>(null);
  const [manage, setManage] = useState(false);
  const [mail, setMail] = useState(false);
  const [tab, setTab] = useState("edit");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [focusID, setFocusID] = useState("");
  const operation = useRef(false);
  const alive = useRef(true);
  const generation = useRef(0);
  const changedCompanies = companyChanges(companies, savedCompanies);
  const dirty =
    changedCompanies.length > 0 ||
    (jobs !== saved && JSON.stringify(jobChanges(jobs)) !== JSON.stringify(jobChanges(saved)));
  const locked = busy || running || saving || loading || !!loadError;
  const currentDraft = useRef({ jobs, companies });
  currentDraft.current = { jobs, companies };
  const platforms = Array.from(new Set(jobs.map((j) => j.platform_id)));
  const current = jobs.filter((j) => j.platform_id === platform);
  const available = current.filter((j) => !j.company_profile_id || j.company_profile_id === company);
  const chosen = current.filter((j) => j.enabled);
  const selected = available.filter((j) => j.enabled && j.company_profile_id === company);
  const outside = chosen.length - selected.length;
  const companyNames = Object.fromEntries(companies.map((c) => [c.id, c.name]));
  const preferences = useRef({ platform: "", company: "", focus: "", companyName: "" });
  preferences.current = { platform, company, focus: focusID, companyName: companyNames[company]?.trim() || "" };
  const previousRevision = useRef(revision);
  const [outdated, setOutdated] = useState(false);

  /** reload 以同一登录身份读取岗位与公司，过期请求不能覆盖新一轮草稿。 */
  const reload = useCallback(async (created?: {id:string; platform:string}) => {
    const seq = ++generation.current,
      token = getToken();
    setLoading(true);
    setLoadError("");
    try {
      const [{ rows, library, admin, legacy }, profiles] = await Promise.all([loadReplyDesk(), loadCompanyProfiles()]);
      if (seq !== generation.current || !alive.current || !token || token !== getToken()) return;
      const params = new URLSearchParams(window.location.search);
      const focused = rows.find(
        (j) => j.id === (created?.id || (preferences.current.platform ? preferences.current.focus : params.get("position"))),
      );
      const prior = created ? {company:"",companyName:"",platform:created.platform} : preferences.current;
      const initial =
        rows.find((j) => j.platform_id === prior.platform) || focused || rows.find((j) => j.enabled) || rows[0];
      const companyID =
        profiles.find(
          (c) => c.id === prior.company || (prior.company.startsWith("new_") && c.name === prior.companyName),
        )?.id ||
        focused?.company_profile_id ||
        rows.find((j) => j.platform_id === initial?.platform_id && j.enabled)?.company_profile_id ||
        initial?.company_profile_id ||
        profiles[0]?.id ||
        "";
      setPlatform(initial?.platform_id || "");
      setCompany(companyID);
      setCompanies(profiles);
      setSavedCompanies(profiles);
      setLibrary(library);
      setLegacyJobs(legacy);
      setAdmin(admin);
      setFocusID(focused?.id || "");
      setJobs(rows);
      setSaved(rows);
      setConflict(false);
      setOutdated(false);
      return { rows, profiles };
    } catch (cause) {
      if (seq === generation.current)
        setLoadError(cause instanceof Error ? cause.message : "岗位资料没读到，请再试一次。");
    } finally {
      if (seq === generation.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    alive.current = true;
    setChat(!window.matchMedia("(max-width: 1100px)").matches);
    if (standalone && new URLSearchParams(location.search).get("tab") === "shared") setTab("shared");
    void reload();
    return () => {
      alive.current = false;
      generation.current++;
    };
  }, [reload, standalone]);
  useEffect(() => {
    if (previousRevision.current === revision) return;
    previousRevision.current = revision;
    if (dirty) setOutdated(true);
    else void reload();
  }, [revision, dirty, reload]);
  useEffect(() => {
    if (!dirty) return;
    /** leave 离开有草稿的页面时提示防止误刷新。 */
    function leave(event: BeforeUnloadEvent) {
      event.preventDefault();
      event.returnValue = true;
    }
    window.addEventListener("beforeunload", leave);
    return () => window.removeEventListener("beforeunload", leave);
  }, [dirty]);
  /** changePlatform 保留跨平台草稿，切换后默认显示当前公司的勾选范围。 */
  function changePlatform(next: string) {
    setPlatform(next);
    setFocusID("");
    setSearch("");
    setCompany(
      jobs.find((j) => j.platform_id === next && j.enabled)?.company_profile_id ||
        jobs.find((j) => j.platform_id === next && j.company_profile_id)?.company_profile_id ||
        company,
    );
  }
  /** createFirst 首次使用只需填一个公司名称，复用原来的公司档案和权限检查。 */
  async function createFirst() {
    if (operation.current || !firstName.trim() || companies.length || locked) return;
    operation.current = true;
    setSaving(true);
    const token = getToken();
    try {
      const profile = await saveCompanyProfile({ ...emptyCompanyProfile(), name: firstName.trim() });
      if (!alive.current || token !== getToken()) return;
      setCompanies([profile]);
      setSavedCompanies([profile]);
      setCompany(profile.id);
      setFirstName("");
      notify("公司已保存，选好岗位就能填答案了。", "success");
    } catch (cause) {
      notify(cause instanceof Error ? cause.message : "公司没保存成功，可以再试一次。", "error");
    } finally {
      operation.current = false;
      setSaving(false);
    }
  }
  /** select 只改动本次勾选的岗位，撤销勾选时保留原有答案。 */
  function select(ids: string[], value: boolean) {
    if (locked) return;
    if (!company) {
      setPanel("company");
      return;
    }
    setJobs(
      jobs.map((j) => {
        if (!ids.includes(j.id)) return j;
        const wasBound = saved.find((k) => k.id === j.id)?.company_profile_id;
        const keep = value || wasBound || Object.keys(j.faq_answers).length;
        return { ...j, enabled: value, company_profile_id: keep ? j.company_profile_id || company : "" };
      }),
    );
  }
  /** save 保存操作不触发招聘动作；启动前一律以重读到的实际范围生成确认清单。 */
  async function save(review: boolean) {
    if (operation.current || locked || (!platform && !changedCompanies.length)) return;
    const deleted = changedCompanies.filter((c) => c.deleted).map((c) => c.name);
    const moved = jobs
      .filter((j) => {
        const c = saved.find((k) => j.id === k.id)?.company_profile_id;
        return c && c !== j.company_profile_id;
      })
      .map((j) => j.name);
    if (
      (deleted.length || moved.length) &&
      !(await confirm(
        "核对公司资料",
        [
          deleted.length ? "将删除公司档案「" + deleted.join("、") + "」。" : "",
          moved.length
            ? "将更换「" +
              moved.join("、") +
              "」的公司，原问答会清空。请核对新问答和保留的 AI 备注、岗位 JD、话术与条件。"
            : "",
        ].join(""),
      ))
    )
      return;
    if (currentDraft.current.jobs !== jobs || currentDraft.current.companies !== companies) {
      notify("确认期间草稿有更新，请核对后再保存。", "warning");
      return;
    }
    const others = platforms.filter(
      (p) =>
        p !== platform &&
        jobs.some(
          (j) => j.platform_id === p && JSON.stringify(j) !== JSON.stringify(saved.find((o) => o.id === j.id)),
        ),
    );
    if (review && (!chosen.length || chosen.some((j) => !companyNames[j.company_profile_id]))) {
      notify("请先选好公司和岗位。", "warning");
      return;
    }
    operation.current = true;
    setSaving(true);
    const token = getToken();
    try {
      if (dirty)
        await cloudRequest("/api/auto-reply/workspace", {
          method: "PUT",
          body: {
            platform_id: platform,
            jobs: jobChanges(
              jobs.filter((j) => j.platform_id === platform || others.includes(j.platform_id)),
              saved,
            ),
            ...(others.length ? { other_platforms: others } : {}),
            ...(changedCompanies.length ? { companies: changedCompanies } : {}),
          },
        });
      if (!alive.current || token !== getToken()) return;
      const data = await reload();
      if (!data || !alive.current || token !== getToken()) return;
      if (!review) {
        notify("设置已保存，还没有开始回复。", "success");
        return;
      }
      const actual = data.rows.filter((j) => j.platform_id === platform && j.enabled);
      if (
        actual.length !== chosen.length ||
        actual.some(
          (j) =>
            !chosen.some(
              (k) =>
                k.id === j.id &&
                (k.company_profile_id === j.company_profile_id ||
                  (k.company_profile_id.startsWith("new_") &&
                    companyNames[k.company_profile_id]?.trim() ===
                      data.profiles.find((c) => c.id === j.company_profile_id)?.name)),
            ),
        )
      ) {
        notify("岗位范围有更新，请核对后再继续。", "warning");
        return;
      }
      onReview({
        platform,
        jobs: actual,
        companies: Object.fromEntries(data.profiles.map((c) => [c.id, c.name])),
      });
    } catch (cause) {
      if (cause && typeof cause === "object" && "status" in cause && cause.status === 409) setConflict(true);
      notify(cause instanceof Error ? cause.message : "没保存成功，草稿还在。", "error");
    } finally {
      operation.current = false;
      setSaving(false);
    }
  }
  /** reset 仅在 HR 确认后丢弃本地修改并重新载入。 */
  async function reset() {
    if (!dirty || (await confirm("重新载入设置？", "重新载入会放弃当前未保存的全部修改。"))) await reload();
  }
  const focused = available.find((j) => j.id === focusID);
  const editor = focused || selected[0] || available[0];
  const individual = panel === "phrases" || panel === "settings";
  const target = focused || (!selected.length ? editor : undefined);
  const editJobs = target && !target.enabled ? [target] : selected;
  const view = { jobs, companies, company, platform, focus: (individual ? editor : target)?.id || "" };
  const filtered = available.filter((j) => j.name.toLowerCase().includes(search.trim().toLowerCase()));
  const importButton = library && (
    <Button type="primary" disabled={locked} icon={<PlusOutlined aria-hidden />}
      onClick={() => setImportID(focused?.id || "")}>
      粘贴 JD 一键配置
    </Button>
  );
  /** switchPanel 将助手和手动入口指向相同的编辑区域。 */
  function switchPanel(next: string) {
    if (next === "inbox") {
      onInbox();
      return;
    }
    if (next === "mail") {
      setMail(true);
      return;
    }
    if (next === "logs" || next === "shared") {
      setTab(next);
      return;
    }
    setTab("edit");
    if (next === "trial") {
      setTrial("rest");
      return;
    }
    setPanel(next);
    requestAnimationFrame(() => {
      if (scroll.current) scroll.current.scrollTop = 0;
    });
  }
  /** applyDraft 已切换工作区域或继续手填时只更新草稿，不跳转、不打断当前输入。 */
  function applyDraft(next: DraftView, open?: string) {
    setJobs(next.jobs);
    setCompanies(next.companies);
    if (!open) {
      setCompany(id => next.companies.some(c => c.id === id) ? id : next.companies[0]?.id || "");
      return;
    }
    setCompany(next.company);
    setPlatform(next.platform);
    setFocusID(next.focus);
    setSearch("");
    switchPanel(open);
    if (window.matchMedia("(max-width: 1100px)").matches) setChat(false);
  }
  /** bind 切换公司时清除上一家公司的常见问答，其他岗位不受影响。 */
  function bind(id: string) {
    if (!editor || editor.company_profile_id === id) return;
    setJobs(
      jobs.map((j) =>
        j.id === editor.id
          ? { ...j, company_profile_id: id, faq_answers: j.company_profile_id ? {} : j.faq_answers }
          : j,
      ),
    );
    setCompany(id);
    setFocusID(editor.id);
  }
  /** updateAnswers 首次填写未勾选岗位时只绑定公司，不自动开启。 */
  function updateAnswers(rows: ReplyJob[]) {
    setJobs(
      rows.map((j) =>
        !j.company_profile_id && Object.keys(j.faq_answers).length ? { ...j, company_profile_id: company } : j,
      ),
    );
  }
  const stateText = running ? "正在回复" : !agentBase ? "本机未连接" : !ready ? "正在核对状态" : "未启动";
  const count = summaryError ? "?" : (summary?.pending_count ?? "…");
  const pending = typeof count === "number" && count > 0;
  const inboxHint = summaryError
    ? "数量暂时没读到，点击查看待补充消息"
    : typeof count === "number"
      ? count + " 项待确认补充"
      : "正在读取待补充消息数量";
  return (
    <section className={styles.workspace} aria-label="自动回复工作台">
      <header className={styles.header} data-running={running}>
        <nav className={styles.tabs} aria-label="自动回复内容">
          {[
            ["edit", "回复", "设置"],
            ["shared", "", "已补充"],
            ["logs", "运行", "日志"],
          ].map(([value, prefix, label]) => (
            <button
              type="button"
              aria-label={prefix + label}
              aria-current={value === tab ? "page" : undefined}
              key={value}
              onClick={() => setTab(value)}
            >
              <span>{prefix}</span>{label}
            </button>
          ))}
        </nav>
        <Tooltip title={stateText}>
          <span className={styles.state} data-live={running} aria-label={stateText} role="status">
            <span>{stateText}</span>
          </span>
        </Tooltip>
        <div className={styles.tools}>
          {tab === "edit" && legacyJobs.length > 0 && (
            <Select
              aria-label="历史岗位设置"
              placeholder="历史岗位设置"
              value={null}
              disabled={locked || dirty}
              popupMatchSelectWidth={false}
              options={legacyJobs.map(j => ({ value: j.id, label: j.name }))}
              onChange={(id) => setAdvanced(legacyJobs.find(j => j.id === id) || null)}
            />
          )}
          {tab === "edit" && (
            <Button type="text" aria-label="测试回答" title="测试回答" icon={<ExperimentOutlined />}
              disabled={loading || !!loadError || !editor || !company}
              onClick={() => setTrial("rest")}>
              <span className={styles.toolLabel}>测试回答</span>
            </Button>
          )}
          {library ? (
            tab === "edit" &&
            !chat && (
              <Button
                aria-label="AI 设置助手"
                title="AI 设置助手"
                icon={<ReplyLogo size={20} />}
                onClick={() => setChat(true)}
              >
                <span className={styles.toolLabel}>AI 设置助手</span>
              </Button>
            )
          ) : (
            <Tooltip
              title={
                dirty
                  ? "先保存问答，再编辑话术"
                  : !available.length
                    ? "当前公司没有可选岗位"
                    : "按岗位查看和编辑沟通话术"
              }
            >
              <Button
                type="primary"
                ghost
                aria-label="沟通话术"
                icon={<MessageOutlined aria-hidden />}
                disabled={dirty || locked || !available.length}
                onClick={() =>
                  setPhraseJob(available.find((j) => j.id === focusID) || selected[0] || available[0])
                }
              >
                <span className={styles.toolLabel}>沟通话术</span>
              </Button>
            </Tooltip>
          )}

          <Button type="text" aria-label="邮件提醒" title="邮件提醒" onClick={() => setMail(true)} icon={<MailOutlined />}>
            <span className={styles.toolLabel}>邮件提醒</span>
          </Button>
          <Button
            className={styles.inbox}
            danger
            type={pending ? "primary" : "default"}
            aria-label="待补充消息"
            aria-description={inboxHint}
            title={inboxHint}
            icon={<CommentOutlined aria-hidden />}
            onClick={onInbox}
          >
            <span className={styles.inboxLabel}>待补充<span>消息</span></span>
            <span className={styles.inboxCount} aria-hidden>
              {typeof count === "number" && count > 99 ? "99+" : count}
            </span>
          </Button>
          {retry}
          {running && (
            <Button danger aria-label="停止自动回复" title="停止自动回复" icon={<StopOutlined aria-hidden />} loading={busy} onClick={onStop}>
              <span className={styles.toolLabel}>停止自动回复</span>
            </Button>
          )}
        </div>
      </header>
      {error && <Alert type="error" showIcon title={error} />}
      {loadError && (
        <Alert
          type="warning"
          showIcon
          title={loadError}
          action={<Button onClick={() => void reset()}>重试</Button>}
        />
      )}
      {tab === "logs" && <div className={styles.section}>{logs}</div>}
      {tab === "shared" && (
        <ReplySupplements jobs={saved} locked={locked || dirty} refresh={() => void reload()} />
      )}
      <div hidden={tab !== "edit"} className={desk.split} data-chat={!!library && chat}>
        {loading && !jobs.length ? (
          <Skeleton active />
        ) : !jobs.length && !loadError && panel !== "company" ? (
          <div className={styles.section}>
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={library ? "粘贴一份岗位 JD，我来整理常见问答和公司资料。" : "还没有可回复的岗位。先建一个开放招聘的岗位，我就能帮你回消息了。"}
            >
              {importButton}
              <Button
                type={library ? "link" : "primary"}
                icon={<PlusOutlined aria-hidden />}
                onClick={() => router.push("/admin/positions")}
              >
                去新建岗位
              </Button>
            </Empty>
            <p>支持 BOSS直聘、猎聘企业端、猎聘猎头端和智联招聘。</p>
            {library && <Button onClick={() => switchPanel("company")}>先填写公司资料</Button>}
            <AutoReplyTestNotice compact />
          </div>
        ) : (
          <div className={desk.main}>
            <div className={desk.edit}>
              <nav className={desk.rail} aria-label="自动回复岗位">
                <div className={desk.row}>
                  <strong>回复岗位</strong>
                  {available.length > 1 && (
                    <Button
                      type="link"
                      size="small"
                      disabled={locked || !company}
                      onClick={() => {
                        setFocusID("");
                        select(
                          available.map((j) => j.id),
                          selected.length !== available.length,
                        );
                      }}
                    >
                      {selected.length === available.length ? "取消全选" : "全选本公司"}
                    </Button>
                  )}
                </div>
                {importButton}
                {platforms.length > 0 && (
                  <Select
                    aria-label="招聘平台"
                    value={platform}
                    disabled={saving || loading}
                    onChange={changePlatform}
                    options={platforms.map((p) => ({ value: p, label: platformLabels[p] }))}
                  />
                )}
                {!!companies.length && (
                  <Select
                    aria-label="所属公司"
                    showSearch={{ optionFilterProp: "label" }}
                    placeholder="选择公司"
                    disabled={saving || loading}
                    value={company || undefined}
                    onChange={(id) => {
                      setCompany(id);
                      setFocusID("");
                      setSearch("");
                    }}
                    options={companies.map((c) => ({ value: c.id, label: c.name || "新公司" }))}
                  />
                )}
                {available.length > 5 && (
                  <Input
                    aria-label="搜索岗位"
                    allowClear
                    prefix={<SearchOutlined />}
                    placeholder="搜索岗位"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                  />
                )}
                <small>勾选参与回复，点名称编辑</small>
                <div className={desk.list}>
                  {selected.length > 1 && (
                    <button
                      type="button"
                      className={desk.batch}
                      aria-pressed={!focused && panel === "faq"}
                      onClick={() => {
                        setFocusID("");
                        switchPanel("faq");
                      }}
                    >
                      批量填写 · {selected.length} 个岗位
                    </button>
                  )}
                  {filtered.map((j) => {
                    const n = answeredQuestions(j.faq_answers).length;
                    const status = n
                      ? "已填 " + n + " 项常见问答"
                      : j.position_description
                        ? "已填岗位 JD"
                        : "还没填常见问答";
                    return (
                      <div
                        key={j.id}
                        data-active={
                          panel !== "company" &&
                          (individual
                            ? editor?.id === j.id
                            : target?.id === j.id ||
                              (!focused && selected.length === 1 && selected[0].id === j.id))
                        }
                        className={desk.job}
                      >
                        <button
                          className={desk.tick}
                          type="button"
                          disabled={locked || !companies.length}
                          onClick={() => select([j.id], !j.enabled)}
                          aria-pressed={j.enabled}
                          aria-label={j.name + " " + status}
                        >
                          {j.enabled ? <CheckCircleFilled /> : <span className={styles.circle} />}
                        </button>
                        <button
                          type="button"
                          className={desk.name}
                          aria-label={"编辑岗位 " + j.name}
                          title={j.name}
                          onClick={() => {
                            setFocusID(j.id);
                            switchPanel(panel === "company" ? "faq" : panel);
                            // 每个未配置的岗位仅首次主动打开时提示，跳过后继续原来的手填流程。
                            if (library && !locked && !j.version && !n && !j.position_description && !prompted.current.has(j.id)) {
                              prompted.current.add(j.id);
                              setImportID(j.id);
                            }
                          }}
                        >
                          <b>{j.name}</b>
                          <small>{status}</small>
                        </button>
                        {!library && (
                          <Button
                            type="text"
                            icon={<SettingOutlined />}
                            aria-label={j.name + "高级设置"}
                            disabled={locked || dirty}
                            onClick={() => setAdvanced(j)}
                          />
                        )}
                      </div>
                    );
                  })}
                  {!filtered.length && <small>{search ? "没找到这个岗位" : "这家公司暂无可选岗位"}</small>}
                </div>
              </nav>
              <div className={desk.center}>
                <div className={desk.panels}>
                  {library &&
                    [
                      ["faq", "常见问答"],
                      ["phrases", "沟通话术"],
                      ["settings", "岗位设置"],
                      ["company", "公司资料"],
                    ].map(([key, title]) => (
                      <button
                        key={key}
                        type="button"
                        aria-pressed={panel === key}
                        onClick={() => {
                          if ((key === "settings" || key === "phrases") && editor) setFocusID(editor.id);
                          switchPanel(key);
                        }}
                      >
                        {title}
                      </button>
                    ))}
                  {!library && companies.length > 0 && (
                    <Button disabled={locked || dirty} onClick={() => setManage(true)}>
                      公司资料
                    </Button>
                  )}
                </div>
                <div className={desk.content} ref={scroll}>
                  {(conflict || outdated) && (
                    <Alert
                      type="warning"
                      title="资料刚有更新，草稿还在。请核对后再保存。"
                      action={
                        <Button disabled={saving || loading} onClick={() => void reset()}>
                          载入最新设置
                        </Button>
                      }
                    />
                  )}
                  {panel === "company" && library ? (
                    <div inert={locked}>
                      <ReplyCompanyFields
                        rows={companies}
                        id={company}
                        inUse={jobs.some((j) => j.company_profile_id === company)}
                        canDelete={admin}
                        change={(rows, id) => {
                          setCompanies(rows);
                          setCompany(id);
                          if (company !== id) {
                            setFocusID("");
                            setSearch("");
                          }
                        }}
                      />
                    </div>
                  ) : !companies.length ? (
                    <div className={styles.first}>
                      <strong>先告诉我公司名称</strong>
                      <p>填一次就能给多个岗位用。公司地址和介绍可以稍后补充。</p>
                      <div className={styles.tools}>
                        <Input
                          aria-label="公司名称"
                          placeholder="候选人看到的公司名称"
                          maxLength={100}
                          value={firstName}
                          disabled={locked}
                          onChange={(e) => setFirstName(e.target.value)}
                          onPressEnter={(e) => {
                            if (!e.nativeEvent.isComposing) void createFirst();
                          }}
                        />
                        <Button
                          type="primary"
                          disabled={locked || !firstName.trim()}
                          loading={saving}
                          onClick={() => void createFirst()}
                        >
                          保存公司
                        </Button>
                      </div>
                    </div>
                  ) : individual && library && editor?.settings ? (
                    <div inert={locked} key={editor.id}>
                      <div className={desk.context}>正在编辑 · {editor.name}</div>
                      <ReplyJobFields
                        job={editor}
                        library={library}
                        companies={companies}
                        phrases={panel === "phrases"}
                        bind={bind}
                        change={(next) => setJobs(jobs.map((j) => (j.id === next.id ? next : j)))}
                      />
                    </div>
                  ) : !available.length ? (
                    <Empty description="换家公司，或先添加招聘岗位。" />
                  ) : (
                    <>
                      {target && !target.enabled && (
                        <div className={desk.context}>正在编辑「{target.name}」，勾选后才参与回复。</div>
                      )}
                      <ReplyQuestionsEditor
                        key={platform + company}
                        jobs={jobs}
                        selected={editJobs}
                        preview={setTrial}
                        change={updateAnswers}
                        locked={locked || !editJobs.length}
                        focusID={target?.id || ""}
                        setScope={setFocusID}
                      />
                    </>
                  )}
                </div>
              </div>
            </div>
            <footer className={desk.foot}>
              <div className={desk.footSummary}>
                {!running && (
                  <b>
                    已选 {chosen.length} 个岗位{outside > 0 ? "（含其他公司 " + outside + " 个）" : ""}
                  </b>
                )}
                <AutoReplyTestNotice compact />
              </div>
              {!running && (
                <div className={styles.tools}>
                  {dirty && (
                    <Button type="text" disabled={locked} onClick={() => void reset()}>
                      撤销修改
                    </Button>
                  )}
                  <Button
                    type={dirty ? "primary" : "default"}
                    aria-label="保存设置"
                    disabled={!dirty || locked}
                    loading={saving}
                    onClick={() => void save(false)}
                  >
                    保存设置
                  </Button>
                  <Button
                    type={dirty ? "default" : "primary"}
                    aria-label="开始自动回复"
                    icon={<PlayCircleOutlined />}
                    disabled={!chosen.length || locked || !ready || !agentBase}
                    loading={busy || saving}
                    onClick={() => void save(true)}
                  >
                    下一步，确认启动
                  </Button>
                </div>
              )}
            </footer>
          </div>
        )}
        {library && (
          <ReplyAssistant
            visible={chat}
            view={view}
            context={JSON.stringify([tab, panel, focusID, search, !!trial, mail])}
            saved={saved}
            locked={locked}
            close={() => setChat(false)}
            apply={applyDraft}
          />
        )}
      </div>
      {importID !== undefined && library && (
        <ReplyJDDialog
          view={view} initial={jobs.find(j => j.id === importID)} dirty={dirty} locked={locked}
          saving={setSaving} close={() => setImportID(undefined)}
          apply={next => {
            setImportID(undefined);
            applyDraft(next, "faq");
            notify("已填入这个岗位的草稿，核对后记得保存。","success");
          }}
          created={(id, platform) => {
            setImportID(undefined);
            setSearch("");
            switchPanel("faq");
            void reload({id, platform});
            notify("岗位已保存，可以继续补充。","success");
          }}
        />
      )}
      {trial !== undefined && editor && company && (
        <ReplyPreviewDialog
          key={platform + ":" + company}
          jobs={available}
          initialID={editor.id}
          company={company}
          profile={library ? companies.find((c) => c.id === company) : undefined}
          sample={trial}
          close={() => setTrial(undefined)}
        />
      )}
      <AdminDialog
        open={manage}
        title="公司资料"
        cancelText="完成"
        maxWidth="md"
        onClose={() => setManage(false)}
      >
        {manage && (
          <PositionReplyCompanies
            profiles={companies}
            selected={company}
            notify={notify}
            confirm={confirm}
            onSelect={(id) => {
              setCompany(id);
              if (id) setManage(false);
            }}
            onProfiles={(list) => {
              const added = list.find((c) => !companies.some((old) => old.id === c.id));
              setCompanies(list);
              setSavedCompanies(list);
              if (added) {
                setCompany(added.id);
                setManage(false);
              }
            }}
          />
        )}
      </AdminDialog>
      <AutoReplyPositionDialog
        open={!!advanced || !!phraseJob}
        position={phraseJob || advanced}
        phrasePicker={
          phraseJob
            ? {
                options: available.map((j) => ({
                  value: j.id,
                  label: j.name + " · " + platformLabels[j.platform_id],
                })),
                select: (id) => setPhraseJob(available.find((j) => j.id === id) || null),
              }
            : undefined
        }
        notify={notify}
        confirm={confirm}
        allowAutoReply={canUseAutoReply(subscription)}
        onClose={() => {
          setAdvanced(null);
          setPhraseJob(null);
          void reload();
        }}
        onRequireMax={() => router.push("/admin/subscription")}
      />
      <AdminDialog open={mail} title="邮件提醒" cancelText="完成" onClose={() => setMail(false)}>
        {mail && <ReplyMailbox />}
      </AdminDialog>
    </section>
  );
}
