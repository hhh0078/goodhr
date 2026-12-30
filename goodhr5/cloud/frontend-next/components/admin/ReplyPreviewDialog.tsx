/** 本文件在独立的聊天弹框中测试当前草稿。历史只存在当前岗位的测试窗口，不触发保存或发送。 */
"use client";

import { DeleteOutlined, PlayCircleOutlined } from "@ant-design/icons";
import { Button, Select } from "antd";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { cloudRequest, getToken } from "@/lib/admin-api";
import type { CompanyProfile } from "@/lib/auto-reply";
import { companyFields, customPrefix, customQuestions, questionID, replyFields, type ReplyJob } from "@/lib/reply-workspace";
import AdminDialog from "./AdminDialog";
import { ReplyLogo } from "./ReplyLogo";
import { ReplyComposer } from "./ReplyComposer";
import { useReplyAIRequest } from "./useReplyAIRequest";
import desk from "./reply-desk.module.css";

type Props = {
  jobs: ReplyJob[];
  initialID: string;
  company: string;
  profile?: CompanyProfile;
  sample: string;
  close: () => void;
};
type Turn = { question: string; answer: string };
type Simulation = { questions: string[]; done: number; start: number };
const total = 20;

/** ReplyPreviewDialog 独立选择要测试的岗位，不影响左侧勾选、编辑范围和 AI 设置助手。 */
export default function ReplyPreviewDialog({ close, ...props }: Props) {
  // 固定本次试答的资料，避免设置助手中途返回导致测试对话被清空或同一轮使用两份草稿。
  const [{ jobs, initialID, company, profile, sample }] = useState(props);
  const [id, setID] = useState(initialID);
  const [reset, setReset] = useState(0);
  const job = jobs.find((j) => j.id === id);
  return (
    <AdminDialog open maxWidth="sm" showCancel={false} onClose={close}
      title={<span className={desk.previewTitle}><ReplyLogo size={28} />测试回答</span>}>
      <div className={desk.preview}>
        <div className={desk.previewBar}>
          <span>测试岗位</span>
          <Select aria-label="测试岗位" value={job?.id} placeholder="请选择岗位"
            showSearch={{ optionFilterProp: "label" }}
            options={jobs.map((j) => ({ value: j.id, label: j.name }))}
            onChange={(next) => { setID(next); setReset((n) => n + 1); }} />
          <Button type="text" title="清空测试对话" aria-label="清空测试对话" icon={<DeleteOutlined />}
            onClick={() => setReset((n) => n + 1)} />
        </div>
        {job && <PreviewChat key={job.id + ":" + reset}
          job={job} company={company} profile={profile} sample={reset ? "rest" : sample} />}
      </div>
    </AdminDialog>
  );
}

