// 本文件负责Redis登录认证存储，原子校验验证码并管理登录会话。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisAuthStore struct {
	client *redis.Client
}

func NewRedisAuthStore(addr string, password string, db int) *RedisAuthStore {
	return &RedisAuthStore{
		client: redis.NewClient(&redis.Options{
			Addr:     addr,
			Password: password,
			DB:       db,
		}),
	}
}

// Ping 检查 Redis 客户端是否能正常连接。
func (s *RedisAuthStore) Ping(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.client.Ping(pingCtx).Err(); err != nil {
		return fmt.Errorf("Redis 连接失败: %w", err)
	}
	return nil
}

// SaveLoginCode 原子保存新登录验证码并重置错误次数，兼容现有字符串验证码。
func (s *RedisAuthStore) SaveLoginCode(email string, code string, ttl time.Duration) error {
	ctx := context.Background()
	key, failures := loginCodeKey(email), loginCodeFailuresKey(email)
	if ttl <= 0 {
		return s.client.Del(ctx, key, failures).Err()
	}
	_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, key, code, ttl)
		pipe.Del(ctx, failures)
		return nil
	})
	return err
}

// consumeLoginCodeScript 在同一原子操作内计错和消费，防止并发请求绕过三次限制或重复登录。
var consumeLoginCodeScript = redis.NewScript(`
local saved=redis.call('GET',KEYS[1])
if not saved then
 redis.call('DEL',KEYS[2])
 return 0
end
local ttl=redis.call('PTTL',KEYS[1])
if ttl<=0 then
 redis.call('DEL',KEYS[1],KEYS[2])
 return 0
end
if saved==ARGV[1] then
 redis.call('DEL',KEYS[1],KEYS[2])
 return 1
end
local failures=redis.call('INCR',KEYS[2])
if failures>=tonumber(ARGV[2]) then
 redis.call('DEL',KEYS[1],KEYS[2])
else
 redis.call('PEXPIRE',KEYS[2],ttl)
end
return 0
`)

// ConsumeLoginCode 校验登录验证码；累计输错三次立即失效，错误计数不会延长验证码有效期。
func (s *RedisAuthStore) ConsumeLoginCode(email string, code string) (bool, error) {
	result, err := consumeLoginCodeScript.Run(context.Background(), s.client,
		[]string{loginCodeKey(email), loginCodeFailuresKey(email)}, code, maxLoginCodeAttempts).Int()
	return result == 1, err
}

// SavePasswordResetCode 在 Redis 保存一个只能用于重置密码的验证码。
func (s *RedisAuthStore) SavePasswordResetCode(email string, code string, ttl time.Duration) error {
	return s.client.Set(context.Background(), passwordResetCodeKey(email), code, ttl).Err()
}

