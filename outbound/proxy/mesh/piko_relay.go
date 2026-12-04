package mesh

import (
	"context"
	"errors"
	"net"
	"net/url"

	pikoclient "github.com/andydunstall/piko/client"
)

// ErrRelayUnavailable 中继载体不可用:proxy url 未配置(软失败契约,与
// app/tunnel 的同名义务对齐——该包未导出,此处独立定义供 core 进程路径用)。
var ErrRelayUnavailable = errors.New("mesh relay carrier unavailable: proxy url not configured")

// DialPikoRelay 用给定 piko 代理面配置拨中继载体端点。
//
// 不依赖 app/tunnel 的 Manager:core 进程(56432 代理流量的 mesh 拨号在此)
// 没有隧道,配置经 IPC 从 agent 进程同步(见 processor/tcp 的
// SetMeshRelayConfig);agent 进程自己的 Manager.dialMeshEndpoint 走原路径,
// 两者共用 piko client 的拨号语义。
func DialPikoRelay(ctx context.Context, proxyURL *url.URL, token, endpointID string) (net.Conn, error) {
	if proxyURL == nil {
		return nil, ErrRelayUnavailable
	}
	dialer := &pikoclient.Dialer{URL: proxyURL, Token: token}
	conn, err := dialer.Dial(ctx, endpointID)
	if err != nil {
		return nil, err
	}
	return conn, nil
}
