package services

// [1m] 后缀 → 1M 上下文窗口自动推导(2026-12-03 用户拍板):
//  - 手机显式滑杆(context_window)仍然优先;
//  - 没显式给窗口时,模型名带 [1m] = 该模型自带 1M 窗口,直接当上限——
//    否则内核按 200k 兜底,150k 就开始自动压缩,1M 模型被当成 200k 用,
//    压缩提前触发就是「为什么这么多上下文自动压缩」的直接答案之一。

import "testing"

func TestAgentCoreContextWindowForModel(t *testing.T) {
	cases := []struct {
		name     string
		model    string
		explicit int
		want     int
	}{
		{"1m 模型无显式窗口 → 1M", "glm-5.3-flash[1m]", 0, 1_000_000},
		{"1m 大写标签同样识别", "glm-5.3-flash[1M]", 0, 1_000_000},
		{"显式滑杆优先于 1m 标签", "glm-5.3-flash[1m]", 300_000, 300_000},
		{"显式 0 = 未设置,走 1m 推导", "glm-5.3-flash[1m]", -1, 1_000_000},
		{"显式值原样透传(入口已 clamp,不得二次 clamp)", "glm-5.2", 10_000, 10_000},
		{"无后缀模型保持未设置", "glm-5.3-flash", 0, 0},
		{"无后缀显式窗口照常", "glm-5.3-flash", 500_000, 500_000},
		{"后缀只在尾部才认", "glm-5.3-flash[1m]beta", 0, 0},
		{"空模型名不推导", "", 0, 0},
	}
	for _, tc := range cases {
		if got := agentCoreContextWindowFor(tc.model, tc.explicit); got != tc.want {
			t.Fatalf("%s: agentCoreContextWindowFor(%q,%d) = %d, want %d", tc.name, tc.model, tc.explicit, got, tc.want)
		}
	}
}
