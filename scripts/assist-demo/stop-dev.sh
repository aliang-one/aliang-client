#!/bin/bash
# stop-dev.sh — 只停本 harness 的两个进程(dev agent + mock cloud)。
# 已安装的正式 agent(launchctl one.aliang.aliang,56431/56433)零接触:
# 按 pidfile 精确杀,且杀前校验进程名。
set -u

ROOT="${ASSIST_DEV_ROOT:-$HOME/assist-dev}"

stop_pid() {
  local name="$1" pidfile="$2"
  [ -f "$pidfile" ] || { echo "$name: no pidfile, skip"; return 0; }
  local pid; pid="$(cat "$pidfile")"
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "$name: pid $pid not running, cleaning pidfile"
    rm -f "$pidfile"
    return 0
  fi
  local cmd; cmd="$(ps -p "$pid" -o comm= 2>/dev/null || true)"
  case "$cmd" in
    *agent-dev*|*mockcloud-bin*)
      kill -TERM "$pid" 2>/dev/null
      for _ in $(seq 1 20); do kill -0 "$pid" 2>/dev/null || break; sleep 0.3; done
      if kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid" 2>/dev/null; fi
      echo "$name: stopped (pid $pid)"
      ;;
    *)
      echo "$name: pid $pid is '$cmd' — not ours, refusing"
      ;;
  esac
  rm -f "$pidfile"
}

# dev agent 的子进程(core)也归它管:按进程名+HOME 路径精确匹配兜底。
pkill -TERM -f "$ROOT/agent-dev" 2>/dev/null || true

stop_pid "dev agent" "$ROOT/agent-dev.pid"
stop_pid "mockcloud" "$ROOT/mockcloud.pid"
echo "harness stopped. installed agent untouched."
