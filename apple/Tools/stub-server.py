#!/usr/bin/env python3
"""A tiny Acorn server stand-in for UI tests and simulator screenshots.

It serves the fixture JSON (AcornKit/Sources/AcornFixtures/Fixtures) over the
REST API in docs/PROTOCOL.md, plus a minimal /api/ws that sends `hello` and
streams a canned reply when you send a message. Standard library only.

  python3 apple/Tools/stub-server.py [--port 7799] [--fresh]

Pairing code: 123456. Any other code fails with the server's error envelope.
--fresh starts with no bots, so onboarding walks through brain + first bot.
This is test tooling only; the shipped apps have no demo mode.
"""
import argparse, base64, copy, hashlib, json, os, re, struct, threading, time, uuid
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse, parse_qs

HERE = os.path.dirname(os.path.abspath(__file__))
FIXTURES = os.path.join(HERE, "..", "AcornKit", "Sources", "AcornFixtures", "Fixtures")
TOKEN = "stub-token"
CODE = "123456"
UNUSED = {"/api/addresses": {"addresses": []}, "/api/apple": {"devices": [], "bots": {}}, "/api/chat-list": {"pins": [], "sections": [], "chats": {}},
          "/api/features": {"off": []}, "/api/groups": [], "/api/pages": [], "/api/tasks": [], "/api/turn-settings": {"fallback": None, "autoResume": False}}


def now():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def load(name):
    with open(os.path.join(FIXTURES, name + ".json")) as f:
        return json.load(f)


class State:
    def __init__(self, fresh):
        self.lock = threading.Lock()
        self.seq = 100
        self.sockets = []
        self.uploads = {}
        names = ["bots", "approvals", "notifications", "routines", "agents", "providers", "brains", "templates",
                 "connections", "catalog", "secrets", "rules", "devices", "memory-files", "files", "info", "channels", "skills"]
        self.data = {n: load(n) for n in names}
        self.threads = {}
        for f in os.listdir(FIXTURES):
            m = re.match(r"items-(.+)\.json$", f)
            if m:
                self.threads[m.group(1)] = load(f[:-5])["items"]
        if fresh:
            self.data["bots"] = []
            self.data["approvals"] = []
            self.data["notifications"] = []
            self.data["routines"] = []

    def emit(self, type_, data):
        with self.lock:
            self.seq += 1
            msg = json.dumps({"type": type_, "seq": self.seq, "data": data})
            socks = list(self.sockets)
        for s in socks:
            try:
                ws_send(s, msg)
            except OSError:
                with self.lock:
                    if s in self.sockets:
                        self.sockets.remove(s)


STATE = None


def ws_send(sock, text):
    payload = text.encode()
    header = bytes([0x81])
    n = len(payload)
    if n < 126:
        header += bytes([n])
    elif n < 65536:
        header += bytes([126]) + struct.pack(">H", n)
    else:
        header += bytes([127]) + struct.pack(">Q", n)
    sock.sendall(header + payload)


