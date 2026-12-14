package services

// 记忆总开关 apply(批次 1 spec §5.3(b)、§8「记忆开关 apply」)。

import (
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// 三态:true / false 置值;nil(缺省或 null)不改内存值。三层浅拷贝后换指针,旧指针
// 不被改;AgentCore 为 nil 时空指针安全。
func TestApplyAgentMemoryEnabledTriState(t *testing.T) {
	old := config.GetGlobalConfig()
	t.Cleanup(func() { config.SetGlobalConfig(old) })
	svc := &AgentService{}

	// 内存配置没有 AgentCore 段:apply true 不得 panic
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{}})
	before := config.GetGlobalConfig()
	if !svc.ApplyAgentMemoryEnabled(boolPtr(true)) {
		t.Fatal("apply true 后有效值必须为 true")
	}
	if config.GetGlobalConfig() == before || openVikingConfigSection(before) != nil {
		t.Fatalf("apply 必须换指针且不改旧指针")
	}
	if before.Customer.AgentCore != nil {
		t.Fatal("旧指针的 AgentCore 不得被改")
	}

	// false
	if svc.ApplyAgentMemoryEnabled(boolPtr(false)) {
		t.Fatal("apply false 后有效值必须为 false")
	}
	cur := config.GetGlobalConfig()
	if cur.Customer == nil || cur.Customer.AgentCore == nil || cur.Customer.AgentCore.MemoryEnabled == nil || *cur.Customer.AgentCore.MemoryEnabled {
		t.Fatalf("Customer.AgentCore.MemoryEnabled 必须已置 false: %+v", cur.Customer.AgentCore)
	}

	// nil:不改
	frozen := config.GetGlobalConfig()
	if svc.ApplyAgentMemoryEnabled(nil) {
		t.Fatal("nil 不改内存值,有效值应仍为 false")
	}
	if config.GetGlobalConfig() != frozen {
		t.Fatal("nil 不得换指针")
	}

	// 其余 AgentCore 字段随浅拷贝保留
	withTuning := &config.Config{Customer: &config.CustomerConfig{AgentCore: &config.AgentCoreTuningConfig{SubagentMaxParallel: 4}}}
	config.SetGlobalConfig(withTuning)
	svc.ApplyAgentMemoryEnabled(boolPtr(true))
	if got := config.GetGlobalConfig().Customer.AgentCore; got.SubagentMaxParallel != 4 || got.MemoryEnabled == nil || !*got.MemoryEnabled {
		t.Fatalf("浅拷贝必须保留其余调优字段: %+v", got)
	}
	if withTuning.Customer.AgentCore.MemoryEnabled != nil {
		t.Fatal("旧指针不得被改")
	}
	// Customer 的其余段也保留
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(false)}}})
	svc.ApplyAgentMemoryEnabled(boolPtr(false))
	if ov := openVikingConfigSection(config.GetGlobalConfig()); ov == nil || ov.Enabled == nil || *ov.Enabled {
		t.Fatalf("浅拷贝必须保留 Customer 其余段: %+v", ov)
	}
}
