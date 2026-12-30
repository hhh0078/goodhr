-- 文件作用：保存按岗位填写的公开问答与独立的收件邮箱，旧配置和原登录身份不变。
ALTER TABLE position_auto_reply_configs ADD COLUMN IF NOT EXISTS faq_answers JSONB NOT NULL DEFAULT '{}'::jsonb;
COMMENT ON COLUMN position_auto_reply_configs.faq_answers IS '本岗位已确认的对外常见问题答案，未填写的字段不生成回答';
CREATE TABLE IF NOT EXISTS auto_reply_mailboxes (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email TEXT NOT NULL DEFAULT '',
    verified_at TIMESTAMPTZ,
    pending_email TEXT NOT NULL DEFAULT '',
    code_hash TEXT NOT NULL DEFAULT '',
    sent_at TIMESTAMPTZ,
    failures SMALLINT NOT NULL DEFAULT 0
);
COMMENT ON TABLE auto_reply_mailboxes IS '自动回复收件邮箱及单独的验证码，不用于登录或账户合并';
COMMENT ON COLUMN auto_reply_mailboxes.user_id IS '绑定提醒邮箱的账号';
COMMENT ON COLUMN auto_reply_mailboxes.email IS '已验证的提醒邮箱，空值沿用真实登录邮箱';
COMMENT ON COLUMN auto_reply_mailboxes.verified_at IS '提醒邮箱最近一次验证成功时间';
COMMENT ON COLUMN auto_reply_mailboxes.pending_email IS '正在验证的目标邮箱';
COMMENT ON COLUMN auto_reply_mailboxes.code_hash IS '仅用于提醒邮箱的验证码摘要，验证后失效';
COMMENT ON COLUMN auto_reply_mailboxes.sent_at IS '最近一次申请验证码时间，限制重发及有效期';
COMMENT ON COLUMN auto_reply_mailboxes.failures IS '当前验证尝试失败次数，超过限制须重新获取';
CREATE INDEX IF NOT EXISTS idx_auto_reply_mailbox_pending ON auto_reply_mailboxes(pending_email,sent_at);
COMMENT ON INDEX idx_auto_reply_mailbox_pending IS '按目标邮箱限制短时间内重复发码';
