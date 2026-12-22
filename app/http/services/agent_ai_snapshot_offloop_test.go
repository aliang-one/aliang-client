package services

// 快赢 #5:订阅快照构建离读循环。单 worker FIFO 保证同一连接上先后多次订阅的
// 快照按序入队——乱序 = 旧快照后到整体替换掉新状态(2026-11-09 审计吞流根因的
// 同款形态);每个会话都要真的订阅上,读循环不因 journal 读取被卡。

import (
	"reflect"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

func TestSnapshotBuildOffLoopOrdersAndSubscribes(t *testing.T) {
	m := newTestAISocketsManager(t)
	m.enableSnapshotBuildOffLoop()
	svc := &AgentService{ai: m}
	replies := make(chan map[string]interface{}, 8)
	sock := m.registerAISocket("local", func(p interface{}) error {
		replies <- p.(map[string]interface{})
		return nil
	})
	defer m.unregisterAISocket(sock.id)

	// 三次订阅:两个会话交错——FIFO 下快照必须按请求序到达。
	want := []string{"offloop-s1", "offloop-s2", "offloop-s1"}
	for _, sid := range want {
		svc.DispatchLocalAI(map[string]interface{}{
			"type":                   models.AgentEventAISessionSubscribe,
			"session_id":             sid,
			agentAIOriginSocketField: sock.id,
		}, func(p interface{}) error { return nil })
	}

	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < len(want) {
		select {
		case p := <-replies:
			if p["type"] != models.AgentEventAISessionSnapshot {
				t.Fatalf("期望快照,收到 %v", p["type"])
			}
			got = append(got, p["session_id"].(string))
		case <-deadline:
			t.Fatalf("离读循环快照只到 %d/%d: %v", len(got), len(want), got)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("快照入队乱序: got %v want %v", got, want)
	}
	if !sock.subscribed("offloop-s1") || !sock.subscribed("offloop-s2") {
		t.Fatal("两个会话都应订阅上")
	}
}

// 未开启离读循环(测试与直构路径的默认)保持同步:订阅帧处理完快照已入队——
// 既有「订阅 → 快照」断言的确定性不变。
func TestSnapshotBuildSyncByDefault(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	replies := make(chan map[string]interface{}, 8)
	sock := m.registerAISocket("local", func(p interface{}) error {
		replies <- p.(map[string]interface{})
		return nil
	})
	defer m.unregisterAISocket(sock.id)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":                   models.AgentEventAISessionSubscribe,
		"session_id":             "sync-s1",
		agentAIOriginSocketField: sock.id,
	}, func(p interface{}) error { return nil })
	// 快照经 socket pump 协程写出(入队与写出不同协程),与既有订阅用例同款
	// 有界等待;「同步」的判定由下面的开关断言承担。
	select {
	case p := <-replies:
		if p["session_id"] != "sync-s1" {
			t.Fatalf("快照会话错: %v", p["session_id"])
		}
	case <-time.After(time.Second):
		t.Fatal("订阅未回快照")
	}
	if m.snapshotBuildOffLoop {
		t.Fatal("默认不应开启离读循环")
	}
}
