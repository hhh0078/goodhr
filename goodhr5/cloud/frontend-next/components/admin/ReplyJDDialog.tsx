/** 本文件在独立弹框内识别和核对岗位 JD。已有岗位仅填入草稿，新岗位须由 HR 明确确认后才保存。 */
"use client";

import { useEffect, useRef, useState } from "react";
import { Alert, Button, Checkbox, Input, Select } from "antd";
import { cloudRequest, getToken } from "@/lib/admin-api";
import {
  emptyCompanyProfile,
  replyJDHint,
  replyJDPlaceholder,
  type CompanyProfile,
  type PositionReplyCondition,
} from "@/lib/auto-reply";
import { companyFields, platformLabels, replyFields, type ReplyJob } from "@/lib/reply-workspace";
import type { DraftView } from "./ReplyAssistant";
import AdminDialog from "./AdminDialog";
import styles from "./reply-desk.module.css";

const endpoint = "/api/auto-reply/workspace/jd";
const companyFieldsList = [
  ["address", "公司地址"],
  ["contact", "公开联系方式"],
  ["overview", "公司简介"],
  ["extra_info", "补充信息"],
] as const;
const fresh = "create";
const platforms = Object.entries(platformLabels).map(([value, label]) => ({ value, label }));
type Result = {
  name: string;
  company: Partial<CompanyProfile>;
  faq_answers: Record<string, string>;
  conditions: Pick<PositionReplyCondition, "type" | "content">[];
};
type Props = {
  view: DraftView;
  initial?: ReplyJob;
  dirty: boolean;
  locked: boolean;
  close: () => void;
  apply: (view: DraftView) => void;
  created: (id: string, platform: string) => void;
  saving: (active: boolean) => void;
};

/** matchName 只忽略空格和大小写，不把不同地区或职级的相似岗位当成同一个。 */
function matchName(text = "") {
  return text.replace(/\s/g, "").toLowerCase();
}

/** conditionKey 与服务端的待确认点去重规则一致，忽略空格、标点和大小写。 */
function conditionKey(text: string) {
  return matchName(text).replace(/\p{P}/gu, "");
}

