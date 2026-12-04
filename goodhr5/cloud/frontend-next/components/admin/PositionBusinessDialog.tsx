/** 本文件直接编辑既有岗位的客户和业务JD，迁入岗位完成平台配置前禁止自动运行。 */
"use client";
import { Alert, Button, Flex, Form, Input, InputNumber, Select } from "antd";
import { useEffect, useState } from "react";
import AdminDialog from "./AdminDialog";
import GoodTalentDetails from "./GoodTalentDetails";
import { cloudRequest } from "@/lib/admin-api";
import { loadHeadhunterCustomers } from "@/lib/headhunter-api";
type Business=Record<string,unknown>;

/** PositionBusinessDialog 保存真实岗位关系，旧客户岗位只保留兼容入口，不再新建一套业务主体。 */
export default function PositionBusinessDialog({id,onClose,onSaved}:{id:string;onClose:()=>void;onSaved:()=>void}) {
 const [form]=Form.useForm();const [customers,setCustomers]=useState<{id:string;name:string}[]>([]);const [original,setOriginal]=useState<Business>({});const [configured,setConfigured]=useState(true);const [error,setError]=useState("");const [busy,setBusy]=useState(false);const [loaded,setLoaded]=useState(false);
 useEffect(()=>{let active=true;setLoaded(false);setError("");
  /** load 共同读取岗位与本团队客户，失败时禁止提交缺失草稿。 */
  async function load(){try{const [result,items]=await Promise.all([cloudRequest(`/api/positions-business/${encodeURIComponent(id)}`),loadHeadhunterCustomers()]);if(!active)return;const data=result.data;setCustomers(items);setOriginal(data.business_config||{});setConfigured(data.automation_configured);form.setFieldsValue({...data.business_config,customer_id:data.customer_id||undefined});setLoaded(true);}catch(cause){if(active)setError(cause instanceof Error?cause.message:"岗位资料暂时没读出来");}}
  void load();return()=>{active=false;};
 },[id,form]);
 /** save 合并本次表单字段，保留未编辑的来源业务字段。 */
 async function save(complete=false){if(!loaded||busy)return;setBusy(true);try{const values=await form.validateFields();const {customer_id,...business}=values;await cloudRequest(`/api/positions-business/${encodeURIComponent(id)}`,{method:"PATCH",body:{customer_id:customer_id||"",business_config:{...original,...business},...(complete?{automation_configured:true}:{})}});onSaved();onClose();}catch(cause){setError(cause instanceof Error?cause.message:"这次没保存完整，请核对后重试");}finally{setBusy(false);}}
 return <AdminDialog open title="岗位与客户资料" maxWidth="md" onClose={onClose} onConfirm={()=>void save()} confirmText="保存资料" loading={busy}>
  <Flex vertical gap={12}>{error?<Alert type="error" title={error}/>:null}{!configured?<Alert type="info" title="这是业务岗位，资料和推荐照常使用。" description="需要自动招聘时，先在岗位编辑里选择平台、登录对应账号，再确认配置。"/>:null}
  <Form form={form} layout="vertical" disabled={!loaded||busy}>
   <Form.Item name="customer_id" label="关联客户"><Select allowClear showSearch optionFilterProp="label" options={customers.map(item=>({value:item.id,label:item.name}))} placeholder="可留空"/></Form.Item>
   <Flex gap={8} wrap><Form.Item name="city" label="城市"><Input/></Form.Item><Form.Item name="department" label="部门"><Input/></Form.Item><Form.Item name="headcount" label="人数"><InputNumber min={0}/></Form.Item></Flex>
   <Flex gap={8} wrap><Form.Item name="salaryMin" label="最低年薪（万元）"><InputNumber min={0}/></Form.Item><Form.Item name="salaryMax" label="最高年薪（万元）"><InputNumber min={0}/></Form.Item><Form.Item name="status" label="原业务状态"><Select options={['open','paused','closed'].map(value=>({value,label:({open:'招聘中',paused:'暂停',closed:'关闭'} as Record<string,string>)[value]}))}/></Form.Item></Flex>
   <Form.Item name="education" label="学历"><Input/></Form.Item><Form.Item name="experience" label="经验"><Input/></Form.Item><Form.Item name="description" label="岗位职责"><Input.TextArea autoSize={{minRows:3,maxRows:12}}/></Form.Item><Form.Item name="requirement" label="任职要求"><Input.TextArea autoSize={{minRows:3,maxRows:12}}/></Form.Item><Form.Item name="remark" label="备注"><Input.TextArea autoSize={{minRows:2,maxRows:8}}/></Form.Item>
  </Form>
  {!configured?<Button disabled={!loaded} loading={busy} onClick={()=>void save(true)}>我已配置平台和账号</Button>:null}<GoodTalentDetails kind="jobs" id={id}/>
  <a href="/admin/headhunter/jobs">查看历史客户岗位</a>
  </Flex>
 </AdminDialog>;
}
