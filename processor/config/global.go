package config

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/geoip"
)

var (
	globalConfig *Config
	configMutex  sync.RWMutex
)

// SetGlobalConfig sets the global configuration instance.
// 该函数是配置生效（Apply 成功）的唯一咽喉：启动加载、客户配置提交、核心配置
// 提交三条路径都在 Validate 通过后到达这里——customer.geoip.download_url 的
// 注入挂在此处，保证任意路径生效的配置同步到 geoip 下载源（env 层仍最高）。
// 注入必须在 configMutex 临界区内完成：两个并发提交若在解锁后各自注入，
// 旧配置的 override 可能后落地并持久到下次提交（顺序翻转窗口）。
// SetDownloadURLOverride 是非阻塞 atomic store 且 geoip 不回调 config，
// 锁内调用零死锁风险。
func SetGlobalConfig(cfg *Config) {
	configMutex.Lock()
	defer configMutex.Unlock()
	globalConfig = cfg
	geoip.SetDownloadURLOverride(cfg.EffectiveGeoIPDownloadURL())
}

// GetGlobalConfig returns the global configuration instance
func GetGlobalConfig() *Config {
	configMutex.RLock()
	defer configMutex.RUnlock()
	return globalConfig
}

// SaveConfigToFile persists the global configuration to a JSON file
func SaveConfigToFile(cfg *Config, filePath string) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	// 关键字段变更审计:mesh/ssh_ingress 的开关被意外覆盖时(2026-12-04
	// 0.196 真机:fallback.enable 在无操作时段被改成 false,搭桥出口静默
	// 失效),Debug 级日志在生产看不到,排障无从下手。写文件前对比旧配置,
	// 有变化打 Info 并带调用方位置——下次复现直接定位写入源。
	logMeshConfigChanges(filePath, cfg)

	parentDir := filepath.Dir(filePath)
	if parentDir != "" && parentDir != "." {
		if err := os.MkdirAll(parentDir, 0o755); err != nil {
			return fmt.Errorf("failed to create config directory %s: %w", parentDir, err)
		}
	}

	if err := ioutil.WriteFile(filePath, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	logger.Debug(fmt.Sprintf("Configuration saved to: %s", filePath))
	return nil
}

// logMeshConfigChanges 对比落盘前的旧配置与即将写入的新配置,mesh 与
// ssh_ingress 的关键字段有变化时打 Info(带调用方文件:行)。旧文件缺失/
// 解析失败静默跳过——审计是旁路,不能影响正常保存。
func logMeshConfigChanges(filePath string, next *Config) {
	if next == nil {
		return
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	var prev Config
	if err := json.Unmarshal(raw, &prev); err != nil {
		return
	}
	changes := diffMeshConfig(&prev, next)
	if len(changes) == 0 {
		return
	}
	_, file, line, ok := runtime.Caller(2)
	caller := "unknown"
	if ok {
		caller = fmt.Sprintf("%s:%d", filepath.Base(file), line)
	}
	logger.Info(fmt.Sprintf("[CONFIG-WRITE] %s: %s (caller %s)",
		filepath.Base(filePath), strings.Join(changes, "; "), caller))
}

// diffMeshConfig 返回 mesh/ssh_ingress 关键字段的变更描述(空=无变化)。
// 只看会影响数据面的开关与下一跳,不逐字段对比(全量 diff 噪声大且易
// 把正常保存刷成日志风暴)。
func diffMeshConfig(prev, next *Config) []string {
	var changes []string
	boolChange := func(name string, from, to *bool) {
		if boolVal(from) != boolVal(to) {
			changes = append(changes, fmt.Sprintf("%s: %v -> %v", name, boolVal(from), boolVal(to)))
		}
	}
	meshOf := func(c *Config) *MeshConfig {
		if c == nil || c.Customer == nil {
			return nil
		}
		return c.Customer.Mesh
	}
	pm, nm := meshOf(prev), meshOf(next)
	if pm != nil && nm != nil {
		boolChange("mesh.enable", pm.Enable, nm.Enable)
		boolChange("mesh.forward_enable", pm.ForwardEnable, nm.ForwardEnable)
		boolChange("mesh.punch_enable", pm.PunchEnable, nm.PunchEnable)
		boolChange("mesh.auto_peers", pm.AutoPeers, nm.AutoPeers)
		if pf, nf := pm.Fallback, nm.Fallback; pf != nil && nf != nil {
			boolChange("mesh.fallback.enable", pf.Enable, nf.Enable)
			if strings.TrimSpace(pf.NextHop) != strings.TrimSpace(nf.NextHop) {
				changes = append(changes, fmt.Sprintf("mesh.fallback.next_hop: %q -> %q", pf.NextHop, nf.NextHop))
			}
		}
		if len(pm.Peers) != len(nm.Peers) {
			changes = append(changes, fmt.Sprintf("mesh.peers: %d -> %d", len(pm.Peers), len(nm.Peers)))
		}
	}
	sshOf := func(c *Config) *SSHIngressConfig {
		if c == nil || c.Customer == nil {
			return nil
		}
		return c.Customer.SSHIngress
	}
	if ps, ns := sshOf(prev), sshOf(next); ps != nil && ns != nil {
		boolChange("ssh_ingress.enable", ps.Enable, ns.Enable)
	}
	return changes
}

func boolVal(b *bool) bool { return b != nil && *b }

// ===== Test-Only Exports =====

// ResetGlobalConfigForTest resets global config state for testing
// This allows tests to run in isolation without state pollution
func ResetGlobalConfigForTest() {
	configMutex.Lock()
	defer configMutex.Unlock()
	globalConfig = nil
	geoip.SetDownloadURLOverride("")

	// Also reset the config state
	state := GetConfigState()
	state.mu.Lock()
	defer state.mu.Unlock()
	state.usingDefaultConfig = false
	state.hasLocalUserInfo = false
}
