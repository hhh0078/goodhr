// 本文件把同一账号全部岗位和浏览器日志放在一个 Redis 有序集合，追加后原子裁剪并刷新三天有效期。
package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const positionLogRedisTTL = 72 * time.Hour
const runtimeLogPrefix = "goodhr:runtime:v2:"

// RedisPositionLogStore 只存短期日志。主动生成的分享快照独立于运行记录。
type RedisPositionLogStore struct {
	client *redis.Client
	shares PositionLogShareStore
}

// NewRedisPositionLogStore 复用现有 Redis 地址，不再将运行日志回写数据库。
func NewRedisPositionLogStore(addr, password string, db int, shares PositionLogShareStore) *RedisPositionLogStore {
	return &RedisPositionLogStore{client: redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: db, MaxRetries: -1, ContextTimeoutEnabled: true}), shares: shares}
}

// positionLogCacheKey 按登录账号隔离全部岗位，Redis 键名不包含邮箱。
func positionLogCacheKey(email string) string {
	sum := sha256.Sum256([]byte(email))
	return runtimeLogPrefix + hex.EncodeToString(sum[:])
}

// runtimeLogHeader 仅保存筛选所需信息，管理员翻页无需解压全部日志。
type runtimeLogHeader struct {
	ID, PositionID, Level, Category string
	Time                            time.Time
	Browser                         bool
	Action                          string
}

// runtimeEncoders 复用压缩缓冲，避免一次上传千条诊断时重复分配大块内存。
var runtimeEncoders = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

// encodeRuntimeLog 把来源与岗位放在固定前缀，便于只替换一个岗位。大段诊断正文压缩后存放。
func encodeRuntimeLog(h runtimeLogHeader, message string) (string, error) {
	prefix := "p:" + h.PositionID + ":"
	if h.Browser {
		prefix = "b:" + h.PositionID + ":"
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	head := prefix + string(raw) + "\n"
	if len(message) < 768 {
		return head + "t" + message, nil
	}
	var buf bytes.Buffer
	zw := runtimeEncoders.Get().(*gzip.Writer)
	zw.Reset(&buf)
	defer func() { zw.Reset(io.Discard); runtimeEncoders.Put(zw) }()
	if _, err = io.WriteString(zw, message); err != nil {
		return "", err
	}
	if err = zw.Close(); err != nil {
		return "", err
	}
	return head + "z" + buf.String(), nil
}

// decodeLogBody 限制解压上限与原诊断上传上限一致，损坏的单条日志不影响其他记录。
func decodeLogBody(body string) (string, error) {
	if strings.HasPrefix(body, "t") {
		return body[1:], nil
	}
	if !strings.HasPrefix(body, "z") {
		return "", errors.New("日志格式不正确")
	}
	r, err := gzip.NewReader(strings.NewReader(body[1:]))
	if err != nil {
		return "", err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, 64<<20+1))
	if len(raw) > 64<<20 {
		return "", errors.New("日志超过上限")
	}
	return string(raw), err
}

// splitLogHeader 解析内部头部，正文始终按二进制处理。
func splitLogHeader(member string) (h runtimeLogHeader, body string, ok bool) {
	head, body, _ := strings.Cut(member, "\n")
	_, head, _ = strings.Cut(head, ":")
	_, head, ok = strings.Cut(head, ":")
	ok = ok && json.Unmarshal([]byte(head), &h) == nil
	return h, body, ok
}

// 追加、替换、单岗清理、裁剪和续期不可交错。只清理时保留其他岗位剩余的过期时间。
var writeRuntimeLogs = redis.NewScript(`
local prefix=ARGV[1]
if prefix~='' then
 for _,v in ipairs(redis.call('ZRANGE',KEYS[1],0,-1)) do
  if string.sub(v,1,#prefix)==prefix then redis.call('ZREM',KEYS[1],v) end
 end
end
if #ARGV>3 then
 for i=4,#ARGV,2 do redis.call('ZADD',KEYS[1],ARGV[i],ARGV[i+1]) end
 redis.call('ZREMRANGEBYRANK',KEYS[1],0,-tonumber(ARGV[2])-1)
 redis.call('EXPIRE',KEYS[1],ARGV[3])
end
return 1`)

