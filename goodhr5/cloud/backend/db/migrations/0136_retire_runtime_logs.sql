-- 文件作用：在 Redis 运行日志版本上线后退役两张临时日志表，保留统计视图中的业务数据与有效诊断分享。
-- 正式发布必须核对完整备份和只使用 Redis 记录日志的回退版本。存在额外依赖时禁止级联删除。
SET LOCAL lock_timeout = '5s';

CREATE OR REPLACE VIEW system_stat_facts(event_key,kind,occurred_at,actor_id,dimension,revision,metrics) AS
SELECT 'login:'||id||':'||(last_login_at AT TIME ZONE 'Asia/Shanghai')::date,
       'login'::text,last_login_at,id,''::text,1::bigint,'{}'::jsonb
FROM users WHERE last_login_at IS NOT NULL
UNION ALL
SELECT 'ai:'||id,'ai_usage',created_at,user_id,model_id,1::bigint,
       jsonb_build_object('units',-change_units::numeric,'bonus',CASE WHEN wallet_ledger_version=1 THEN -bonus_change_units ELSE NULL END,'prompt',prompt_tokens,'completion',completion_tokens)
FROM ai_balance_records WHERE category='ai_usage' AND change_units<0
UNION ALL
SELECT 'screening:'||encode(sha256(convert_to(tenant_id||'/'||position_id||'/'||attempt_id,'UTF8')),'hex'),
       'screening',occurred_at,owner_user_id,COALESCE(snapshot->>'platform_id',''),revision,screening_stat_metrics(snapshot)
FROM position_screening_records
UNION ALL
SELECT 'greeting:'||encode(sha256(convert_to(id||'/'||daily_greeted_date,'UTF8')),'hex'),
       'greeting',daily_greeted_date::timestamp AT TIME ZONE 'Asia/Shanghai',user_id,platform_id,daily_greeted_count::bigint,
       jsonb_build_object('count',daily_greeted_count)
FROM positions WHERE daily_greeted_count>0;

COMMENT ON VIEW system_stat_facts IS '业务统计只读视图。临时运行事件由服务端按用户从 Redis 汇总。';
COMMENT ON COLUMN system_stat_facts.kind IS '即时分类，包括登录、AI扣费、筛选和当日招呼';

DROP TABLE IF EXISTS position_logs, browser_events RESTRICT;
