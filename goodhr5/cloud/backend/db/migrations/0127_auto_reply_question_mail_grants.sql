-- 本文件保存自动回复待确认问题的三天免登录凭证，仅持久化凭证摘要和答复版本。
CREATE TABLE auto_reply_question_mail_grants (
    token_hash text PRIMARY KEY,
    notice_id uuid NOT NULL REFERENCES auto_reply_notice_summaries(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES auto_reply_cloud_questions(id) ON DELETE CASCADE,
    question_version integer NOT NULL,
    expires_at timestamptz NOT NULL DEFAULT (now() + interval '72 hours')
);

COMMENT ON TABLE auto_reply_question_mail_grants IS '收件人通过邮件免登录补充单个待确认问题的授权';
COMMENT ON COLUMN auto_reply_question_mail_grants.token_hash IS '不可反推原凭证的 SHA256 摘要';
COMMENT ON COLUMN auto_reply_question_mail_grants.notice_id IS '限定发信时的团队、岗位和收件邮箱';
COMMENT ON COLUMN auto_reply_question_mail_grants.question_id IS '本凭证唯一允许补充的问题';
COMMENT ON COLUMN auto_reply_question_mail_grants.question_version IS '发信时绑定的问题版本，或本凭证最后一次领取的答复版本';
COMMENT ON COLUMN auto_reply_question_mail_grants.expires_at IS '凭证有效截止时间，签发后七十二小时';

CREATE INDEX ar_question_mail_grants_expiry ON auto_reply_question_mail_grants(expires_at);
CREATE INDEX ar_question_mail_grants_notice ON auto_reply_question_mail_grants(notice_id);
CREATE INDEX ar_question_mail_grants_question ON auto_reply_question_mail_grants(question_id);