def ws_recv(sock):
    def exact(n):
        buf = b""
        while len(buf) < n:
            chunk = sock.recv(n - len(buf))
            if not chunk:
                raise OSError("closed")
            buf += chunk
        return buf
    b1, b2 = exact(2)
    op = b1 & 0x0F
    n = b2 & 0x7F
    if n == 126:
        n = struct.unpack(">H", exact(2))[0]
    elif n == 127:
        n = struct.unpack(">Q", exact(8))[0]
    mask = exact(4) if b2 & 0x80 else b"\0\0\0\0"
    data = bytes(c ^ mask[i % 4] for i, c in enumerate(exact(n)))
    return op, data


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        print("[stub]", self.command, self.path, flush=True)

    def send_json(self, obj, status=200):
        body = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def send_bytes(self, body, mime):
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def error(self, status, code, message, hint=None):
        self.send_json({"error": {"code": code, "message": message, "hint": hint}}, status)

    def body(self):
        n = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(n) if n else b""
        try:
            return json.loads(raw) if raw else {}
        except ValueError:
            return {}

    def authed(self, query):
        auth = self.headers.get("Authorization", "")
        return auth == f"Bearer {TOKEN}" or query.get("token", [None])[0] == TOKEN

    def do_GET(self):
        self.route("GET")

    def do_POST(self):
        self.route("POST")

    def do_PATCH(self):
        self.route("PATCH")

    def do_PUT(self):
        self.route("PUT")

    def do_DELETE(self):
        self.route("DELETE")

    def route(self, method):
        url = urlparse(self.path)
        path, q = url.path, parse_qs(url.query)
        d = STATE.data
        if path == "/api/info":
            return self.send_json(d["info"])
        if path == "/api/pair" and method == "POST":
            body = self.body()
            if body.get("code") != CODE:
                return self.error(400, "invalid_code", "That pairing code isn't valid.",
                                  "Codes expire after 10 minutes. Run `acorn pair` on the server for a new one.")
            dev = {"id": "dev_" + uuid.uuid4().hex[:6], "name": body.get("deviceName", "Device"), "platform": body.get("platform", "ios"),
                   "createdAt": now(), "lastSeenAt": now(), "online": True, "computer": None}
            return self.send_json({"token": TOKEN, "device": dev, "server": d["info"]})
        if not self.authed(q):
            return self.error(401, "unauthorized", "This device is no longer paired.", "Pair it again from Settings › Devices.")
        if path == "/api/ws":
            return self.websocket()

        simple = {"/api/bots": "bots", "/api/approvals": "approvals", "/api/notifications": "notifications",
                  "/api/routines": "routines", "/api/agents": "agents", "/api/providers": "providers", "/api/brains": "brains",
                  "/api/bot-templates": "templates", "/api/connections": "connections", "/api/connection-catalog": "catalog",
                  "/api/secrets": "secrets", "/api/approval-rules": "rules", "/api/devices": "devices", "/api/files": "files",
                  "/api/channels": "channels", "/api/skills": "skills"}
        if method == "GET" and path in simple:
            val = d[simple[path]]
            if path == "/api/routines" and "botId" in q:
                val = [r for r in val if r["botId"] == q["botId"][0]]
            return self.send_json(val)
        if method == "GET" and path in UNUSED:
            return self.send_json(UNUSED[path])
        if method == "GET" and path == "/api/usage":
            rng = q.get("range", ["7d"])[0]
            if rng not in ("today", "7d", "30d", "month"):
                return self.error(400, "invalid_input", "Unknown range.")
            return self.send_json(load("usage-" + rng))
        if method == "GET" and path == "/api/usage/limits":
            return self.send_json(load("usage-limits"))
        m = re.match(r"^/api/channels/([^/]+)(/test)?$", path)
        if m and method in ("PATCH", "POST"):
            ch = next((c for c in d["channels"] if c["id"] == m.group(1)), None)
            if ch is None:
                return self.error(404, "not_found", "This channel does not exist.", "Reload the list of channels.")
            if m.group(2):
                msg = "Sent a test message to 1 chat." if ch["kind"] == "telegram" else "Checked. No new mail for the bot."
                return self.send_json({"ok": True, "message": msg, "channel": ch})
            body = self.body()
            for k in ("enabled", "botId", "name"):
                if k in body:
                    ch[k] = body[k]
            for sub in ("telegram", "email"):
                if isinstance(body.get(sub), dict) and ch.get(sub):
                    ch[sub].update({k: v for k, v in body[sub].items() if k in ch[sub]})
            ch["updatedAt"] = now()
            return self.send_json(ch)
        m = re.match(r"^/api/bots/([^/]+)/memory$", path)
        if m and method == "GET":
            files = [x for x in d["memory-files"] if x["shared"] or x.get("botId") == m.group(1)]
            return self.send_json({"limit": 24000, "used": sum(len(x["content"].encode()) for x in files), "files": files})
        m = re.match(r"^/api/threads/([^/]+)/items$", path)
        if m and method == "GET":
            items = STATE.threads.get(m.group(1), [])
            if "after" in q:
                after = int(q["after"][0])
                return self.send_json({"items": [i for i in items if i["seq"] > after], "hasMore": False})
            if "before" in q:
                return self.send_json({"items": [], "hasMore": False})
            return self.send_json({"items": items, "hasMore": False})
        m = re.match(r"^/api/threads/([^/]+)/messages$", path)
        if m and method == "POST":
            return self.post_message(m.group(1), self.body())
        if path == "/api/uploads" and method == "POST":
            raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
            name, mime, content = re.search(rb'filename="([^"]*)"\r\nContent-Type: ([^\r\n]+)\r\n\r\n(.*)\r\n--', raw, re.S).groups()
            ref = "upl_" + uuid.uuid4().hex[:6]
            STATE.uploads["/api/uploads/" + ref] = (content, mime.decode())
            return self.send_json({"id": ref, "name": name.decode(), "mimeType": mime.decode(), "size": len(content), "url": "/api/uploads/" + ref})
        if path in STATE.uploads and method == "GET":
            return self.send_bytes(*STATE.uploads[path])
        m = re.match(r"^/api/approvals/([^/]+)$", path)
        if m and method == "POST":
            body = self.body()
            for a in d["approvals"]:
                if a["id"] == m.group(1):
                    dec, note = body.get("decision", ""), body.get("note") or ""
                    a["state"] = "denied" if dec in ("deny", "deny_always") else "allowed"
                    if a.get("kind") == "question" and a["state"] == "allowed":
                        a["answer"] = note if note and dec == "allow_once" else (f"{dec}: {note}" if note else dec)
                    a["decidedAt"] = now()
                    STATE.emit("approval.resolved", a)
                    d["approvals"] = [x for x in d["approvals"] if x["id"] != a["id"]]
                    return self.send_json(a)
            return self.error(404, "not_found", "That approval no longer exists.")
        if path == "/api/bots" and method == "POST":
            body = self.body()
            handle = re.sub(r"[^a-z0-9]", "", body.get("name", "bot").lower()) or "bot"
            bot = copy.deepcopy(load("bots")[0])
            bot.update({k: v for k, v in body.items() if v is not None})
            bot.update({"id": "bot_" + handle, "handle": handle, "threadId": "thr_" + handle, "unreadCount": 0,
                        "lastItemPreview": None, "status": {"state": "idle", "detail": None, "queueLength": 0, "currentTurnId": None}})
            d["bots"].append(bot)
            STATE.threads.setdefault(bot["threadId"], [])
            STATE.emit("bot.updated", bot)
            return self.send_json(bot, 201)
        m = re.match(r"^/api/bots/([^/]+)(/brain)?$", path)
        if m and method in ("PATCH", "PUT", "POST"):
            body = self.body()
            for b in d["bots"]:
                if b["id"] == m.group(1):
                    if m.group(2):
                        b["brain"] = body.get("brain", body)
                    else:
                        b.update(body)
                    STATE.emit("bot.updated", b)
                    return self.send_json(b)
        if path == "/api/devices/pairing-code" and method == "POST":
            return self.send_json({"code": "482913", "expiresAt": "2030-01-01T00:00:00Z", "rights": self.body().get("rights", "all")})
        if path == "/api/files/content":
            return self.send_bytes(b"# Thursday\n\nDinner at Trattoria Lume, 19:30.\n", "text/markdown")
        if method == "DELETE":
            self.send_response(204)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        if method in ("POST", "PATCH", "PUT"):
            body = self.body()
            if isinstance(body, dict):
                body.setdefault("id", path.rstrip("/").split("/")[-1])
            return self.send_json(body)
        return self.error(404, "not_found", f"No stub for {method} {path}.")

    def post_message(self, thread, body):
        items = STATE.threads.setdefault(thread, [])
        bot = next((b for b in STATE.data["bots"] if b["threadId"] == thread), None)
        seq = (items[-1]["seq"] if items else 0) + 1
        user = {"id": "itm_" + uuid.uuid4().hex[:8], "threadId": thread, "seq": seq, "turnId": None, "kind": "user_message",
                "author": {"type": "user", "id": None, "name": "You"}, "createdAt": now(), "updatedAt": now(), "status": "done",
                "text": body.get("text", ""), "data": {"attachments": body.get("attachments") or [], "voice": False, "clientId": body.get("clientId")}}
        items.append(user)
        self.send_json(user, 201)
        STATE.emit("item.created", user)
        if bot:
            threading.Thread(target=self.reply, args=(thread, bot, user["text"]), daemon=True).start()

    def reply(self, thread, bot, asked):
        items = STATE.threads[thread]
        time.sleep(0.4)
        bot["status"] = {"state": "thinking", "detail": None, "queueLength": 0, "currentTurnId": "turn_x"}
        STATE.emit("bot.status", {"botId": bot["id"], "status": bot["status"]})
        time.sleep(0.8)
        text = f"On it! I'll keep you posted on “{asked}”."
        item = {"id": "itm_" + uuid.uuid4().hex[:8], "threadId": thread, "seq": items[-1]["seq"] + 1, "turnId": "turn_x",
                "kind": "assistant_message", "author": {"type": "bot", "id": bot["id"], "name": bot["name"]},
                "createdAt": now(), "updatedAt": now(), "status": "streaming", "text": "", "data": {}}
        items.append(item)
        STATE.emit("item.created", item)
        for word in re.findall(r"\S+\s*", text):
            time.sleep(0.05)
            item["text"] += word
            STATE.emit("item.delta", {"itemId": item["id"], "threadId": thread, "seq": item["seq"], "textDelta": word})
        item["status"] = "done"
        STATE.emit("item.updated", item)
        bot["status"] = {"state": "idle", "detail": None, "queueLength": 0, "currentTurnId": None}
        STATE.emit("bot.status", {"botId": bot["id"], "status": bot["status"]})

    def websocket(self):
        key = self.headers.get("Sec-WebSocket-Key")
        if not key:
            return self.error(400, "bad_request", "Expected a WebSocket upgrade.")
        accept = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
        self.send_response(101)
        self.send_header("Upgrade", "websocket")
        self.send_header("Connection", "Upgrade")
        self.send_header("Sec-WebSocket-Accept", accept)
        self.end_headers()
        sock = self.connection
        ws_send(sock, json.dumps({"type": "hello", "data": {"deviceId": "dev_stub", "serverTime": now(), "eventSeq": STATE.seq}}))
        with STATE.lock:
            STATE.sockets.append(sock)
        try:
            while True:
                op, data = ws_recv(sock)
                if op == 0x8:
                    break
                if op == 0x9:
                    sock.sendall(bytes([0x8A, len(data)]) + data)
                elif op == 0x1:
                    try:
                        msg = json.loads(data)
                    except ValueError:
                        continue
                    if msg.get("type") == "ping":
                        ws_send(sock, json.dumps({"type": "pong", "data": {}}))
        except OSError:
            pass
        finally:
            with STATE.lock:
                if sock in STATE.sockets:
                    STATE.sockets.remove(sock)
            self.close_connection = True


def main():
    global STATE
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=7799)
    ap.add_argument("--fresh", action="store_true")
    args = ap.parse_args()
    STATE = State(args.fresh)
    srv = ThreadingHTTPServer(("0.0.0.0", args.port), Handler)
    srv.daemon_threads = True
    print(f"[stub] listening on :{args.port} (pairing code {CODE}{', fresh' if args.fresh else ''})", flush=True)
    srv.serve_forever()


if __name__ == "__main__":
    main()
