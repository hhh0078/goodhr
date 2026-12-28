-- 文件作用：仅按北京自然日累计当日新账号的安装包点击次数，不保存逐次下载明细。
ALTER TABLE system_daily_stats ADD COLUMN IF NOT EXISTS registration_download_clicks BIGINT NOT NULL DEFAULT 0;
COMMENT ON COLUMN system_daily_stats.registration_download_clicks IS '当日注册且已登录的账号在官网最终点击 Windows 或 macOS 安装包的总次数，重复点击分别计数';
-- 保留首次采集时间，历史空白不能按零次展示。
INSERT INTO system_stat_coverage(kind) VALUES ('registration_download') ON CONFLICT DO NOTHING;
