/** 本文件按更新时间分页展示本人所有岗位的待确认问题，直接显示姓名、原话和岗位，HR 回复草稿在切换状态和翻页时留在当前面板内。 */
"use client";

import { Alert, Button, Empty, Flex, Input, Spin, Table, Tag, Typography } from "antd";
import { useCallback, useEffect, useRef, useState } from "react";
import { APIRequestError, cloudRequest, getToken } from "@/lib/admin-api";
import { loadReplyInboxPage, normalizeReplyQuestion, type ReplyInboxView, type ReplyQuestion } from "@/lib/auto-reply-inbox";
import { useAdmin } from "./AdminApp";
import styles from "./auto-reply-inbox.module.css";

type Props = { view: ReplyInboxView; active: boolean; onApplied: () => void };
type AnswerDraft = { text: string; version: number };
const statusText: Record<string, string> = { processing: "整理中", resolved: "已补充", failed: "待重试" };

/** QuestionTitle 逐条展示候选人的原话，来源已清理时保留可答复的问题摘要。 */
function QuestionTitle({ row }: { row: ReplyQuestion }) {
  const { replySummary: { summary } } = useAdmin();
  const position = summary?.positions.find((item) => item.position_id === row.position_id);
  return <div className={styles.questionTitle}>
    {row.source_messages.length ? row.source_messages.map((source, index) => (
      <div className={styles.sourceText} key={source.message_id || index}>
        {source.candidate_name.trim() || "候选人"}：{source.text.trim() || row.question}
      </div>
    )) : <div className={styles.sourceText}>{row.question}</div>}
    {position && <div className={styles.positionName}>{position.position_name}</div>}
  </div>;
}

/** AnswerEditor 共用桌面表格和手机卡片的答复、状态与重试操作。 */
function AnswerEditor({ row, value, busy, conflict, onChange, onReply, onReview }: {
  row: ReplyQuestion; value: string; busy: boolean; conflict: boolean; onChange: (value: string) => void; onReply: (source: HTMLElement) => void; onReview: () => void;
}) {
  const canSave = !busy && !conflict && !!value.trim();
  return <div className={styles.answer} role="group" aria-label={`HR回复：${row.question}`}>
    <div className={styles.answerInput}>
      <Input.TextArea aria-label={`回复${row.question}`} value={value} autoSize={{ minRows: 2, maxRows: 6 }} maxLength={2000}
        disabled={busy} placeholder="填写已核实的答复，回车保存，Shift + 回车换行" onChange={event => onChange(event.target.value)}
        onPressEnter={event => {
          // 输入法选字、组合键由浏览器处理。长按回车时，不能把下一条的草稿一起提交。
          if (event.shiftKey || event.ctrlKey || event.altKey || event.metaKey || event.nativeEvent.isComposing || event.keyCode === 229) return;
          event.preventDefault();
          if (canSave && !event.repeat) onReply(event.currentTarget);
        }} />
      <Button type="primary" aria-label="保存回复" aria-busy={busy} loading={busy} disabled={!canSave} onClick={(event) => onReply(event.currentTarget)}>保存回复</Button>
    </div>
    {!busy && (row.status !== "pending" || row.error) && <div className={styles.answerMeta}>
      {row.status !== "pending" && <Tag color={row.status === "failed" ? "warning" : undefined}>{statusText[row.status] || "待确认"}</Tag>}
      {row.error && <Typography.Text type="danger">{row.error}</Typography.Text>}
    </div>}
    {conflict && <Alert type="warning" showIcon title="这条答复刚有更新，你的草稿还在。"
      description={<><div className={styles.sourceText}>最新已保存答复：{row.answer || "目前还没有已保存答复。"}</div>
        <Button disabled={busy} onClick={onReview} style={{ marginTop: 8 }}>已核对，继续用我的草稿</Button></>} />}
  </div>;
}

