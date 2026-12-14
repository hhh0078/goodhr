/** 本文件兼容旧后台入口，保留本地程序连接端口、邀请参数和页内锚点。 */
"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";

/** AdminHome 将历史书签替换为岗位管理地址，返回时不再绕回旧入口。 */
export default function AdminHome() {
  const router = useRouter();
  useEffect(() => {
    router.replace(`/admin/positions${window.location.search}${window.location.hash}`);
  }, [router]);
  return null;
}
