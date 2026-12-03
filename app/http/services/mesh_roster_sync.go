package services

// mesh roster 同步(自动组网批次):本机 mesh 身份上送(公钥行 + ssh_ingress
// host key 指纹)+ 同账号 roster 拉取缓存。
//
// 信任锚语义(评审 major 定案):平台 roster 是自动组网的**带外权威**——
// beacon 明文自报无认证,自动准入/拨号凭据必须与 roster 核验后才成立;
// roster 不可得(未拉取/服务端不可达)= 自动组网 fail-closed(候选仅展示)。
// 拉取失败保留既有缓存(fail-open with cached roster):攻击者无法经网络
// 注入 roster 条目,陈旧条目由服务端侧生命周期兜底。
//
// 节流:30s 周期(内部节流,任意调用方随时 MeshRosterSyncTick 都安全),
// in-flight 防重入(atomic CAS),不阻塞任何调用方。

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/common/cache"
	sshin "aliang.one/nursorgate/inbound/ssh"
	gossh "golang.org/x/crypto/ssh"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

// meshRosterEntry 单条 roster:对端 device_id ↔ mesh 公钥行 ↔ host key 指纹
// (服务端权威绑定)。
type meshRosterEntry struct {
	PubKeyLine string `json:"mesh_pub_key"`
	HostKeyFp  string `json:"host_key_fingerprint"`
}

var (
	meshRosterMu        sync.RWMutex
	meshRosterCache     map[string]meshRosterEntry
	meshRosterFetchedAt time.Time
	meshRosterLastError string // 上一轮 roster 拉取失败原因;成功轮清空
	meshSyncInFlight    atomic.Bool
	meshSyncStarted     sync.Once
	meshIdentitySig     string // 上送去重签名(公钥行+NUL+host fp;变化才 POST)
	// meshRosterSelfStaleStreak 自愈连续触发计数(见 applyMeshRoster 尾注):
	// 达上限后停止重传直到 roster 恢复正常。
	meshRosterSelfStaleStreak int
)

// meshRosterSyncInterval 同步节流周期(评审:发现即重启不可接受,同理发现
// 即全量拉取也不必——roster 变更频率远低于 beacon 频率)。
const meshRosterSyncInterval = 30 * time.Second

// StartMeshRosterSync boot 启动 roster 同步循环(幂等;两个 boot 形态各调
// 一次,Once 保证单例)。失败仅日志,不影响任何 boot 路径。
func StartMeshRosterSync() {
	meshSyncStarted.Do(func() {
		go func() {
			MeshRosterSyncTick() // 启动即首同步
			ticker := time.NewTicker(meshRosterSyncInterval)
			defer ticker.Stop()
			for range ticker.C {
				MeshRosterSyncTick()
			}
		}()
	})
}

// MeshRosterSyncTick 单次同步(30s 内重复调用为 no-op;in-flight 防重入)。
// 任意调用方(装配 reconcile/boot 循环)随时安全调用。
func MeshRosterSyncTick() {
	if !meshSyncInFlight.CompareAndSwap(false, true) {
		return
	}
	defer meshSyncInFlight.Store(false)
	syncMeshRosterOnce()
}

// syncMeshRosterOnce 一轮同步:①身份上送(变化检测)②roster 拉取。
// customer.mesh 整块缺失=总开关默认开,照常同步(身份对缺失只跳过上送,
// 见 meshIdentityForRoster);整份配置缺失才跳过不耗 HTTP。
func syncMeshRosterOnce() {
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil {
		return
	}
	s := GetSharedAgentService()
	if s == nil {
		return
	}
	// 无用户凭据(未登录/已登出)= 无账号语义:roster 是「同账号名单」,空鉴权
	// 拉取必 401 且不进通道退避。默认开之后未配置设备也进本循环——这道闸让
	// 登出态设备保持静默(不白拉、不刷日志)。
	if strings.TrimSpace(s.currentAccessToken()) == "" {
		return
	}
	pubLine, hostFp := meshIdentityForRoster()
	if pubLine != "" && hostFp != "" {
		s.uploadMeshIdentity(pubLine, hostFp)
	}
	fetchMeshRoster(s, cfg)
}

