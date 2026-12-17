-- 文件作用：0138 上线并核对备份后分批汇总、删除历史 AI 消费，重复执行至返回 0 行已清理。
-- 只处理已建立独立分笔资金账本的账号；请在全部批次完成后核对剩余记录，跳过的锁定行需重试。
-- 每次单独执行这条语句并提交，按北京时间日期和模型合并，出错时整批自动回退。
WITH selected AS MATERIALIZED (
    SELECT r.id FROM ai_balance_records r JOIN users u ON r.user_id=u.id
    WHERE r.category='ai_usage' AND r.change_units<0 AND u.ai_wallet_ledger_version=1
    ORDER BY r.created_at,r.id LIMIT 10000 FOR UPDATE OF r SKIP LOCKED
), removed AS (
    DELETE FROM ai_balance_records r USING selected s
    WHERE r.id=s.id AND r.category='ai_usage' AND r.change_units<0
    RETURNING (r.created_at AT TIME ZONE 'Asia/Shanghai')::date AS d,r.user_id,r.model_id,
              r.change_units,r.bonus_change_units,r.wallet_ledger_version,r.prompt_tokens,r.completion_tokens
), totals AS MATERIALIZED (
    SELECT d,user_id,model_id,SUM(-change_units::numeric)::bigint AS units,
           CASE WHEN bool_and(wallet_ledger_version=1) THEN SUM(-bonus_change_units::numeric)::bigint END AS bonus,
           COUNT(*) AS calls,SUM(prompt_tokens) AS prompts,SUM(completion_tokens) AS completions
    FROM removed GROUP BY d,user_id,model_id
), saved AS MATERIALIZED (
    SELECT add_ai_usage_totals(d,user_id,model_id,units,bonus,calls,prompts,completions),calls,units
    FROM totals ORDER BY d,user_id,model_id
)
SELECT COALESCE(SUM(calls),0) AS deleted_count,COALESCE(SUM(units),0) AS transferred_units FROM saved;
