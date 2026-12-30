-- 文件作用：官网最终点击桌面安装包的全站次数与注册当日登录点击分开累计，保留全部历史数据。
ALTER TABLE system_daily_stats ADD COLUMN IF NOT EXISTS site_download_clicks BIGINT NOT NULL DEFAULT 0;
COMMENT ON COLUMN system_daily_stats.site_download_clicks IS '北京时间当天官网 Windows 和 macOS 安装包最终点击次数，含未登录访客，每次点击单独计数，不代表安装成功';
