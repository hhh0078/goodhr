-- 文件作用：将四种标准套餐的旧默认额度从 999 元调整为 9,999 元。保留自定义额度、订单快照和已有用户权益。
UPDATE system_configs AS c
SET config_value = (
    SELECT jsonb_agg(
        CASE WHEN plan->>'id' IN ('2day','monthly','quarterly','yearly')
                  AND plan->'balance_cents' = '99900'::jsonb
             THEN jsonb_set(plan, '{balance_cents}', '999900'::jsonb)
             ELSE plan END ORDER BY seq
    )
    FROM jsonb_array_elements(c.config_value) WITH ORDINALITY AS plans(plan, seq)
)
WHERE c.config_key = 'system.ai_time_plans'
  AND jsonb_typeof(c.config_value) = 'array'
  AND c.config_value @> '[{"balance_cents":99900}]'::jsonb;