/** ReplyJDDialog 先识别，再核对归属和可填的空白项。保留原来的问答、话术、开关和公司绑定。 */
export default function ReplyJDDialog({ view, initial, dirty, locked, close, apply, created, saving }: Props) {
  const [jd, setJD] = useState(initial?.position_description || "");
  const [result, setResult] = useState<Result>();
  const [target, setTarget] = useState(initial?.id || "");
  const [platform, setPlatform] = useState(initial?.platform_id || view.platform || "boss");
  const [name, setName] = useState("");
  const [company, setCompany] = useState("");
  const [newName, setNewName] = useState("");
  const [excluded, setExcluded] = useState<string[]>([]);
  const [replace, setReplace] = useState(false);
  const [reading, setReading] = useState(false);
  const [writing, setWriting] = useState(false);
  const [error, setError] = useState("");
  const request = useRef<AbortController | null>(null);
  const [token] = useState(getToken);
  useEffect(() => () => request.current?.abort(), []);
  const { jobs, companies } = view;
  const job = jobs.find((j) => j.id === target);
  const isNew = target === fresh;
  const matches = jobs.filter((j) => j.platform_id === platform && matchName(j.name) === matchName(name));
  const linked = job?.company_profile_id;
  const companyID = linked || company;
  const profile = companies.find((c) => c.id === companyID);
  const newCompany = companyID === fresh;
  const companyConflict = newCompany && companies.some((c) => matchName(c.name) === matchName(newName));
  const previousJD = job?.settings?.position_description?.trim() || "";
  const keepJD = previousJD && previousJD !== jd.trim();
  const otherCompany =
    !!result?.company.name && !!profile && matchName(profile.name) !== matchName(result.company.name);
  const companyRows = companyFieldsList.filter(
    ([key]) => !otherCompany && result?.company[key] && !profile?.[key]?.trim(),
  );
  const answers = replyFields.filter(([key]) => result?.faq_answers[key] && !job?.faq_answers[key]?.trim());
  const conditions =
    result?.conditions.filter(
      (c) => !job?.settings?.conditions.some((old) => conditionKey(old.content) === conditionKey(c.content)),
    ) || [];
  const blocked =
    !target ||
    (isNew ? dirty || !name.trim() || matches.length > 0 : !job?.settings) ||
    (newCompany ? !newName.trim() || companyConflict : !profile) ||
    locked;
  const options = jobs.map((j) => ({
    value: j.id,
    label:
      platformLabels[j.platform_id] +
      " · " +
      j.name +
      (j.company_profile_id ? " · " + (companies.find((c) => c.id === j.company_profile_id)?.name || "") : ""),
  }));

  /** selectTarget 重新核对所属公司，不将前一个岗位的选择带到下一个岗位。 */
  function selectTarget(id: string, data?: Result) {
    setTarget(id);
    setError("");
    setReplace(false);
    setExcluded([]);
    const found = jobs.find((j) => j.id === id);
    if (found) setPlatform(found.platform_id);
    const proposed = data?.company.name || "";
    const same = companies.filter((c) => matchName(c.name) === matchName(proposed));
    setCompany(
      proposed ? (same.length === 1 ? same[0].id : same.length ? "" : fresh) : companies.length ? "" : fresh,
    );
    setNewName(proposed);
  }

  /** readJD 只发送粘贴的原文，取消、切换账号或失败时都不会写入草稿。 */
  async function readJD() {
    if (!jd.trim() || request.current || locked || token !== getToken()) return;
    const ctrl = new AbortController();
    request.current = ctrl;
    setReading(true);
    setError("");
    try {
      const { result: data }: { result: Result } = await cloudRequest(endpoint, {
        method: "POST",
        body: { jd: jd.trim() },
        signal: ctrl.signal,
      });
      if (ctrl.signal.aborted || token !== getToken()) return;
      if (!data?.company || !data.faq_answers || !Array.isArray(data.conditions))
        throw new Error("没有读完整，原文还在，请再试一次。");
      const same = jobs.filter((j) => matchName(j.name) === matchName(data.name));
      // 已选岗位优先。发现不同岗位名时需重新选择，不能默认把 JD 填错岗位。
      let chosen = "";
      if (job) {
        if (!data.name || matchName(job.name) === matchName(data.name)) chosen = job.id;
      } else if (same.length === 1) {
        chosen = same[0].id;
      } else if (!same.length && (data.name || !jobs.length)) {
        chosen = fresh;
      }
      setName(data.name || "");
      selectTarget(chosen, data);
      setResult(data);
    } catch (e) {
      if (!ctrl.signal.aborted) setError(e instanceof Error ? e.message : "暂时没读完，请重试。");
    } finally {
      request.current = null;
      setReading(false);
    }
  }

  /** confirm 仅提交预览中勾选的项目。新建失败保留整份输入和选择，已有岗位沿用原保存按钮。 */
  async function confirm() {
    if (!result || blocked || request.current || writing || !token || token !== getToken()) return;
    const updated = profile
      ? { ...profile }
      : { ...emptyCompanyProfile(), id: "new_" + crypto.randomUUID(), name: newName.trim() };
    let fillCompany = !profile;
    for (const [key] of companyRows)
      if (!excluded.includes(key)) {
        updated[key] = result.company[key]!;
        fillCompany = true;
      }
    const faq = { ...job?.faq_answers };
    for (const [key] of answers) if (!excluded.includes(key)) faq[key] = result.faq_answers[key];
    const rows = [...(job?.settings?.conditions || [])];
    for (const { content, type } of conditions)
      if (!excluded.includes("point:" + content))
        rows.push({ content, type, id: "", enabled: true, sort_order: rows.length });
    if (job?.settings) {
      const description = keepJD && !replace ? previousJD : jd.trim();
      const next = {
        ...job,
        company_profile_id: updated.id,
        faq_answers: faq,
        position_description: description,
        settings: { ...job.settings, conditions: rows, position_description: description },
      };
      apply({
        jobs: jobs.map((j) => (j.id === job.id ? next : j)),
        platform: job.platform_id,
        company: updated.id,
        focus: job.id,
        companies: profile
          ? companies.map((c) => (c.id === updated.id ? updated : c))
          : [...companies, updated],
      });
      return;
    }
    if (!isNew) return;
    setWriting(true);
    saving(true);
    setError("");
    try {
      const data = await cloudRequest(endpoint, {
        method: "PUT",
        body: {
          name: name.trim(),
          platform_id: platform,
          jd: jd.trim(),
          company_profile_id: updated.id,
          profile: fillCompany ? companyFields(updated) : undefined,
          faq_answers: faq,
          conditions: rows,
        },
      });
      if (token === getToken() && data.position_id) created(data.position_id, platform);
    } catch (e) {
      setError(e instanceof Error ? e.message : "岗位没保存，请核对后重试。");
    } finally {
      saving(false);
      setWriting(false);
    }
  }

  /** choice 将原文和写入位置放在一起，允许逐项取消。 */
  function choice(key: string, label: string, text: string) {
    return (
      <Checkbox
        key={key}
        checked={!excluded.includes(key)}
        disabled={writing}
        onChange={(e) =>
          setExcluded((old) => (e.target.checked ? old.filter((k) => k !== key) : [...old, key]))
        }
      >
        <strong>{label}</strong>　{text}
      </Checkbox>
    );
  }
  return (
    <AdminDialog
      open
      title={result ? "核对一键配置" : "粘贴 JD 一键配置"}
      onClose={close}
      loading={writing}
      confirmLoading={reading}
      onConfirm={result ? confirm : readJD}
      confirmText={result ? (isNew ? "新建岗位并保存" : "填入草稿") : reading ? "正在识别…" : "一键识别"}
      cancelText={result ? "取消" : "先手动填"}
      confirmDisabled={result ? blocked : locked || !jd.trim()}
      extraActions={
        result ? (
          <Button
            type="text"
            disabled={writing}
            onClick={() => {
              setResult(undefined);
              setError("");
            }}
          >
            返回修改 JD
          </Button>
        ) : undefined
      }
    >
      <div className={styles.jd}>
        {!result ? (
          <>
            {jobs.length > 0 && (
              <Select
                aria-label="要配置的岗位"
                showSearch={{ optionFilterProp: "label" }}
                disabled={reading}
                value={job?.id}
                allowClear
                placeholder="按 JD 匹配已有岗位，也可手动选择"
                options={options}
                onChange={(id) => {
                  if (jd === initial?.position_description) setJD("");
                  selectTarget(id || "");
                }}
              />
            )}
            <strong>岗位 JD</strong>
            <Input.TextArea
              aria-label="粘贴岗位 JD"
              disabled={reading}
              placeholder={replyJDPlaceholder}
              rows={9}
              maxLength={20000}
              value={jd}
              onChange={(e) => setJD(e.target.value)}
            />
            <small>我会整理岗位名称、常见问答、待确认点和公司资料，已有内容会保留。</small>
            <small>{replyJDHint} 识别会使用 AI，可能产生费用。</small>
          </>
        ) : (
          <>
            <strong>配置到哪个岗位？</strong>
            <Select
              aria-label="核对岗位"
              disabled={writing}
              showSearch={{ optionFilterProp: "label" }}
              placeholder="请选择已有岗位，或新建岗位"
              value={target || undefined}
              options={[...options, { value: fresh, label: "＋ 新建岗位" }]}
              onChange={(id) => selectTarget(id, result)}
            />
            {!target && (
              <small>
                {result.name
                  ? "识别到「" + result.name + "」，请核对岗位后再填写。"
                  : "没找到岗位名称，请选择已有岗位或新建。"}
              </small>
            )}
            {isNew && (
              <>
                <div className={styles.jdLine}>
                  <Select
                    aria-label="新岗位平台"
                    disabled={writing}
                    value={platform}
                    options={platforms}
                    onChange={setPlatform}
                  />
                  <Input
                    aria-label="岗位名称"
                    disabled={writing}
                    value={name}
                    maxLength={200}
                    placeholder="请填写岗位名称"
                    onChange={(e) => setName(e.target.value)}
                  />
                </div>
                {matches.length > 0 && (
                  <Alert type="warning" title="该平台已有同名岗位，请在上方选择已有岗位。" />
                )}
                {dirty && <Alert type="warning" title="还有草稿没保存，请先保存再新建岗位。" />}
              </>
            )}
            {!!target && (
              <>
                {keepJD && (
                  <Checkbox checked={replace} disabled={writing} onChange={(e) => setReplace(e.target.checked)}>
                    用这份 JD 替换原岗位 JD
                  </Checkbox>
                )}
                <strong>所属公司</strong>
                {linked ? (
                  <span>{profile?.name || "请先核对公司资料"}</span>
                ) : (
                  <Select
                    aria-label="选择所属公司"
                    showSearch={{ optionFilterProp: "label" }}
                    disabled={writing}
                    value={companyID || undefined}
                    placeholder="选择已有公司，或新增公司"
                    onChange={setCompany}
                    options={[
                      ...companies.map((c) => ({ value: c.id, label: c.name })),
                      { value: fresh, label: "＋ 新增公司" },
                    ]}
                  />
                )}
                {newCompany && (
                  <Input
                    aria-label="新公司名称"
                    disabled={writing}
                    maxLength={100}
                    placeholder="请填写公司名称"
                    value={newName}
                    onChange={(e) => setNewName(e.target.value)}
                  />
                )}
                {companyConflict && <small>这家公司已有档案，请直接选择已有公司。</small>}
                {otherCompany && (
                  <Alert
                    type="warning"
                    title={"JD 中的公司是「" + result.company.name + "」，请核对岗位。不会写入这家公司的资料。"}
                  />
                )}
                {companyRows.length > 0 && <small>以下资料同公司岗位共用，只补空白项。</small>}
                {companyRows.map(([key, label]) => choice(key, label, result.company[key]!))}
                <strong>常见问答 · 可补 {answers.length} 项</strong>
                {answers.map(([key, label]) => choice(key, label, result.faq_answers[key]))}
                <strong>待确认点 · 可补 {conditions.length} 项</strong>
                {conditions.map((c) =>
                  choice(
                    "point:" + c.content,
                    { required: "必须满足", confirm: "需要确认", bonus: "加分项" }[c.type],
                    c.content,
                  ),
                )}
                <small>
                  {isNew
                    ? "保存后可继续补充，不会自动打招呼或回复。"
                    : "只补这个岗位的空白项，回到页面保存后生效。"}
                </small>
              </>
            )}
          </>
        )}
        {error && <Alert type="error" title={error} />}
      </div>
    </AdminDialog>
  );
}
