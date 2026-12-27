-- 文件作用：按上次失败原因、状态码和本次主备去向汇总 AI 重试次数，不保存逐次调用明细。
CREATE TABLE IF NOT EXISTS ai_retry_stats (
    reason text NOT NULL,
    http_status integer NOT NULL,
    from_provider text NOT NULL,
    to_provider text NOT NULL,
    retry_count bigint NOT NULL CHECK (retry_count > 0),
    first_retry_at timestamptz NOT NULL DEFAULT now(),
    last_retry_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (reason, http_status, from_provider, to_provider)
);
COMMENT ON TABLE ai_retry_stats IS 'AI 服务端实际重试累计统计，异步写入，不用于计费';
COMMENT ON COLUMN ai_retry_stats.reason IS '触发本次重试的失败原因代码，例如模型正文 JSON 无效或超时';
COMMENT ON COLUMN ai_retry_stats.http_status IS '上次请求的 HTTP 状态码，未收到响应时为 0';
COMMENT ON COLUMN ai_retry_stats.from_provider IS '上次失败的渠道，primary 为主用，fallback 为备用';
COMMENT ON COLUMN ai_retry_stats.to_provider IS '此次重试的渠道，primary 为主用，fallback 为备用';
COMMENT ON COLUMN ai_retry_stats.retry_count IS '同一原因、状态码和主备去向的累计重试次数';
COMMENT ON COLUMN ai_retry_stats.first_retry_at IS '该组首次重试统计写入时间';
COMMENT ON COLUMN ai_retry_stats.last_retry_at IS '该组最近重试统计写入时间';
