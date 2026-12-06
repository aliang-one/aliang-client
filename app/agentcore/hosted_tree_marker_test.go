//go:build !windows

package agentcore

import (
	"os"
	"strconv"
	"testing"
)

// RUN-03:owner 标记恒只留一条、值 = 本进程 pid;继承来的陈旧标记先剔除;
// nil(继承语义)也落标记。
func TestMarkHostedEnv(t *testing.T) {
	want := HostedTreeOwnerEnv + "=" + strconv.Itoa(os.Getpid())
	got := MarkHostedEnv([]string{"A=1", HostedTreeOwnerEnv + "=999"})
	if len(got) != 2 || got[0] != "A=1" || got[1] != want {
		t.Fatalf("应剔除陈旧标记并追加本进程标记, got %v", got)
	}
	fromNil := MarkHostedEnv(nil)
	if len(fromNil) < 2 || fromNil[len(fromNil)-1] != want {
		t.Fatalf("nil(继承)应落当前环境 + 标记, got %d 条, 末条 %q", len(fromNil), fromNil[len(fromNil)-1])
	}
}
