/** 本文件提供可跳过的自动回复收件邮箱验证，不修改注册邮箱或登录凭证。 */
"use client";
import { Alert, Button, Flex, Input, Spin } from "antd";
import { MailOutlined } from "@ant-design/icons";
import { useEffect, useRef, useState } from "react";
import { cloudRequest, getToken } from "@/lib/admin-api";
import { useAdmin } from "./AdminApp";
import styles from "./reply-workspace.module.css";

/** ReplyMailbox 启动前仅引导未绑定用户，允许跳过、改绑和稍后处理。 */
export default function ReplyMailbox({ optional = false }: { optional?: boolean }) {
  const { notify } = useAdmin();
  const [current, setCurrent] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [sent, setSent] = useState("");
  const [seconds, setSeconds] = useState(0);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const [skipped, setSkipped] = useState(false);
  useEffect(() => {
    let active = true;
    setError("");
    cloudRequest("/api/auto-reply/mailbox")
      .then((data) => {
        if (!active) return;
        if (typeof data?.email !== "string") throw new Error();
        setCurrent(data.email);
        setEditing(!data.email);
      })
      .catch(() => {
        if (active) setError("提醒邮箱暂时没读到，可以稍后再试。");
      });
    return () => {
      active = false;
    };
  }, [retry]);
  useEffect(() => {
    if (seconds < 1) return;
    const timer = setTimeout(() => setSeconds((n) => n - 1), 1000);
    return () => clearTimeout(timer);
  }, [seconds]);
  /** submit 发送或验证本次输入的号码，旧邮箱在新邮箱验证前仍然有效。 */
  async function submit(action: "send" | "verify") {
    if (pending.current) return;
    const token = getToken(),
      address = email.trim();
    setBusy(true);
    pending.current = true;
    setError("");
    try {
      const data = await cloudRequest("/api/auto-reply/mailbox", {
        method: "POST",
        body: { action, email: address, code: code.trim() },
      });
      if (!token || getToken() !== token) return;
      if (action === "send") {
        setSeconds(60);
        setSent(address);
        setCode("");
        notify("验证码已发出，10 分钟内有效。", "success");
      } else {
        setCurrent(data.email);
        setEditing(false);
        setCode("");
        setSent("");
        notify("邮箱已验证，下次有待补充消息我会发邮件。", "success");
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "验证没有完成，可以重试。");
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <section className={styles.mail}>
      <div className={styles.between}>
        <strong>
          <MailOutlined /> 待补充邮件提醒
        </strong>
        {current !== null && !editing && (
          <Button
            type="link"
            size="small"
            disabled={busy}
            onClick={() => {
              setEditing(true);
              setSkipped(false);
              setError("");
            }}
          >
            {current ? "更换邮箱" : "绑定邮箱"}
          </Button>
        )}
        {editing && (current || optional) && (
          <Button
            type="link"
            size="small"
            disabled={busy}
            onClick={() => {
              setEditing(false);
              setSkipped(true);
              setError("");
            }}
          >
            {current ? "取消更换" : "先跳过"}
          </Button>
        )}
      </div>
      {current === null && !error && <Spin size="small" />}
      {current && !editing && (
        <div>
          有问题需要你补充时，我会发到 <b>{current}</b>。
        </div>
      )}
      {skipped && !editing && !current && <span>可以直接开始，记得回来查看「待补充消息」。</span>}
      {editing && (
        <>
          <p>
            {current ? "验证成功前，邮件仍发到原邮箱。" : "遇到拿不准的问题，我会发邮件请你补充。不绑定也能启动。"}
          </p>
          <Flex gap={8}>
            <Input
              aria-label="提醒邮箱"
              type="email"
              placeholder="常用邮箱"
              disabled={busy}
              maxLength={254}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
            <Button loading={busy} disabled={seconds > 0 || !email.trim()} onClick={() => void submit("send")}>
              {seconds > 0 ? seconds + " 秒后重发" : "发送验证码"}
            </Button>
          </Flex>
          {sent === email.trim() && sent && (
            <Flex gap={8}>
              <Input
                aria-label="邮箱验证码"
                placeholder="6 位验证码"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
              />
              <Button
                type="primary"
                disabled={code.length !== 6}
                loading={busy}
                onClick={() => void submit("verify")}
              >
                验证并绑定
              </Button>
            </Flex>
          )}
        </>
      )}
      {error && (
        <Alert
          type="warning"
          title={error}
          action={current === null ? <Button onClick={() => setRetry((n) => n + 1)}>重试</Button> : null}
        />
      )}
    </section>
  );
}
