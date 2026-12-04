#!/bin/bash
# run-dev-agent.sh — 远程协助隔离 dev agent + mock 云端(2026-12-03 重建版,
# /tmp 版随重启丢失;家目录挪 ~/assist-dev 防 /tmp 清理;mockcloud 源码同目录)。
#
# 与已安装的正式 agent 完全并行跑第二实例:
#   HOME=~/assist-dev/home                 → 状态/身份/锁/DB 全落这里(cmd/agent
#                                            会 unset ALIANG_DATA_DIR,HOME 是唯一隔离杆)
#   ALIANG_USER_AGENT_ADDR=127.0.0.1:56493 → dev agent 监听此口(不占 56433)
#   ALIANG_SESSION_OWNER_ADDR=http://127.0.0.1:56493 → owner 回环拨自己
#   --config ~/assist-dev/config.json      → AgentServer 指向 mock(56499)
#
# 端口被占一律拒绝,绝不杀任何进程。正式 agent(56431/56433)零接触。
set -euo pipefail

ROOT="${ASSIST_DEV_ROOT:-$HOME/assist-dev}"
REPO="${ASSIST_DEV_REPO:-/Users/mac/MyProgram/GoProgram/nursor/alianggate}"
DEV_AGENT_ADDR="${ASSIST_DEV_AGENT_ADDR:-127.0.0.1:56493}"
MOCK_ADDR="${ASSIST_DEV_MOCK_ADDR:-127.0.0.1:56499}"
HOME_DIR="$ROOT/home"
LOG_DIR="$ROOT/logs"
AUTH_TOKEN="${ASSIST_DEV_TOKEN:-mock-dev-token}"

mkdir -p "$HOME_DIR" "$LOG_DIR" "$ROOT/data"

port_in_use() { lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1; }
port_owner() { lsof -nP -iTCP:"$1" -sTCP:LISTEN 2>/dev/null | tail -n +2 | awk '{print $1, $2}' | head -1; }
die() { echo "run-dev-agent: $*" >&2; exit 1; }

# --- already running? -------------------------------------------------------
if [ -f "$ROOT/agent-dev.pid" ] && kill -0 "$(cat "$ROOT/agent-dev.pid")" 2>/dev/null; then
  die "dev agent already running (pid $(cat "$ROOT/agent-dev.pid")); use $ROOT/stop-dev.sh first"
fi
if [ -f "$ROOT/mockcloud.pid" ] && kill -0 "$(cat "$ROOT/mockcloud.pid")" 2>/dev/null; then
  die "mockcloud already running (pid $(cat "$ROOT/mockcloud.pid")); use $ROOT/stop-dev.sh first"
fi

# --- port occupancy: refuse, never kill -------------------------------------
mock_port="${MOCK_ADDR##*:}"
dev_port="${DEV_AGENT_ADDR##*:}"
if port_in_use "$mock_port"; then
  die "port $mock_port (mock cloud) occupied by: $(port_owner "$mock_port")"
fi
if port_in_use "$dev_port"; then
  die "port $dev_port (dev agent) occupied by: $(port_owner "$dev_port") — pick another via ASSIST_DEV_AGENT_ADDR"
fi

echo "== installed agent (read-only probe; NOT touched) =="
for p in 56431 56433; do
  if port_in_use "$p"; then echo "   port $p: UP ($(port_owner "$p"))"; else echo "   port $p: down"; fi
done

# --- build -------------------------------------------------------------------
echo "== building dev agent binary =="
( cd "$REPO" && go build -o "$ROOT/agent-dev" ./cmd/aliang ) || die "agent build failed"
chmod +x "$ROOT/agent-dev"

echo "== building mock cloud =="
( cd "$ROOT/mockcloud" && go build -o "$ROOT/mockcloud-bin" . ) || die "mock build failed"

# --- config(缓存:已有则复用,键缺失才补写)-----------------------------------
if [ ! -f "$ROOT/config.json" ]; then
  cat > "$ROOT/config.json" <<EOF
{
  "server": "http://${MOCK_ADDR}",
  "core": {
    "api_server": "http://${MOCK_ADDR}",
    "aliangServer": {
      "type": "aliang",
      "core_server": "127.0.0.1:${mock_port}",
      "agent_server": "http://${MOCK_ADDR}"
    }
  }
}
EOF
fi

# --- start mock --------------------------------------------------------------
nohup "$ROOT/mockcloud-bin" --addr "$MOCK_ADDR" > "$LOG_DIR/mockcloud.log" 2>&1 &
echo $! > "$ROOT/mockcloud.pid"
for i in $(seq 1 30); do
  curl -fsS "http://$MOCK_ADDR/healthz" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS "http://$MOCK_ADDR/healthz" >/dev/null || die "mock cloud failed to come up; see $LOG_DIR/mockcloud.log"

