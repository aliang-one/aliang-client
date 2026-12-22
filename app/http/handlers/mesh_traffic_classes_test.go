package handlers

import (
	"testing"

	"aliang.one/nursorgate/processor/config"
)

func trafficClassByID(classes []meshTrafficClass, id string) meshTrafficClass {
	for _, c := range classes {
		if c.ID == id {
			return c
		}
	}
	return meshTrafficClass{}
}

// TestMeshTrafficClassesDefault nil 配置:控制面/业务消息流恒云端,设备互访
// 与文件传输走云端(无 mesh 规则、打洞未开),出口流量未启用。
func TestMeshTrafficClassesDefault(t *testing.T) {
	got := meshTrafficClasses(nil)
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5", len(got))
	}
	for _, id := range []string{"control", "business", "peer", "file"} {
		if c := trafficClassByID(got, id); c.Link != "cloud" {
			t.Fatalf("%s link = %q, want cloud", id, c.Link)
		}
	}
	if c := trafficClassByID(got, "egress"); c.Link != "off" {
		t.Fatalf("egress link = %q, want off", c.Link)
	}
}

// TestMeshTrafficClassesDerived 配置推导:mesh: 规则 → 设备互访直连;
// punch 开 → 文件直连;fallback 开 → 出口走下一跳。
func TestMeshTrafficClassesDerived(t *testing.T) {
	on := true
	cfg := &config.Config{Customer: &config.CustomerConfig{
		ProxyRules: []string{"domains,x.com", "ip-cidr,10.0.0.0/8,mesh:dev-b"},
		Mesh: &config.MeshConfig{
			PunchEnable: &on,
			Fallback:    &config.MeshFallbackConfig{Enable: &on, NextHop: "dev-b"},
		},
	}}
	got := meshTrafficClasses(cfg)
	if c := trafficClassByID(got, "peer"); c.Link != "direct" {
		t.Fatalf("peer link = %q, want direct(有 mesh: 规则)", c.Link)
	}
	if c := trafficClassByID(got, "file"); c.Link != "direct" {
		t.Fatalf("file link = %q, want direct(punch 开)", c.Link)
	}
	c := trafficClassByID(got, "egress")
	if c.Link != "next_hop" {
		t.Fatalf("egress link = %q, want next_hop", c.Link)
	}
	if c.Detail != "经下一跳 dev-b 出网" {
		t.Fatalf("egress detail = %q, want 含 device_id", c.Detail)
	}
}
