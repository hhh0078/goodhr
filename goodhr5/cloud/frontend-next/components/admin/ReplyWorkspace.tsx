/** 本文件集中选择自动回复岗位和公司、维护批量草稿、复用答案，最终启停由原控制器负责。 */
"use client";
import { Alert, Badge, Button, Empty, Input, Select, Skeleton, Tooltip } from "antd";
import {
  BankOutlined,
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
  loadReplyJobs,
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
import ReplyMailbox from "./ReplyMailbox";
import ReplySupplements from "./ReplySupplements";
import { ReplyQuestionsEditor } from "./ReplyQuestionsEditor";
import styles from "./reply-workspace.module.css";

type Props = {
  standalone: boolean;
  running: boolean;
  busy: boolean;
  ready: boolean;
  error: string;
  retry: ReactNode;
  onConfigured?: () => void;
  onReview: (plan: ReplyPlan) => void;
  onStop: () => void;
  onInbox: () => void;
  logs: ReactNode;
  revision: number;
  onDirty: (value: boolean) => void;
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
  onConfigured,
  onStop,
  onInbox,
  logs,
  revision,
  onDirty,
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
  const [firstName, setFirstName] = useState("");
  const [company, setCompany] = useState("");
  const [platform, setPlatform] = useState("");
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
  const dirty = jobs !== saved && JSON.stringify(jobChanges(jobs)) !== JSON.stringify(jobChanges(saved));
  const locked = busy || running || saving || loading || !!loadError;
  const platforms = Array.from(new Set(jobs.map((j) => j.platform_id)));
  const current = jobs.filter((j) => j.platform_id === platform);
  const available = current.filter((j) => !j.company_profile_id || j.company_profile_id === company);
  const chosen = current.filter((j) => j.enabled);
  const selected = available.filter((j) => j.enabled && j.company_profile_id === company);
  const outside = chosen.length - selected.length;
  const companyNames = Object.fromEntries(companies.map((c) => [c.id, c.name]));
  const preferences = useRef({ platform: "", company: "" });
  preferences.current = { platform, company };
  const previousRevision = useRef(revision);
  const [outdated, setOutdated] = useState(false);

  /** reload 以同一登录身份读取岗位与公司，过期请求不能覆盖新一轮草稿。 */
  const reload = useCallback(async () => {
    const seq = ++generation.current,
      token = getToken();
    setLoading(true);
    setLoadError("");
    try {
      const [rows, profiles] = await Promise.all([loadReplyJobs(), loadCompanyProfiles()]);
      if (seq !== generation.current || !alive.current || !token || token !== getToken()) return;
      const params = new URLSearchParams(window.location.search);
      const focused = rows.find((j) => j.id === params.get("position"));
      const prior = preferences.current;
      const initial =
        rows.find((j) => j.platform_id === prior.platform) || focused || rows.find((j) => j.enabled) || rows[0];
      const companyID =
        profiles.find((c) => c.id === prior.company)?.id ||
        focused?.company_profile_id ||
        rows.find((j) => j.platform_id === initial?.platform_id && j.enabled)?.company_profile_id ||
        initial?.company_profile_id ||
        profiles[0]?.id ||
        "";
      setPlatform(initial?.platform_id || "");
      setCompany(companyID);
      setCompanies(profiles);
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
    onDirty(dirty || saving);
    if (!dirty) return;
    /** leave 离开有草稿的页面时提示防止误刷新。 */
    function leave(event: BeforeUnloadEvent) {
      event.preventDefault();
      event.returnValue = true;
    }
    window.addEventListener("beforeunload", leave);
    return () => window.removeEventListener("beforeunload", leave);
  }, [dirty, saving, onDirty]);
  /** changePlatform 跨平台前明确处理尚未保存的草稿。 */
  async function changePlatform(next: string) {
    if (dirty && !(await confirm("切换招聘平台？", "当前修改还没有保存，继续切换会放弃这些修改。"))) return;
    setJobs(saved);
    setConflict(false);
    setPlatform(next);
    setCompany(
      saved.find((j) => j.platform_id === next && j.enabled)?.company_profile_id ||
        saved.find((j) => j.platform_id === next && j.company_profile_id)?.company_profile_id ||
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
      setManage(true);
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
    if (operation.current || locked || !platform) return;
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
          body: { platform_id: platform, jobs: jobChanges(current) },
        });
      if (!alive.current || token !== getToken()) return;
      if (dirty) onConfigured?.();
      const data = await reload();
      if (!data || !alive.current || token !== getToken()) return;
      if (!review) {
        notify("设置已保存，还没有开始回复。", "success");
        return;
      }
      const actual = data.rows.filter((j) => j.platform_id === platform && j.enabled);
      if (
        actual.length !== chosen.length ||
        actual.some((j) => !chosen.some((k) => k.id === j.id && k.company_profile_id === j.company_profile_id))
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
    if (!dirty || (await confirm("重新载入设置？", "重新载入会放弃当前未保存的答案。"))) await reload();
  }
  const count = summaryError ? "?" : (summary?.pending_count ?? "…");
  return (
    <section className={styles.workspace} aria-label="自动回复工作台">
      <header className={styles.header}>
        <div className={styles.tools}>
          {standalone && <h2>自动回复</h2>}
          <span className={styles.state} data-live={running}>
            {running ? "正在回复" : !agentBase ? "本机未连接" : !ready ? "正在核对状态" : "未启动"}
          </span>
        </div>
        <div className={styles.tools}>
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
              icon={<MessageOutlined aria-hidden />}
              disabled={dirty || locked || !available.length}
              onClick={() => setPhraseJob(available.find((j) => j.id === focusID) || selected[0] || available[0])}
            >
              沟通话术
            </Button>
          </Tooltip>
          <Button onClick={() => setMail(true)} icon={<MailOutlined />}>
            邮件提醒
          </Button>
          <Badge
            count={count}
            showZero
            color={count === 0 ? "var(--goodhr-text-secondary)" : undefined}
            size="small"
          >
            <Button aria-label="待补充消息" icon={<CommentOutlined aria-hidden />} onClick={onInbox}>
              待补充消息
            </Button>
          </Badge>
          {retry}
          {running && (
            <Button danger type="primary" icon={<StopOutlined aria-hidden />} loading={busy} onClick={onStop}>
              停止自动回复
            </Button>
          )}
        </div>
      </header>
      <nav className={styles.tabs} aria-label="自动回复内容">
        {[
          ["edit", "回复设置"],
          ["shared", "已补充"],
          ["logs", "运行日志"],
        ].map(([value, label]) => (
          <button
            type="button"
            aria-current={value === tab ? "page" : undefined}
            key={value}
            onClick={() => setTab(value)}
          >
            {label}
          </button>
        ))}
      </nav>
      {error && <Alert type="error" showIcon title={error} />}
      {loadError && (
        <Alert
          type="warning"
          showIcon
          title={loadError}
          action={<Button onClick={() => void reset()}>重试</Button>}
        />
      )}
      {tab === "logs" ? (
        <div className={styles.section}>{logs}</div>
      ) : tab === "shared" ? (
        <ReplySupplements jobs={saved} locked={locked || dirty} refresh={() => void reload()} />
      ) : (
        <>
          {loading && !jobs.length ? (
            <Skeleton active />
          ) : !jobs.length && !loadError ? (
            <div className={styles.section}>
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description="还没有可回复的岗位。先建一个开放招聘的岗位，我就能帮你回消息了。"
              >
                <Button
                  type="primary"
                  icon={<PlusOutlined aria-hidden />}
                  onClick={() => router.push("/admin/positions")}
                >
                  去岗位管理
                </Button>
              </Empty>
              <p>支持 BOSS直聘、猎聘企业端、猎聘猎头端和智联招聘。</p>
            </div>
          ) : (
            jobs.length > 0 && (
              <>
                <section className={styles.section}>
                  <div className={styles.between}>
                    <h3>哪些岗位交给我回复？</h3>
                    <div className={styles.tools}>
                      {platforms.length === 1 ? (
                        <span className={styles.platform}>{platformLabels[platform]}</span>
                      ) : (
                        <Select
                          aria-label="招聘平台"
                          className={styles.picker}
                          value={platform}
                          disabled={locked}
                          onChange={(v) => void changePlatform(v)}
                          options={platforms.map((p) => ({ value: p, label: platformLabels[p] }))}
                        />
                      )}
                      {companies.length > 0 && (
                        <Select
                          className={styles.picker}
                          aria-label="所属公司"
                          placeholder="选择公司"
                          value={company || undefined}
                          disabled={saving || loading}
                          onChange={setCompany}
                          options={companies.map((c) => ({ value: c.id, label: c.name }))}
                        />
                      )}
                      {companies.length > 0 && (
                        <Button
                          icon={<BankOutlined aria-hidden />}
                          disabled={locked || dirty}
                          onClick={() => setManage(true)}
                        >
                          公司资料
                        </Button>
                      )}
                    </div>
                  </div>
                  {companies.length === 0 ? (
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
                  ) : (
                    <div className={styles.between}>
                      <p>
                        {!available.length
                          ? "这家公司在该平台没有可选岗位。换家公司看看。"
                          : "选中后统一填答案，有例外可以单独改。保存不会发消息。"}
                      </p>
                      {available.length > 1 && (
                        <Button
                          type="link"
                          size="small"
                          disabled={locked || !company}
                          onClick={() =>
                            select(
                              available.map((j) => j.id),
                              selected.length !== available.length,
                            )
                          }
                        >
                          {selected.length === available.length ? "取消全选" : "全选本公司"}
                        </Button>
                      )}
                    </div>
                  )}
                  <div className={styles.tiles}>
                    {available.map((j) => (
                      <div className={styles.tile} key={j.id} data-chosen={j.enabled}>
                        <button
                          type="button"
                          disabled={locked || !companies.length}
                          aria-pressed={j.enabled}
                          className={styles.job}
                          onClick={() => select([j.id], !j.enabled)}
                        >
                          {j.enabled ? <CheckCircleFilled /> : <span className={styles.circle} />}
                          <span>
                            <b>{j.name}</b>
                            <small>
                              {answeredQuestions(j.faq_answers).length
                                ? "已填 " + answeredQuestions(j.faq_answers).length + " 项常见问答"
                                : j.position_description
                                  ? "已有岗位说明"
                                  : "还没填常见问答"}
                            </small>
                          </span>
                        </button>
                        <Tooltip title={dirty ? "请先保存设置" : "岗位说明、筛选条件与话术"}>
                          <Button
                            type="text"
                            size="small"
                            icon={<SettingOutlined aria-hidden />}
                            aria-label={j.name + "高级设置"}
                            disabled={locked || dirty}
                            onClick={() => setAdvanced(j)}
                          >
                            高级
                          </Button>
                        </Tooltip>
                      </div>
                    ))}
                  </div>
                  {outside > 0 && (
                    <div className={styles.sharedNote}>
                      同平台还有 {outside} 个已选岗位，一起参与回复。
                      {chosen
                        .filter((j) => j.company_profile_id !== company)
                        .map((j) => (
                          <Button
                            key={j.id}
                            type="link"
                            size="small"
                            onClick={() => setCompany(j.company_profile_id)}
                          >
                            {companyNames[j.company_profile_id]} · {j.name}
                          </Button>
                        ))}
                    </div>
                  )}
                </section>
                <ReplyQuestionsEditor
                  key={platform + company}
                  jobs={jobs}
                  selected={selected}
                  change={setJobs}
                  locked={locked || !selected.length}
                  focusID={focusID}
                />
                {(conflict || outdated) && (
                  <Alert
                    type="warning"
                    title="资料刚有更新，草稿还在。请核对后再保存。"
                    action={<Button onClick={() => void reset()}>载入最新设置</Button>}
                  />
                )}
                {!running && (
                  <footer className={styles.footer}>
                    <div>
                      <b>已选 {chosen.length} 个岗位</b>
                      <p>
                        {!agentBase
                          ? "可以先保存，启动时需要连接本地程序。"
                          : dirty
                            ? "还有修改未保存，下一步会先保存设置。"
                            : "确认前不会给候选人发消息。"}
                      </p>
                    </div>
                    <div className={styles.tools}>
                      {dirty && (
                        <Button type="text" disabled={locked} onClick={() => void reset()}>
                          撤销修改
                        </Button>
                      )}
                      <Button
                        aria-label="保存设置"
                        disabled={!dirty || locked}
                        loading={saving}
                        onClick={() => void save(false)}
                      >
                        保存设置
                      </Button>
                      <Button
                        type="primary"
                        aria-label="开始自动回复"
                        icon={<PlayCircleOutlined />}
                        disabled={!chosen.length || locked || !ready || !agentBase}
                        loading={busy || saving}
                        onClick={() => void save(true)}
                      >
                        下一步，确认启动
                      </Button>
                    </div>
                  </footer>
                )}
              </>
            )
          )}
        </>
      )}
      <AutoReplyTestNotice compact />
      <AdminDialog open={manage} title="公司资料" cancelText="完成" maxWidth="md" onClose={() => setManage(false)}>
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
        onSaved={() => onConfigured?.()}
      />
      <AdminDialog open={mail} title="邮件提醒" cancelText="完成" onClose={() => setMail(false)}>
        {mail && <ReplyMailbox />}
      </AdminDialog>
    </section>
  );
}
