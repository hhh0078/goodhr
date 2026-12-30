/** 本文件复用网站的 GoodHR 标志，供两个自动回复对话入口使用。 */
import desk from "./reply-desk.module.css";

/** ReplyLogo 用固定尺寸显示原色标志，名称由相邻标题提供。 */
export function ReplyLogo({ size = 32 }: { size?: number }) {
  return <img alt="" src="/brand/goodhr-logo-transparent-512.png" className={desk.avatar} width={size} height={size} />;
}
