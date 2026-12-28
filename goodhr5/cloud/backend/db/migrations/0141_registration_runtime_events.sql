-- 文件作用：新账号仅在注册当日记录两类组件事件，各保留一条，不改变原有引导和安装记录。
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_flow_registration_runtime
    ON user_flow_events (user_id, event_key)
    WHERE source='registration_runtime' AND event_key IN ('runtime_download_started','runtime_install_failed');
COMMENT ON INDEX idx_user_flow_registration_runtime IS '新账号注册当天开始下载组件和下载或安装失败各去重一次，避免并发轮询及重试重复写入';
