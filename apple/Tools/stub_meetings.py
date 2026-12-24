"""Meetings for stub-server.py: lists, one meeting, setup, sound with Range,
uploads that ask for the right place, and a live call whose lines grow.

Two meetings are only here: `mtg_long` has 3000 lines (three hours), and the
sound of every finished meeting is a quiet tone as long as the meeting."""
import copy, json, math, os, re, struct, threading, time, uuid
from datetime import datetime, timedelta, timezone

RATE = 8000
WRITTEN_FOR = datetime(2026, 12, 17, 9, 41, tzinfo=timezone.utc)
STAMP = re.compile(r"\d{4}-\d\d-\d\dT[0-9:.]+Z")


def stamp(t):
    return t.strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def now():
    return stamp(datetime.now(timezone.utc))


class Meetings:
    def __init__(self, folder, emit, fresh):
        self.emit = emit
        shift = datetime.now(timezone.utc) - WRITTEN_FOR

        def load(name):
            with open(os.path.join(folder, name + ".json")) as f:
                text = f.read()
            return json.loads(STAMP.sub(lambda m: stamp(datetime.fromisoformat(m.group(0).replace("Z", "+00:00")) + shift), text))

        self.lock = threading.RLock()
        self.meetings = [] if fresh else load("meetings")["meetings"]
        self.upcoming = {"events": [], "sources": []} if fresh else load("meetings-upcoming")
        self.setup = load("meeting-setup")
        if fresh:
            self.setup["joiner"] = {"state": "not_set_up", "canInstall": True, "message": "Bots cannot join calls yet.", "hint": "Acorn sets up a program on your server that joins calls."}
            self.setup["feeds"] = []
        said = load("meeting-transcript")["segments"]
        for m in self.meetings:
            if m.get("audio"):
                m["audio"]["contentType"] = "audio/wav"   # what `audio` below makes
        self.lines = {m["id"]: copy.deepcopy(said) if m.get("audio") else [] for m in self.meetings}
        self.uploads = {}
        self.rev = 1
        if not fresh:
            self.lines["mtg_live"] = load("meeting-live")["segments"]
            long = copy.deepcopy(self.get("mtg_kitchen"))
            long.update({"id": "mtg_long", "title": "Three hours of planning", "durationMs": 3000 * 3600})
            long["transcript"]["segments"] = 3000
            self.meetings.append(long)
            self.lines["mtg_long"] = [dict(said[i % len(said)], id=f"x{i}", startMs=i * 3600, endMs=i * 3600 + 3300) for i in range(3000)]
            threading.Thread(target=self.talk, args=(said,), daemon=True).start()

    def get(self, id_):
        return next((m for m in self.meetings if m["id"] == id_), None)

    def changed(self, m):
        m["updatedAt"] = now()
        self.emit("meeting.updated", m)
        return m

    def talk(self, said):
        """The live call: a line grows word by word, then stays."""
        n = 0
        while True:
            m = self.get("mtg_live")
            if not m or m["state"] != "live":
                return
            began = datetime.fromisoformat(m["startedAt"].replace("Z", "+00:00"))
            start = int((datetime.now(timezone.utc) - began).total_seconds() * 1000)
            words = said[n % len(said)]["text"].split()
            who = m["speakers"][n % len(m["speakers"])]["id"]
            for k in range(1, len(words) + 1):
                time.sleep(0.25)
                line = {"id": f"t{n}", "speakerId": who, "startMs": start, "endMs": start + k * 250, "text": " ".join(words[:k]), "final": k == len(words)}
                with self.lock:
                    self.rev += 1
                    lines = self.lines["mtg_live"]
                    if lines and lines[-1]["id"] == line["id"]:
                        lines[-1] = line
                    else:
                        lines.append(line)
                    rev = self.rev
                self.emit("meeting.segments", {"meetingId": "mtg_live", "segments": [line], "removed": [], "rev": rev})
            n += 1
            time.sleep(1)

    # --- one request; `h` is the handler. False: not ours.
    def handle(self, h, method, path, q):
        if path != "/api/meetings" and not path.startswith("/api/meetings/"):
            return False
        parts = [p for p in path.split("/") if p][2:]
        one = lambda name: q.get(name, [None])[0]
        if not parts:
            if method == "GET":
                found = [m for m in self.meetings if one("botId") in (None, m["botId"])]
                if one("q"):
                    text, hits = one("q").lower(), []
                    for m in found:
                        if text in m["title"].lower():
                            hits.append({"meeting": m, "field": "title", "snippet": re.sub(re.escape(text), lambda x: f"[[{x.group(0)}]]", m["title"], flags=re.I)})
                        for s in self.lines.get(m["id"], []):
                            if text in s["text"].lower() and len(hits) < 40:
                                hits.append({"meeting": m, "field": "transcript", "atMs": s["startMs"], "snippet": re.sub(re.escape(text), lambda x: f"[[{x.group(0)}]]", s["text"], flags=re.I)})
                    h.send_json({"hits": hits, "more": False})
                else:
                    h.send_json({"meetings": [] if one("before") else [dict(m, notes=dict(m["notes"], markdown="")) for m in found], "more": False})
                return True
            body = h.body()
            if "http" not in body.get("url", ""):
                h.error(400, "not_a_meeting_link", "This is no link to a call.", "Google Meet, Teams, Zoom and Webex work.")
                return True
            m = self.new({"title": body.get("title") or "New call", "source": "bot", "state": "joining", "platform": "meet", "url": body["url"]}, body)
            threading.Thread(target=self.join, args=(m,), daemon=True).start()
            h.send_json(m, 201)
            return True
        head = parts[0]
        if head == "recordings":
            body = h.body()
            m = self.new({"title": body.get("title") or "Recording", "source": body.get("source", "room"), "state": "live", "platform": "", "startedAt": now()}, body)
            h.send_json(m, 201)
        elif head == "upcoming":
            if len(parts) > 1:
                e = next((e for e in self.upcoming["events"] if e["id"] == parts[1]), None)
                e.update(h.body())
                h.send_json(e)
            else:
                h.send_json(self.upcoming)
        elif head in ("setup", "settings", "joiner", "cal", "feeds"):
            body = h.body() if method != "GET" else {}
            if head == "settings":
                self.setup["settings"].update(body)
            elif head == "joiner" and parts[1:] == ["install"]:
                threading.Thread(target=self.install, daemon=True).start()
                self.setup["joiner"].update({"state": "installing", "step": "Getting the program", "progress": 0.0, "own": True})
            elif head == "feeds" and method == "POST":
                self.setup["feeds"].append({"id": uuid.uuid4().hex[:6], "kind": "feed", "name": body.get("name") or "Calendar", "readAt": now()})
            elif head == "feeds" and method == "DELETE":
                self.setup["feeds"] = [f for f in self.setup["feeds"] if f["id"] != parts[1]]
            elif head == "cal":
                self.setup["cal"] = {"connected": method != "DELETE"}
            h.send_json(self.setup)
        else:
            m = self.get(head)
            if not m:
                h.body()
                h.error(404, "not_found", "This meeting is gone.")
            else:
                self.meeting(h, method, m, parts[1:], one)
        return True

    def new(self, fields, body):
        m = {"id": "mtg_" + uuid.uuid4().hex[:8], "botId": body.get("botId") or "bot_pip", "detail": "", "durationMs": 0, "speakers": [],
             "transcript": {"state": "none", "source": "", "language": "", "segments": 0},
             "notes": {"state": "none", "summary": "", "markdown": "", "actions": [], "chapters": [], "edited": False}, "createdAt": now(), "updatedAt": now(), **fields}
        self.meetings.insert(0, m)
        self.lines[m["id"]] = []
        self.emit("meeting.updated", m)
        return m

    def join(self, m):
        for state, wait in (("waiting", 3), ("live", 5)):
            time.sleep(wait)
            if m["state"] not in ("joining", "waiting"):
                return
            m["state"] = state
            if state == "live":
                m["startedAt"] = now()
            self.changed(m)

    def install(self):
        for i in range(1, 11):
            time.sleep(0.8)
            self.setup["joiner"].update({"progress": i / 10, "step": "Getting the program" if i < 6 else "Starting it"})
            self.emit("meetings.setup", self.setup)
        self.setup["joiner"] = {"state": "ready", "own": True, "message": "Ready", "hint": "", "canInstall": True, "seats": {"total": 3, "busy": 0},
                                "platforms": {"meet": True, "teams": True, "webex": True, "zoom": False}}
        self.emit("meetings.setup", self.setup)

    def finish(self, m):
        """After a call: writes the transcript and the notes, as the server does."""
        time.sleep(4)
        said = self.lines.get("mtg_kitchen", [])
        self.lines[m["id"]] = self.lines[m["id"]] or copy.deepcopy(said)
        m["transcript"].update({"state": "final", "source": "scribe", "segments": len(self.lines[m["id"]])})
        m["speakers"] = m["speakers"] or copy.deepcopy(self.get("mtg_kitchen")["speakers"])
        m["state"] = "done"
        m["notes"].update({"state": "ready", "summary": "A short talk.", "markdown": "## Notes\n\n- A short talk.", "updatedAt": now()})
        self.changed(m)

    def meeting(self, h, method, m, rest, one):
        id_ = m["id"]
        what = rest[0] if rest else ""
        if what == "audio":
            return self.audio(h, method, m, rest, one)
        body = h.body() if method != "GET" else {}
        if not what:
            if method == "DELETE":
                self.meetings.remove(m)
                self.emit("meeting.deleted", {"id": id_})
                return h.send_json({})
            if method == "PATCH":
                for k in ("title", "botId"):
                    if k in body:
                        m[k] = body[k]
                m["notes"].update({k: v for k, v in body.items() if k in ("summary", "markdown")})
                self.changed(m)
            return h.send_json(m)
        if what == "transcript":
            with self.lock:
                return h.send_json({"segments": self.lines.get(id_, []) if not one("after") else [], "removed": [], "rev": self.rev})
        if what in ("leave", "finish", "abandon"):
            m["state"] = "processing"
            m["endedAt"] = now()
            if what == "finish":
                m["durationMs"] = body.get("durationMs", 0)
                m["audio"] = {"bytes": sum(self.uploads.get((id_, "mix"), b"")[:1]) or 1, "contentType": "audio/wav"}
            threading.Thread(target=self.finish, args=(m,), daemon=True).start()
        elif what == "actions":
            acts = m["notes"]["actions"]
            if len(rest) == 1:
                acts.append({"id": uuid.uuid4().hex[:6], "text": body.get("text", ""), "owner": "", "due": "", "done": False})
            else:
                a = next((a for a in acts if a["id"] == rest[1]), None)
                if method == "DELETE":
                    acts.remove(a)
                elif rest[2:] == ["give"]:
                    a["given"] = True
                else:
                    a.update(body)
        elif what == "speakers" and len(rest) > 1:
            for s in m["speakers"]:
                if s["id"] == rest[1]:
                    s.update({k: v for k, v in body.items() if k in ("name", "isMe")})
        elif what == "segments":
            for s in self.lines.get(id_, []):
                if len(rest) > 1 and s["id"] == rest[1]:
                    s.update(body)
        elif what == "export":
            data = f"# {m['title']}\n".encode()
            return self.raw(h, 200, data, "text/plain", {})
        self.changed(m)
        h.send_json(m)

    def raw(self, h, status, data, type_, headers):
        h.send_response(status)
        h.send_header("Content-Type", type_)
        h.send_header("Content-Length", str(len(data)))
        for k, v in headers.items():
            h.send_header(k, v)
        h.end_headers()
        try:
            h.wfile.write(data)
        except OSError:
            pass

    def audio(self, h, method, m, rest, one):
        if method == "PUT":
            key, offset = (m["id"], rest[1]), int(one("offset") or 0)
            data = h.rfile.read(int(h.headers.get("Content-Length") or 0))
            have = self.uploads.setdefault(key, bytearray())
            if offset != len(have):
                return h.send_json({"error": {"code": "wrong_offset", "message": "Go on at another place.", "details": {"received": len(have)}}}, 409)
            have += data
            time.sleep(0.3)
            return h.send_json({"received": len(have)})
        if len(rest) > 1:
            return h.send_json({"received": len(self.uploads.get((m["id"], rest[1]), b""))})
        if not m.get("audio"):
            return h.error(404, "audio_gone", "The sound of this meeting is not on the server.", "It was not in the backup.")
        frames = max(1, m["durationMs"]) * RATE // 1000
        head = b"RIFF" + struct.pack("<I", 36 + frames) + b"WAVEfmt " + struct.pack("<IHHIIHH", 16, 1, 1, RATE, RATE, 1, 8) + b"data" + struct.pack("<I", frames)
        total = len(head) + frames
        a, b = 0, total - 1
        r = re.match(r"bytes=(\d+)-(\d*)", h.headers.get("Range") or "")
        if r:
            a, b = int(r.group(1)), min(int(r.group(2) or total - 1), total - 1)
        # A tone that repeats every 40 samples, so any piece is cheap to make.
        period = bytes(128 + int(9 * math.sin(2 * math.pi * i / 40)) for i in range(40))
        want, out = b - a + 1, b""
        if a < len(head):
            out = head[a:b + 1]
        if len(out) < want:
            at = max(0, a - len(head)) % 40
            left = want - len(out)
            out += (period * (left // 40 + 2))[at:at + left]
        self.raw(h, 206 if r else 200, out, "audio/wav", {"Accept-Ranges": "bytes", **({"Content-Range": f"bytes {a}-{b}/{total}"} if r else {})})
