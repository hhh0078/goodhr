/** 本文件让自动回复工作台和岗位高级设置共用同一个 AI 备注输入框。 */
"use client";

import { Input } from "antd";

/** ReplyAINote 仅修改当前岗位的草稿，不会把备注作为对外岗位说明保存。 */
export default function ReplyAINote({ value, onChange }: { value?: string; onChange: (note: string) => void }) {
  return (
    <label>
      <span><strong>AI 备注</strong> <small>仅供本岗位 AI 参考</small></span>
      <Input.TextArea
        aria-label="AI 备注"
        autoSize={{ minRows: 3, maxRows: 8 }}
        maxLength={2000}
        value={value ?? ""}
        onChange={(event) => onChange(event.target.value)}
        placeholder="想对 AI 说什么，都可以写在这里。比如开头叫「亲」、语气温和、优先索要简历或引导交换微信。也可以留下微信号，写清什么时候可以告诉候选人。"
      />
    </label>
  );
}
