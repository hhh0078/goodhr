// 本文件负责提供 Agent 本地程序连接记录的 PostgreSQL 存储实现。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PostgresAgentStore 使用 PostgreSQL 持久化本地程序连接记录。
type PostgresAgentStore struct {
	db *sql.DB
}

// NewPostgresAgentStore 创建 PostgreSQL Agent 连接记录存储。
func NewPostgresAgentStore(db *sql.DB) *PostgresAgentStore {
	return &PostgresAgentStore{db: db}
}

// CurrentBinding 读取 PostgreSQL 中当前用户最近活跃的一台本地机器。
func (s *PostgresAgentStore) CurrentBinding(userEmail string) (AgentBinding, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var binding AgentBinding
	binding.UserEmail = userEmail
	err := s.db.QueryRowContext(
		ctx,
		`
		SELECT la.machine_id, la.agent_version, la.public_key, la.bind_status, la.last_seen_at, la.created_at
		FROM local_agents la
		INNER JOIN users u ON u.id = la.user_id
		WHERE u.email = $1 AND la.bind_status = 'active'
		ORDER BY la.last_seen_at DESC NULLS LAST, la.created_at DESC
		LIMIT 1
		`,
		userEmail,
	).Scan(
		&binding.MachineID,
		&binding.AgentVersion,
		&binding.PublicKey,
		&binding.BindStatus,
		&binding.LastSeenAt,
		&binding.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentBinding{}, ErrNotFound
	}
	if err != nil {
		return AgentBinding{}, err
	}
	return binding, nil
}

// ActiveBindingCount 统计 PostgreSQL 中当前有效本地程序绑定数量。
// 返回 bind_status 为 active 的绑定记录数。
func (s *PostgresAgentStore) ActiveBindingCount() (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)::int FROM local_agents WHERE bind_status = 'active'`).Scan(&count)
	return count, err
}