// write 只处理当前账号。批量诊断替换不会覆盖其他岗位和浏览器的独立事件。
func (s *RedisPositionLogStore) write(ctx context.Context, email, replace string, items []runtimeLogHeader, messages []string) error {
	if email == "" || len(items) != len(messages) {
		return errors.New("日志账号或条数不正确")
	}
	args := []any{replace, maxPositionLogsPerUser, int(positionLogRedisTTL / time.Second)}
	for i, h := range items {
		member, err := encodeRuntimeLog(h, messages[i])
		if err != nil {
			return err
		}
		args = append(args, h.Time.UnixMicro(), member)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return writeRuntimeLogs.Run(ctx, s.client, []string{positionLogCacheKey(email)}, args...).Err()
}

// positionHeader 规范原岗位日志的事件编号、时间和级别，保留前端字段。
func positionHeader(log *PositionLog) runtimeLogHeader {
	if log.ID == "" {
		log.ID = newWSMessageID()
	}
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now().UTC()
	}
	if log.Level == "" {
		log.Level = "info"
	}
	category := "运行"
	if log.Level == "error" {
		category = "错误"
	}
	if strings.Contains(log.Message, `"category":"异常退出"`) {
		category = "异常退出"
	}
	return runtimeLogHeader{ID: log.ID, PositionID: log.PositionID, Level: log.Level, Category: category, Time: log.CreatedAt}
}

// AddPositionLog 追加一条岗位记录。
func (s *RedisPositionLogStore) AddPositionLog(item PositionLog) (PositionLog, error) {
	h := positionHeader(&item)
	return item, s.write(context.Background(), item.UserEmail, "", []runtimeLogHeader{h}, []string{item.Message})
}

// ReplacePositionLogs 只替换上传岗位的诊断快照，重复上传不叠加。
func (s *RedisPositionLogStore) ReplacePositionLogs(positionID, email string, logs []PositionLog) error {
	headers := make([]runtimeLogHeader, 0, len(logs))
	messages := make([]string, 0, len(logs))
	for _, item := range logs {
		item.PositionID = positionID
		headers = append(headers, positionHeader(&item))
		messages = append(messages, item.Message)
	}
	return s.write(context.Background(), email, "p:"+positionID+":", headers, messages)
}

// ClearPositionLogs 仅清除指定岗位可见的诊断日志，后台浏览器事件不会混入共享页面。
func (s *RedisPositionLogStore) ClearPositionLogs(tenantID, email, positionID string, isAdmin bool) error {
	return s.write(context.Background(), email, "p:"+positionID+":", nil, nil)
}

// positionItems 按账号和时间读取，跳过后台专用事件和其他岗位，避免把浏览器日志发给候选人或分享页。
func (s *RedisPositionLogStore) positionItems(email, positionID string, q PositionLogQuery) ([]PositionLog, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	bounds := &redis.ZRangeBy{Min: "-inf", Max: "+inf"}
	if q.Since != nil {
		bounds.Min = strconv.FormatInt(q.Since.UnixMicro(), 10)
	}
	if q.Before != nil {
		bounds.Max = strconv.FormatInt(q.Before.UnixMicro(), 10)
	}
	rows, err := s.client.ZRevRangeByScore(ctx, positionLogCacheKey(email), bounds).Result()
	if err != nil {
		return nil, err
	}
	items := []PositionLog{}
	for _, r := range rows {
		if !strings.HasPrefix(r, "p:") {
			continue
		}
		h, body, ok := splitLogHeader(r)
		if !ok || h.Browser || (positionID != "" && h.PositionID != positionID) || (q.Since != nil && h.Time.Before(*q.Since)) || (q.Before != nil && !h.Time.Before(*q.Before)) {
			continue
		}
		msg, err := decodeLogBody(body)
		if err != nil {
			continue
		}
		items = append(items, PositionLog{ID: h.ID, Level: h.Level, Message: msg, CreatedAt: h.Time, PositionID: h.PositionID, UserEmail: email})
	}
	return items, nil
}

// ListPositionLogs 在单用户集合内分页，管理员的岗位归属由上层权限检查确定。
func (s *RedisPositionLogStore) ListPositionLogs(tenantID, email, positionID string, isAdmin bool, q PositionLogQuery) ([]PositionLog, bool, error) {
	items, err := s.positionItems(email, positionID, q)
	limit := normalizePositionLogLimit(q.Limit)
	if len(items) > limit {
		return items[:limit], true, err
	}
	return items, false, err
}

// SummarizePositionCounts 只汇总指定账号，不在普通请求中扫描所有租户。
func (s *RedisPositionLogStore) SummarizePositionCounts(tenantID, email string, isAdmin bool, since *time.Time) (map[string]PositionCountSummary, error) {
	items, err := s.positionItems(email, "", PositionLogQuery{Since: since})
	result := map[string]PositionCountSummary{}
	for _, item := range items {
		a, b, c, d := classifyPositionLogMessage(item.Message)
		v := result[item.PositionID]
		v.ScannedCount += a
		v.GreetedCount += b
		v.SkippedCount += c
		v.FailedCount += d
		result[item.PositionID] = v
	}
	return result, err
}
