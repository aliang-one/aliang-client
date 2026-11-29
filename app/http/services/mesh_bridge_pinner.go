package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"aliang.one/nursorgate/processor/config"
)

// BridgePinner 搭桥批准后的「自动钉扎」(NET-02 优化 A 第三步 a 半)。
//
// 细化稿 §4 第一步.4:批准后自动做完今天要手做的三件事里的 B 侧两件——
// 把 C 的组网公钥写进自己的授权列表(带 device_id 尾注释),打开「允许转发」。
// C 侧的钉扎(C 把 B 的 host key 写进自己的 peers)由 C 拉到 approved 后
// 自己做,B 不代劳——B 看不到 C 的配置面。
//
// 写入走 UpdateCommittedCustomerConfig:整对象 deep-merge + 校验 + 落盘,
// 与仪表盘手填同一条路径,不自开配置写入口。
type BridgePinner struct {
	cfg *CustomerConfigService
}

// NewBridgePinner 构造。cfg 为 nil 时用默认 CustomerConfigService。
func NewBridgePinner(cfg *CustomerConfigService) *BridgePinner {
	if cfg == nil {
		cfg = NewCustomerConfigService()
	}
	return &BridgePinner{cfg: cfg}
}

// bridgeKeyLinePattern 公钥行的最低形态要求:以 "ssh-" 开头、至少两段。
// 完整校验由 config.ValidateMesh 在提交路径做,这里提前拦明显垃圾,
// 不让脏行进 authorized_keys 再被整单拒绝。
func bridgeKeyLineLooksValid(pubLine string) bool {
	pubLine = strings.TrimSpace(pubLine)
	if !strings.HasPrefix(pubLine, "ssh-") {
		return false
	}
	fields := strings.Fields(pubLine)
	return len(fields) >= 2
}

// Pin 把 req 的公钥钉进 customer.ssh_ingress.mesh_authorized_keys(幂等),
// 并在 req 申请了 egress 时把 customer.mesh.forward_enable 置 true。
// 只申请 peer(互访)不动 forward——forward 是「允许被搭桥出网」的让渡开关。
func (p *BridgePinner) Pin(req BridgeRequest) error {
	pubLine := strings.TrimSpace(req.MeshPubKey)
	devID := strings.TrimSpace(req.DeviceID)
	if devID == "" || len(devID) > 160 {
		return errors.New("bridge pin: malformed device_id")
	}
	if !bridgeKeyLineLooksValid(pubLine) {
		return fmt.Errorf("bridge pin: malformed mesh public key line")
	}
	// authorized_keys 行尾注释 = device_id(config 的 mesh 准入靠它识别节点;
	// 含空白的 device_id 会把注释撕成多段,拒)。
	if strings.ContainsAny(devID, " \t\n") {
		return errors.New("bridge pin: malformed device_id (whitespace)")
	}
	line := pubLine + " " + devID

	current := config.GetGlobalConfig()
	if current == nil || current.Customer == nil {
		return errors.New("bridge pin: global config not initialized")
	}
	var existing []string
	if current.Customer.SSHIngress != nil {
		existing = append([]string(nil), current.Customer.SSHIngress.MeshAuthorizedKeys...)
	}
	// 幂等:同 (公钥, device_id) 已在则不追加;不在则追加到存量末尾。
	// 存量可能是空(首个被批准的节点),空也要写——「没有键」≠「已钉过」。
	alreadyPinned := false
	for _, k := range existing {
		if strings.TrimSpace(k) == line {
			alreadyPinned = true
			break
		}
	}
	sshIngressPatch := map[string]any{}
	if !alreadyPinned {
		sshIngressPatch["mesh_authorized_keys"] = append(existing, line)
	}
	wantsEgress := false
	for _, s := range req.Scopes {
		if s == "egress" {
			wantsEgress = true
			break
		}
	}
	meshPatch := map[string]any{}
	if wantsEgress && !current.Customer.Mesh.EffectiveForwardEnabled() {
		meshPatch["forward_enable"] = true
	}
	if len(sshIngressPatch) == 0 && len(meshPatch) == 0 {
		return nil // 已钉过且 forward 已开,无需写
	}
	customer := map[string]any{}
	if len(sshIngressPatch) > 0 {
		customer["ssh_ingress"] = sshIngressPatch
	}
	if len(meshPatch) > 0 {
		customer["mesh"] = meshPatch
	}
	payload, err := json.Marshal(map[string]any{"customer": customer})
	if err != nil {
		return fmt.Errorf("bridge pin: marshal patch: %w", err)
	}
	if _, err := p.cfg.UpdateCommittedCustomerConfig(payload); err != nil {
		return fmt.Errorf("bridge pin: commit: %w", err)
	}
	return nil
}
