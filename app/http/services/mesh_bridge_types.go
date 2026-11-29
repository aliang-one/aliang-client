package services

import "time"

// BridgeRequest 一条到达的搭桥请求(NET-02 优化 A,验签通过后的规范化形态)。
// 领域类型住在 services 包:handlers.BridgeAcceptor 与 services.BridgePinner
// 共用,放 handlers 会让 services→handlers 成环。
type BridgeRequest struct {
	DeviceID   string    `json:"device_id"`
	MeshPubKey string    `json:"mesh_pub_key"`
	Name       string    `json:"name"`
	Scopes     []string  `json:"scopes"`
	Auto       bool      `json:"auto"`  // true=同账号自动批准
	State      string    `json:"state"` // pending | approved | rejected
	ReceivedAt time.Time `json:"received_at"`
}

// 搭桥请求状态值。
const (
	BridgeStatePending  = "pending"
	BridgeStateApproved = "approved"
	BridgeStateRejected = "rejected"
)
