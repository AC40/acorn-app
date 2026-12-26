#!/usr/bin/env python3
"""The switch in front of the scratch servers of tools/breakui.sh. Dev only.

Port 7850 shows one dataset and can change it while an app is open: the page
/__data has the switch, and each change closes the apps' event connections, so
that they load everything again. Ports 7851… show one dataset each.

An answer goes through unchanged, except for what overlay.json of the dataset
holds: the things only a running brain, mail server or calendar can produce.
"""
import http.client, json, os, re, secrets, select, socket, subprocess, sys, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qsl, urlencode, urlparse

LABELS = {"demo": "Demo", "worst": "Worst case", "empty": "Empty", "one": "One", "huge": "1,000 rows", "fresh": "No bots", "office": "80 secrets"}
# What breakui.sh says is there: demo:7841 worst:7842 … The port that shows only
# one dataset is 10 above that of its server.
PORTS = {name: int(port) for name, port in (a.split(":") for a in sys.argv[1:])}
FIXED = {name: port + 10 for name, port in PORTS.items()}
ROOT = os.path.expanduser("~/.acorn-test")
FRONT = f"{ROOT}/breakui"
os.makedirs(FRONT, mode=0o700, exist_ok=True)


def keep(name, make):
    p = f"{FRONT}/{name}"
    if not os.path.exists(p):
        with open(os.open(p, os.O_WRONLY | os.O_CREAT, 0o600), "w") as f:
            f.write(make())
    return open(p).read().strip()


TOKEN = keep("token", lambda: secrets.token_hex(24))
CODE = keep("code", lambda: f"{secrets.randbelow(900000) + 100000}")
state = {"now": keep("now", lambda: "worst")}
sockets, lock = {}, threading.Lock()


def back(name):
    d = f"{ROOT}/srv-{PORTS[name]}"
    return PORTS[name], open(f"{d}/token").read().strip(), json.load(open(f"{d}/overlay.json")) if os.path.exists(f"{d}/overlay.json") else {}


