//go:build linux

package services

// tmux Esc 投递内核（injectEscapeIntoTty）：查找与发送都走接缝桩，验证参数透传
// 与目标校验——socket 路径与 pane id 会作为 argv 交给 tmux，不能吃任意值。不依赖
// 真实 tmux 与 /proc。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stubTmuxDelivery(t *testing.T, socket, pane string, lookupErr, sendErr error) (lookedTTY *string, sent *[]string) {
	t.Helper()
	var looked string
	var calls []string
	previousLookup, previousSend := tmuxPaneLookup, tmuxSendEscape
	tmuxPaneLookup = func(tty string) (string, string, error) {
		looked = tty
		return socket, pane, lookupErr
	}
	tmuxSendEscape = func(socket, paneID string) error {
		calls = append(calls, socket+" "+paneID)
		return sendErr
	}
	t.Cleanup(func() { tmuxPaneLookup, tmuxSendEscape = previousLookup, previousSend })
	return &looked, &calls
}

func userTmuxSocket(name string) string {
	return filepath.Join("/tmp", fmt.Sprintf("tmux-%d", os.Getuid()), name)
}

func TestInjectEscapeIntoTtySendsEscapeToOwningPane(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", "")
	looked, sent := stubTmuxDelivery(t, userTmuxSocket("default"), "%3", nil, nil)

	require.NoError(t, injectEscapeIntoTty("/dev/pts/2"))

	assert.Equal(t, "/dev/pts/2", *looked)
	assert.Equal(t, []string{userTmuxSocket("default") + " %3"}, *sent)
}

func TestInjectEscapeIntoTtyRefusesForeignTargets(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", "")
	cases := []struct {
		name, socket, pane string
	}{
		{"socket 不在本用户 tmux 目录", "/tmp/evil/x", "%3"},
		{"socket 带路径穿越", userTmuxSocket("default") + "/../../x", "%3"},
		{"别人的 tmux 目录", filepath.Join("/tmp", fmt.Sprintf("tmux-%d", os.Getuid()+1), "default"), "%3"},
		{"pane id 缺 % 前缀", userTmuxSocket("default"), "3"},
		{"pane id 带分隔符", userTmuxSocket("default"), "%3;reboot"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sent := stubTmuxDelivery(t, tc.socket, tc.pane, nil, nil)
			err := injectEscapeIntoTty("/dev/pts/2")
			require.Error(t, err)
			assert.Empty(t, *sent, "非法目标不得执行 tmux send-keys")
		})
	}
}

func TestInjectEscapeIntoTtyPropagatesLookupAndSendErrors(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", "")
	t.Run("找不到 pane", func(t *testing.T) {
		_, sent := stubTmuxDelivery(t, "", "", errors.New("no tmux pane owns tty /dev/pts/2"), nil)
		err := injectEscapeIntoTty("/dev/pts/2")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no tmux pane")
		assert.Empty(t, *sent)
	})
	t.Run("send-keys 失败", func(t *testing.T) {
		_, sent := stubTmuxDelivery(t, userTmuxSocket("default"), "%3", nil, errors.New("tmux send-keys: exit status 1"))
		err := injectEscapeIntoTty("/dev/pts/2")
		require.Error(t, err)
		assert.Len(t, *sent, 1)
	})
}

func TestValidTmuxSocketPathHonorsTMUXTMPDIR(t *testing.T) {
	custom := t.TempDir()
	t.Setenv("TMUX_TMPDIR", custom)
	assert.True(t, validTmuxSocketPath(filepath.Join(custom, fmt.Sprintf("tmux-%d", os.Getuid()), "work")))
	assert.False(t, validTmuxSocketPath(filepath.Join(custom, fmt.Sprintf("tmux-%d", os.Getuid()), "a/b")))
	// 设了 TMUX_TMPDIR 之后默认 /tmp 目录不再被接受（只认当前配置的那一个）。
	assert.False(t, validTmuxSocketPath(userTmuxSocket("default")))
}
