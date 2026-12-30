/** 本文件展示已补到岗位的公开事实，仅在本人明确选择后复用到同公司岗位。 */
"use client";
import { Alert, Button, Checkbox, Empty, Spin } from "antd";
import { useEffect, useState, useRef } from "react";
import { cloudRequest } from "@/lib/admin-api";
import { platformLabels, type ReplyJob } from "@/lib/reply-workspace";
import { useAdmin } from "./AdminApp";
import AdminDialog from "./AdminDialog";
import styles from "./reply-workspace.module.css";

type Fact = {
  id: string;
  position_id: string;
  position_name: string;
  company_profile_id: string;
  version: number;
  fact: string;
};

/** ReplySupplements 限制在同公司且未含原文的岗位，默认保持原岗位独享。 */
export default function ReplySupplements({
  jobs,
  refresh,
  locked,
}: {
  jobs: ReplyJob[];
  refresh: () => void;
  locked: boolean;
}) {
  const { notify } = useAdmin();
  const [facts, setFacts] = useState<Fact[] | null>(null);
  const [fact, setFact] = useState<Fact>();
  const [targets, setTargets] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  useEffect(() => {
    let active = true;
    setError("");
    cloudRequest("/api/auto-reply/supplements")
      .then((data) => {
        if (active) setFacts(data.items || []);
      })
      .catch(() => {
        if (active) setError("已补充的答案暂时没读出来。");
      });
    return () => {
      active = false;
    };
  }, [retry]);
  const eligible = jobs.filter(
    (j) =>
      fact &&
      j.company_profile_id === fact.company_profile_id &&
      j.id !== fact.position_id &&
      !j.position_description.split("\n").includes(fact.fact),
  );
  /** copy 只提交选中的目标及其版本，已核实的正文由服务器读取。 */
  async function copy() {
    if (!fact || !targets.length || locked || pending.current) return;
    pending.current = true;
    setBusy(true);
    try {
      await cloudRequest("/api/auto-reply/supplements", {
        method: "POST",
        body: {
          id: fact.id,
          version: fact.version,
          targets: eligible.filter((j) => targets.includes(j.id)).map(({ id, version }) => ({ id, version })),
        },
      });
      setFact(undefined);
      notify("已加到所选岗位的对外说明里。", "success");
      refresh();
    } catch (cause) {
      notify(cause instanceof Error ? cause.message : "没有复用成功，请重新核对岗位。", "error");
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <div className={styles.section}>
      <div>
        <h3>已补充的答案</h3>
        <p>这里保留最近 100 条可复用的补充，包括邮件里的答复。默认只用于原岗位。</p>
      </div>
      {locked && <Alert type="info" title="请先保存设置或停止运行，再复用答案。" />}
      {error ? (
        <Alert title={error} action={<Button onClick={() => setRetry((n) => n + 1)}>重试</Button>} />
      ) : !facts ? (
        <Spin />
      ) : !facts.length ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="还没有可复用的补充。" />
      ) : (
        facts.map((f) => (
          <div key={f.id} className={styles.fact}>
            <div>
              <p>{f.position_name}</p>
              {f.fact}
            </div>
            <Button
              disabled={locked}
              onClick={() => {
                setFact(f);
                setTargets([]);
              }}
            >
              复用到其他岗位
            </Button>
          </div>
        ))
      )}
      <AdminDialog
        open={!!fact}
        title="复用到同公司岗位"
        confirmText={"添加到 " + targets.length + " 个岗位"}
        confirmDisabled={!targets.length || locked}
        loading={busy}
        onClose={() => setFact(undefined)}
        onConfirm={() => void copy()}
      >
        <div className={styles.stack}>
          <strong>{fact?.fact}</strong>
          <p>将追加到对外岗位说明。请确认与这些岗位的原有安排一致，不会开启岗位或发消息。</p>
          {eligible.length ? (
            eligible.map((j) => (
              <Checkbox
                key={j.id}
                checked={targets.includes(j.id)}
                onChange={(e) =>
                  setTargets(e.target.checked ? [...targets, j.id] : targets.filter((id) => id !== j.id))
                }
              >
                {j.name} · {platformLabels[j.platform_id]}
              </Checkbox>
            ))
          ) : (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="没有能添加的岗位。请检查公司归属，已添加过的岗位会自动跳过。"
            />
          )}
        </div>
      </AdminDialog>
    </div>
  );
}
