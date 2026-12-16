// 本文件合并聊天请求的身份、账期、余额和模型读取。Redis 只存加密快照，扣费仍由 PostgreSQL 事务完成。
package httpapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// aiAccountSnapshot 以配置与资金行的版本标识快照，不包含用户密钥或上游配置。
type aiAccountSnapshot struct {
	UserID, KeyVersion, Email string
	AccountID, FundsVersion   string
	Balance                   int64
}

// aiModelSnapshot 的上游凭据仅随进程存活，不进入外部缓存。
type aiModelSnapshot struct {
	version string
	cfg     builtinAIConfig
}

// aiAccountCache 对同一进程创建的快照进行认证，跨进程或损坏的旧记录按未命中处理。
type aiAccountCache struct {
	client *redis.Client
	seal   cipher.AEAD
	models atomic.Pointer[aiModelSnapshot]
}

// newAIAccountCache 使用现有 Redis 配置和独立短超时，缓存故障不能挤占数据库重试时间。
func newAIAccountCache(c Config) *aiAccountCache {
	if c.RedisAddr == "" {
		return nil
	}
	var secret [32]byte
	rand.Read(secret[:])
	block, err := aes.NewCipher(secret[:])
	if err != nil {
		return nil
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil
	}
	return &aiAccountCache{seal: seal, client: redis.NewClient(&redis.Options{
		Addr: c.RedisAddr, Password: c.RedisPassword, DB: c.RedisDB, MaxRetries: -1, ContextTimeoutEnabled: true,
		DialTimeout: 100 * time.Millisecond, ReadTimeout: 100 * time.Millisecond, WriteTimeout: 100 * time.Millisecond, PoolTimeout: 100 * time.Millisecond,
	})}
}

// accountCacheKey 只缓存系统生成的长随机密钥，键名只使用摘要。
func accountCacheKey(key string) string {
	if len(key) != 53 || !strings.HasPrefix(key, "ghai_") {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return "goodhr:ai:account:v1:" + hex.EncodeToString(sum[:])
}

// read 解密并校验缓存所属密钥，任何错误均改查数据库。
func (c *aiAccountCache) read(ctx context.Context, key string) (s aiAccountSnapshot) {
	if key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		return
	}
	raw, err := c.seal.Open(nil, nil, data, []byte(key))
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return aiAccountSnapshot{}
	}
	return
}

// put 写入短期快照。并发旧读即使晚到，下一次读取也必须通过数据库版本核对。
func (c *aiAccountCache) put(ctx context.Context, key string, s aiAccountSnapshot) {
	if key == "" {
		return
	}
	data, err := json.Marshal(s)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	_ = c.client.Set(ctx, key, c.seal.Seal(nil, nil, data, []byte(key)), 5*time.Minute).Err()
}

// chatAccount 优先复用 Redis 定位账号。测试钱包与未启用 Redis 的安装保留原核验路径。
func (s *AIWalletService) chatAccount(ctx context.Context, key string) (string, aiUsageFunding, int64, *builtinAIConfig, error) {
	if pg, ok := s.wallet.(*PostgresAIWalletStore); ok && pg.accountCache != nil {
		return pg.cachedChatAccount(ctx, key)
	}
	email, err := lookupAIKey(ctx, s.wallet, key)
	if err != nil {
		return "", aiUsageFunding{}, 0, nil, err
	}
	funding, err := captureAIUsageFunding(s.wallet, email)
	if err != nil {
		return "", aiUsageFunding{}, 0, nil, errors.New("套餐额度暂时没查清楚，请稍后再试")
	}
	balance, err := balanceForFunding(s.wallet, email, funding)
	if err != nil {
		return "", aiUsageFunding{}, 0, nil, errors.New("AI 余额暂时没查清楚，请稍后再试")
	}
	return email, funding, balance, nil, nil
}

// cachedChatAccount 用一次只读查询验证版本。命中时按用户索引读取，不查密钥列；换钥、禁用或旧缓存回放时重新鉴权。
func (s *PostgresAIWalletStore) cachedChatAccount(ctx context.Context, key string) (string, aiUsageFunding, int64, *builtinAIConfig, error) {
	cache := s.accountCache
	name := accountCacheKey(key)
	prior := cache.read(ctx, name)
	model := cache.models.Load()
	if model == nil {
		model = &aiModelSnapshot{}
	}
	var fresh aiAccountSnapshot
	var balance sql.NullInt64
	var version string
	var config sql.NullString
	err := retryAIAccountQuery(ctx, func(q context.Context) error {
		read := func(condition string, identity ...any) error {
			args := append([]any{prior.AccountID, prior.FundsVersion, model.version}, identity...)
			return s.queryAIAccount(q, `
    SELECT u.id::text, ai.xmin::text, u.email, COALESCE(a.id,''),
      COALESCE(a.rev,u.xmin::text),
      CASE WHEN COALESCE(a.id,'')=$1 AND COALESCE(a.rev,u.xmin::text)=$2
           THEN NULL ELSE COALESCE(a.balance_units,u.ai_balance_units) END,
      COALESCE(c.xmin::text,''),
      CASE WHEN c.xmin::text<>$3 THEN c.config_value::text END
    FROM user_ai_configs ai JOIN users u ON u.id=ai.user_id
    LEFT JOIN LATERAL (
      SELECT id,xmin::text AS rev,balance_units FROM ai_time_accounts
      WHERE user_email=u.email AND expires_at>statement_timestamp()
      ORDER BY expires_at DESC,id LIMIT 1
    ) a ON true
    LEFT JOIN system_configs c ON c.config_key='system.app_config' AND c.enabled
    WHERE ai.enabled AND `+condition, args, &fresh.UserID, &fresh.KeyVersion, &fresh.Email, &fresh.AccountID, &fresh.FundsVersion, &balance, &version, &config)
		}
		if prior.UserID != "" {
			err := read("ai.user_id=$4 AND ai.xmin::text=$5", prior.UserID, prior.KeyVersion)
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			// 账号变化时不能沿用旧余额，即使两行恰好在同一事务写入。
			prior = aiAccountSnapshot{}
		}
		err := read("ai.api_key_encrypted=$4", key)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) && name != "" {
			// 数据库确认失效才移除，查询超时不视作吊销。
			_ = cache.client.Del(ctx, name).Err()
		}
		return "", aiUsageFunding{}, 0, nil, err
	}
	if fresh.Email == "" || ctx.Err() != nil {
		return "", aiUsageFunding{}, 0, nil, errAIKeyLookupUnavailable
	}
	fresh.Balance = prior.Balance
	if balance.Valid {
		fresh.Balance = balance.Int64
	}
	if fresh != prior {
		cache.put(ctx, name, fresh)
	}
	if version == "" || version != model.version {
		cfg, _ := loadBuiltinAIConfig(nil)
		if config.Valid {
			cfg, err = parseBuiltinAIConfig(cfg, config.String)
			if err != nil {
				return "", aiUsageFunding{}, 0, nil, ErrBuiltinAIConfigUnavailable
			}
		}
		model = &aiModelSnapshot{version: version, cfg: cfg}
		cache.models.Store(model)
	}
	return fresh.Email, aiUsageFunding{AccountID: fresh.AccountID}, fresh.Balance, &model.cfg, nil
}
