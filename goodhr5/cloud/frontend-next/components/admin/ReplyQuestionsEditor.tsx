/** 本文件负责常见问答的批量填写、单岗例外、同公司填空和自定义问题。 */
"use client";
import { Button, Input, Select } from "antd";
import { CopyOutlined, CheckOutlined } from "@ant-design/icons";
import { useEffect, useState } from "react";
import CustomReplyQuestions from "./CustomReplyQuestions";
import {
  customPrefix,
  customQuestions,
  questionID,
  maxQuestions,
  replyFields,
  platformLabels,
  type ReplyJob,
} from "@/lib/reply-workspace";
import { useAdmin } from "./AdminApp";
import styles from "./reply-workspace.module.css";

type EditorProps = {
  jobs: ReplyJob[];
  selected: ReplyJob[];
  preview: (key: string) => void;
  locked: boolean;
  change: (next: ReplyJob[]) => void;
  focusID: string;
  setScope: (id: string) => void;
};

/** ReplyQuestionsEditor 单项不同值不隐式覆盖，整组编辑时默认只补齐空白。 */
export function ReplyQuestionsEditor({
  jobs,
  selected,
  locked,
  change,
  focusID,
  setScope,
  preview,
}: EditorProps) {
  const { notify, confirm } = useAdmin();
  const scope = focusID;
  const [source, setSource] = useState("");

  const individual = selected.find((j) => j.id === scope);
  const editing = individual ? [individual] : selected;
  const job = individual || selected[0];
  const sources = jobs.filter(
    (j) =>
      job &&
      j.company_profile_id === job.company_profile_id &&
      Object.values(j.faq_answers).some((v) => v.trim()) &&
      (editing.length > 1 || j.id !== editing[0]?.id),
  );
  const from = sources.find((j) => j.id === source) || sources[0];
  const [explicit, setExplicit] = useState<string[]>([]);
  const scopeKey = editing.map((j) => j.id).join(",");
  useEffect(() => {
    setExplicit([]);
  }, [scopeKey]);
  /** update 按当前使用范围改写单项，保留其它答案和独立的岗位说明。 */
  function update(key: string, value: string) {
    change(
      jobs.map((j) => {
        if (!editing.includes(j)) return j;
        const faq_answers = { ...j.faq_answers };
        if (value) faq_answers[key] = value;
        else delete faq_answers[key];
        return { ...j, faq_answers };
      }),
    );
  }
  /** copyBlank 从同公司来源填充未回答项，保留单岗特殊情况及已填写的内容。 */
  function copyBlank() {
    if (!from || locked) return;
    let count = 0,
      skipped = 0;
    const next = jobs.map((j) => {
      if (j.id === from.id || !editing.includes(j) || j.company_profile_id !== from.company_profile_id)
        return j;
      const faq_answers = { ...j.faq_answers };
      const keys = customQuestions(faq_answers);
      for (const [key, value] of Object.entries(from.faq_answers)) {
        if (!value.trim()) continue;
        let target = key;
        if (key.startsWith(customPrefix)) {
          const id = questionID(key.slice(customPrefix.length));
          if (!keys.has(id) && keys.size >= maxQuestions) {
            skipped++;
            continue;
          }
          target = keys.get(id) || key;
          keys.set(id, target);
        }
        if (!faq_answers[target]?.trim()) {
          faq_answers[target] = value;
          count++;
        }
      }
      return { ...j, faq_answers };
    });
    if (count) change(next);
    if (skipped)
      return notify(
        "已补齐 " + count + " 处。每个岗位最多 30 道自定义题，跳过 " + skipped + " 处。",
        "warning",
      );
    notify(
      count ? "已补齐 " + count + " 处空白，原答案都保留了。" : "没有需要补的空白，原答案已保留。",
      count ? "success" : "info",
    );
  }
  /** question 汇总当前所选岗位对这一问题的答案，存在差异时先让 HR 确认范围。 */
  function question([key, title]: (typeof replyFields)[number]) {
    const values = new Set(editing.map((j) => j.faq_answers[key] || ""));
    const mixed = values.size > 1;
    const value = mixed ? "" : editing[0]?.faq_answers[key] || "";
    return (
      <div key={key} className={styles.question}>
        <div className={styles.between}>
          <strong>{title}</strong>
          {mixed ? (
            <span className={styles.different}>各岗位答案不同</span>
          ) : value ? (
            <span className={styles.filled}>
              <CheckOutlined /> 已填
            </span>
          ) : (
            <small>选填</small>
          )}
        </div>
        {mixed && !explicit.includes(key) ? (
          <>
            {editing.map((j) => (
              <div className={styles.variation} key={j.id}>
                <span>{j.name}</span>
                <span>{j.faq_answers[key] || "未填写"}</span>
                <Button
                  size="small"
                  type="link"
                  onClick={() => {
                    setScope(j.id);
                  }}
                >
                  单独改
                </Button>
              </div>
            ))}
            <Button
              disabled={locked}
              size="small"
              onClick={async () => {
                if (
                  await confirm(
                    "统一修改这项答案？",
                    "填写新答案后，将替换所选 " + editing.length + " 个岗位在这一项的不同安排。",
                  )
                )
                  setExplicit((v) => [...v, key]);
              }}
            >
              统一修改这项
            </Button>
          </>
        ) : (
          <Input
            aria-label={title}
            disabled={locked}
            allowClear
            placeholder="填写可以告诉候选人的答案"
            maxLength={300}
            value={value}
            onChange={(event) => update(key, event.target.value)}
          />
        )}
      </div>
    );
  }
  return (
    <div className={styles.columns}>
      <section className={styles.section}>
        <CustomReplyQuestions
          key={scopeKey}
          jobs={jobs}
          editing={editing}
          locked={locked}
          change={change}
          preview={preview}
        />
        {from && (
          <div className={styles.copy}>
            {sources.length > 1 && (
              <>
                <small>从其他岗位复制</small>
                <Select
                  className={styles.picker}
                  aria-label="复制来源岗位"
                  value={from.id}
                  options={sources.map((j) => ({
                    label: j.name + " · " + platformLabels[j.platform_id],
                    value: j.id,
                  }))}
                  onChange={setSource}
                />
              </>
            )}
            <Button
              className={styles.copyButton}
              title="只补空白，不覆盖已填答案"
              icon={<CopyOutlined />}
              disabled={locked}
              onClick={copyBlank}
            >
              {sources.length > 1 ? "只填空白" : "用「" + from.name + "」的答案填空"}
            </Button>
          </div>
        )}
        {!job && <p>先选一个岗位。答案留空也没关系，拿不准的我会请你补充。</p>}
        {replyFields.map(question)}
      </section>
    </div>
  );
}
