// 本文件在独立后台任务中汇总实际发出的 AI 重试，不保留请求、模型正文、用户标识或错误原文。
package httpapi

import (
	"context"
	"database/sql"
	"log"
	"sync/atomic"
	"time"
)

// aiRetryKey 只使用服务器已归类的原因和主备标记，不按每次请求单独建行。
type aiRetryKey struct {
	reason   string
	status   int
	from, to string
}

// aiRetryLog 由进程内统一请求入口共享，只有后台任务读取队列，退出时不关闭队列。
type aiRetryLog struct {
	queue   chan aiRetryKey
	dropped atomic.Uint64
}

var activeAIRetryLog atomic.Pointer[aiRetryLog]

// recordAIRetry 在下一次请求即将发出时尝试入队，未启用或队列已满时立即返回。
func recordAIRetry(key aiRetryKey) {
	if logger := activeAIRetryLog.Load(); logger != nil {
		select {
		case logger.queue <- key:
		default:
			logger.dropped.Add(1)
		}
	}
}

// StartAIRetryLog 启动唯一的异步写入任务，用独立连接避免占用业务连接池。
func StartAIRetryLog(ctx context.Context, dsn string) {
	if dsn == "" {
		return
	}
	logger := &aiRetryLog{queue: make(chan aiRetryKey, 1024)}
	if !activeAIRetryLog.CompareAndSwap(nil, logger) {
		return
	}
	go func() {
		defer activeAIRetryLog.CompareAndSwap(logger, nil)
		defer func() {
			if recover() != nil {
				log.Print("[AI重试统计] 后台记录已暂停，AI 请求不受影响")
			}
		}()
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			log.Print("[AI重试统计] 日志连接初始化失败")
			return
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var lastWarning time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				logger.flush(ctx, db.ExecContext)
				if logger.dropped.Load() > 0 && time.Since(lastWarning) >= time.Minute {
					lastWarning = time.Now()
					log.Printf("[AI重试统计] 队列满或写入失败，本次丢弃 %d 条统计", logger.dropped.Swap(0))
				}
			}
		}
	}()
}

// flush 只取本轮已有的记录，合并同类后限时写入。异常只丢弃未确认的统计，不重放业务请求。
func (l *aiRetryLog) flush(parent context.Context, exec func(context.Context, string, ...any) (sql.Result, error)) {
	pending := len(l.queue)
	if pending == 0 {
		return
	}
	defer func() {
		if recover() != nil || pending > 0 {
			l.dropped.Add(uint64(pending))
		}
	}()
	batch := make(map[aiRetryKey]int)
	for range pending {
		batch[<-l.queue]++
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	for key, count := range batch {
		_, err := exec(ctx, `INSERT INTO ai_retry_stats AS s (reason, http_status, from_provider, to_provider, retry_count)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (reason, http_status, from_provider, to_provider)
			DO UPDATE SET retry_count = s.retry_count + EXCLUDED.retry_count,
				last_retry_at = GREATEST(s.last_retry_at, EXCLUDED.last_retry_at)`,
			key.reason, key.status, key.from, key.to, count)
		if err != nil {
			return
		}
		pending -= count
	}
}