/** PositionReplyQuestions 仅轮询正在打开的当前页，保存和换页均不会丢掉其他题目的未提交草稿。 */
export default function PositionReplyQuestions({ view, active, onApplied }: Props) {
  const { notify } = useAdmin();
  const [rows, setRows] = useState<ReplyQuestion[] | null>(null);
  const [drafts, setDrafts] = useState<Record<string, AnswerDraft>>({});
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [loading, setLoading] = useState(false);
  const [busyIDs, setBusyIDs] = useState<Set<string>>(new Set());
  const [loadedScope, setLoadedScope] = useState("");
  const [nextCursor, setNextCursor] = useState("");
  const [pages, setPages] = useState({ scope: "", cursors: [""], index: 0 });
  // 同一岗位的答复会依次更新同一份岗位说明，按提交顺序处理，避免互相造成版本冲突。
  const saves = useRef(new Map<string, { position: string; task: Promise<void> }>());
  const epoch = useRef(0);
  const pendingRead = useRef<AbortController | null>(null);
  const pageIndex = pages.scope === view ? pages.index : 0;
  const cursors = pages.scope === view ? pages.cursors : [""];
  const cursor = cursors[pageIndex] || "";
  const pageScope = `${view}:${cursor}`;
  const visibleRows = loadedScope === pageScope ? rows : null;

  /** load 读取当前页；失败保留已展示记录与草稿，迟到响应不能覆盖其他状态或页码。 */
  const load = useCallback(async (silent = false) => {
    if (!active || pendingRead.current) return;
    const controller = new AbortController();
    pendingRead.current = controller;
    const current = epoch.current;
    const timeout = window.setTimeout(() => controller.abort(), 30000);
    if (!silent) setLoading(true);
    try {
      const data = await loadReplyInboxPage(view, cursor, controller.signal);
      if (current === epoch.current && !controller.signal.aborted) {
        setRows(data.questions.filter(item => item.status !== "resolved")); setNextCursor(data.next_cursor); setLoadedScope(pageScope); setError("");
      }
    } catch (cause) {
      if (current === epoch.current && cursor && cause instanceof APIRequestError && cause.status === 400) {
        setPages({ scope: view, cursors: [""], index: 0 });
        setNotice("列表刚有更新，已回到第一页，填写的草稿还在。");
        setError("");
        return;
      }
      if (current === epoch.current) setError(controller.signal.aborted ? "待确认问题读取超时，请重试。" : cause instanceof Error ? cause.message : "待确认问题没读出来，可以重试。");
    } finally {
      window.clearTimeout(timeout);
      if (pendingRead.current === controller) { pendingRead.current = null; setLoading(false); }
    }
  }, [active, view, cursor, pageScope]);

  const refreshPage = useRef<typeof load | null>(null);
  useEffect(() => { setNotice(""); }, [view]);

  useEffect(() => {
    epoch.current += 1; pendingRead.current?.abort(); pendingRead.current = null;
    setRows(null); setNextCursor(""); setError(""); setLoadedScope("");
    if (!active) return;
    refreshPage.current = load;
    void load();
    const timer = window.setInterval(() => {
      if (!saves.current.size && document.visibilityState === "visible") void load(true);
    }, 10000);
    return () => { refreshPage.current = null; epoch.current += 1; pendingRead.current?.abort(); pendingRead.current = null; window.clearInterval(timer); };
  }, [active, load]);

  /** reply 只锁定本次提交的问题，直接把光标移到当前布局中的下一个可填输入框。 */
  function reply(row: ReplyQuestion, source: HTMLElement) {
    const draft = drafts[row.id];
    const answer = (draft?.text ?? row.answer).trim();
    if (saves.current.has(row.id) || !answer || draft && draft.version !== row.version) return;
    const token = getToken();
    if (!token) return;
    const fields = Array.from(source.closest("table, [data-reply-list]")?.querySelectorAll<HTMLTextAreaElement>("textarea[aria-label]") ?? []);
    const index = fields.findIndex((field) => field.closest('[role="group"]')?.contains(source));
    if (index >= 0) fields.slice(index + 1).find((field) => !field.disabled)?.focus();
    pendingRead.current?.abort(); pendingRead.current = null; setLoading(false);
    epoch.current++;
    const last = Array.from(saves.current.values()).reverse().find((save) => save.position === row.position_id);
    const task = saveAnswer(row, answer, token, last?.task);
    saves.current.set(row.id, { position: row.position_id, task });
    setBusyIDs(new Set(saves.current.keys()));
  }

  /** saveAnswer 同岗位排队，不同岗位可以同时保存。最后一条完成再读取当前页，保留其他行未提交的草稿。 */
  async function saveAnswer(row: ReplyQuestion, answer: string, token: string, previous?: Promise<void>) {
    try {
      await previous;
      if (getToken() !== token) return;
      const data = await cloudRequest(`/api/auto-reply/positions/${encodeURIComponent(row.position_id)}/questions/reply`, {
        method: "POST", body: { id: row.id, answer, position_only: true, version: row.version },
      });
      if (getToken() !== token) return;
      const saved = normalizeReplyQuestion(data.question);
      if (saved.id !== row.id || saved.position_id !== row.position_id) throw new Error("答复结果暂时没核实，请稍后查看这条问题。");
      const resolved = saved.status === "resolved";
      // 保存接口不附带原话时，保留当前已核实来源，随后以分页读取结果更新，避免短暂误报“原话已清理”。
      setRows(items => items?.flatMap(item => item.id !== row.id ? [item] : resolved ? []
        : [{ ...saved, source_messages: Array.isArray(data.question.source_messages) ? saved.source_messages : item.source_messages }]) ?? null);
      if (resolved) setDrafts(items => { const next = { ...items }; delete next[row.id]; return next; });
      // 本次归档失败仍是自己的同一份答复，接受服务端领取版本以便直接重试；并发更新仍由后续轮询再次拦住。
      else setDrafts(items => items[row.id] ? { ...items, [row.id]: { ...items[row.id], version: saved.version } } : items);
      onApplied();
    } catch (cause) {
      if (getToken() === token) notify(cause instanceof Error ? cause.message : "这次没补充成功，回答还在，可以重试。", "error");
    } finally {
      saves.current.delete(row.id);
      setBusyIDs(new Set(saves.current.keys()));
      if (!saves.current.size && getToken() === token && refreshPage.current) {
        // 保存期间可能切换视图；丢弃提交完成前发起的读取，以免重新显示已解决的问题。
        if (pendingRead.current) {
          epoch.current++;
          pendingRead.current.abort();
          pendingRead.current = null;
        }
        void refreshPage.current(true);
      }
    }
  }

  /** reviewDraft 仅在 HR 看过当前服务器答复后绑定这次版本，之后再变更仍需重新核对。 */
  function reviewDraft(row: ReplyQuestion) {
    setDrafts(items => items[row.id] ? { ...items, [row.id]: { ...items[row.id], version: row.version } } : items);
  }

  /** answer 为不同屏幕复用同一个问题草稿和写入入口。 */
  function answer(row: ReplyQuestion) {
    const draft = drafts[row.id];
    return <AnswerEditor row={row} value={draft?.text ?? row.answer} busy={busyIDs.has(row.id)} conflict={Boolean(draft && draft.version !== row.version)}
      onChange={text => setDrafts(values => ({ ...values, [row.id]: { text, version: values[row.id]?.version ?? row.version } }))}
      onReply={(source) => reply(row, source)} onReview={() => reviewDraft(row)} />;
  }

  /** movePage 仅使用当前查询收到的已核对游标翻页，关闭面板不写入任何本地缓存。 */
  function movePage(direction: -1 | 1) {
    if (loading) return;
    if (direction === 1 && nextCursor) setPages({ scope: view, cursors: [...cursors.slice(0, pageIndex + 1), nextCursor], index: pageIndex + 1 });
    else if (direction === -1 && pageIndex > 0) setPages({ scope: view, cursors, index: pageIndex - 1 });
  }

  return <section aria-label="待确认问题">
    {notice && <Alert type="info" showIcon title={notice} style={{ marginBottom: 12 }} />}
    {error && <Alert type="warning" showIcon title={error} action={<Button loading={loading} onClick={() => void load()}>重试</Button>} style={{ marginBottom: 12 }} />}
    {visibleRows === null && (!error || loading) && <Flex role="status" align="center" gap={8}><Spin size="small" /><Typography.Text type="secondary">正在读取待确认问题…</Typography.Text></Flex>}
    {visibleRows !== null && (visibleRows.length ? <>
      <div className={styles.desktopTable}><Table<ReplyQuestion> rowKey="id" size="small" dataSource={visibleRows} loading={loading} pagination={false} tableLayout="fixed" columns={[
        { title: "候选人提问", width: "42%", render: (_, row) => <QuestionTitle row={row} /> },
        { title: "HR 回复", render: (_, row) => answer(row) },
      ]} /></div>
      <div className={styles.mobileList} data-reply-list>{visibleRows.map(row => <article className={styles.mobileRow} key={row.id}><QuestionTitle row={row} />{answer(row)}</article>)}</div>
    </> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={view === "pending" ? "暂时没有需要补充的问题。" : "这里暂时没有待确认事项。"} />)}
    {visibleRows !== null && (pageIndex > 0 || nextCursor) && <nav aria-label="待确认问题分页" className={`${styles.pager} goodhr-table-pagination`}>
      <Button disabled={loading || pageIndex === 0} onClick={() => movePage(-1)}>上一页</Button>
      <Typography.Text type="secondary">第 {pageIndex + 1} 页</Typography.Text>
      <Button disabled={loading || !nextCursor} onClick={() => movePage(1)}>下一页</Button>
    </nav>}
  </section>;
}
