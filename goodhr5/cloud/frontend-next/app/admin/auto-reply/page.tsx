/** 本页集中管理自动回复岗位、公开问答、待补充、提醒邮箱和运行记录。 */
"use client";
import { AutoReplyGlobalControl } from "@/components/admin/AutoReplyControls";

/** AutoReplyPage 使用与岗位管理相同的运行控制和确认流程。 */
export default function AutoReplyPage() {
  return <AutoReplyGlobalControl standalone />;
}
