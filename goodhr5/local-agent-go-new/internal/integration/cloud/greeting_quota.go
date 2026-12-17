// 本文件负责在真正点击打招呼前申请名额，并用同一筛选编号回传结果。
package cloud

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// GreetingQuota 仅包含当前账号的今日可用数及用户提示，不包含候选人资料。
type GreetingQuota struct {
	OK        bool   `json:"ok"`
	Allowed   bool   `json:"allowed"`
	Unlimited bool   `json:"unlimited"`
	Remaining int    `json:"remaining"`
	Message   string `json:"message"`
}

// GreetingQuota 申请或结算一次招呼，回执失败时只允许重试结算，不重发招呼。
func (c *Client) GreetingQuota(ctx context.Context, token, positionID, attemptID, action string) (GreetingQuota, error) {
	var result GreetingQuota
	if c == nil || strings.TrimSpace(token) == "" || positionID == "" || attemptID == "" {
		return result, fmt.Errorf("没有拿到本次招呼的凭据，请重新启动岗位")
	}
	request := struct {
		PositionID string `json:"position_id"`
		AttemptID  string `json:"attempt_id"`
		Action     string `json:"action"`
	}{positionID, attemptID, action}
	err := c.do(ctx, http.MethodPost, "/api/positions/greeting-quota", token, request, &result)
	if err == nil && !result.OK {
		err = fmt.Errorf("今日招呼额度没有核对成功，请稍后再试")
	}
	return result, err
}
