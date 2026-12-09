/** 本文件展示GoodTalent迁移的目标授权、数据库实际进度与安全撤回结果，不在浏览器保存集成密钥。 */
"use client";
import { Alert, Button, Flex, Popconfirm, Progress, Table, Typography } from "antd";
import { useParams } from "next/navigation";
import { useEffect, useState } from "react";
import { cloudRequest } from "@/lib/admin-api";
import { SectionPanel } from "@/components/admin/AdminUI";

type Count = { expected: number; received: number; created: number; reused: number; overwritten?: number; failed: number };
type Batch = { batch_id: string; candidate_phone_conflict_policy?: "manual"|"overwrite"|"skip"; target_email: string; status: string; counts: Record<string, Count>; files: { expected: number; verified: number }; message?: string; rollback: { deleted: number; restored?: number; preserved_conflicts: number }; conflicts?: { entity_type: string; source_id: string; message: string }[] };
const states: Record<string,string> = { awaiting_approval:"等接收管理员确认", uploading:"正在接收", validating:"正在核对", needs_resolution:"有重复或缺失项待处理", ready:"核对通过，等待导入", importing:"正在写入", completed:"迁移完成", partial_failed:"部分资料没写成功", rolling_back:"正在撤回本批迁移", rolled_back:"本批迁移已撤回", rollback_conflict:"已撤回，部分后来使用的资料保留" };
const names: Record<string,string> = { user_snapshots:"历史成员", pipeline_nodes:"推进节点", customers:"客户", projects:"独立项目", jobs:"岗位", candidates:"简历", labels:"团队标签", label_assignments:"标签关联", notes:"备注", recommendations:"推荐", recommendation_events:"跟进历史", files:"文件资料", file_links:"文件关联", recommendation_documents:"推荐稿" };

/** MigrationApprovalPage 轮询服务器真实回执；授权与撤回均由当前登录团队管理员决定。 */
export default function MigrationApprovalPage() {
 const { id } = useParams<{id:string}>(); const [batch,setBatch]=useState<Batch|null>(null); const [error,setError]=useState(""); const [busy,setBusy]=useState(false);
 useEffect(()=>{let active=true;let timer:ReturnType<typeof setTimeout>;
  /** poll 仅在上轮结束后继续读取，页面离开后停止更新。 */
  async function poll(){try{const result=await cloudRequest(`/api/integrations/goodtalent/v1/batches/${encodeURIComponent(id)}`);if(active){setBatch(result.data);setError("");}}catch(cause){if(active)setError(cause instanceof Error?cause.message:"进度暂时没读出来");}finally{if(active)timer=setTimeout(poll,2000);}}
  void poll();return()=>{active=false;clearTimeout(timer);};
 },[id]);
 /** act 提交明确授权动作，失败保留实际进度供继续处理。 */
 async function act(action:string){setBusy(true);try{const result=await cloudRequest(`/api/integrations/goodtalent/v1/batches/${encodeURIComponent(id)}/${action}`,{method:"POST",body:{}});setBatch(result.data);setError("");}catch(cause){setError(cause instanceof Error?cause.message:"这一步没完成，请再试一次");}finally{setBusy(false);}}
 const counts=Object.entries(batch?.counts||{}).map(([type,value])=>({type,...value}));const expected=counts.reduce((sum,item)=>sum+item.expected,0);const committed=counts.reduce((sum,item)=>sum+item.created+item.reused+(item.overwritten||0),0);
 return <SectionPanel><Flex vertical gap={12}>
  <Typography.Title level={4}>接收 GoodTalent 资料</Typography.Title>
  {error?<Alert type="error" title={error}/>:null}
  {batch?<><Typography.Text>接收账号：{batch.target_email}</Typography.Text><Alert type={batch.status==="completed"?"success":batch.status==="partial_failed"||batch.status==="rollback_conflict"?"warning":"info"} title={states[batch.status]||batch.status} description={batch.message||undefined}/>
  <Typography.Text>手机号重复：{batch.candidate_phone_conflict_policy==="overwrite"?"覆盖已有简历字段":batch.candidate_phone_conflict_policy==="skip"?"跳过并关联已有简历":"逐条确认（旧批次）"}。原有备注、推荐和附件保留。</Typography.Text>
  <Progress percent={expected?Math.floor(committed/expected*100):0} format={()=>`${committed} / ${expected}`}/><Typography.Text type="secondary">附件已核验 {batch.files.verified} / {batch.files.expected}，撤回新增 {batch.rollback.deleted}，恢复覆盖 {batch.rollback.restored||0}，保护保留 {batch.rollback.preserved_conflicts}。</Typography.Text>
  <Flex gap={8} wrap>{batch.status==="awaiting_approval"?<Button type="primary" loading={busy} onClick={()=>void act("approve")}>确认接收到当前团队</Button>:null}
  {!['awaiting_approval','rolled_back','rolling_back'].includes(batch.status)?<Popconfirm title="撤回本批迁移？" description="本批新增会删除，覆盖字段会恢复；后来编辑或使用的资料会保留并提示。" onConfirm={()=>act("rollback")} okText="撤回本批" cancelText="先不撤回"><Button danger loading={busy}>撤回本批迁移</Button></Popconfirm>:null}</Flex>
  <Table rowKey="type" size="small" pagination={false} dataSource={counts} scroll={{x:640}} columns={[{title:"资料",dataIndex:"type",render:(type:string)=>names[type]||type},{title:"清单",dataIndex:"expected"},{title:"已接收",dataIndex:"received"},{title:"新增",dataIndex:"created"},{title:"复用",dataIndex:"reused"},{title:"覆盖",dataIndex:"overwritten",render:(value?:number)=>value||0},{title:"失败",dataIndex:"failed"}]}/>
  {batch.conflicts?.length?<Table rowKey={item=>item.entity_type+item.source_id} size="small" pagination={{pageSize:10}} dataSource={batch.conflicts} columns={[{title:"资料",dataIndex:"entity_type",render:(type:string)=>names[type]||type},{title:"来源编号",dataIndex:"source_id"},{title:"需要核对",dataIndex:"message"}]}/>:null}</>:<Typography.Text>正在读取迁移进度……</Typography.Text>}
 </Flex></SectionPanel>;
}
