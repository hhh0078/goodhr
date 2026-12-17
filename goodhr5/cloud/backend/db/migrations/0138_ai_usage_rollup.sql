-- 文件作用：余额表保留充值、赠送、退款等凭据。AI 扣费在同一事务按北京时间汇总，不保存逐笔记录。
-- 本迁移不删除旧明细。升级验收通过后，使用 scripts/compact_ai_usage.sql 逐批清理历史。
SET LOCAL lock_timeout = '5s';

CREATE TABLE ai_usage_model_daily (
    usage_day date NOT NULL,
    user_id uuid NOT NULL,
    model_id text NOT NULL,
    usage_units bigint NOT NULL CHECK (usage_units>0),
    bonus_units bigint,
    record_count bigint NOT NULL CHECK (record_count>0),
    prompt_tokens bigint NOT NULL,
    completion_tokens bigint NOT NULL,
    PRIMARY KEY(usage_day,user_id,model_id)
);
COMMENT ON TABLE ai_usage_model_daily IS '后台统计日汇总，不含逐次调用时间、余额、订单、邮箱、简历或调用内容';
COMMENT ON COLUMN ai_usage_model_daily.usage_day IS '北京时间消费日期';
COMMENT ON COLUMN ai_usage_model_daily.user_id IS '用于统计去重人数及活跃团队的账号编号';
COMMENT ON COLUMN ai_usage_model_daily.model_id IS '计费模型标识';
COMMENT ON COLUMN ai_usage_model_daily.usage_units IS '当日累计消费，单位为万分之一元';
COMMENT ON COLUMN ai_usage_model_daily.bonus_units IS '当日赠送余额消费，单位为万分之一元，旧记录不可拆分时为空';
COMMENT ON COLUMN ai_usage_model_daily.record_count IS '实际扣费调用次数';
COMMENT ON COLUMN ai_usage_model_daily.prompt_tokens IS '累计输入令牌数';
COMMENT ON COLUMN ai_usage_model_daily.completion_tokens IS '累计输出令牌数';

-- add_ai_usage_totals 同一事务内累加总额和报表维度，未知的赠送拆分不能按零处理。
CREATE FUNCTION add_ai_usage_totals(d date, u uuid, m text, units bigint, bonus bigint, calls bigint, prompts bigint, completions bigint)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO ai_usage_daily AS a(usage_day,usage_units,record_count)
    VALUES (d,units,calls)
    ON CONFLICT (usage_day) DO UPDATE SET usage_units=a.usage_units+EXCLUDED.usage_units,
        record_count=a.record_count+EXCLUDED.record_count,updated_at=now();
    INSERT INTO ai_usage_model_daily AS b(usage_day,user_id,model_id,usage_units,bonus_units,record_count,prompt_tokens,completion_tokens)
    VALUES (d,u,m,units,bonus,calls,prompts,completions)
    ON CONFLICT (usage_day,user_id,model_id) DO UPDATE SET usage_units=b.usage_units+EXCLUDED.usage_units,
        bonus_units=b.bonus_units+EXCLUDED.bonus_units, record_count=b.record_count+EXCLUDED.record_count,
        prompt_tokens=b.prompt_tokens+EXCLUDED.prompt_tokens, completion_tokens=b.completion_tokens+EXCLUDED.completion_tokens;
END;
$$;
COMMENT ON FUNCTION add_ai_usage_totals IS '原子累加消费日汇总及后台模型统计，金额单位为万分之一元';

-- redirect_ai_usage 在写入余额表之前截住新旧服务发起的 AI 消费，按量钱包与时间套餐共用此入口。
CREATE FUNCTION redirect_ai_usage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.change_units<0 THEN
        PERFORM add_ai_usage_totals((NEW.created_at AT TIME ZONE 'Asia/Shanghai')::date,NEW.user_id,NEW.model_id,
            -NEW.change_units,CASE WHEN NEW.wallet_ledger_version=1 THEN -NEW.bonus_change_units ELSE NULL END,
            1,NEW.prompt_tokens,NEW.completion_tokens);
    END IF;
    RETURN NULL;
END;
$$;
COMMENT ON FUNCTION redirect_ai_usage IS '只对 AI 调用累计消费，不在余额表落逐笔消费记录';
CREATE TRIGGER ai_usage_before_wallet_insert BEFORE INSERT ON ai_balance_records
FOR EACH ROW WHEN (NEW.category='ai_usage') EXECUTE FUNCTION redirect_ai_usage();
COMMENT ON TRIGGER ai_usage_before_wallet_insert ON ai_balance_records IS '仅转换 AI 消费，不影响任何其他类型的资金变动';

-- 迁移过渡期同时读取尚未清理的原记录和日汇总，其他统计口径原样保留。
CREATE OR REPLACE VIEW system_stat_facts(event_key,kind,occurred_at,actor_id,dimension,revision,metrics) AS
SELECT 'login:'||id||':'||(last_login_at AT TIME ZONE 'Asia/Shanghai')::date,
       'login'::text,last_login_at,id,''::text,1::bigint,'{}'::jsonb
FROM users WHERE last_login_at IS NOT NULL
UNION ALL
SELECT 'ai:'||id,'ai_usage',created_at,user_id,model_id,1::bigint,
       jsonb_build_object('units',-change_units::numeric,'bonus',CASE WHEN wallet_ledger_version=1 THEN -bonus_change_units ELSE NULL END,'prompt',prompt_tokens,'completion',completion_tokens)
FROM ai_balance_records WHERE category='ai_usage' AND change_units<0
UNION ALL
SELECT 'ai-day:'||usage_day||':'||user_id||':'||model_id,'ai_usage',usage_day::timestamp AT TIME ZONE 'Asia/Shanghai',
       user_id,model_id,record_count,jsonb_build_object('units',usage_units,'calls',record_count,'bonus',bonus_units,
       'prompt',prompt_tokens,'completion',completion_tokens)
FROM ai_usage_model_daily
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
