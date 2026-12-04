#!/bin/bash
# inject-live-loop.sh — 持续推 counter mutation(每 3s 一次),让观看页保持活性。
# 用法: inject-live-loop.sh <session_id> [mock_addr]
SID="${1:?session_id required}"
MOCK="${2:-http://127.0.0.1:56499}"
i=0
while true; do
  i=$((i+1))
  curl -fsS -X POST "$MOCK/rr-event" -H 'Content-Type: application/json' -d "{
    \"session_id\":\"$SID\",
    \"data\":{\"type\":3,\"timestamp\":$(python3 -c 'import time; print(int(time.time()*1000))'),\"data\":{\"source\":0,\"texts\":[{\"id\":231,\"value\":\"live $i\"}]}}
  }" >/dev/null 2>&1 || { sleep 3; continue; }
  sleep 3
done
