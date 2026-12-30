/** 本文件负责常见问答的批量填写、单岗例外、同公司填空和与真实会话隔离的试答。 */
"use client";
import { Alert, Button, Flex, Input, Select } from "antd";
import { CopyOutlined, MessageOutlined, SendOutlined, CheckOutlined } from "@ant-design/icons";
import { useEffect, useRef, useState } from "react";
import { cloudRequest, getToken } from "@/lib/admin-api";
import CustomReplyQuestions from "./CustomReplyQuestions";
import {
  companyFields,
  type DraftCompany,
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
  profile?: DraftCompany;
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
  profile,
}: EditorProps) {
  const { notify, confirm } = useAdmin();
  const scope = focusID;
  const [source, setSource] = useState("");

  const [custom, setCustom] = useState<string[]>([]);
  const preview = useRef<HTMLElement>(null);
  const [sample, setSample] = useState("rest");
  const [trial, setTrial] = useState(focusID);
  const individual = selected.find((j) => j.id === scope);
  const editing = individual ? [individual] : selected;
  const job = individual || selected.find((j) => j.id === trial) || selected[0];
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
    setCustom([]);
    setSample("rest");
  }, [scopeKey]);
  /** update 按当前使用范围改写单项，保留其它答案和独立的岗位说明。 */
  function update(key: string, value: string) {
    setSample(key);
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
  function question([key, title, options]: (typeof replyFields)[number]) {
    const values = new Set(editing.map((j) => j.faq_answers[key] || ""));
    const mixed = values.size > 1;
    const value = mixed ? "" : editing[0]?.faq_answers[key] || "";
    const free = !options.length || custom.includes(key) || Boolean(value && !options.includes(value));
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
                    setSample(key);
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
          <>
            {options.length > 0 && (
              <Flex gap={8} wrap>
                {options.map((option) => (
                  <Button
                    key={option}
                    disabled={locked}
                    aria-pressed={!free && value === option}
                    className={styles.choice}
                    onClick={() => {
                      setCustom((c) => c.filter((x) => x !== key));
                      update(key, value === option && !free ? "" : option);
                    }}
                  >
                    {option}
                  </Button>
                ))}
                <Button
                  disabled={locked}
                  aria-pressed={free}
                  className={styles.choice}
                  onClick={() => {
                    setSample(key);
                    setCustom((c) => [...c, key]);
                  }}
                >
                  自己填
                </Button>
              </Flex>
            )}
            {free && (
              <Input
                allowClear
                disabled={locked}
                aria-label={title}
                placeholder="填可以告诉候选人的实际安排"
                maxLength={300}
                value={value}
                onFocus={() => setSample(key)}
                onChange={(event) => update(key, event.target.value)}
              />
            )}
          </>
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
          preview={(key) => {
            setSample(key);
            preview.current?.scrollIntoView({ block: "nearest" });
          }}
        >
          {selected.length > 1 ? (
            <Select
              aria-label="填写范围"
              className={styles.picker}
              value={individual?.id || ""}
              onChange={(id) => {
                setScope(id);
                if (id) setTrial(id);
              }}
              options={[
                { label: "统一填 · " + selected.length + " 个岗位", value: "" },
                ...selected.map((j) => ({ label: "只改 · " + j.name, value: j.id })),
              ]}
            />
          ) : (
            <small>只填确定的就好</small>
          )}
        </CustomReplyQuestions>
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
      <aside ref={preview} className={styles.side}>
        <section className={styles.section}>
          <div className={styles.between}>
            <h3>
              <MessageOutlined /> 先试试怎么回
            </h3>
            <span className={styles.safe}>仅预览</span>
          </div>
          {selected.length > 1 && !individual ? (
            <Select
              aria-label="试答岗位"
              value={job?.id}
              options={selected.map((j) => ({ value: j.id, label: j.name }))}
              onChange={setTrial}
            />
          ) : (
            job && <p>{job.name}</p>
          )}
          <ReplyTrial
            key={(job?.id || "empty") + ":" + scopeKey}
            job={job}
            profile={profile}
            sample={sample}
            setSample={setSample}
          />
        </section>
      </aside>
    </div>
  );
}

