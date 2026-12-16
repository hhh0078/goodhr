// 本文件统一内置 AI 密钥的只读核验、超时重试和脱敏诊断，核验完成后才能进入计费流程。
package httpapi

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log"
	"net"
	"strings"
	"time"
)

var errAIKeyLookupUnavailable = errors.New("AI 账号暂时核验不了，请稍后再试。")

// lookupAIKey 在调用模型前核对密钥。每次查询独立计时，调用方取消时立即结束，不重放模型请求。
func lookupAIKey(ctx context.Context, wallet AIWalletStore, key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", ErrNotFound
	}
	var email string
	err := retryAIAccountQuery(ctx, func(q context.Context) error {
		var err error
		email, err = wallet.UserEmailByAIKey(q, key)
		return err
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(email) == "" {
		return "", errAIKeyLookupUnavailable
	}
	return email, nil
}

// retryAIAccountQuery 仅重试只读的账号核验，不包含任何写账或上游请求。
func retryAIAccountQuery(ctx context.Context, query func(context.Context) error) error {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return errAIKeyLookupUnavailable
		}
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := query(queryCtx)
		deadline := errors.Is(queryCtx.Err(), context.DeadlineExceeded)
		cancel()
		if ctx.Err() != nil {
			return errAIKeyLookupUnavailable
		}
		if errors.Is(err, ErrNotFound) {
			return ErrNotFound
		}
		if err == nil {
			return nil
		}

		// PostgreSQL 取消慢查询时可能返回驱动错误，按本次子上下文识别超时。
		var netErr net.Error
		timeout := deadline || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
		retry := attempt < attempts && (timeout || errors.Is(err, driver.ErrBadConn))
		log.Printf("[ai-key] attempt=%d timeout=%t retry=%t error_type=%T", attempt, timeout, retry, err)
		if !retry {
			return errAIKeyLookupUnavailable
		}
		select {
		case <-ctx.Done():
			return errAIKeyLookupUnavailable
		case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
		}
	}
}

// UserEmailByAIKey 查询启用的密钥，分开记录获取连接和执行 SQL 的耗时，不记录密钥、邮箱或数据库错误正文。
func (s *PostgresAIWalletStore) UserEmailByAIKey(ctx context.Context, apiKey string) (string, error) {
	var email string
	err := s.queryAIAccount(ctx, `
		SELECT u.email
		FROM user_ai_configs ai
		INNER JOIN users u ON u.id=ai.user_id
		WHERE ai.api_key_encrypted=$1 AND ai.enabled=true
	`, []any{apiKey}, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return email, err
}

// queryAIAccount 分开记录连接等待与查询时间，只记录错误类型，不记录输入或返回值。
func (s *PostgresAIWalletStore) queryAIAccount(ctx context.Context, query string, args []any, dest ...any) error {
	start := time.Now()
	conn, err := s.db.Conn(ctx)
	acquired := time.Now()
	if err != nil {
		stats := s.db.Stats()
		log.Printf("[ai-key] stage=acquire wait_ms=%d in_use=%d max=%d", acquired.Sub(start).Milliseconds(), stats.InUse, stats.MaxOpenConnections)
		return err
	}
	defer conn.Close()
	err = conn.QueryRowContext(ctx, query, args...).Scan(dest...)
	if time.Since(start) >= 500*time.Millisecond || (err != nil && !errors.Is(err, sql.ErrNoRows)) {
		log.Printf("[ai-key] stage=query wait_ms=%d query_ms=%d error_type=%T", acquired.Sub(start).Milliseconds(), time.Since(acquired).Milliseconds(), err)
	}
	return err
}
