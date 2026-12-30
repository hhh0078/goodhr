/** 本文件共用设置助手和测试回答的输入框、发送及中止控件，不共享两处会话状态。 */
"use client";

import { ArrowUpOutlined } from "@ant-design/icons";
import { Button, Input } from "antd";
import desk from "./reply-desk.module.css";

type Props = {
  label: string;
  sendLabel: string;
  placeholder: string;
  value: string;
  maxLength: number;
  locked: boolean;
  pending: boolean;
  change: (value: string) => void;
  submit: () => void;
  stop: () => void;
};

/** ReplyComposer 输入法确认时不发送，Shift + Enter 可以换行。 */
export function ReplyComposer({ label, sendLabel, placeholder, value, maxLength, locked, pending, change, submit, stop }: Props) {
  return (
    <div className={desk.compose}>
      <Input.TextArea
        aria-label={label}
        variant="borderless"
        placeholder={placeholder}
        disabled={locked}
        maxLength={maxLength}
        autoSize={{ minRows: 1, maxRows: 5 }}
        value={value}
        onChange={(e) => change(e.target.value)}
        onPressEnter={(e) => {
          if (!e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (!locked && !pending && value.trim()) submit();
          }
        }}
      />
      <div className={desk.send}>
        {pending ? (
          <Button onClick={stop}>停止</Button>
        ) : (
          <Button type="primary" shape="circle" aria-label={sendLabel} disabled={!value.trim() || locked}
            icon={<ArrowUpOutlined />} onClick={submit} />
        )}
      </div>
    </div>
  );
}
