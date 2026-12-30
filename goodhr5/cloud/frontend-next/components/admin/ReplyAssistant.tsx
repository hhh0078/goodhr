/** 本文件提供可收起的自动回复助手。模型只能提议编辑，所有保存、启动及邮箱验证均需 HR 手动操作。 */
"use client";
import { Button, Tooltip } from "antd";
import { ReplyLogo } from "./ReplyLogo";
import { ReplyComposer } from "./ReplyComposer";
import { CloseOutlined, DeleteOutlined, UndoOutlined } from "@ant-design/icons";
import { useEffect, useRef, useState } from "react";
import { cloudRequest, getToken } from "@/lib/admin-api";
import type { CompanyProfile } from "@/lib/auto-reply";
import { companyFields, jobChanges, type DraftCompany, type ReplyJob } from "@/lib/reply-workspace";
import { mergeDraftEdits } from "@/lib/reply-draft-merge";
import desk from "./reply-desk.module.css";

export type DraftView = {
  jobs: ReplyJob[];
  companies: CompanyProfile[];
  focus: string;
  platform: string;
  company: string;
};
type Turn = { question: string; answer?: string; changes?: string[]; failed?: boolean };
type Result = {
  jobs: ReplyJob[];
  companies: DraftCompany[];
  message: string;
  changes?: string[];
  touched?: string[];
  open?: string;
};
type Props = {
  view: DraftView;
  visible: boolean;
  close: () => void;
  locked: boolean;
  context: string;
  saved: ReplyJob[];
  apply: (view: DraftView, open?: string) => void;
};

/** mergeReplyDraft 将服务端验证过的值映射回已有岗位，保留本地未提交给模型的招聘要求和团队资料。 */
function mergeReplyDraft(view: DraftView, data: Result) {
  const incoming = new Map(data.jobs.map((row) => [row.id, row]));
  if (incoming.size !== view.jobs.length) throw new Error("岗位列表有变化，请先重新加载。");
  const jobs = view.jobs.map((row) => {
    const next = incoming.get(row.id);
    if (!next?.settings || row.version !== next.version || !next.faq_answers)
      throw new Error("岗位资料没有读完整，草稿没动。");
    return {
      ...row,
      enabled: next.enabled,
      faq_answers: next.faq_answers,
      settings: next.settings,
      company_profile_id: next.company_profile_id,
      position_description: next.settings.position_description,
    };
  });
  const companies = data.companies
    .filter((c) => !c.deleted)
    .map((c) => ({ ...view.companies.find((r) => r.id === c.id), ...companyFields(c) }));
  const target = jobs.find((j) => j.id === data.touched?.[0]);
  const changed = companies.find((c) => {
    const old = view.companies.find((o) => o.id === c.id);
    return !old || JSON.stringify(companyFields(old)) !== JSON.stringify(companyFields(c));
  });
  const company =
    target?.company_profile_id ||
    changed?.id ||
    companies.find((c) => c.id === view.company)?.id ||
    companies[0]?.id ||
    "";
  const focus = target
    ? data.touched?.length === 1
      ? target.id
      : ""
    : company === view.company
      ? view.focus
      : "";
  const platform = target?.platform_id || view.platform;
  return { jobs, companies, focus, company, platform };
}

