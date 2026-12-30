/** 本文件负责自定义常见问题的分岗合并、批量编辑和删除，不直接保存或发送回复。 */
"use client";
import { DeleteOutlined, EditOutlined, PlusOutlined } from "@ant-design/icons";
import { Alert, Button, Checkbox, Flex, Input } from "antd";
import { useState, type ReactNode } from "react";
import {
  customPrefix,
  customQuestions,
  maxQuestions,
  questionID,
  replyFields,
  type ReplyJob,
} from "@/lib/reply-workspace";
import AdminDialog from "./AdminDialog";
import { useAdmin } from "./AdminApp";
import styles from "./reply-workspace.module.css";

type Props = {
  jobs: ReplyJob[];
  editing: ReplyJob[];
  locked: boolean;
  change: (jobs: ReplyJob[]) => void;
  preview: (key: string) => void;
  children: ReactNode;
};
type Draft = { original: string; title: string; answer: string; mixed: boolean; replace: boolean };

/** CustomReplyQuestions 根据填写范围合并同名题目，不把某个岗位的答案默认带给其他岗位。 */
export default function CustomReplyQuestions({ jobs, editing, locked, change, preview, children }: Props) {
  const { confirm, notify } = useAdmin();
  const [draft, setDraft] = useState<Draft>();
  const grouped = new Map(editing.map((job) => [job, customQuestions(job.faq_answers)]));
  const questions = new Map(Array.from(grouped.values()).flatMap((map) => Array.from(map)));
  const scope =
    editing.length === 1 ? "仅修改「" + editing[0].name + "」" : "修改所选 " + editing.length + " 个岗位";
  const title = draft?.title.trim() || "";
  const id = questionID(title);
  const duplicate =
    replyFields.some(([, label]) => questionID(label) === id) || (id !== draft?.original && questions.has(id));
  const full = Array.from(grouped.values()).some(
    (map) => map.size >= maxQuestions && !map.has(draft?.original || ""),
  );
  const problem = full
    ? "每个岗位最多添加 30 个自定义问题，请先整理已有问题。"
    : duplicate
      ? "已有相同的问题，请直接编辑原题。"
      : title && !id
        ? "请填写具体问题。"
        : "";

  /** remove 仅移除当前范围内匹配的自定义项，不触碰其他岗位或话术。 */
  async function remove(key: string, label: string) {
    if (
      locked ||
      !(await confirm("删除这个问题？", scope + "。删除「" + label + "」和对应答案后，需保存设置才会生效。"))
    )
      return;
    change(
      jobs.map((job) => {
        const previous = grouped.get(job)?.get(key);
        if (!previous) return job;
        const faq_answers = { ...job.faq_answers };
        delete faq_answers[previous];
        return { ...job, faq_answers };
      }),
    );
    preview("rest");
  }
  /** apply 统一修改需要显式同意，单纯改题时保留每个岗位自己的回答。 */
  function apply() {
    if (!draft || !id || problem || locked || !editing.length) return;
    const key = customPrefix + title;
    change(
      jobs.map((job) => {
        const map = grouped.get(job);
        if (!map) return job;
        const previous = map.get(draft.original);
        const faq_answers = { ...job.faq_answers };
        const value =
          draft.mixed && !draft.replace ? (previous ? faq_answers[previous] : "") : draft.answer.trim();
        if (previous) delete faq_answers[previous];
        faq_answers[key] = value;
        return { ...job, faq_answers };
      }),
    );
    preview(key);
    setDraft(undefined);
    notify("已加入草稿，点「保存设置」后生效。", "success");
  }
  return (
    <>
      <div className={styles.between}>
        <Flex align="center" gap={8} wrap>
          <h3>候选人常问</h3>
          <Button
            type="primary"
            ghost
            icon={<PlusOutlined aria-hidden />}
            disabled={locked || !editing.length}
            onClick={() => setDraft({ original: "", title: "", answer: "", mixed: false, replace: true })}
          >
            自定义问题
          </Button>
        </Flex>
        {children}
      </div>
      {Array.from(questions, ([key, raw]) => {
        const label = raw.slice(customPrefix.length);
        const values = editing.map((job) => job.faq_answers[grouped.get(job)?.get(key) || ""] || "");
        const mixed = new Set(values).size > 1;
        const answer = mixed ? "" : values[0];
        return (
          <div className={styles.customRow} key={key}>
            <button
              className={styles.customText}
              type="button"
              title="查看回复示例"
              onClick={() => preview(raw)}
            >
              <strong>{label}</strong>
              {mixed ? (
                <>
                  <span className={styles.different}>各岗位答案不同</span>
                  {editing.map((job, index) => (
                    <span key={job.id}>
                      {job.name} · {values[index] || "未填写"}
                    </span>
                  ))}
                </>
              ) : answer ? (
                <span>{answer}</span>
              ) : (
                <small>待填写 · 暂不用于回复</small>
              )}
            </button>
            <Button
              type="text"
              icon={<EditOutlined />}
              aria-label={"编辑问题：" + label}
              title="编辑问题"
              disabled={locked}
              onClick={() => setDraft({ original: key, title: label, answer, mixed, replace: !mixed })}
            />
            <Button
              type="text"
              icon={<DeleteOutlined />}
              aria-label={"删除问题：" + label}
              title="删除问题"
              disabled={locked}
              onClick={() => void remove(key, label)}
            />
          </div>
        );
      })}
      {draft && (
        <AdminDialog
          open
          title={draft.original ? "编辑自定义问题" : "添加自定义问题"}
          description={scope}
          onClose={() => setDraft(undefined)}
          onConfirm={apply}
          confirmText={draft.original ? "应用修改" : "添加到问答"}
          confirmDisabled={!id || !!problem || locked || !editing.length}
        >
          <div className={styles.stack}>
            <label>
              候选人会怎么问？
              <Input
                aria-label="自定义问题"
                maxLength={100}
                showCount
                autoFocus
                value={draft.title}
                placeholder="例如，公司有班车吗？"
                onChange={(e) => setDraft({ ...draft, title: e.target.value })}
              />
            </label>
            {problem && <Alert type="warning" title={problem} />}
            {draft.mixed && (
              <Checkbox
                checked={draft.replace}
                onChange={(e) => setDraft({ ...draft, replace: e.target.checked })}
              >
                用下方答案替换所选岗位的不同答案
              </Checkbox>
            )}
            <label>
              可以告诉候选人的答案
              <Input.TextArea
                aria-label="自定义答案"
                maxLength={300}
                showCount
                autoSize={{ minRows: 3, maxRows: 6 }}
                disabled={!draft.replace}
                placeholder={draft.replace ? "只填已核实的信息，也可以先留空" : "保留每个岗位原来的答案"}
                value={draft.answer}
                onChange={(e) =>
                  setDraft({ ...draft, answer: e.target.value.replace(/[\r\n\u2028\u2029]+/g, " ") })
                }
              />
            </label>
            <small>
              {draft.replace ? "答案留空时，这道题不会用于自动回复。" : "只改问题，不会覆盖各岗位的答案。"}
            </small>
          </div>
        </AdminDialog>
      )}
    </>
  );
}
