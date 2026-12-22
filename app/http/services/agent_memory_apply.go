package services

// 「记忆」总开关的运行期 apply(OpenViking 批次 1 spec §5.3(b))。
//
// 为什么需要:customer 配置保存后只在 core 进程更新内存,runtime(user-agent)
// 进程的全局配置只在启动时加载,没有运行期重载。capture 在 runtime——不把开关
// 同步过去,关「记忆」拦不住 OpenViking 上传,要等 agent 重启才生效。
//
// 语义:null / 缺省不改内存值:三态里的「跟随默认」在前端是「从 patch 删键」,
// 持久层的 deep-merge 无法清除已落盘的显式值(开关 hint 已如实声明);此时若改
// 内存,会出现「本次运行开、重启后又关」的漂移。

import (
	"aliang.one/nursorgate/processor/config"
)

// ApplyAgentMemoryEnabled 把记忆总闸同步进 runtime 内存:enabled 为 true / false
// 时 Customer.AgentCore.MemoryEnabled 置为该值(Config、CustomerConfig、AgentCore
// 三层都浅拷贝后换指针,理由同 syncPeerMCPConfigInMemory);nil 不改。返回同步
// 后的有效值(nil 与 true 等价,见 EffectiveAgentCoreMemoryEnabled)。
func (s *AgentService) ApplyAgentMemoryEnabled(enabled *bool) bool {
	if enabled != nil {
		syncAgentCoreMemoryEnabledInMemory(*enabled)
	}
	return config.GetGlobalConfig().EffectiveAgentCoreMemoryEnabled()
}

func syncAgentCoreMemoryEnabledInMemory(v bool) {
	runtimeConfigSwapMu.Lock() // 与 openviking 段、peer MCP 的同步互斥,防交叠的读-写丢段
	defer runtimeConfigSwapMu.Unlock()
	old := config.GetGlobalConfig()
	if old == nil {
		return
	}
	next := *old
	next.Customer = &config.CustomerConfig{}
	if old.Customer != nil {
		*next.Customer = *old.Customer
	}
	agentCore := &config.AgentCoreTuningConfig{}
	if old.Customer != nil && old.Customer.AgentCore != nil {
		*agentCore = *old.Customer.AgentCore
	}
	agentCore.MemoryEnabled = &v
	next.Customer.AgentCore = agentCore
	config.SetGlobalConfig(&next)
}
