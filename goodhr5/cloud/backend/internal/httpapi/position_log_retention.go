// 本文件启动正式服务的每日维护，运行日志由 Redis 自动过期，无需数据库清理任务。
package httpapi

import "context"

// StartDailyMaintenance 启动正式服务的每日维护；构造测试服务及读取路由时不启动清理任务。
func (s *Server) StartDailyMaintenance(ctx context.Context) {
	if s != nil {
		s.candidateRetention.Start(ctx)
		s.goodTalent.Start(ctx)
	}
}
