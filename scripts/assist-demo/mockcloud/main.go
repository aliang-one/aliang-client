// mockcloud — 远程协助本地联调「假云端」(2026-11-28 初版 /tmp 版本于 12-03 重启后
// 丢失,本版按同契约重建;挪到 ~/assist-dev 防再次被 /tmp 清理)。
//
//	设备 WS  GET  /ws/agent            — 设备侧拨入(Authorization 任意值都收,
//	                                     X-Aliang-Device-ID 做设备登记键)
//	控制面   GET  /healthz /status /devices /log[?type=&dir=&limit=]
//	         POST /approve /reject /term-in /term-resize /rr-event /rr-snapshot
//	              /nav /end /state /raw
//
// 下行帧从控制面 POST 进来按设备广播(或按 device_id 定投);设备上行帧进
// 环形日志(/log 查询)。rr 帧(assist.rr.*)出站时自动重戳 timestamp=now——
// mock 语义:采集时钟=当下,配合观看端 startLive(未来 baseline) 全走 isSync。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type frameLog struct {
	TS       time.Time              `json:"ts"`
	Dir      string                 `json:"dir"` // up(设备→云) / down(云→设备)
	DeviceID string                 `json:"device_id"`
	Type     string                 `json:"type"`
	Frame    map[string]interface{} `json:"frame"`
}

type deviceConn struct {
	id string
	ws *websocket.Conn
	mu sync.Mutex // 写串行(gorilla 并发写禁)
}

type mockCloud struct {
	mu      sync.Mutex
	devices map[string]*deviceConn
	ring    []frameLog // 上行帧环形日志
	upseq   int
}

const ringCap = 2000

func (m *mockCloud) logFrame(dir, deviceID string, frame map[string]interface{}) {
	typ, _ := frame["type"].(string)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ring = append(m.ring, frameLog{TS: time.Now(), Dir: dir, DeviceID: deviceID, Type: typ, Frame: frame})
	if len(m.ring) > ringCap {
		m.ring = m.ring[len(m.ring)-ringCap:]
	}
}

// restamp 递归重戳 rr 事件(单事件/数组/包装对象)的 timestamp=now。
func restamp(v interface{}, now int64) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		if _, ok := t["type"]; ok {
			if _, ok := t["timestamp"]; ok {
				t["timestamp"] = now
			}
		}
		for k, vv := range t {
			t[k] = restamp(vv, now)
		}
		return t
	case []interface{}:
		for i := range t {
			t[i] = restamp(t[i], now)
		}
		return t
	default:
		return v
	}
}

func (m *mockCloud) sendDown(dev *deviceConn, frame map[string]interface{}) error {
	typ, _ := frame["type"].(string)
	// rr 族重戳:mock 语义「采集时钟=当下」(观看端未来 baseline 全走 isSync)。
	if strings.HasPrefix(typ, "assist.rr.") {
		if data, ok := frame["data"]; ok {
			frame["data"] = restamp(data, time.Now().UnixMilli())
		}
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	dev.mu.Lock()
	defer dev.mu.Unlock()
	dev.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return dev.ws.WriteMessage(websocket.TextMessage, b)
}

// broadcastDown 控制面下行:按 device_id 定投,空=广播全员。返回投递名单。
func (m *mockCloud) broadcastDown(frame map[string]interface{}, deviceID string) []string {
	m.mu.Lock()
	targets := make([]*deviceConn, 0, len(m.devices))
	for id, dev := range m.devices {
		if deviceID == "" || id == deviceID {
			targets = append(targets, dev)
		}
	}
	m.mu.Unlock()
	delivered := make([]string, 0, len(targets))
	for _, dev := range targets {
		if err := m.sendDown(dev, frame); err == nil {
			delivered = append(delivered, dev.id)
		}
	}
	m.logFrame("down", strings.Join(delivered, ","), frame)
	return delivered
}

func (m *mockCloud) handleWS(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade: %v", err)
		return
	}
	devID := r.Header.Get("X-Aliang-Device-ID")
	if devID == "" {
		devID = fmt.Sprintf("dev-anon-%d", time.Now().UnixNano()%100000)
	}
	dev := &deviceConn{id: devID, ws: ws}
	m.mu.Lock()
	m.devices[devID] = dev
	m.mu.Unlock()
	log.Printf("device connected: %s", devID)
	defer func() {
		m.mu.Lock()
		delete(m.devices, devID)
		m.mu.Unlock()
		log.Printf("device disconnected: %s", devID)
		_ = ws.Close()
	}()

	// 握手即回 registered(生产语义:注册确认后设备才开闸下行处理)。
	_ = m.sendDown(dev, map[string]interface{}{
		"type": "agent.registered", "device_id": devID, "ok": true,
	})

	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var frame map[string]interface{}
		if json.Unmarshal(raw, &frame) != nil {
			continue
		}
		m.logFrame("up", devID, frame)
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mockCloud) decodeBody(w http.ResponseWriter, r *http.Request, into interface{}) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
		return false
	}
	return true
}

func str(v interface{}) string {
	s, _ := v.(string)
	return s
}

