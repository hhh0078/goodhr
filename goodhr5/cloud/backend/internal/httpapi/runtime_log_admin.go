// 本文件从 Redis 读取超级管理员的运行日志，先筛选轻量索引并分页，再读取本页正文，避免加载全站简历诊断。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
)

type runtimeLogFilter struct {
	category, account, position string
	from, to                    time.Time
}

type runtimeIndexRow struct {
	runtimeLogHeader
	key, owner, name string
}

// runtimeHeaderScript 只传回筛选所需的元数据。岗位正文和原始事件保留在当前用户唯一的有序集合中。
var runtimeHeaderScript = redis.NewScript(`
local result={}
for _,v in ipairs(redis.call('ZRANGEBYSCORE',KEYS[1],ARGV[1],ARGV[2])) do
 local n=string.find(v,'\n',1,true)
 if n then table.insert(result,string.sub(v,1,n-1)) end
end
return result`)

// runtimeIndex 由服务端账号清单限定可读键，分批读取，不阻塞普通用户写日志。
func (s *RedisPositionLogStore) runtimeIndex(ctx context.Context, owners map[string]string, filter runtimeLogFilter) ([]runtimeIndexRow, error) {
	minScore, maxScore := "-inf", "+inf"
	if !filter.from.IsZero() {
		minScore = strconv.FormatInt(filter.from.UnixMicro(), 10)
	}
	if !filter.to.IsZero() {
		maxScore = strconv.FormatInt(filter.to.UnixMicro(), 10)
	}
	keys := []string{}
	it := s.client.Scan(ctx, 0, runtimeLogPrefix+"*", 200).Iterator()
	seen := map[string]bool{}
	for it.Next(ctx) {
		key := it.Val()
		if owners[key] != "" && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	if err := it.Err(); err != nil {
		return nil, err
	}
	var rows []runtimeIndexRow
	for len(keys) > 0 {
		n := min(12, len(keys))
		batch := keys[:n]
		keys = keys[n:]
		pipe := s.client.Pipeline()
		commands := make([]*redis.Cmd, n)
		for i, key := range batch {
			commands[i] = runtimeHeaderScript.Eval(ctx, pipe, []string{key}, minScore, maxScore)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, err
		}
		for i, cmd := range commands {
			headers, err := cmd.StringSlice()
			if err != nil {
				return nil, err
			}
			for _, raw := range headers {
				h, _, ok := splitLogHeader(raw)
				if !ok || (filter.category != "" && h.Category != filter.category) || (!filter.from.IsZero() && h.Time.Before(filter.from)) || (!filter.to.IsZero() && h.Time.After(filter.to)) {
					continue
				}
				rows = append(rows, runtimeIndexRow{runtimeLogHeader: h, owner: owners[batch[i]], key: batch[i]})
			}
		}
	}
	return rows, nil
}

// runtimeOwners 一次读取授权账号索引，日志中的岗位编号必须与数据库账号相符才展示名称。
func runtimeOwners(ctx context.Context, db *sql.DB, account string) (map[string]string, map[string]string, error) {
	q, err := db.QueryContext(ctx, `SELECT u.email,coalesce(p.id::text,''),coalesce(p.name,'') FROM users u LEFT JOIN positions p ON p.user_id=u.id`)
	if err != nil {
		return nil, nil, err
	}
	defer q.Close()
	owners, names := map[string]string{}, map[string]string{}
	for q.Next() {
		var email, id, name string
		if err = q.Scan(&email, &id, &name); err != nil {
			return nil, nil, err
		}
		if !strings.Contains(strings.ToLower(email), account) {
			continue
		}
		key := positionLogCacheKey(email)
		owners[key] = email
		if id != "" {
			names[key+":"+id] = name
		}
	}
	return owners, names, q.Err()
}

// adminPage 在授权后按原页面约定聚合、倒序、分页。正文用时间和事件编号二次核对，避免翻页期间串行。
func (s *BrowserEventService) adminPage(ctx context.Context, filter runtimeLogFilter, page, size int) ([]map[string]any, int, error) {
	owners, names, err := runtimeOwners(ctx, s.db, filter.account)
	if err != nil {
		return nil, 0, err
	}
	index, err := s.logs.runtimeIndex(ctx, owners, filter)
	if err != nil {
		return nil, 0, err
	}
	matches := index[:0]
	for _, item := range index {
		name, owned := names[item.key+":"+item.PositionID]
		if !owned {
			item.PositionID = ""
		}
		item.name = name
		if strings.Contains(strings.ToLower(name), filter.position) {
			matches = append(matches, item)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Time.Equal(matches[j].Time) {
			return matches[i].ID > matches[j].ID
		}
		return matches[i].Time.After(matches[j].Time)
	})
	total := len(matches)
	matches = matches[min(total, (page-1)*size):min(total, page*size)]
	items := make([]map[string]any, 0, len(matches))
	if len(matches) == 0 {
		return items, total, nil
	}
	pipe := s.logs.client.Pipeline()
	commands := make([]*redis.StringSliceCmd, len(matches))
	for i, item := range matches {
		score := strconv.FormatInt(item.Time.UnixMicro(), 10)
		commands[i] = pipe.ZRangeByScore(ctx, item.key, &redis.ZRangeBy{Min: score, Max: score})
	}
	if _, err = pipe.Exec(ctx); err != nil {
		return nil, 0, err
	}
	for i, item := range matches {
		for _, raw := range commands[i].Val() {
			h, body, ok := splitLogHeader(raw)
			if !ok || h.ID != item.ID || !h.Time.Equal(item.Time) || h.Browser != item.Browser {
				continue
			}
			message, err := decodeLogBody(body)
			if err != nil {
				continue
			}
			row := map[string]any{"id": item.ID, "account": item.owner, "position_name": item.name, "position_id": item.PositionID, "category": item.Category, "message": message, "created_at": item.Time}
			var event map[string]any
			if json.Unmarshal([]byte(message), &event) == nil {
				row["event"] = event
			}
			items = append(items, row)
			break
		}
	}
	return items, total, nil
}

// addRuntimeStatistics 从保留的浏览器事件计算错误分布，并将启动账号与数据库中的其他活跃账号去重。
func (s *postgresSystemStatistics) addRuntimeStatistics(ctx context.Context, r *SystemStatistics, start, end time.Time) error {
	owners, _, err := runtimeOwners(ctx, s.db, "")
	if err != nil {
		return err
	}
	headers, err := s.runtime.runtimeIndex(ctx, owners, runtimeLogFilter{from: start, to: end.Add(-time.Nanosecond)})
	if err != nil {
		return err
	}
	affected, started := map[string]bool{}, map[string]bool{}
	counts := map[string]int64{}
	for _, h := range headers {
		if !h.Browser {
			continue
		}
		if h.Action == "agent.start" {
			started[h.owner] = true
		}
		if h.Category == "错误" || h.Category == "异常退出" {
			affected[h.owner] = true
			counts[h.Action]++
		}
	}
	active := make([]string, 0, len(started))
	for email := range started {
		active = append(active, email)
	}
	if len(active) > 0 {
		var users, teams int64
		if err = s.db.QueryRowContext(ctx, `
    SELECT count(DISTINCT u.id),count(DISTINCT u.tenant_id)
    FROM users u WHERE u.email=ANY($3) OR u.id IN (
     SELECT actor_id FROM system_stat_facts WHERE occurred_at >= $1 AND occurred_at < $2
     AND kind IN ('login','screening','ai_usage'))`, start, end, pq.Array(active)).Scan(&users, &teams); err != nil {
			return err
		}
		r.Metrics["active_users"], r.Metrics["active_teams"] = users, teams
	}
	r.Metrics["runtime_errors"] = 0
	r.Metrics["affected_users"] = int64(len(affected))
	r.Errors = []SystemStatisticGroup{}
	for name, count := range counts {
		r.Errors = append(r.Errors, SystemStatisticGroup{Name: name, Count: count})
		r.Metrics["runtime_errors"] += count
	}
	sort.Slice(r.Errors, func(i, j int) bool {
		if r.Errors[i].Count == r.Errors[j].Count {
			return r.Errors[i].Name < r.Errors[j].Name
		}
		return r.Errors[i].Count > r.Errors[j].Count
	})
	r.Errors = r.Errors[:min(10, len(r.Errors))]
	r.Warnings = append(r.Warnings, "运行错误按每个账号最近 1000 条日志统计，连续 3 天没写入会自动过期。")
	return nil
}
