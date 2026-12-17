// 本文件统一核对新旧会员权益与每日主动招呼额度，充值和注册赠送只影响 AI 消费。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const defaultGreetingLimit = 50

type quotaCommand struct {
	Action   string `json:"action"`
	Attempt  string `json:"attempt_id"`
	Position string `json:"position_id"`
}

type greetingQuota struct {
	OK        bool   `json:"ok"`
	Allowed   bool   `json:"allowed"`
	Unlimited bool   `json:"unlimited"`
	Limit     int    `json:"limit"`
	Remaining int    `json:"remaining"`
	Message   string `json:"message"`
}

// parseGreetingLimit 读取原公共配置，未配置时采用免费版缺省值，显式输入必须是正整数。
func parseGreetingLimit(raw string) (int, error) {
	var config struct {
		Limit json.RawMessage `json:"free_daily_greet_limit"`
	}
	if strings.TrimSpace(raw) == "null" {
		return 0, errors.New("公共配置需要使用 JSON 对象")
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return 0, err
	}
	if len(config.Limit) == 0 {
		return defaultGreetingLimit, nil
	}
	var n int
	if json.Unmarshal(config.Limit, &n) != nil || n < 1 || n > 2147483647 {
		return 0, errors.New("请把每日打招呼上限填成正整数")
	}
	return n, nil
}

// greetingEntitlement 按请求时刻分别核对历史会员、时间套餐，套餐余额用完不影响有效期。
func (s *PositionExecutionService) greetingEntitlement(email string, now time.Time) (greetingQuota, error) {
	var q greetingQuota
	legacy, err := s.subscriptions.UserSubscription(email)
	if err != nil {
		return q, err
	}
	q.Unlimited = subscriptionActive(legacy)
	if !q.Unlimited {
		if store := timeStoreOf(s.aiWallet); store != nil {
			account, err := store.Current(email, now)
			if err != nil {
				return q, err
			}
			q.Unlimited = account.active(now)
		}
	}
	if !q.Unlimited {
		cfg, err := s.systemConfigs.Get("system.app_config")
		if err != nil {
			return q, err
		}
		q.Limit, err = parseGreetingLimit(cfg.ConfigValue)
		if err != nil {
			return q, err
		}
	}
	return q, nil
}

// dailyGreetingQuota 由云端确定账号、日期和上限，收据只改变同一筛选编号的状态。
func (s *PositionExecutionService) dailyGreetingQuota(ctx context.Context, email string, c quotaCommand) (greetingQuota, error) {
	now := time.Now()
	q, err := s.greetingEntitlement(email, now)
	if err != nil {
		return q, err
	}
	used, allowed, err := s.store.GreetingUsage(ctx, email, positionBusinessDate(now), q.Limit, c)
	if err != nil {
		return q, err
	}
	q.OK = true
	q.Allowed = allowed
	if !q.Unlimited {
		q.Remaining = max(0, q.Limit-used)
		if q.Remaining == 0 {
			q.Message = fmt.Sprintf("今天的 %d 个免费招呼用完啦，明天零点恢复。想继续打招呼，可以订阅任意套餐。", q.Limit)
		} else {
			q.Message = fmt.Sprintf("您当前没有订阅套餐，每天最多打 %d 个招呼，今天还剩 %d 个。订阅任意套餐即可解除每日上限。", q.Limit, q.Remaining)
		}
	}
	return q, nil
}

// GreetingQuota 查询剩余数量，或在平台操作前后申请、确认、释放一个名额。
func (s *PositionExecutionService) GreetingQuota(w http.ResponseWriter, r *http.Request) {
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	var c quotaCommand
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&c) != nil || len(c.Attempt) != 36 || strings.TrimSpace(c.Position) == "" || (c.Action != "reserve" && c.Action != "sent" && c.Action != "cancel") {
			writeError(w, 400, "招呼记录不完整，请重新启动岗位")
			return
		}
	default:
		writeError(w, 405, "请求方式不支持")
		return
	}
	q, err := s.dailyGreetingQuota(r.Context(), session.Email, c)
	if err != nil {
		if errors.Is(err, errGreetingConflict) {
			writeError(w, 409, "本次招呼已处理或岗位已停止，先暂停避免重复发送")
			return
		}
		writeError(w, 503, "没查清今天的招呼额度，请稍后再试")
		return
	}
	writeJSON(w, 200, q)
}
