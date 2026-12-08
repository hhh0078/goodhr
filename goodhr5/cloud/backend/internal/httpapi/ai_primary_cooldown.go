// Package httpapi 本文件维护内置聊天主 AI 的全账号冷却和单请求恢复探测。
package httpapi

import (
	"sync"
	"time"
)

const aiPrimaryCooldownDuration = time.Minute

// aiPrimaryCooldown 由同一云端 AI 钱包服务的所有账号和聊天入口共享。
type aiPrimaryCooldown struct {
	mu       sync.Mutex
	until    time.Time
	probing  bool
	revision uint64
}

// reserve 为当前请求选择主 AI；冷却到期后只允许一个请求探测。
func (c *aiPrimaryCooldown) reserve(now time.Time) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.probing || now.Before(c.until) {
		return 0, false
	}
	c.probing = !c.until.IsZero()
	return c.revision, true
}

// finish 根据实际主 AI 结果更新冷却；忽略切换前已发出请求的迟到结果。
func (c *aiPrimaryCooldown) finish(revision uint64, now time.Time, success bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if revision != c.revision || success && !c.probing {
		return
	}
	c.revision++
	c.probing = false
	c.until = time.Time{}
	if !success {
		c.until = now.Add(aiPrimaryCooldownDuration)
	}
}