// meshIdentityForRoster 本机 mesh 身份二元组:公钥行(config private_key
// 派生)+ host key 指纹(cache/ssh 读盘,不触发生成——生成职责单一归
// ingress Server.Start,与装配层指纹同纪律)。任一缺失 → 空串。
func meshIdentityForRoster() (pubLine, hostFp string) {
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil || cfg.Customer.Mesh == nil {
		return "", ""
	}
	if pem := strings.TrimSpace(cfg.Customer.Mesh.PrivateKey); pem != "" {
		if signer, err := gossh.ParsePrivateKey([]byte(pem)); err == nil {
			pubLine = strings.TrimSpace(string(gossh.MarshalAuthorizedKey(signer.PublicKey())))
		}
	}
	if dir, err := cache.GetCacheSubdir("ssh"); err == nil {
		if info, err := sshin.ReadHostKeyInfo(filepath.Join(dir, sshin.IngressHostKeyFileName)); err == nil {
			hostFp = info.Fingerprint
		}
	}
	return pubLine, hostFp
}

// uploadMeshIdentity 身份上送(变化检测:签名=公钥行+NUL+指纹,未变化不
// POST——roster 目录不需要心跳式重传)。401 恢复链由 callAgentServer 自带。
func (s *AgentService) uploadMeshIdentity(pubLine, hostFp string) {
	sig := pubLine + "\x00" + hostFp
	meshRosterMu.Lock()
	changed := meshIdentitySig != sig
	meshRosterMu.Unlock()
	if !changed {
		return
	}
	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return
	}
	deviceID := strings.TrimSpace(s.CurrentDeviceID())
	if deviceID == "" {
		return
	}
	payload := map[string]interface{}{
		"device_id":            deviceID,
		"mesh_pub_key":         pubLine,
		"host_key_fingerprint": hostFp,
	}
	if _, err := s.callAgentServer("POST", cfg.GetAgentMeshIdentityURL(), payload, ""); err != nil {
		return // 失败静默:下轮签名仍视为未上送(changed 保持),自动重试
	}
	meshRosterMu.Lock()
	meshIdentitySig = sig
	meshRosterMu.Unlock()
}

// meshRosterWireEntry roster 拉取响应的 wire 形态(与 PhoneServer
// meshRosterForUser 输出字段对齐)。
type meshRosterWireEntry struct {
	DeviceID   string `json:"device_id"`
	PubKeyLine string `json:"mesh_pub_key"`
	HostKeyFp  string `json:"host_key_fingerprint"`
}

