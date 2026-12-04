/** 本文件展示独立项目资料和材料，项目不强制绑定客户或岗位。 */
"use client";
import { Alert, Button, Input, Table, Typography } from "antd";
import { useEffect, useState } from "react";
import { cloudRequest } from "@/lib/admin-api";
import AdminDialog from "@/components/admin/AdminDialog";
import { SectionPanel } from "@/components/admin/AdminUI";
import GoodTalentDetails from "@/components/admin/GoodTalentDetails";
type Project={id:string;name:string;overview:string;owner_email:string};
/** ProjectsPage 提供独立项目的检索与完整资料查看，缺失数据不会显示为成功空列表。 */
export default function ProjectsPage(){const [items,setItems]=useState<Project[]>([]);const [query,setQuery]=useState("");const [error,setError]=useState("");const [loading,setLoading]=useState(true);const [total,setTotal]=useState(0);const [page,setPage]=useState(1);const [selected,setSelected]=useState<Project|null>(null);
 useEffect(()=>{let active=true;setLoading(true);
  /** load 读取当前权限内项目，组件离开后丢弃过时响应。 */
  async function load(){try{const result=await cloudRequest(`/api/headhunter/projects?page=${page}&page_size=20&q=${encodeURIComponent(query)}`);if(active){setItems(result.data.items);setTotal(result.data.total);}}catch(cause){if(active)setError(cause instanceof Error?cause.message:"项目暂时没读出来");}finally{if(active)setLoading(false);}}
  void load();return()=>{active=false;};
 },[page,query]);
 return <SectionPanel>{error?<Alert type="error" title={error}/>:null}<div className="goodhr-compact-toolbar" style={{marginBottom:12}}><Input.Search aria-label="搜索独立项目" placeholder="搜索项目名称或概述" value={query} onChange={event=>{setQuery(event.target.value);setPage(1);}} style={{maxWidth:320}}/></div>
 <Table<Project> rowKey="id" loading={loading} dataSource={items} pagination={{pageSize:20,current:page,total,onChange:setPage,className:"goodhr-table-pagination"}} scroll={{x:620}} columns={[{title:"项目",dataIndex:"name",render:(name:string,item:Project)=><Button type="link" onClick={()=>setSelected(item)}>{name}</Button>},{title:"概述",dataIndex:"overview",ellipsis:true},{title:"负责人",dataIndex:"owner_email"}]}/>
 <AdminDialog open={Boolean(selected)} title={selected?.name||"项目资料"} maxWidth="md" onClose={()=>setSelected(null)} cancelText="关闭">{selected?<><Typography.Paragraph style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{selected.overview||"暂时没有项目概述"}</Typography.Paragraph><GoodTalentDetails kind="projects" id={selected.id}/></>:null}</AdminDialog></SectionPanel>;
}
