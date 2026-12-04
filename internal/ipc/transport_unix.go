//go:build darwin || linux

package ipc

import (
	"fmt"
	"net"
	"os"
	"runtime"
)

// unixTransport implements Transport using Unix Domain Socket.
type unixTransport struct {
	path string
}

// NewTransport creates a new Unix Domain Socket transport.
func NewTransport() Transport {
	return &unixTransport{path: SocketPath()}
}

func (t *unixTransport) Listen() (net.Listener, error) {
	// Remove existing socket file
	os.Remove(t.path)

	// Create socket
	listener, err := net.Listen("unix", t.path)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on unix socket %s: %w", t.path, err)
	}

	// 权限:非 root 部署收到 0600(同用户可读写,其他本机用户连不上,
	// DEBT-08 简单版);root 部署保持 0666——core 以 root 跑、agent 以
	// 普通用户跑的形态下收紧会让 agent 连不上,那套形态的组权限方案
	// 待需要时再做。Windows 管道(SYSTEM 服务 + 用户态 agent)保持现状。
	perm := os.FileMode(0600)
	if os.Geteuid() == 0 {
		perm = 0666
	}
	if err := os.Chmod(t.path, perm); err != nil {
		listener.Close()
		return nil, fmt.Errorf("failed to set socket permissions: %w", err)
	}

	return listener, nil
}

func (t *unixTransport) Dial() (net.Conn, error) {
	conn, err := net.Dial("unix", t.path)
	if err != nil {
		return nil, fmt.Errorf("failed to dial unix socket %s: %w", t.path, err)
	}
	return conn, nil
}

func (t *unixTransport) SocketPath() string {
	return t.path
}

// EnsureRunDir ensures the parent directory of the socket exists.
func EnsureRunDir() error {
	runDir := "/var/run"
	if runtime.GOOS == "linux" {
		runDir = "/run"
	}
	return os.MkdirAll(runDir, 0755)
}