# --- start dev agent ---------------------------------------------------------
# HOME 是隔离杆(cmd/agent unset ALIANG_DATA_DIR/ALIANG_CACHE_DIR;状态/身份/
# 锁全走 $HOME/.aliang)。ALIANG_MANAGEMENT_ADDR 覆写 core 监听口(5d752ee6)。
env -i HOME="$HOME_DIR" PATH="$PATH" \
  ALIANG_USER_AGENT_ADDR="$DEV_AGENT_ADDR" \
  ALIANG_SESSION_OWNER_ADDR="http://$DEV_AGENT_ADDR" \
  ALIANG_MANAGEMENT_ADDR="127.0.0.1:56431" \
  nohup "$ROOT/agent-dev" agent --config "$ROOT/config.json" > "$LOG_DIR/agent-dev.log" 2>&1 &
echo $! > "$ROOT/agent-dev.pid"
for i in $(seq 1 60); do
  curl -fsS "http://$DEV_AGENT_ADDR/api/agent/status" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS "http://$DEV_AGENT_ADDR/api/agent/status" >/dev/null || { tail -30 "$LOG_DIR/agent-dev.log"; die "dev agent failed to come up"; }

# --- register against the mock + open the WS (the real chain) ---------------
echo "== registering dev agent against mock + opening remote WS =="
curl -fsS -X POST "http://$DEV_AGENT_ADDR/api/agent/sync" \
  -H "X-Aliang-User-Authorization: Bearer $AUTH_TOKEN" > "$LOG_DIR/sync.json" 2>&1 \
  || { tail -30 "$LOG_DIR/agent-dev.log"; die "sync/register failed; see $LOG_DIR/agent-dev.log"; }

# --- assist master switch on ------------------------------------------------
curl -fsS -X POST "http://$DEV_AGENT_ADDR/api/agent/assist/gates" \
  -H 'Content-Type: application/json' -d '{"enabled":true}' > "$LOG_DIR/gates.json" \
  || die "assist gates toggle failed"

sleep 1
echo "== status =="
curl -fsS "http://$DEV_AGENT_ADDR/api/agent/status" | python3 -c 'import json,sys; d=json.load(sys.stdin).get("data") or {}; print(json.dumps({k:d.get(k) for k in ("status","enabled","registered","remote_connected","agent_server","sync_status","sync_message")}, ensure_ascii=False))'
curl -fsS "http://$DEV_AGENT_ADDR/api/agent/assist/gates"

cat <<EOF

== harness ready ==
 dev agent    : http://$DEV_AGENT_ADDR   (pid $(cat "$ROOT/agent-dev.pid"), log $LOG_DIR/agent-dev.log)
 mock cloud   : http://$MOCK_ADDR        (pid $(cat "$ROOT/mockcloud.pid"), log $LOG_DIR/mockcloud.log)

 full assist chain (申请→批准→终端→观看→结束):
   1. 申请     curl -X POST http://$DEV_AGENT_ADDR/api/agent/assist/request -H 'Content-Type: application/json' -d '{"message":"请协助"}'
      → mock GET  http://$MOCK_ADDR/log?type=assist.request  shows the uplink
   2. 批准     curl -X POST http://$MOCK_ADDR/approve -H 'Content-Type: application/json' -d '{"session_id":"<sid>"}'
      → device self-authorizes a PTY; uplink terminal.created in /log
   3. 终端     curl -X POST http://$MOCK_ADDR/term-in -H 'Content-Type: application/json' -d '{"session_id":"<sid>","data":"echo hi\n"}'
      → uplink terminal.output carries the bytes
   4. 观看     ws://$DEV_AGENT_ADDR/api/agent/assist/stream  (viewer WS: terminal.output + assist.rr.* + assist.end)
      mirror injection: curl -X POST http://$MOCK_ADDR/rr-event  -H 'Content-Type: application/json' -d '{"session_id":"<sid>","data":{...rrweb event...}}'
                        curl -X POST http://$MOCK_ADDR/rr-snapshot -H 'Content-Type: application/json' -d '{"session_id":"<sid>","data":{"events":[...]}}'
                        curl -X POST http://$MOCK_ADDR/nav -H 'Content-Type: application/json' -d '{"session_id":"<sid>","url":"..."}'
   5. 结束     curl -X POST http://$MOCK_ADDR/end -H 'Content-Type: application/json' -d '{"session_id":"<sid>","reason":"admin_end"}'
      (reason REQUIRED — device rejects reason-less end frames)

 observation: curl "http://$MOCK_ADDR/log?limit=N" ; curl http://$MOCK_ADDR/devices
 stop:        $ROOT/stop-dev.sh   (kills ONLY the two pids above)
EOF
