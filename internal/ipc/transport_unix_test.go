//go:build darwin || linux

package ipc

import (
	"os"
	"fmt"
	"testing"
)

// TestUnixSocketPermissionsNonRoot 非 root 部署的 socket 文件权限须为
// 0600(DEBT-08 简单版:同用户可读写,其他本机用户连不上)。root 环境
// 跳过——那套形态保持 0666,见 transport_unix.go 注释。
func TestUnixSocketPermissionsNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 环境保持 0666,本测试只覆盖非 root 形态")
	}
	// macOS 的 sun_path 上限 104 字节,t.TempDir() 的路径会超;用 /tmp 短路径。
	sockPath := fmt.Sprintf("/tmp/aliang-ipc-perm-%d.sock", os.Getpid())
	t.Cleanup(func() { _ = os.Remove(sockPath) })
	tr := &unixTransport{path: sockPath}
	ln, err := tr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	info, err := os.Stat(tr.path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("socket perm = %o, want 600", perm)
	}
}
