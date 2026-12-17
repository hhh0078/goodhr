-- 文件作用：按账号和北京时间核算主动招呼，保留岗位历史统计、会员和 AI 余额。
CREATE TABLE greeting_quota_entries (
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 attempt_id TEXT NOT NULL,
 position_id TEXT NOT NULL,
 business_day DATE NOT NULL,
 state TEXT NOT NULL CHECK (state IN ('reserved','sent','cancel')),
 units INTEGER NOT NULL DEFAULT 1 CHECK (units>0),
 PRIMARY KEY(user_id,attempt_id)
);
COMMENT ON TABLE greeting_quota_entries IS '主动招呼每日额度，按账号隔离，删除岗位不返还名额';
COMMENT ON COLUMN greeting_quota_entries.user_id IS '实际启动账号编号';
COMMENT ON COLUMN greeting_quota_entries.attempt_id IS '本次筛选唯一编号，历史汇总使用独立标识';
COMMENT ON COLUMN greeting_quota_entries.position_id IS '发起招呼的岗位编号，历史汇总为空串';
COMMENT ON COLUMN greeting_quota_entries.business_day IS '申请名额时的北京时间自然日';
COMMENT ON COLUMN greeting_quota_entries.state IS 'reserved 发送待确认，sent 已成功，cancel 明确未发送';
COMMENT ON COLUMN greeting_quota_entries.units IS '使用的名额数，新申请每次一个，历史汇总为当天已发送数';
CREATE INDEX greeting_quota_day ON greeting_quota_entries(user_id,business_day);
INSERT INTO greeting_quota_entries(user_id,attempt_id,position_id,business_day,state,units)
SELECT user_id,'prior','',(now() AT TIME ZONE 'Asia/Shanghai')::date,'sent',sum(daily_greeted_count)
FROM positions WHERE daily_greeted_date=(now() AT TIME ZONE 'Asia/Shanghai')::date AND daily_greeted_count>0 GROUP BY user_id;
-- 只替换历史缺省值，保留管理员已有的非默认设置和所有其他配置。
UPDATE system_configs SET config_value=jsonb_set(config_value,'{free_daily_greet_limit}','50'::jsonb,true)
WHERE config_key='system.app_config' AND jsonb_typeof(config_value)='object'
AND (NOT (config_value ? 'free_daily_greet_limit') OR config_value->>'free_daily_greet_limit'='100');
