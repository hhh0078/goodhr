/** 本文件提供本人及超级管理员的 AI 余额流水页面。 */
"use client";
import { useSearchParams } from "next/navigation";
import { PageHeader, SectionPanel } from "@/components/admin/AdminUI";
import { useAdmin } from "@/components/admin/AdminApp";
import AIWalletRecords from "@/components/payment/AIWalletRecords";

/** AIRecordsPage 保留原有账单路由和超级管理员的指定账号入口。 */
export default function AIRecordsPage() {
  const { user } = useAdmin();
  const params = useSearchParams();
  const email = user?.role === "super_admin" ? params.get("email")?.trim() : undefined;
  return <>
    <PageHeader title={email ? "AI 使用记录" : "我的 AI 使用记录"}
      description={email ? `正在查看 ${email} 的内置 AI 余额流水。` : "这里记录内置 AI 的充值、赠送、调整和调用扣费。"} />
    <SectionPanel>
      <AIWalletRecords key={email || "self"} email={email} />
    </SectionPanel>
  </>;
}