// fetchMeshRoster 拉取同账号 roster 并刷新缓存(失败保留旧缓存——陈旧
// roster 优于空 roster,服务端生命周期兜底)。
func fetchMeshRoster(s *AgentService, cfg *config.Config) {
	raw, err := s.callAgentServer("GET", cfg.GetAgentMeshRosterURL(), nil, "")
	if err != nil {
		recordMeshRosterFetchError(err)
		return
	}
	var resp struct {
		Roster []meshRosterWireEntry `json:"roster"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		recordMeshRosterFetchError(err)
		return
	}
	next := make(map[string]meshRosterEntry, len(resp.Roster))
	for _, e := range resp.Roster {
		id := strings.TrimSpace(e.DeviceID)
		if id == "" {
			continue
		}
		next[id] = meshRosterEntry{
			PubKeyLine: strings.TrimSpace(e.PubKeyLine),
			HostKeyFp:  strings.TrimSpace(e.HostKeyFp),
		}
	}
	meshRosterMu.Lock()
	meshRosterCache = next
	meshRosterFetchedAt = time.Now()
	meshRosterLastError = ""
	meshRosterMu.Unlock()
	// 自愈(2026-11-29 真机定谳):PhoneServer 的 meshIdentity 只驻内存,pod
	// 重启即清;agent 侧 uploadMeshIdentity 靠签名去重,进程不重启就永远
	// 「未变」不重传——roster 从此为空,所有自动批准失效。roster 含自身:
	// 拉回来后发现自身缺席或与本机身份不一致,清掉去重签名逼下轮重传。
	pubLine, hostFp := meshIdentityForRoster()
	applyMeshRosterSelfHeal(next, selfDeviceIDForRoster(), pubLine, hostFp)
}

// applyMeshRosterSelfHeal 是 applyMeshRoster 的自愈尾段(拆出便于单测)。
// roster 已写入 meshRosterCache 之后调用;内部自锁 meshRosterMu。
func applyMeshRosterSelfHeal(roster map[string]meshRosterEntry, selfID, pubLine, hostFp string) {
	next := roster
	reason := rosterSelfStale(next, selfID, pubLine, hostFp)
	meshRosterMu.Lock()
	if reason == "" {
		if meshRosterSelfStaleStreak > 0 {
			logger.Info(fmt.Sprintf("[MESH-ROSTER] self entry healthy again after %d stale rounds", meshRosterSelfStaleStreak))
		}
		meshRosterSelfStaleStreak = 0
		meshRosterMu.Unlock()
		return
	}
	// 止血上限(2026-12-03 真机:服务端旧版滤 self 时自愈每 30s 空转,一天 3480 条):
	// 连续 3 轮重传后服务端仍判 stale,说明不是「没传」而是「传了收不下/版本
	// 不兼容」,再刷只是噪音。停止重传、升级 Warn 留痕,直到 roster 恢复正常
	// (streak 归零)或进程重启。重传次数耗尽不影响 roster 其余条目的消费。
	if meshRosterSelfStaleStreak >= meshRosterSelfStaleMaxStreak {
		// 放弃后不是永久:服务端可能修好了(升级/持久化上线),每 meshRosterSelfStaleRetryEvery
		// 轮(≈5min)探一次。否则放弃状态没有恢复路径——222.1 真机:v1.1.177 的
		// 止血已放弃,PhoneServer 随后部署了持久化,agent 却永远不再重传。
		if (meshRosterSelfStaleStreak-meshRosterSelfStaleMaxStreak)%meshRosterSelfStaleRetryEvery != 0 {
			meshRosterSelfStaleStreak++ // 静默轮也计数,否则永远停在 cap+1 探不到
			meshRosterMu.Unlock()
			return
		}
		if meshRosterSelfStaleStreak == meshRosterSelfStaleMaxStreak {
			logger.Warn(fmt.Sprintf("[MESH-ROSTER] self %s persists after %d re-uploads; probing every %d rounds until roster recovers", reason, meshRosterSelfStaleMaxStreak, meshRosterSelfStaleRetryEvery))
		}
		meshRosterSelfStaleStreak++
		meshIdentitySig = ""
		meshRosterMu.Unlock()
		logger.Info(fmt.Sprintf("[MESH-ROSTER] self %s; periodic re-upload probe (round %d past cap)", reason, meshRosterSelfStaleStreak-meshRosterSelfStaleMaxStreak))
		return
	}
	meshRosterSelfStaleStreak++
	meshIdentitySig = ""
	meshRosterMu.Unlock()
	logger.Info(fmt.Sprintf("[MESH-ROSTER] self %s; will re-upload mesh identity (attempt %d/%d)", reason, meshRosterSelfStaleStreak, meshRosterSelfStaleMaxStreak))
}

// meshRosterSelfStaleMaxStreak 自愈连续触发的上限(轮)。见 applyMeshRoster 尾注。
const meshRosterSelfStaleMaxStreak = 3

// meshRosterSelfStaleRetryEvery 放弃后的探测周期(轮,×30s ≈ 5min)。
const meshRosterSelfStaleRetryEvery = 10

// rosterSelfStale 判定服务端 roster 里本机条目是否需要重传:
//   - 本机身份齐全(公钥+指纹都有)且 selfID 非空才判,否则返回空串
//   - 条目缺席 → "missing from roster"
//   - 条目的公钥或指纹与本机不一致 → "entry stale on server"
//
// 纯函数,便于单测;副作用(清签名)在调用方。
func rosterSelfStale(roster map[string]meshRosterEntry, selfID, pubLine, hostFp string) string {
	selfID = strings.TrimSpace(selfID)
	pubLine = strings.TrimSpace(pubLine)
	hostFp = strings.TrimSpace(hostFp)
	if selfID == "" || pubLine == "" || hostFp == "" {
		return ""
	}
	self, ok := roster[selfID]
	if !ok {
		return "missing from roster"
	}
	if strings.TrimSpace(self.PubKeyLine) != pubLine || strings.TrimSpace(self.HostKeyFp) != hostFp {
		return "entry stale on server"
	}
	return ""
}

// selfDeviceIDForRoster 本机 device_id(roster 键);取不到返回空串(永不匹配)。
func selfDeviceIDForRoster() string {
	s := GetSharedAgentService()
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.CurrentDeviceID())
}

// recordMeshRosterFetchError 失败记账(保留旧缓存不动——fail-open with
// cached roster 语义不变);/api/mesh/status 经 MeshRosterSyncStatus 消费。
func recordMeshRosterFetchError(err error) {
	meshRosterMu.Lock()
	meshRosterLastError = err.Error()
	meshRosterMu.Unlock()
}

// MeshRosterSyncSnapshot roster 同步运行态快照载荷;/api/mesh/status 消费
// (D2)。命名拍板:类型带 Snapshot 后缀,与同名查询函数 MeshRosterSyncStatus()
// 错开(Go 包级类型与函数共用一个标识符命名空间,同名=重声明编译错)。
// synced=false=从未同步(boot 未接线即此态);synced=true+last_error 非空=
// 上一轮拉取失败(旧缓存仍在);两者皆空=健康。三态齐全后「roster 空表」
// 不再被误读成服务端故障——接线孤儿(start.go 漏接线同族)一眼可见。
// 四态空间讲全:首拉从未成功=synced=false+last_error 非空(接线已通但
// 服务端自 boot 起不可达,有诊断信息量,勿当作非法态)。
type MeshRosterSyncSnapshot struct {
	Synced     bool   `json:"synced"`
	LastSyncAt string `json:"last_sync_at"` // RFC3339 UTC;synced=false 恒空串
	LastError  string `json:"last_error"`   // 上一轮拉取失败原因;成功轮清空
}

func MeshRosterSyncStatus() MeshRosterSyncSnapshot {
	meshRosterMu.RLock()
	defer meshRosterMu.RUnlock()
	st := MeshRosterSyncSnapshot{LastError: meshRosterLastError}
	if !meshRosterFetchedAt.IsZero() {
		st.Synced = true
		st.LastSyncAt = meshRosterFetchedAt.UTC().Format(time.RFC3339)
	}
	return st
}

// MeshRosterEntryFor 自动组网消费方(准入闭包/拨号探针)的 roster 回查:
// device_id ↔ (公钥行, host key 指纹)。未拉取/无条目 = false(自动组网
// fail-closed,候选仍可见)。
func MeshRosterEntryFor(deviceID string) (pubLine, hostFp string, ok bool) {
	meshRosterMu.RLock()
	defer meshRosterMu.RUnlock()
	e, ok := meshRosterCache[strings.TrimSpace(deviceID)]
	if !ok {
		return "", "", false
	}
	return e.PubKeyLine, e.HostKeyFp, true
}

// —— 测试支持(同包直测缓存种子;生产路径只经 fetchMeshRoster 刷新)——

func seedMeshRosterForTest(entries map[string]meshRosterEntry) {
	meshRosterMu.Lock()
	defer meshRosterMu.Unlock()
	meshRosterCache = entries
	meshRosterFetchedAt = time.Now()
}
