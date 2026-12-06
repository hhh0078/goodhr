// Package boss 实现 Boss 直聘平台的页面、候选人和消息能力。
package boss

import (
	"goodhr5/local-agent-go-new/internal/browser/contract"
)

// Runtime 是 Boss 直聘平台运行时。
type Runtime struct {
	inboxScan   inboxScan
	receipt     bossReadback                    // 本轮刚核实的回执，仅供同一聊天只读复查。
	contactRows map[string]contract.FindAllItem // 仅缓存本轮已核实的页面行，聊天与处理水位仍由服务器保存。
}

// NewRuntime 创建 Boss 直聘平台运行时。
func NewRuntime() *Runtime {
	return &Runtime{}
}

// PlatformID 返回 Boss 平台编号。
func (r *Runtime) PlatformID() string {
	return "boss"
}
