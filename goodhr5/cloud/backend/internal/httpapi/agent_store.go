// 本文件负责定义云端 Agent 本地程序连接记录的数据模型和存储接口。
package httpapi

import (
	"strings"
	"sync"
	"time"
)

const stableAgentMachineIDPrefix = "goodhr-device-v1-"

// AgentBinding 表示一个云端账号和一台本地程序的连接记录。
type AgentBinding struct {
	UserEmail    string
	MachineID    string
	AgentVersion string
	LocalPort    int
	PublicKey    string
	BindStatus   string
	LastSeenAt   time.Time
	CreatedAt    time.Time
}

// AgentStore 定义本地程序连接记录的持久化能力。
type AgentStore interface {
	CurrentBinding(userEmail string) (AgentBinding, error)
	ActiveBindingCount() (int, error)
}

// MemoryAgentStore 提供开发期使用的内存连接记录存储。
type MemoryAgentStore struct {
	mu       sync.Mutex
	bindings map[string]AgentBinding
	now      func() time.Time
}

// NewMemoryAgentStore 创建开发期内存连接记录存储。
func NewMemoryAgentStore() *MemoryAgentStore {
	return &MemoryAgentStore{
		bindings: make(map[string]AgentBinding),
		now:      time.Now,
	}
}

// CurrentBinding 读取当前用户最近连接的一台本地机器。
func (s *MemoryAgentStore) CurrentBinding(userEmail string) (AgentBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var binding AgentBinding
	found := false
	for _, item := range s.bindings {
		if item.BindStatus != "active" || !strings.EqualFold(item.UserEmail, userEmail) {
			continue
		}
		if !found || item.LastSeenAt.After(binding.LastSeenAt) {
			binding = item
			found = true
		}
	}
	if !found {
		return AgentBinding{}, ErrNotFound
	}
	return binding, nil
}

// isStableAgentMachineID 判断机器码是否来自新版稳定硬件编号算法。
func isStableAgentMachineID(machineID string) bool {
	return strings.HasPrefix(strings.TrimSpace(machineID), stableAgentMachineIDPrefix)
}

// agentBindingKey 生成内存存储使用的账号和设备联合键。
func agentBindingKey(email string, machineID string) string {
	return strings.ToLower(strings.TrimSpace(email)) + "\x00" + strings.TrimSpace(machineID)
}

// ActiveBindingCount 统计当前有效绑定数量。
// 返回 bind_status 为 active 的内存绑定数量。
func (s *MemoryAgentStore) ActiveBindingCount() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, binding := range s.bindings {
		if binding.BindStatus == "active" {
			count++
		}
	}
	return count, nil
}