// ctrlDownlink 生成控制面下行注入 handler:frame.type 定死,必填键校验。
// extra 前置补帧键(如 end 帧的 reason 在 body 里但直通 frame)。
func (m *mockCloud) ctrlDownlink(frameType string, required []string, extra func(map[string]interface{}, map[string]interface{}) map[string]interface{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if !m.decodeBody(w, r, &body) {
			return
		}
		frame := map[string]interface{}{"type": frameType}
		for _, key := range required {
			v, ok := body[key]
			if !ok || v == nil {
				writeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": key + " required"})
				return
			}
			frame[key] = v
		}
		for _, key := range []string{"reason", "url"} {
			if v, ok := body[key]; ok {
				frame[key] = v
			}
		}
		if extra != nil {
			frame = extra(frame, body)
		}
		delivered := m.broadcastDown(frame, str(body["device_id"]))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "delivered_to": delivered, "frame": frame})
	}
}

func main() {
	addr := flag.String("addr", "127.0.0.1:56499", "listen address")
	flag.Parse()
	m := &mockCloud{devices: map[string]*deviceConn{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
	})
	mux.HandleFunc("/ws/agent", m.handleWS)

	// agent HTTP 面:注册 + 状态同步(设备 register_sync 链路必经;鉴权头
	// 任意值都收——mock 语义「凭据恒有效」)。
	mux.HandleFunc("/api/devices/register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		deviceID := str(body["device_id"])
		if deviceID == "" {
			deviceID = "dev-mock-unknown"
		}
		m.logFrame("up", deviceID, map[string]interface{}{"type": "http.register", "device_id": deviceID})
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"device_id": deviceID,
			"device": map[string]interface{}{
				"id": deviceID, "device_id": deviceID, "name": "assist-dev-mac",
				"platform": "darwin", "status": "online", "registered": true,
			},
			"user_id":  "mock-user",
			"bound_at": time.Now().UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("/api/agent/status", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		deviceID := str(body["device_id"])
		m.logFrame("up", deviceID, map[string]interface{}{"type": "http.status_sync"})
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok": true, "status": "online", "project_count": 0, "vibe_session_count": 0,
			"device": map[string]interface{}{"id": deviceID, "device_id": deviceID, "status": "online"},
		})
	})

	// approve/reject:信令帧(session_id 必填)。
	mux.HandleFunc("/approve", m.ctrlDownlink("assist.approved", []string{"session_id"}, nil))
	mux.HandleFunc("/reject", m.ctrlDownlink("assist.rejected", []string{"session_id"}, nil))
	// end:reason 必填(设备拒无 reason 的 end 帧)。
	mux.HandleFunc("/end", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if !m.decodeBody(w, r, &body) {
			return
		}
		sid := str(body["session_id"])
		reason := str(body["reason"])
		if sid == "" || reason == "" {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "session_id and reason required"})
			return
		}
		frame := map[string]interface{}{"type": "assist.end", "session_id": sid, "reason": reason}
		delivered := m.broadcastDown(frame, str(body["device_id"]))
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "delivered_to": delivered, "frame": frame})
	})
	// term-in/term-resize:透传终端帧。
	mux.HandleFunc("/term-in", m.ctrlDownlink("terminal.input", []string{"session_id", "data"}, nil))
	mux.HandleFunc("/term-resize", m.ctrlDownlink("terminal.resize", []string{"session_id"}, nil))
	// rr 族/nav/state:透传。
	mux.HandleFunc("/rr-event", m.ctrlDownlink("assist.rr.event", []string{"session_id", "data"}, nil))
	mux.HandleFunc("/rr-snapshot", m.ctrlDownlink("assist.rr.snapshot", []string{"session_id", "data"}, nil))
	mux.HandleFunc("/nav", m.ctrlDownlink("assist.nav", []string{"session_id", "url"}, nil))
	mux.HandleFunc("/state", m.ctrlDownlink("assist.state", []string{"session_id", "state"}, nil))
	// raw 自由注入:frame.type 必填。
	mux.HandleFunc("/raw", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			DeviceID string                 `json:"device_id"`
			Frame    map[string]interface{} `json:"frame"`
		}
		if !m.decodeBody(w, r, &body) {
			return
		}
		if body.Frame == nil || str(body.Frame["type"]) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "frame.type required"})
			return
		}
		delivered := m.broadcastDown(body.Frame, body.DeviceID)
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "delivered_to": delivered})
	})

	mux.HandleFunc("/devices", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		list := make([]map[string]interface{}, 0, len(m.devices))
		for id := range m.devices {
			list = append(list, map[string]interface{}{"device_id": id, "connected": true, "registered": true, "last_seen": time.Now().UTC().Format(time.RFC3339)})
		}
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "devices": list})
	})
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := 200
		if v := q.Get("limit"); v != "" {
			fmt.Sscanf(v, "%d", &limit)
		}
		m.mu.Lock()
		out := make([]frameLog, 0, limit)
		for i := len(m.ring) - 1; i >= 0 && len(out) < limit; i-- {
			e := m.ring[i]
			if t := q.Get("type"); t != "" && e.Type != t {
				continue
			}
			if dir := q.Get("dir"); dir != "" && e.Dir != dir {
				continue
			}
			out = append(out, e)
		}
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "count": len(out), "frames": out})
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		n := len(m.devices)
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "devices_connected": n, "ts": time.Now().UTC().Format(time.RFC3339)})
	})

	log.Printf("mockcloud listening on %s (control plane + device WS /ws/agent)", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
