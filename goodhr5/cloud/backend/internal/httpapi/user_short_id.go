// 本文件负责读取免邮箱账号的固定短 ID，并将团队邀请解析到原账号。
package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"regexp"
	"strings"
	"time"
)

var userShortIDPattern = regexp.MustCompile(`^GH-[A-Z0-9]{8}$`)

// ShortID 为已登录的免邮箱账号读取或分配内存短 ID。
func (s *MemoryTenantStore) ShortID(email string) (string, error) {
	if !isWechatAccount(email) {
		return "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id := s.shortIDs[email]; id != "" {
		return id, nil
	}
	for {
		var random [5]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", err
		}
		id := "GH-" + base32.StdEncoding.EncodeToString(random[:])
		if s.shortIDEmails[id] == "" {
			s.shortIDs[email] = id
			s.shortIDEmails[id] = email
			return id, nil
		}
	}
}

// EmailByShortID 将内存短 ID 解析为注册账号的内部邮箱。
func (s *MemoryTenantStore) EmailByShortID(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if email := s.shortIDEmails[id]; email != "" {
		return email, nil
	}
	return "", ErrNotFound
}

// ShortID 读取数据库为免邮箱账号分配的固定短 ID。
func (s *PostgresTenantStore) ShortID(email string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var id string
	err := s.db.QueryRowContext(ctx, `
		SELECT short.short_id FROM users u JOIN user_short_ids short ON short.user_id=u.id WHERE u.email=$1
	`, email).Scan(&id)
	return id, err
}

// EmailByShortID 从数据库解析短 ID，只允许查找当前仍使用免邮箱身份的账号。
func (s *PostgresTenantStore) EmailByShortID(id string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var email string
	err := s.db.QueryRowContext(ctx, `
		SELECT u.email FROM user_short_ids short JOIN users u ON u.id=short.user_id WHERE short.short_id=$1
	`, id).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !isWechatAccount(email)) {
		return "", ErrNotFound
	}
	return email, err
}

// normalizeUserShortID 接受大小写及首尾空白，统一为库内的短 ID 格式。
func normalizeUserShortID(value string) (string, bool) {
	id := strings.ToUpper(strings.TrimSpace(value))
	return id, userShortIDPattern.MatchString(id)
}
