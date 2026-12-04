/** 本文件按父资料权限展示迁移原始资料、历史备注与私有附件，不把外链交给服务器抓取。 */
"use client";
import { Alert, Button, Collapse, Descriptions, Flex, Typography } from "antd";
import { useEffect, useState, useRef } from "react";
import { CLOUD_API_BASE, cloudRequest, getToken } from "@/lib/admin-api";
type FileLink = {id:string;download_url:string;payload:{name?:string;usage?:string;externalUrl?:string}};
const labels:Record<string,string>={name:"名称",title:"岗位",source:"原来源渠道",status:"原业务状态",overview:"项目概述",remark:"原备注",description:"岗位职责",requirement:"任职要求",city:"城市",department:"部门",salaryMin:"最低年薪（万元）",salaryMax:"最高年薪（万元）",headcount:"招聘人数",education:"学历",experience:"经验",contacts:"联系人",tags:"原技能标签",color:"标签颜色",sortOrder:"原顺序"};

/** GoodTalentDetails 在父资料打开时核对迁入补充，既有复用记录也能看附件，普通来源不显示空面板。 */
export default function GoodTalentDetails({kind,id}:{kind:string;id:string}) {
 const generation=useRef(0);const [dataKey,setDataKey]=useState("");
 const [data,setData]=useState<{sources:Record<string,unknown>[];files:FileLink[];notes?:Record<string,unknown>[]}|null>(null);const [error,setError]=useState("");const [busy,setBusy]=useState("");
 useEffect(()=>{setData(null);setError("");void load();return()=>{generation.current+=1;};},[kind,id]);
 /** load 由明确展开动作读取当前实体补充资料，拒绝把失败显示为空。 */
 async function load(){const current=++generation.current;try{const result=await cloudRequest(`/api/integrations/goodtalent/v1/records/${kind}/${encodeURIComponent(id)}`);if(current!==generation.current)return;setData(result.data);setDataKey(kind+":"+id);setError("");}catch(cause){if(current!==generation.current)return;setDataKey(kind+":"+id);setError(cause instanceof Error?cause.message:"迁移资料暂时没读出来");}}

 /** download 通过当前Bearer读取私有文件，临时对象地址用完立即释放。 */
 async function download(file:FileLink){setBusy(file.id);try{const response=await fetch(CLOUD_API_BASE+file.download_url,{headers:{Authorization:`Bearer ${getToken()}`}});if(!response.ok)throw new Error("附件暂时没下载成功，请稍后重试");const blob=await response.blob();const url=URL.createObjectURL(blob);const link=document.createElement("a");link.href=url;link.download=file.payload.name||"迁移附件";link.click();setTimeout(()=>URL.revokeObjectURL(url),1000);}catch(cause){setError(cause instanceof Error?cause.message:"附件没下载成功");}finally{setBusy("");}}
 if(dataKey!==kind+":"+id||(!data&&!error)||(data&&!data.sources.length&&!data.files.length&&!data.notes?.length))return null;
 return <Collapse style={{marginTop:12}} items={[{key:"source",label:"GoodTalent 原资料与附件",children:<Flex vertical gap={12}>
  {error?<Alert type="error" title={error} action={<Button onClick={()=>void load()}>重试</Button>}/>:null}
  {!data&&!error?<Typography.Text type="secondary">正在读取原资料……</Typography.Text>:null}
  {data?.sources.map((source,index)=><Descriptions key={index} column={1} size="small" items={Object.entries(source).filter(([key,value])=>labels[key]&&value!==""&&value!=null&&(!Array.isArray(value)||value.length>0)).map(([key,value])=>({key,label:labels[key],children:<Typography.Paragraph style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere",margin:0}}>{formatSourceValue(value)}</Typography.Paragraph>}))}/>)}
  {data?.notes?.map((note,index)=><div key={index}><Typography.Text type="secondary">{String(note.author_name||"历史成员")} · {String(note.occurred_at||"")}</Typography.Text><Typography.Paragraph style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{String(note.content||"")}</Typography.Paragraph></div>)}
  {data?.files.map(file=>file.payload.externalUrl?<a key={file.id} href={/^https?:\/\//i.test(file.payload.externalUrl)?file.payload.externalUrl:undefined} target="_blank" rel="noopener noreferrer">{file.payload.name||"外链资料"}（外链）</a>:<Button key={file.id} loading={busy===file.id} onClick={()=>void download(file)}>{file.payload.name||({resume:"简历附件",avatar:"头像",material:"材料",recommendation_document:"推荐稿"} as Record<string,string>)[file.payload.usage||""]||"下载附件"}</Button>)}
  {data&&!data.sources.length&&!data.files.length?<Typography.Text type="secondary">这份资料没有 GoodTalent 迁移补充。</Typography.Text>:null}
 </Flex>}]} />;
}

/** formatSourceValue 将业务联系人与材料名称按普通文案展示，避免把JSON结构交给HR阅读。 */
function formatSourceValue(value:unknown):string {
 if(Array.isArray(value))return value.map(formatSourceValue).filter(Boolean).join("\n");
 if(value&&typeof value==="object")return Object.entries(value).filter(([key,v])=>v!=null&&v!==""&&!['id','uid','tenantId'].includes(key)).map(([key,v])=>`${({name:'姓名',phone:'电话',email:'邮箱',position:'职务',url:'链接'} as Record<string,string>)[key]||labels[key]||key}：${formatSourceValue(v)}`).join(" · ");
 return value==null?"":String(value);
}
