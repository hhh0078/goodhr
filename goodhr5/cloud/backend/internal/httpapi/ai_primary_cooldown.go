// Package httpapi 本文件按主站模型隔离冷却与恢复探测，同一模型的各账号共享状态。
package httpapi

import (
	"sync"
	"time"
)

const aiPrimaryCooldownDuration = time.Minute

// aiPrimaryCooldown 只按已配置的模型 ID 记录失败，客户端传来的任意旧 ID 不会进入状态表。
type aiPrimaryCooldown struct {
	mu     sync.Mutex
	models map[string]aiPrimaryState
}

// aiPrimaryState 区分临时故障和明确失效的 ID，只有后者需要重新选主站模型。
type aiPrimaryState struct {
	until    time.Time
	probing  bool
	invalid  bool
	revision uint64
}

// aiPrimaryTicket 关联实际出站模型与本次放行的版本，隔离其他模型和迟到的响应。
type aiPrimaryTicket struct {
	model    string
	revision uint64
	invalid  bool
}

// reserve 为指定模型放行请求，到期后该模型只能有一个在途探测。
func (c *aiPrimaryCooldown) reserve(model string, now time.Time) (aiPrimaryTicket, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.models[model]
	ticket := aiPrimaryTicket{model: model, revision: state.revision, invalid: state.invalid}
	if state.probing || now.Before(state.until) {
		return ticket, false
	}
	if !state.until.IsZero() {
		state.probing = true
		c.models[model] = state
	}
	return ticket, true
}

// finish 只处理同一代的返回，失败重开一分钟，探测成功后恢复该模型的正常并发。
func (c *aiPrimaryCooldown) finish(ticket aiPrimaryTicket, now time.Time, success, invalid bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.models[ticket.model]
	if ticket.revision != state.revision || success && !state.probing {
		return
	}
	if c.models == nil {
		c.models = make(map[string]aiPrimaryState)
	}
	state = aiPrimaryState{revision: state.revision + 1}
	if !success {
		state.until = now.Add(aiPrimaryCooldownDuration)
		state.invalid = invalid
	}
	c.models[ticket.model] = state
}

// firstReady 在读取或保存失效配置时跳过冷却及探测中的模型。这里不占用实际请求的探测机会。
func (c *aiPrimaryCooldown) firstReady(models []builtinAIModel, now time.Time) (builtinAIModel, bool) {
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	for _, model := range models {
		if c != nil {
			state := c.models[model.ID]
			if state.probing || now.Before(state.until) {
				continue
			}
		}
		return model, true
	}
	return builtinAIModel{}, false
}
