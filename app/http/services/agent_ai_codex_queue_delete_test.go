package services

// deleteRemoteQueuedSubmission 的单元测试(agent_ai_codex_queue_delete.go):用 io.Pipe
// 伪造一次短命 codex app-server,按行回 JSON-RPC,断言三帧协议形状与 deleted/err 语义。
// 不依赖真 codex 二进制、不依赖平台 shell。原与 §4.8 重启恢复的用例同文件
// (agent_ai_codex_remote_recovery_test.go),恢复移除后(2026-12-21 终审)只剩本组。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- thread/queue/delete ----

// fakeCodexQueueDeleteProcess 用 io.Pipe 伪造一次 app-server：按行读 stdin，对 id=0
// 回 initReply、对 id=1 回 deleteReply（空串 = 不应答，用来测超时）；收到的每条
// 请求原样送进返回的 channel 供断言。
func fakeCodexQueueDeleteProcess(t *testing.T, initReply, deleteReply string) <-chan map[string]interface{} {
	t.Helper()
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var once sync.Once
	proc := &codexAppServerOneShot{
		stdin:  stdinW,
		stdout: stdoutR,
		kill: func() {
			once.Do(func() {
				_ = stdinW.Close()
				_ = stdinR.Close()
				_ = stdoutW.Close()
				_ = stdoutR.Close()
			})
		},
	}
	orig := codexAppServerOneShotSpawn
	codexAppServerOneShotSpawn = func(context.Context, string) (*codexAppServerOneShot, error) { return proc, nil }
	t.Cleanup(func() { codexAppServerOneShotSpawn = orig; proc.kill() })
	received := make(chan map[string]interface{}, 8)
	go func() {
		sc := bufio.NewScanner(stdinR)
		for sc.Scan() {
			var msg map[string]interface{}
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			received <- msg
			switch fmt.Sprint(msg["id"]) {
			case "0":
				if initReply != "" {
					_, _ = io.WriteString(stdoutW, initReply+"\n")
				}
			case "1":
				if deleteReply != "" {
					_, _ = io.WriteString(stdoutW, deleteReply+"\n")
				}
			}
		}
	}()
	return received
}

func TestDeleteRemoteQueuedSubmission(t *testing.T) {
	tests := []struct {
		name        string
		initReply   string
		deleteReply string
		timeout     time.Duration
		wantDeleted bool
		wantErr     string // 子串；空 = 期望 err==nil
	}{
		{name: "deleted true", deleteReply: `{"id":1,"result":{"deleted":true}}`, timeout: 2 * time.Second, wantDeleted: true},
		{name: "deleted false = 已被消费", deleteReply: `{"id":1,"result":{"deleted":false}}`, timeout: 2 * time.Second},
		{name: "json-rpc error", deleteReply: `{"id":1,"error":{"code":-32600,"message":"thread not found"}}`, timeout: 2 * time.Second, wantErr: "thread not found"},
		{name: "initialize error 抢先定案", initReply: `{"id":0,"error":{"code":-32600,"message":"experimentalApi required"}}`, timeout: 2 * time.Second, wantErr: "initialize failed"},
		{name: "无应答 → ctx 超时", timeout: 150 * time.Millisecond, wantErr: "context deadline exceeded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			received := fakeCodexQueueDeleteProcess(t, tt.initReply, tt.deleteReply)
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()
			deleted, err := deleteRemoteQueuedSubmission(ctx, "/tmp/proj-del", " th-1 ", "q-1")
			if deleted != tt.wantDeleted {
				t.Fatalf("deleted = %v, 期望 %v (err=%v)", deleted, tt.wantDeleted, err)
			}
			if tt.wantErr == "" && err != nil {
				t.Fatalf("期望 err==nil, got %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("期望 err 含 %q, got %v", tt.wantErr, err)
			}
			// 协议形状：initialize 声明 experimentalApi；queue/delete 参数原样（trim 后）。
			var init, del map[string]interface{}
			for init == nil || del == nil {
				select {
				case msg := <-received:
					switch fmt.Sprint(msg["id"]) {
					case "0":
						init = msg
					case "1":
						del = msg
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("假进程没收到完整三帧: init=%v del=%v", init, del)
				}
			}
			params, _ := init["params"].(map[string]interface{})
			caps, _ := params["capabilities"].(map[string]interface{})
			if caps["experimentalApi"] != true {
				t.Fatalf("initialize 必须声明 capabilities.experimentalApi=true（E9 能力门）: %v", init)
			}
			if del["method"] != "thread/queue/delete" {
				t.Fatalf("method = %v", del["method"])
			}
			dp, _ := del["params"].(map[string]interface{})
			if dp["threadId"] != "th-1" || dp["queuedSubmissionId"] != "q-1" {
				t.Fatalf("queue/delete 参数 = %v", dp)
			}
		})
	}
}

func TestDeleteRemoteQueuedSubmissionRejectsEmptyIDsWithoutSpawn(t *testing.T) {
	spawned := 0
	orig := codexAppServerOneShotSpawn
	codexAppServerOneShotSpawn = func(context.Context, string) (*codexAppServerOneShot, error) {
		spawned++
		return nil, errors.New("unreachable")
	}
	t.Cleanup(func() { codexAppServerOneShotSpawn = orig })
	for _, in := range [][2]string{{"", "q"}, {"th", ""}, {" ", " "}} {
		if _, err := deleteRemoteQueuedSubmission(context.Background(), "/tmp/proj", in[0], in[1]); err == nil {
			t.Fatalf("空 id (%q,%q) 应报错", in[0], in[1])
		}
	}
	if spawned != 0 {
		t.Fatalf("空 id 不该 spawn 子进程, spawned=%d", spawned)
	}
}

func TestDeleteRemoteQueuedSubmissionSpawnError(t *testing.T) {
	orig := codexAppServerOneShotSpawn
	codexAppServerOneShotSpawn = func(context.Context, string) (*codexAppServerOneShot, error) {
		return nil, fmt.Errorf("AI CLI %q was not found in PATH", "codex")
	}
	t.Cleanup(func() { codexAppServerOneShotSpawn = orig })
	deleted, err := deleteRemoteQueuedSubmission(context.Background(), "/tmp/proj", "th-1", "q-1")
	if deleted || err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("spawn 失败应返回 (false, err): deleted=%v err=%v", deleted, err)
	}
}

// projectPath 必须原样穿到 spawn 缝（Fix 4）：短命 app-server 的 cmd.Dir 与
// runCodexAppServer 同源（spawnCodexAppServerOneShot 内部据它设 cmd.Dir，空串 = 不设）。
// 这里只钉穿线——cmd.Dir 本身只有真 spawn 才设，单测不拉 codex 二进制。
func TestDeleteRemoteQueuedSubmissionPassesProjectPathToSpawn(t *testing.T) {
	var gotPath string
	orig := codexAppServerOneShotSpawn
	codexAppServerOneShotSpawn = func(_ context.Context, projectPath string) (*codexAppServerOneShot, error) {
		gotPath = projectPath
		return nil, errors.New("stop before protocol")
	}
	t.Cleanup(func() { codexAppServerOneShotSpawn = orig })
	for _, want := range []string{"/tmp/proj-x", ""} {
		if _, err := deleteRemoteQueuedSubmission(context.Background(), want, "th-1", "q-1"); err == nil {
			t.Fatalf("假 spawn 返回错误应透传 (projectPath=%q)", want)
		}
		if gotPath != want {
			t.Fatalf("spawn 收到 projectPath=%q, 期望原样 %q", gotPath, want)
		}
	}
}