/** ReplyTrial 点击示例仅在本地预览，手动提问才调用试答接口，修改资料时废弃旧回答。 */
function ReplyTrial({
  job,
  profile,
  sample,
  setSample,
}: {
  job?: ReplyJob;
  profile?: DraftCompany;
  sample: string;
  setSample: (value: string) => void;
}) {
  const [input, setInput] = useState("");
  const [result, setResult] = useState<{ question: string; answer: string }>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const ref = useRef<AbortController | null>(null);
  const signature = JSON.stringify([
    job?.faq_answers,
    job?.version,
    job?.position_description,
    profile,
    sample,
  ]);
  useEffect(() => {
    setResult(undefined);
    setPending(false);
    setError("");
    return () => {
      ref.current?.abort();
      ref.current = null;
    };
  }, [signature]);
  /** ask 将草稿和模拟问题发给试答接口，不发送给本地程序，也不入库。 */
  async function ask() {
    const question = input.trim();
    if (!job || !question || ref.current) return;
    const controller = new AbortController(),
      token = getToken();
    ref.current = controller;
    setPending(true);
    setError("");
    try {
      const data = await cloudRequest("/api/auto-reply/positions/" + encodeURIComponent(job.id) + "/preview", {
        method: "POST",
        body: {
          version: job.version,
          company_profile_id: job.company_profile_id || profile?.id || "",
          ...(profile
            ? { profile: companyFields(profile), position_description: job.position_description }
            : {}),
          faq_answers: job.faq_answers,
          question,
        },
        signal: controller.signal,
      });
      if (!data?.reply?.trim()) throw new Error("没收到试答，可以换个问法。");
      if (!controller.signal.aborted && token === getToken()) setResult({ question, answer: data.reply });
    } catch (cause) {
      if (!controller.signal.aborted)
        setError(cause instanceof Error ? cause.message : "试答没有完成，可以重试。");
    } finally {
      if (ref.current === controller) {
        ref.current = null;
        setPending(false);
      }
    }
  }
  const title = sample.startsWith(customPrefix) ? sample.slice(customPrefix.length) : "";
  const sampleKey = title && job ? customQuestions(job.faq_answers).get(questionID(title)) || sample : sample;
  const fact = job?.faq_answers[sampleKey]?.trim();
  return (
    <>
      <div className={styles.chat} aria-live="polite">
        <small>候选人</small>
        <div>{result?.question || title || replyFields.find((f) => f[0] === sample)?.[1]}</div>
        <small>{result ? "AI 试答" : "回复示例"}</small>
        <div>
          {result?.answer ||
            (fact ? "您好，" + fact.replace(/[。！]$/, "") + "。" : "这个我先和同事确认一下，再回复您。")}
        </div>
      </div>
      <Flex gap={8} wrap>
        {[
          ...(title ? [[sample, "用这题试答"]] : []),
          ["rest", "每周休息"],
          ["holiday", "节假日"],
          ["hours", "上班时间"],
        ].map(([k, label]) => (
          <Button
            key={k}
            size="small"
            type="text"
            className={styles.sample}
            aria-pressed={!result && sample === k}
            onClick={() => {
              if (k.startsWith(customPrefix)) setInput(k.slice(customPrefix.length));
              setResult(undefined);
              setSample(k);
            }}
          >
            {label}
          </Button>
        ))}
      </Flex>
      <Flex gap={8}>
        <Input
          aria-label="模拟候选人提问"
          disabled={!job || pending}
          placeholder="换你来问一句…"
          maxLength={500}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onPressEnter={(e) => {
            if (!e.nativeEvent.isComposing) void ask();
          }}
        />
        <Button
          type="primary"
          aria-label="试答"
          icon={<SendOutlined aria-hidden />}
          loading={pending}
          disabled={!job || !input.trim()}
          onClick={() => void ask()}
        >
          试答
        </Button>
      </Flex>
      {error && <Alert type="warning" title={error} />}
      <p>点示例不消耗 AI。手动试答使用当前模型，可能产生费用，不会发给候选人。</p>
    </>
  );
}