PAGE = """<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width"><title>Break UI</title>
<style>body{font:13px system-ui;margin:0;height:100vh;background:Canvas;color:CanvasText;color-scheme:light dark}
nav{position:fixed;bottom:16px;left:50%;transform:translateX(-50%);display:flex;gap:2px;padding:3px;border-radius:9px;background:#8883;white-space:nowrap;max-width:94vw;overflow-x:auto}
button{font:inherit;border:0;background:none;color:inherit;padding:5px 11px;border-radius:7px}button[aria-pressed=true]{background:#fff;color:#000;box-shadow:0 1px 2px #0003}</style>
<p style="padding:16px">Sets what the app paired with port 7850 shows.</p><nav></nav><script>
const token=location.hash.slice(1),names=NAMES;const call=(m,n)=>fetch('/__data'+(n?'/'+n:'/now'),{method:m,headers:{Authorization:'Bearer '+token}}).then(r=>r.json());
const draw=now=>{document.querySelector('nav').replaceChildren(...Object.entries(names).map(([n,l])=>{const b=document.createElement('button');b.textContent=l;b.ariaPressed=n===now;b.onclick=()=>call('POST',n).then(r=>draw(r.now));return b}))};
call('GET').then(r=>draw(r.now))</script>"""


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    fixed = None

    def log_message(self, *a):
        pass

    def answer(self, status, body, ctype="application/json"):
        body = body if isinstance(body, bytes) else body.encode() if isinstance(body, str) else json.dumps(body, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def handle_any(self):
        url = urlparse(self.path)
        name = self.fixed or state["now"]
        query = parse_qsl(url.query, keep_blank_values=True)
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n) if n else None
        if url.path == "/__data" and not self.fixed:
            return self.answer(200, PAGE.replace("NAMES", json.dumps({n: LABELS[n] for n in live})), "text/html")
        authed = self.headers.get("Authorization") == f"Bearer {TOKEN}" or dict(query).get("token") == TOKEN
        if url.path == "/api/pair":
            if (json.loads(body or b"{}").get("code") or "").replace(" ", "") != CODE:
                return self.answer(400, {"error": {"code": "invalid_code", "message": "That pairing code isn't valid.", "hint": "See the output of tools/breakui.sh front."}})
            port, token, _ = back(name)
            devs = self.fetch(port, token, "GET", "/api/devices", None)[2]
            info = json.loads(self.fetch(port, token, "GET", "/api/info", None)[2])
            return self.answer(200, {"token": TOKEN, "device": json.loads(devs)[0], "server": info})
        if url.path != "/api/info" and not authed:
            return self.answer(401, {"error": {"code": "unauthorized", "message": "This device is not paired.", "hint": ""}})
        if url.path.startswith("/__data/") and not self.fixed:
            want = url.path.split("/")[2]
            if self.command == "POST" and want in live:
                state["now"] = want
                with open(f"{FRONT}/now", "w") as f:
                    f.write(want)
                with lock:
                    old = sockets.pop(self.server.server_port, [])
                for s in old:
                    try: s.shutdown(socket.SHUT_RDWR)
                    except OSError: pass
            return self.answer(200, {"now": state["now"]})
        port, token, over = back(name)
        if (self.headers.get("Upgrade") or "").lower() == "websocket":
            return self.tunnel(port, token, url.path, query)
        path = url.path + ("?" + urlencode([(k, v) for k, v in query if k != "token"]) if query else "")
        if self.command == "GET" and url.path in over and url.path.startswith("/api/"):
            return self.answer(200, over[url.path])
        if url.path.startswith(("/api/mail", "/api/voice/settings", "/api/meetings/set", "/api/channels/", "/api/backups", "/api/providers/", "/api/agents/")) and self.command != "GET":
            return self.answer(409, {"error": {"code": "made_up", "message": "This part of the test data is made up and cannot change.", "hint": "It comes from tools/breakui/data.py."}})
        status, headers, out = self.fetch(port, token, self.command, path, body)
        ctype = headers.get("Content-Type", "application/json")
        if status < 300 and out[:1] in (b"{", b"[") and re.match(r"^/api/(bots|access)", url.path):
            out = json.dumps(dress(json.loads(out), over), ensure_ascii=False).encode()
        self.send_response(status)
        for k in ("Content-Disposition", "Accept-Ranges", "Content-Range", "X-Acorn-Voice", "Cache-Control"):
            if k in headers:
                self.send_header(k, headers[k])
        if status not in (204, 304):
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        if status not in (204, 304):
            self.wfile.write(out)

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = handle_any

    def fetch(self, port, token, method, path, body):
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
        h = {k: v for k, v in self.headers.items() if k.lower() in ("content-type", "range", "accept")}
        c.request(method, path, body, {**h, "Authorization": f"Bearer {token}"})
        r = c.getresponse()
        return r.status, r.headers, r.read()

    def tunnel(self, port, token, path, query):
        up = socket.create_connection(("127.0.0.1", port))
        # The place in the events of one server says nothing about another one.
        q = urlencode([(k, v) for k, v in query if k not in ("token", "since")])
        head = f"GET {path}{'?' + q if q else ''} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nAuthorization: Bearer {token}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
        head += "".join(f"{k}: {v}\r\n" for k, v in self.headers.items() if k.lower().startswith("sec-websocket") and "extensions" not in k.lower())
        up.sendall((head + "\r\n").encode())
        me = self.connection
        with lock:
            sockets.setdefault(self.server.server_port, []).append(me)
        try:
            while True:
                for s in select.select([me, up], [], [])[0]:
                    data = s.recv(65536)
                    if not data:
                        return
                    (up if s is me else me).sendall(data)
        except (OSError, ValueError):
            pass
        finally:
            up.close()
            self.close_connection = True


def dress(v, over):
    """The live state of the bots, which their server does not have."""
    if isinstance(v, list):
        return [dress(x, over) for x in v]
    if isinstance(v, dict) and "bots" in v and isinstance(v["bots"], list):
        return {**v, "bots": dress(v["bots"], over)}
    if isinstance(v, dict) and "handle" in v and "status" in v:
        v = {**v, "status": over.get("status", {}).get(v["id"], {"state": "idle", "detail": None, "queueLength": 0, "currentTurnId": None, "queue": [], "canSteer": False})}
        for k in ("context", "fallbackNow"):
            if v["id"] in over.get(k, {}):
                v[k] = over[k][v["id"]]
    return v


live = [n for n, port in PORTS.items() if os.path.exists(f"{ROOT}/srv-{port}/token")]
# Only this machine and the tailnet reach it.
ip = subprocess.run(["tailscale", "ip", "-4"], capture_output=True, text=True).stdout.split()
for host in ["127.0.0.1", *ip]:
    for n, port in [(None, 7850), *((n, FIXED[n]) for n in live)]:
        srv = ThreadingHTTPServer((host, port), type("H", (Handler,), {"fixed": n}))
        srv.daemon_threads = True
        threading.Thread(target=srv.serve_forever, daemon=True).start()
for n in live:
    os.makedirs(f"{ROOT}/srv-{FIXED[n]}", mode=0o700, exist_ok=True)
    with open(os.open(f"{ROOT}/srv-{FIXED[n]}/token", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(TOKEN)
host = json.loads(subprocess.run(["tailscale", "status", "--json"], capture_output=True, text=True).stdout or '{"Self":{"DNSName":"localhost."}}')["Self"]["DNSName"].rstrip(".")
print(f"ready: http://{host}:7850  pairing code {CODE}\nswitch: http://{host}:7850/__data#{TOKEN}\nshows: {state['now']}", flush=True)
threading.Event().wait()