/** ReplyAssistant 等待期间仅锁定助手自身。合并以最新手填草稿为准，撤销也保留等待期间的手动编辑。 */
export default function ReplyAssistant({ view, visible, close, locked, context, saved, apply }: Props) {
  const [pending, setPending] = useState(false);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [input, setInput] = useState("");
  const [undo, setUndo] = useState<{ before: DraftView; after: DraftView }>();
  const box = useRef<HTMLDivElement>(null);
  const request = useRef<AbortController | null>(null);
  const latest = useRef({ view, visible, context, saved, locked });
  latest.current = { view, visible, context, saved, locked };
  const validUndo = undo && undo.after.jobs === view.jobs && undo.after.companies === view.companies;
  const company = view.companies.find((c) => c.id === view.company);
  const count = view.jobs.filter(
    (j) => j.enabled && j.company_profile_id === view.company && j.platform_id === view.platform,
  ).length;
  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
    },
    [],
  );
  useEffect(() => {
    if (visible && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [visible, turns]);
  // 保存、重新加载或启动会切换草稿版本，旧请求不得写进下一版。
  useEffect(() => {
    if (locked) request.current?.abort("workspace-changed");
  }, [locked]);
  /** ask 仅在用户提交后传送配置资料，回复中不包含可以直接执行的链接或代码。 */
  async function ask() {
    const message = input.trim();
    if (!message || locked || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    const token = getToken();
    const history = turns
      .filter((t) => !t.failed)
      .slice(-4)
      .flatMap((t) => [
        "HR：" + t.question,
        "助手：" + [t.answer, ...(t.changes || [])].join(" ").slice(0, 2400),
      ]);
    const before = turns.slice(-29);
    setTurns([...before, { question: message }]);
    setInput("");
    setPending(true);
    try {
      const data: Result = await cloudRequest("/api/auto-reply/workspace/assistant", {
        method: "POST",
        signal: controller.signal,
        body: {
          ...view,
          message,
          history,
          jobs: jobChanges(view.jobs),
          companies: view.companies.map(companyFields),
        },
      });
      if (token !== getToken() || request.current !== controller) return;
      const active = latest.current;
      if (controller.signal.aborted || active.locked || active.saved !== saved)
        throw new Error("设置已更新，本次 AI 修改未应用。需要的话可重新发送。");
      const current = active.view;
      const edited = current.jobs !== view.jobs || current.companies !== view.companies;
      const stay = edited || !active.visible || active.context !== context || current.focus !== view.focus ||
        current.company !== view.company || current.platform !== view.platform;
      const changes = data.changes || [];
      let answer = data.message || "这次没有改动。";
      let conflict = false;
      if (changes.length) {
        const next = mergeReplyDraft(view, data);
        const merged = edited ? mergeDraftEdits(view, current, next) : { ...next, changed: true, conflict: false };
        conflict = merged.conflict;
        if (conflict) answer = merged.changed
          ? "有些内容你刚改过，已保留你的填写。其他修改已放进草稿。"
          : "这项你刚改过，已保留你的填写。";
        const first = changes[0] || "";
        const open = !data.touched?.length
          ? "company"
          : /话术|恢复默认/.test(first)
            ? "phrases"
            : /AI 备注|条件|岗位说明|会话|间隔|所属公司/.test(first)
              ? "settings"
              : "faq";
        if (merged.changed) {
          const after = { ...next, jobs: merged.jobs, companies: merged.companies };
          setUndo({ before: current, after });
          apply(after, stay ? undefined : data.open || open);
        }
      } else if (data.open && !stay) apply(current, data.open);
      setTurns([...before, { question: message, answer, changes: conflict ? [] : changes }]);
    } catch (error) {
      if (token === getToken() && request.current === controller) {
        setTurns([
          ...before,
          {
            question: message,
            failed: true,
            answer: controller.signal.reason === "workspace-changed"
              ? "你已保存或重新载入设置，本次 AI 修改未应用。需要的话可重新发送。"
              : controller.signal.aborted
              ? "已停止，草稿没动。"
              : error instanceof Error
                ? error.message
                : "草稿没动，请再试一次。",
          },
        ]);
        setInput(message);
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
        setPending(false);
      }
    }
  }
  return (
    <aside aria-label="AI 设置助手" hidden={!visible} className={desk.chat}>
      <div className={desk.chatHead}>
        <ReplyLogo />
        <strong>AI 设置助手</strong>
        <Tooltip title="清空本页对话">
          <Button
            type="text"
            aria-label="清空对话"
            disabled={pending || !turns.length}
            onClick={() => {
              setTurns([]);
              setUndo(undefined);
            }}
            icon={<DeleteOutlined />}
          />
        </Tooltip>
        <Button type="text" aria-label="收起 AI 助手" onClick={close} icon={<CloseOutlined />} />
      </div>
      <div ref={box} className={desk.messages} aria-live="polite">
        <div className={desk.reply}>
          想改哪个岗位？直接告诉我就行。
          <br />
          我先填进草稿，你看过、保存后再生效。
        </div>
        {!turns.length && (
          <div className={desk.examples}>
            <small>试试这样说</small>
            {[
              count ? "把勾选的岗位都改成周末双休" : "给当前岗位加一个问题，包午餐吗？",
              "把首次问候改成「你好，方便聊聊吗？」",
              "给当前岗位加条 AI 备注，开头叫「亲」",
              company ? "公司地址改为" : "新增公司，名称是",
            ].map((q) => (
              <button type="button" key={q} onClick={() => setInput(q)}>
                {q}
              </button>
            ))}
          </div>
        )}
        {turns.map((t, i) => (
          <div key={i} className={desk.turn}>
            <div className={desk.mine}>{t.question}</div>
            <div className={desk.reply}>
              {t.answer || "正在核对岗位和设置…"}
              {t.changes?.slice(0, 3).map((line, k) => (
                <div key={k} className={desk.change}>
                  {line}
                </div>
              ))}
              {!!t.changes && t.changes.length > 3 && (
                <details>
                  <summary>其余 {t.changes.length - 3} 项修改</summary>
                  {t.changes.slice(3).map((line, k) => (
                    <div className={desk.change} key={k}>
                      {line}
                    </div>
                  ))}
                </details>
              )}
            </div>
          </div>
        ))}
      </div>
      {validUndo && (
        <Button
          type="link"
          disabled={locked || pending}
          icon={<UndoOutlined />}
          onClick={() => {
            apply(undo.before, "faq");
            setUndo(undefined);
            setTurns((t) => [...t, { question: "撤销上次 AI 修改", answer: "已恢复修改前的草稿。" }]);
          }}
        >
          撤销上次 AI 修改
        </Button>
      )}
      <ReplyComposer label="告诉 AI 怎么改" sendLabel="发送给 AI" placeholder="说说你想改什么…"
        value={input} maxLength={3000} locked={locked || pending} pending={pending} change={setInput}
        stop={() => request.current?.abort()} submit={() => void ask()} />
    </aside>
  );
}
