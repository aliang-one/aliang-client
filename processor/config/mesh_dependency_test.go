package config

import "testing"

// meshCfgFor 用同一个 bool 同时喂 Mesh.Enable 与 SSHIngress.Enable:依赖门
// 的两行断言(双开→生效 / ssh 关→降级)本就要求两闸同起同落。Mesh 块缺失
// 的形态(nil)与共享 bool 冲突,助手表达不了——由用例内单独构造。
func meshCfgFor(on bool) *Config {
	sshOn := on
	return &Config{Customer: &CustomerConfig{
		Mesh:       &MeshConfig{Enable: &sshOn, PrivateKey: "k", Peers: []MeshPeer{{DeviceID: "dev-b", HostKey: "h"}}},
		SSHIngress: &SSHIngressConfig{Enable: &sshOn},
	}}
}

func TestMeshEffectivelyEnabledFollowsSSHIngress(t *testing.T) {
	if !meshCfgFor(true).MeshEffectivelyEnabled() {
		t.Fatal("both on → effective")
	}
	if meshCfgFor(false).MeshEffectivelyEnabled() {
		t.Fatal("ssh off → degraded")
	}
	var nilCfg *Config
	if nilCfg.MeshEffectivelyEnabled() {
		t.Fatal("nil config → false")
	}
	// Mesh 块缺失 = 用户从未触及 mesh 键 = 没组网:MeshEffectivelyEnabled
	// 恒 false(DEBT-03 起不再有 SSH 入口兜底,nil 守卫必须显式)。
	on := true
	meshNil := &Config{Customer: &CustomerConfig{SSHIngress: &SSHIngressConfig{Enable: &on}}}
	if meshNil.MeshEffectivelyEnabled() {
		t.Fatal("mesh 块缺失 → false(没配组网就是没组网)")
	}
}

func TestValidateMeshDependencyFourCombos(t *testing.T) {
	on, off := true, false
	mk := func(mesh, ssh *bool) *Config {
		return &Config{Customer: &CustomerConfig{
			Mesh:       &MeshConfig{Enable: mesh, PrivateKey: "k", Peers: []MeshPeer{{DeviceID: "d", HostKey: "h"}}},
			SSHIngress: &SSHIngressConfig{Enable: ssh},
		}}
	}
	if err := mk(&on, &on).ValidateMeshDependency(); err != nil {
		t.Fatalf("mesh+ssh: %v", err)
	}
	if err := mk(&off, &off).ValidateMeshDependency(); err != nil {
		t.Fatalf("both off: %v", err)
	}
	if err := mk(&off, &on).ValidateMeshDependency(); err != nil {
		t.Fatalf("mesh off: %v", err)
	}
	// DEBT-03 解耦:只开 mesh 合法(入口照起、bare 认证关),不再硬拒。
	if err := mk(&on, &off).ValidateMeshDependency(); err != nil {
		t.Fatalf("mesh on + ssh off must pass (DEBT-03 decoupling), got %v", err)
	}
	// Mesh 块缺失(JSON 无 mesh 键 = 用户从未触及 mesh)→ nil:硬拒只在
	// 保存携带 mesh 块时触发,不在别的键的保存上误伤存量用户。
	meshMissing := &Config{Customer: &CustomerConfig{SSHIngress: &SSHIngressConfig{Enable: &off}}}
	if err := meshMissing.ValidateMeshDependency(); err != nil {
		t.Fatalf("mesh 块缺失(ssh off)→ nil, got %v", err)
	}
	// Mesh 块在场但 Enable 未置(nil=默认开)+ ssh 关 → 通过(DEBT-03):
	// 只开 mesh 合法,入口照起、bare 认证关。
	if err := mk(nil, &off).ValidateMeshDependency(); err != nil {
		t.Fatal("mesh 块在场 Enable 未置 + ssh off must pass (DEBT-03)")
	}
}

// (TestMeshFallbackHostKey 已随出口链路改造移除:fallback.host_key 独立
// 字段不再存在,下一跳钉扎从 peers 条目继承,校验归
// TestMeshValidateFallbackNextHopRequired / TestMeshDelegateNextHopUnpinnedPeerFailsClosed
// 见 mesh_fallback_gate_test.go。)
