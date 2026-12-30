/** 本文件在独立的聊天弹框中测试当前草稿。历史只存在当前岗位的测试窗口，不触发保存或发送。 */
"use client";

import { DeleteOutlined } from "@ant-design/icons";
import { Button, Select, Tooltip } from "antd";
import { useEffect, useRef, useState } from "react";
import { cloudRequest } from "@/lib/admin-api";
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

/** ReplyPreviewDialog 独立选择要测试的岗位，不影响左侧勾选、编辑范围和 AI 设置助手。 */
export default function ReplyPreviewDialog({ jobs, initialID, company, profile, sample, close }: Props) {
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
          <Tooltip title="清空测试对话">
            <Button type="text" aria-label="清空测试对话" icon={<DeleteOutlined />}
              onClick={() => setReset((n) => n + 1)} />
          </Tooltip>
        </div>
        {job && <PreviewChat key={JSON.stringify([job.id, job.version, job.faq_answers, job.position_description, job.settings?.ai_note, profile, reset])}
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
  const pending = useRef<AbortController | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const request = useReplyAIRequest();
  const question = key.startsWith(customPrefix) ? custom : replyFields.find(([k]) => k === key)?.[1];
  const field = key.startsWith(customPrefix) ? customQuestions(job.faq_answers).get(questionID(custom)) : key;
  const answer = field && job.faq_answers[field]?.trim();
  useEffect(() => () => { pending.current?.abort(); pending.current = null; }, []);
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [turns, asking]);

  /** ask 请求只读测试接口，失败保留输入，切岗和关闭后丢弃返回值。 */
  async function ask() {
    const question = input.trim();
    if (!question || pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setAsking(question);
    const reply = await request(controller.signal, async () => {
      const data = await cloudRequest("/api/auto-reply/positions/" + encodeURIComponent(job.id) + "/preview", {
        method: "POST",
        body: {
          version: job.version,
          company_profile_id: job.company_profile_id || company,
          ...(profile ? { profile: companyFields(profile), position_description: job.position_description } : {}),
          ai_note: job.settings?.ai_note,
          faq_answers: job.faq_answers,
          history: turns.slice(-6).map((turn) => ({
            question: turn.question, answer: Array.from(turn.answer).slice(0, 2000).join(""),
          })),
          question,
        },
        signal: controller.signal,
      });
      if (typeof data?.reply !== "string" || !data.reply.trim()) throw new Error("没收到回答，请再试一次。");
      return data.reply.trim() as string;
    });
    if (pending.current !== controller) return;
    pending.current = null;
    setAsking("");
    if (reply) {
      setTurns((items) => [...items, { question, answer: reply }]);
      setInput("");
    }
  }

  const example = !asking && !turns.length;
  return <>
    <div className={desk.messages} ref={box} role="log" aria-label="测试对话" aria-live="polite">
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
    <ReplyComposer label="模拟候选人提问" sendLabel="发送测试问题" placeholder={turns.length ? "继续追问…" : "以候选人的身份提问…"}
      value={asking ? "" : input} change={setInput} maxLength={500} locked={!!asking} pending={!!asking}
      stop={() => pending.current?.abort()} submit={() => void ask()} />
    <small>发送后由 AI 按当前草稿回答，可能产生费用。不会发给候选人。</small>
  </>;
}
