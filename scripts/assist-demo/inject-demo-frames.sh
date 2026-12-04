#!/bin/bash
# inject-demo-frames.sh — 向 mock 云端注入一套 rrweb 演示帧:
#   Meta(带采集端绝对 href,喂 F4 collector)→ FullSnapshot(带绝对 URL 图标)→
#   mousemove 序列(F1 指针叠加层)→ ViewportResize(F2 双通道)→ mutation 计数器跳动。
# 用法: inject-demo-frames.sh <session_id> [mock_addr]
set -euo pipefail
SID="${1:?session_id required}"
MOCK="${2:-http://127.0.0.1:56499}"
TS() { python3 -c 'import time; print(int(time.time()*1000))'; }

# 1) Meta
python3 - "$SID" "$MOCK" <<'PY'
import json, sys, time, urllib.request
sid, mock = sys.argv[1], sys.argv[2]
def post(path, payload):
    req = urllib.request.Request(mock + path, data=json.dumps(payload).encode(),
                                 headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(req) as r:
        body = json.load(r)
        assert body.get('ok'), body
        return body

now = lambda: int(time.time() * 1000)

post('/rr-event', {'session_id': sid, 'data': {
    'type': 4, 'timestamp': now(),
    'data': {'href': 'https://console.example.com/assist/abc123/service/', 'width': 1280, 'height': 800},
}})

# 2) FullSnapshot(采集端绝对 logo URL → 观看端 F4 归一为 /assist/service/assets/logo.svg)
snap = {"type": 2, "timestamp": now(), "data": {
    "node": {"type": 0, "childNodes": [
        {"type": 2, "tagName": "html", "id": 1, "attributes": {"lang": "zh-CN"}, "childNodes": [
            {"type": 2, "tagName": "head", "id": 2, "childNodes": [
                {"type": 2, "tagName": "title", "id": 201, "childNodes": [
                    {"type": 3, "textContent": "远程协助演示页", "id": 202}]},
            ]},
            {"type": 2, "tagName": "body", "id": 3,
             "attributes": {"style": "background:linear-gradient(135deg,#0f2027,#2c5364);margin:0;font-family:-apple-system,sans-serif;color:#fff;"},
             "childNodes": [
                {"type": 2, "tagName": "div", "id": 10,
                 "attributes": {"id": "topbar", "style": "display:flex;align-items:center;gap:16px;padding:18px 28px;background:rgba(255,255,255,0.08);"},
                 "childNodes": [
                    {"type": 2, "tagName": "img", "id": 11,
                     "attributes": {"src": "https://console.example.com/assist/abc123/service/assets/logo.svg", "style": "width:36px;height:36px;"},
                     "childNodes": []},
                    {"type": 2, "tagName": "span", "id": 12,
                     "attributes": {"style": "font-size:22px;font-weight:600;"},
                     "childNodes": [{"type": 3, "textContent": "AliangGate 远程协助 · 页面镜像直播", "id": 121}]},
                    {"type": 2, "tagName": "span", "id": 13,
                     "attributes": {"style": "margin-left:auto;font-size:13px;color:#9fd8ff;"},
                     "childNodes": [{"type": 3, "textContent": "--:--:--", "id": 131}]},
                 ]},
                {"type": 2, "tagName": "div", "id": 20,
                 "attributes": {"id": "hero", "style": "margin:60px auto;max-width:720px;text-align:center;padding:48px;background:rgba(255,255,255,0.06);border-radius:18px;box-shadow:0 8px 32px rgba(0,0,0,0.35);"},
                 "childNodes": [
                    {"type": 2, "tagName": "h1", "id": 21,
                     "attributes": {"style": "font-size:34px;margin:0 0 18px;"},
                     "childNodes": [{"type": 3, "textContent": "rrweb 页面镜像 · 实时渲染中", "id": 211}]},
                    {"type": 2, "tagName": "p", "id": 22,
                     "attributes": {"style": "font-size:16px;line-height:1.8;color:#d8ecf7;"},
                     "childNodes": [{"type": 3, "textContent": "S7 底座缓存+注册即回放已上线:任何时点加入的观看端都会收到设备侧缓存的底座,不再依赖恰逢其会。", "id": 221}]},
                    {"type": 2, "tagName": "div", "id": 23,
                     "attributes": {"id": "counter", "style": "margin-top:24px;font-size:28px;color:#7cf7c4;font-variant-numeric:tabular-nums;"},
                     "childNodes": [{"type": 3, "textContent": "0", "id": 231}]},
                 ]},
             ]},
        ]},
    ]},
    "initialOffset": {"top": 0, "left": 0},
}}
post('/rr-snapshot', {'session_id': sid, 'data': json.dumps([snap])})


# 3) mousemove 序列(F1:叠加层应跟随这些录制端坐标)
for (x, y, dt) in [(200, 120, 0), (420, 180, 300), (640, 260, 300), (760, 330, 300)]:
    post('/rr-event', {'session_id': sid, 'data': {'type': 3, 'timestamp': now(),
        'data': {'source': 1, 'x': x, 'y': y, 'positions': [{'x': x, 'y': y, 'id': 999, 'timeOffset': 0}]}}})
    time.sleep(dt / 1000)

# 4) MouseInteraction down/up(F1 按下态)
post('/rr-event', {'session_id': sid, 'data': {'type': 3, 'timestamp': now(),
    'data': {'source': 2, 'type': 2, 'x': 760, 'y': 330, 'id': 999}}})
time.sleep(0.2)
post('/rr-event', {'session_id': sid, 'data': {'type': 3, 'timestamp': now(),
    'data': {'source': 2, 'type': 3, 'x': 760, 'y': 330, 'id': 999}}})

# 5) ViewportResize(F2:尺寸第二通道 1440x900)
post('/rr-event', {'session_id': sid, 'data': {'type': 3, 'timestamp': now(),
    'data': {'source': 4, 'width': 1440, 'height': 900}}})

# 6) mutation 计数器:每 800ms 跳一次,共 10 跳(证明 live isSync 实时落地)
n0 = 231  # counter text node id
for i in range(1, 11):
    post('/rr-event', {'session_id': sid, 'data': {'type': 3, 'timestamp': now(),
        'data': {'source': 0, 'texts': [{'id': n0, 'value': str(i)}]}}})
    time.sleep(0.8)

print('demo frames injected:', sid)
PY
