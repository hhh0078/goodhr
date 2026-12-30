/** 本文件提供可收起的自动回复助手。模型只能提议编辑，所有保存、启动及邮箱验证均需 HR 手动操作。 */
"use client";
import { Button, Input, Tooltip } from "antd";
import { ArrowUpOutlined, CloseOutlined, DeleteOutlined, RobotOutlined, UndoOutlined } from "@ant-design/icons";
import { useEffect, useRef, useState } from "react";
import { cloudRequest, getToken } from "@/lib/admin-api";
import type { CompanyProfile } from "@/lib/auto-reply";
import { companyFields, jobChanges, type DraftCompany, type ReplyJob } from "@/lib/reply-workspace";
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
  pending: boolean;
  setPending: (busy: boolean) => void;
  apply: (view: DraftView, open: string) => void;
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

/** ReplyAssistant 记录本页对话。请求返回时草稿已变化则忽略；撤销只针对最后一次未被手动覆盖的改动。 */
export default function ReplyAssistant({ view, visible, close, locked, pending, setPending, apply }: Props) {
  const [turns, setTurns] = useState<Turn[]>([]);
  const [input, setInput] = useState("");
  const [undo, setUndo] = useState<{ before: DraftView; after: DraftView }>();
  const box = useRef<HTMLDivElement>(null);
  const request = useRef<AbortController | null>(null);
  const latest = useRef(view);
  latest.current = view;
  const validUndo = undo && undo.after.jobs === view.jobs && undo.after.companies === view.companies;
  const current = view.jobs.find((j) => j.id === view.focus);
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
      if (controller.signal.aborted || token !== getToken()) return;
      if (latest.current.jobs !== view.jobs || latest.current.companies !== view.companies)
        throw new Error("页面资料有更新，这次改动没应用。请重新说一次。");
      const changes = data.changes || [];
      if (changes.length) {
        const next = mergeReplyDraft(view, data);
        setUndo({ before: view, after: next });
        const first = changes[0] || "";
        const open = !data.touched?.length
          ? "company"
          : /话术|恢复默认/.test(first)
            ? "phrases"
            : /条件|岗位说明|会话|间隔|所属公司/.test(first)
              ? "settings"
              : "faq";
        apply(next, data.open || open);
      } else if (data.open) apply(view, data.open);
      setTurns([...before, { question: message, answer: data.message || "这次没有改动。", changes }]);
    } catch (error) {
      if (token === getToken()) {
        setTurns([
          ...before,
          {
            question: message,
            failed: true,
            answer: controller.signal.aborted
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
        <span className={desk.avatar}>
          <RobotOutlined />
        </span>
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
          disabled={locked}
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
      <div className={desk.compose}>
        <div className={desk.scope} title={current?.name || company?.name}>
          {current?.name || (company?.name || "未选公司") + " · 已勾选 " + count + " 个岗位"}
        </div>
        <Input.TextArea
          aria-label="告诉 AI 怎么改"
          variant="borderless"
          placeholder="说说你想改什么…"
          disabled={locked}
          maxLength={3000}
          autoSize={{ minRows: 2, maxRows: 5 }}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onPressEnter={(e) => {
            if (!e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void ask();
            }
          }}
        />
        <div className={desk.send}>
          <small>将岗位和公司资料发给当前 AI</small>
          {pending ? (
            <Button onClick={() => request.current?.abort()}>停止</Button>
          ) : (
            <Button
              type="primary"
              shape="circle"
              aria-label="发送给 AI"
              disabled={!input.trim() || locked}
              icon={<ArrowUpOutlined />}
              onClick={() => void ask()}
            />
          )}
        </div>
      </div>
    </aside>
  );
}
