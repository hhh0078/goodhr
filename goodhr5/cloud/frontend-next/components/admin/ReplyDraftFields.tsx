/** 本文件为手动编辑提供公司、沟通话术和单岗筛选条件表单，只修改外层工作台草稿。 */
"use client";
import { Button, Input, InputNumber, Select, Switch } from "antd";
import { DeleteOutlined, PlusOutlined } from "@ant-design/icons";
import { emptyCompanyProfile, type CompanyProfile, type PositionReplyCondition } from "@/lib/auto-reply";
import type { ReplyJob, ReplyLibrary, ReplySettings } from "@/lib/reply-workspace";
import PositionReplyConditions from "./PositionReplyConditions";
import PositionReplyPhrases from "./PositionReplyPhrases";
import desk from "./reply-desk.module.css";

type CompanyProps = {
  rows: CompanyProfile[];
  id: string;
  canDelete: boolean;
  inUse: boolean;
  change: (rows: CompanyProfile[], id: string) => void;
};
const fields = [
  ["name", "公司名称"],
  ["address", "公司地址"],
  ["contact", "公开联系方式"],
  ["overview", "公司简介"],
  ["extra_info", "补充信息"],
] as const;

/** ReplyCompanyFields 新档案使用临时编号；删除只做标记，外层保存时再次确认。 */
export function ReplyCompanyFields({ rows, id, canDelete, inUse, change }: CompanyProps) {
  const record = rows.find((c) => c.id === id);
  /** add 将新公司留在草稿中，允许先填资料再分配岗位。 */
  function add() {
    const next = { ...emptyCompanyProfile(), id: "new_" + crypto.randomUUID() };
    change([...rows, next], next.id);
  }
  return (
    <div className={desk.fields}>
      <div className={desk.row}>
        <strong>公司资料</strong>
        <Button icon={<PlusOutlined />} disabled={rows.some((c) => !c.name.trim())} onClick={add}>
          新增公司
        </Button>
      </div>
      <small>同一家公司下的岗位共用这些资料。请只填可以告诉候选人的信息。</small>
      {record && (
        <>
          {fields.map(([key, label]) => (
            <label key={key}>
              {label}
              <Input.TextArea
                aria-label={label}
                autoSize={{ minRows: key === "overview" || key === "extra_info" ? 3 : 1, maxRows: 8 }}
                placeholder={key === "name" ? "请输入公司名称" : "选填"}
                maxLength={key === "name" ? 100 : 10000}
                value={record[key]}
                onChange={(e) =>
                  change(
                    rows.map((c) => (c.id === id ? { ...c, [key]: e.target.value } : c)),
                    id,
                  )
                }
              />
            </label>
          ))}
          {(canDelete || id.startsWith("new_")) && (
            <div className={desk.row}>
              <Button
                danger
                disabled={inUse}
                onClick={() => {
                  const next = rows.filter((c) => c.id !== id);
                  change(next, next[0]?.id || "");
                }}
              >
                删除公司档案
              </Button>
              {inUse && <small>有岗位在使用这份资料</small>}
            </div>
          )}
        </>
      )}
    </div>
  );
}

type JobProps = {
  job: ReplyJob;
  library: ReplyLibrary;
  companies: CompanyProfile[];
  phrases: boolean;
  change: (job: ReplyJob) => void;
  bind: (id: string) => void;
};

/** ReplyJobFields 复用场景话术与推荐条件组件，停用的条件也能直接修改和删除。 */
export function ReplyJobFields({ job, library, companies, phrases, change, bind }: JobProps) {
  const settings = job.settings!;
  const { conditions } = settings;
  /** patch 保持列表摘要和对外岗位说明一致。 */
  function patch(fields: Partial<ReplySettings>) {
    const next = { ...settings, ...fields };
    change({ ...job, settings: next, position_description: next.position_description });
  }
  /** edit 更新一条条件并保留原始编号。 */
  function edit(index: number, fields: Partial<PositionReplyCondition>) {
    patch({ conditions: conditions.map((row, i) => (i === index ? { ...row, ...fields } : row)) });
  }
  if (phrases)
    return (
      <div className={desk.fields}>
        <PositionReplyPhrases
          expanded
          config={{
            ...settings,
            position_id: job.id,
            enabled: job.enabled,
            company_profile_id: job.company_profile_id,
            version: job.version,
            default_phrases: library.phrases.filter((p) => !p.deleted),
            condition_options: library.condition_options,
            resume_request_message: "",
          }}
          onLegacyChange={() => {}}
          onChange={(phrase_overrides) => patch({ phrase_overrides })}
        />
      </div>
    );
  return (
    <div className={desk.fields}>
      <label>
        所属公司
        <Select
          aria-label="更换所属公司"
          placeholder="选择公司"
          value={job.company_profile_id || undefined}
          options={companies.map((c) => ({ value: c.id, label: c.name }))}
          onChange={bind}
        />
      </label>
      <label>
        对外岗位说明
        <Input.TextArea
          aria-label="对外岗位说明"
          value={settings.position_description}
          onChange={(e) => patch({ position_description: e.target.value })}
          maxLength={20000}
          autoSize={{ minRows: 3, maxRows: 9 }}
          placeholder="只填写可以告诉候选人的岗位信息"
        />
      </label>
      <div className={desk.numbers}>
        <label>
          检查间隔（秒）
          <InputNumber
            aria-label="检查间隔"
            min={1}
            max={300}
            precision={0}
            value={settings.poll_interval_seconds}
            onChange={(n) => n && patch({ poll_interval_seconds: n })}
          />
        </label>
        <label>
          每次最多处理的会话数
          <InputNumber
            aria-label="会话数"
            min={1}
            max={20}
            precision={0}
            value={settings.max_threads_per_checkpoint}
            onChange={(n) => n && patch({ max_threads_per_checkpoint: n })}
          />
        </label>
      </div>
      <PositionReplyConditions
        editable
        positionID={job.id}
        requirement={job.requirement || ""}
        description={settings.position_description}
        conditions={conditions}
        presets={library.condition_options || []}
        onChange={(next) => patch({ conditions: next })}
      />
      {conditions.map((c, i) => (
        <div key={c.id || i} className={desk.condition}>
          <Switch
            size="small"
            aria-label={"启用条件 " + (i + 1)}
            checked={c.enabled}
            onChange={(enabled) => edit(i, { enabled })}
          />
          <Input.TextArea
            aria-label={"条件内容 " + (i + 1)}
            autoSize
            maxLength={1000}
            value={c.content}
            placeholder="例如，能接受出差"
            onChange={(e) => edit(i, { content: e.target.value })}
          />
          <Select
            aria-label={"条件类型 " + (i + 1)}
            value={c.type}
            onChange={(type) => edit(i, { type })}
            options={[
              { value: "required", label: "必须满足" },
              { value: "confirm", label: "需要确认" },
              { value: "bonus", label: "加分项" },
            ]}
          />
          <Button
            type="text"
            aria-label={"删除条件 " + (i + 1)}
            icon={<DeleteOutlined />}
            onClick={() => patch({ conditions: conditions.filter((_, idx) => idx !== i) })}
          />
        </div>
      ))}
      <Button
        icon={<PlusOutlined />}
        onClick={() =>
          patch({
            conditions: [
              ...conditions,
              { type: "confirm", content: "", sort_order: conditions.length, enabled: true, id: "" },
            ],
          })
        }
      >
        自定义条件
      </Button>
    </div>
  );
}