/** PreviewChat 只携带当前岗位最近六轮成功问答，示例、失败请求和未公开的岗位要求不提交。 */
function PreviewChat({ job, company, profile, sample }: Pick<Props, "company" | "profile" | "sample"> & { job: ReplyJob }) {
  const custom = sample.startsWith(customPrefix) ? sample.slice(customPrefix.length) : "";
  const [key, setKey] = useState(sample);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [input, setInput] = useState(custom);
  const [asking, setAsking] = useState("");
  const [simulation, setSimulation] = useState<Simulation>();
  const [mode, setMode] = useState<"manual" | "generate" | "simulate">();
  const pending = useRef<AbortController | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const request = useReplyAIRequest();
  const question = key.startsWith(customPrefix) ? custom : replyFields.find(([k]) => k === key)?.[1];
  const field = key.startsWith(customPrefix) ? customQuestions(job.faq_answers).get(questionID(custom)) : key;
  const answer = field && job.faq_answers[field]?.trim();
  useLayoutEffect(() => () => { pending.current?.abort(); pending.current = null; }, []);
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [turns, asking]);

  const endpoint = "/api/auto-reply/positions/" + encodeURIComponent(job.id) + "/preview";
  const draft = {
    version: job.version,
    company_profile_id: job.company_profile_id || company,
    ...(profile ? { profile: companyFields(profile), position_description: job.position_description } : {}),
    faq_answers: job.faq_answers,
  };

  /** generate 一次获取本岗位的完整题单，格式不对时不发起任何试答。 */
  async function generate(signal: AbortSignal) {
    const data = await cloudRequest(endpoint, { method: "POST", body: { ...draft, generate_questions: true }, signal });
    const questions: unknown = data?.questions;
    if (!Array.isArray(questions) || questions.length !== total ||
      questions.some(q => typeof q !== "string" || !questionID(q) || Array.from(q).length > 500) ||
      new Set(questions.map(questionID)).size !== total) throw new Error("题目没生成完整，请重新开始模拟。");
    return questions as string[];
  }

  /** answerOne 手动和批量试答共用最近六轮上下文，不提交未完成的问答。 */
  async function answerOne(question: string, previous: Turn[], signal: AbortSignal) {
    const data = await cloudRequest(endpoint, {
      method: "POST", signal,
      body: {
        ...draft, ai_note: job.settings?.ai_note, question,
        history: previous.slice(-6).map(turn => ({
          question: turn.question, answer: Array.from(turn.answer).slice(0, 2000).join(""),
        })),
      },
    });
    if (typeof data?.reply !== "string" || !data.reply.trim()) throw new Error("没收到回答，请再试一次。");
    return data.reply.trim() as string;
  }

  /** ask 按题单顺序等待每次试答。停止或失败时保留已完成进度，继续时从未完成的那题开始。 */
  async function ask(batch: boolean) {
    const manual = input.trim();
    if (pending.current || (!batch && !manual)) return;
    const controller = new AbortController();
    pending.current = controller;
    const { signal } = controller;
    const token = getToken();
    let series = batch && simulation && simulation.done < total ? simulation : undefined;
    try {
      if (batch && !series) {
        setMode("generate");
        const questions = await request(signal, () => generate(signal));
        if (!questions || signal.aborted || token !== getToken()) return;
        series = { questions, done: 0, start: turns.length };
        setSimulation(series);
      }
      const questions = series?.questions ?? [manual];
      const history = turns.slice(series?.start ?? 0);
      setMode(batch ? "simulate" : "manual");
      for (let i = series?.done ?? 0; i < questions.length; i++) {
        if (signal.aborted || token !== getToken()) return;
        const question = questions[i];
        setAsking(question);
        const reply = await request(signal, () => answerOne(question, history, signal));
        if (!reply || signal.aborted || token !== getToken()) return;
        const turn = { question, answer: reply };
        history.push(turn);
        setTurns(items => [...items, turn]);
        if (series) setSimulation({ ...series, done: i + 1 });
        else setInput("");
      }
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setMode(undefined);
        setAsking("");
      }
    }
  }

  const example = !mode && !turns.length;
  const resume = simulation && simulation.done < total;
  const simulating = mode === "generate" || mode === "simulate";
  return <>
    <div className={desk.simulation}>
      <Button type="primary" ghost icon={<PlayCircleOutlined aria-hidden />} onClick={() => void ask(true)}
        disabled={!!mode} loading={mode === "generate"}>
        {mode === "generate" ? "正在生成 20 个问题" : mode === "simulate" ? "模拟提问中" : resume ? "继续模拟" : "模拟候选人提问 20 次"}
      </Button>
      <small role="status">{mode === "generate" ? "正在阅读岗位资料…" : mode === "simulate" && simulation
        ? `第 ${simulation.done + 1} / ${total} 题` : resume ? `已暂停 · ${simulation.done} / ${total} 题`
          : simulation ? "已完成 20 / 20 题" : "AI 出题 1 次，逐题回答 20 次"}</small>
    </div>
    <div className={desk.messages} ref={box} role="log" aria-label="测试对话" aria-live="polite">
      {mode === "generate" && !turns.length && <div className={desk.reply}>我会从候选人的角度，依次问 20 个不同的问题。</div>}
      {example && <div className={desk.example}>
        <span>回复示例 · 不消耗 AI</span>
        <div className={desk.mine}>{question}</div>
        <div className={desk.reply}>{answer ? "您好，" + answer.replace(/[。！]$/, "") + "。" : "这个我先和同事确认一下，再回复您。"}</div>
      </div>}
      {turns.map((turn, index) => <div key={index} className={desk.turn}>
        <div className={desk.mine}>{turn.question}</div>
        <div className={desk.reply}>{turn.answer}</div>
      </div>)}
      {asking && <div className={desk.turn}>
        <div className={desk.mine}>{asking}</div>
        <div className={desk.reply}>正在回答…</div>
      </div>}
    </div>
    {example && <div className={desk.samples}>
      {[...(custom ? [[sample, "用这题试答"]] : []), ["rest", "每周休息"], ["holiday", "节假日"], ["hours", "上班时间"]].map(([k,label]) =>
        <Button key={k} type="text" size="small" aria-pressed={key === k}
          onClick={() => {
            setKey(k);
            setInput(k.startsWith(customPrefix) ? custom : replyFields.find(([id]) => id === k)?.[1] || "");
          }}>{label}</Button>)}
    </div>}
    <ReplyComposer label="模拟候选人提问" sendLabel="发送测试问题" placeholder={simulating ? "模拟中，随时可停止" : turns.length ? "继续追问…" : "以候选人的身份提问…"}
      value={mode ? "" : input} change={setInput} maxLength={500} locked={!!mode} pending={!!mode}
      stop={() => pending.current?.abort()} submit={() => void ask(false)} />
    <small>按打开时的草稿测试，出题和回答可能产生 AI 费用，不会发给候选人。</small>
  </>;
}
