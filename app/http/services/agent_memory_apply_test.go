package services

// 记忆总开关 apply(批次 1 spec §5.3(b)、§8「记忆开关 apply」)。

import (
	"fmt"
	"sync"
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

// 三条写时复制同步(openviking 段 / 记忆开关 / peer MCP)各自「读快照 → 改一段 →
// 换指针」。并发而不加锁时,交叠的读-写会让后写者拿旧快照覆盖掉先写者改的那一段
// ——runtime 内存与磁盘配置从此不一致,要等下一次 apply 才恢复。
func TestRuntimeConfigSwapSyncsAreSerialized(t *testing.T) {
	old := config.GetGlobalConfig()
	t.Cleanup(func() { config.SetGlobalConfig(old) })

	for i := 0; i < 2000; i++ {
		config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{
			OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(false), Endpoint: "base"},
			AgentCore:  &config.AgentCoreTuningConfig{MemoryEnabled: boolPtr(false)},
			PeerMCP:    &config.PeerMCPConfig{Enable: boolPtr(false)},
		}})
		ep := fmt.Sprintf("ep-%d", i)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for k := 0; k < 6; k++ {
			wg.Add(1)
			go func(k int) {
				defer wg.Done()
				<-start
				switch k % 3 {
				case 0:
					syncOpenVikingConfigInMemory(&config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed", Endpoint: ep, APIKey: "k"})
				case 1:
					syncAgentCoreMemoryEnabledInMemory(true)
				default:
					syncPeerMCPConfigInMemory(&config.PeerMCPConfig{Enable: boolPtr(true)})
				}
			}(k)
		}
		close(start)
		wg.Wait()
		cust := config.GetGlobalConfig().Customer
		if cust == nil || cust.OpenViking == nil || cust.OpenViking.Endpoint != ep {
			t.Fatalf("第 %d 轮:openviking 段的最后一次写入被并发的其它同步覆盖: %+v", i, cust)
		}
		if cust.AgentCore == nil || cust.AgentCore.MemoryEnabled == nil || !*cust.AgentCore.MemoryEnabled {
			t.Fatalf("第 %d 轮:记忆开关的写入被并发的其它同步覆盖: %+v", i, cust)
		}
		if cust.PeerMCP == nil || cust.PeerMCP.Enable == nil || !*cust.PeerMCP.Enable {
			t.Fatalf("第 %d 轮:peer MCP 段的写入被并发的其它同步覆盖: %+v", i, cust)
		}
	}
}