// ConsumePasswordResetCode 从 Redis 校验并消费一个重置密码验证码。
func (s *RedisAuthStore) ConsumePasswordResetCode(email string, code string) (bool, error) {
	ctx := context.Background()
	key := passwordResetCodeKey(email)
	saved, err := s.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if saved != code {
		return false, nil
	}
	if err := s.client.Del(ctx, key).Err(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *RedisAuthStore) SaveSession(token string, session Session, ttl time.Duration) error {
	ctx := context.Background()
	if ttl <= 0 {
		return s.client.Del(ctx, sessionKey(token)).Err()
	}
	session.ExpiresAt = time.Now().Add(ttl)
	body, err := json.Marshal(session)
	if err != nil {
		return err
	}
	if err := s.client.Set(ctx, sessionKey(token), body, ttl).Err(); err != nil {
		return err
	}
	return nil
}

// replaceSessionScript 在 Redis 内原子验证会话类型、创建替代会话并消费旧 token，支持多云端实例。
var replaceSessionScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if not current then return {0} end
local session = cjson.decode(current)
if (session.Kind or '') ~= ARGV[1] then return {0} end
if ARGV[2] == '1' then
  if redis.call('EXISTS', KEYS[2]) ~= 0 then return {2} end
  session.CreatedAt = ARGV[3]
  session.ExpiresAt = ARGV[4]
  local replacement = cjson.encode(session)
  redis.call('SET', KEYS[2], replacement, 'PX', ARGV[5])
  redis.call('DEL', KEYS[1])
  return {1, replacement}
end
redis.call('DEL', KEYS[1])
return {1, current}
`)

// ReplaceSession 用 Lua 一次性轮换或注销旧会话；失效、类型不符和重复消费均不能产生新 token。
func (s *RedisAuthStore) ReplaceSession(oldToken string, newToken string, ttl time.Duration, expectedKind string) (Session, error) {
	if oldToken == "" || (newToken != "" && (newToken == oldToken || ttl <= 0)) {
		return Session{}, errors.New("invalid session replacement")
	}
	now := time.Now().UTC()
	create := "0"
	replacementKey := sessionKey(oldToken)
	if newToken != "" {
		create = "1"
		replacementKey = sessionKey(newToken)
	}
	millis := ttl.Milliseconds()
	if millis < 1 {
		millis = 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := replaceSessionScript.Run(ctx, s.client, []string{sessionKey(oldToken), replacementKey}, expectedKind, create, now.Format(time.RFC3339Nano), now.Add(ttl).Format(time.RFC3339Nano), millis).Slice()
	if err != nil {
		return Session{}, err
	}
	if len(result) == 0 || result[0] == int64(0) {
		return Session{}, ErrNotFound
	}
	if result[0] == int64(2) {
		return Session{}, errors.New("replacement token already exists")
	}
	if len(result) != 2 || result[0] != int64(1) {
		return Session{}, errors.New("invalid session replacement result")
	}
	body, ok := result[1].(string)
	if !ok {
		return Session{}, errors.New("invalid session replacement body")
	}
	var session Session
	if err := json.Unmarshal([]byte(body), &session); err != nil {
		return Session{}, err
	}
	return session, nil
}

func (s *RedisAuthStore) GetSession(token string) (Session, error) {
	ctx := context.Background()
	body, err := s.client.Get(ctx, sessionKey(token)).Bytes()
	if err == redis.Nil {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}

	var session Session
	if err := json.Unmarshal(body, &session); err != nil {
		return Session{}, err
	}
	return session, nil
}

func (s *RedisAuthStore) GetSessionUnsafe(token string) (Session, error) {
	body, err := s.client.Get(context.Background(), sessionKey(token)).Bytes()
	if err == redis.Nil {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	var session Session
	if err := json.Unmarshal(body, &session); err != nil {
		return Session{}, err
	}
	return session, nil
}

// PasswordLoginAllowed 从 Redis 读取密码错误次数，限制连续密码尝试。
func (s *RedisAuthStore) PasswordLoginAllowed(email string) (bool, error) {
	count, err := s.client.Get(context.Background(), passwordFailuresKey(email)).Int()
	if err == redis.Nil {
		return true, nil
	}
	return count < maxPasswordLoginAttempts, err
}

// RecordPasswordLoginFailure 在 Redis 原子递增密码错误次数，并刷新等待期。
func (s *RedisAuthStore) RecordPasswordLoginFailure(email string) error {
	ctx := context.Background()
	_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Incr(ctx, passwordFailuresKey(email))
		pipe.Expire(ctx, passwordFailuresKey(email), passwordFailureTTL)
		return nil
	})
	return err
}

// ClearPasswordLoginFailures 在密码登录成功后删除 Redis 中的错误计数。
func (s *RedisAuthStore) ClearPasswordLoginFailures(email string) error {
	return s.client.Del(context.Background(), passwordFailuresKey(email)).Err()
}

// passwordFailuresKey 返回账号密码错误计数的 Redis 键。
func passwordFailuresKey(email string) string {
	return "password_login_failures:" + email
}

func loginCodeKey(email string) string {
	return "login_code:" + email
}

// loginCodeFailuresKey 返回当前登录验证码的错误计数键，保存新验证码时一并重置。
func loginCodeFailuresKey(email string) string {
	return "login_code_failures:" + email
}

// passwordResetCodeKey 返回重置密码验证码的 Redis 键，与登录验证码分开存放。
func passwordResetCodeKey(email string) string {
	return "password_reset_code:" + email
}

func sessionKey(token string) string {
	return "session:" + token
}

func currentSessionKey(email string) string {
	return "session_current:" + email
}
