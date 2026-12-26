#!/usr/bin/env python3
"""Fills a scratch server (tools/testserver.sh) with one dataset. Dev only.

  python3 seed.py <port> demo|worst|empty|one|huge|fresh|office

What the server can store goes in through its API or its database, so the real
server shapes every value the app shows. What only a running brain, mail server
or calendar can produce (live status, plan limits, mail accounts …) is written
to <data>/overlay.json, and serve.py puts it over the server's answers.

Every worst value is one that a real person could have, or the longest one the
server accepts. Sources of the limits: docs/PROTOCOL.md and server/internal.
All addresses use example domains.
"""
import json, os, random, sqlite3, struct, sys, urllib.request, uuid, zlib
from datetime import datetime, timedelta, timezone

PORT, SET = int(sys.argv[1]), sys.argv[2]
DATA = os.path.expanduser(f"~/.acorn-test/srv-{PORT}")
TOKEN = open(f"{DATA}/token").read().strip()
NOW = datetime.now(timezone.utc)
R = random.Random(7)
MIN, HOUR, DAY = 60, 3600, 86400


# --- the server ---------------------------------------------------------------
def api(method, path, body=None, raw=None, ctype="application/json", ok=True):
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    req = urllib.request.Request(f"http://127.0.0.1:{PORT}/api{path}", data=data, method=method,
                                 headers={"Authorization": f"Bearer {TOKEN}", "Content-Type": ctype})
    try:
        with urllib.request.urlopen(req) as r:
            out = r.read()
            return json.loads(out) if out else None
    except urllib.error.HTTPError as e:
        msg = e.read().decode()[:300]
        if ok:
            sys.exit(f"{method} {path}: {e.code} {msg}")
        print("refused", method, path, e.code, msg)


db = sqlite3.connect(f"{DATA}/acorn.db", timeout=30, isolation_level=None)
J = lambda v: json.dumps(v, ensure_ascii=False)
new = lambda p="x": f"{p}{uuid.uuid4().hex[:20]}"


def ms(ago=0.0):
    return int((NOW.timestamp() - ago) * 1000)


def iso(ago=0.0):
    return (NOW - timedelta(seconds=ago)).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def put(table, **row):
    db.execute(f"INSERT INTO {table} ({','.join(row)}) VALUES ({','.join('?' * len(row))})", list(row.values()))


# --- files --------------------------------------------------------------------
def png(w, h, pixel):
    rows = b"".join(b"\0" + b"".join(bytes(pixel(x, y)) for x in range(w)) for y in range(h))
    chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows, 6)) + chunk(b"IEND", b"")


def photo(w, h):
    return png(w, h, lambda x, y: (90 + 120 * x // w, 130 + 90 * y // h, 160 - 60 * x // w, 255))


def logo_on_clear():  # a dark logo on nothing: invisible on a dark page
    return png(320, 120, lambda x, y: (20, 20, 24, 255) if (x // 24) % 2 and 30 < y < 90 else (0, 0, 0, 0))


def upload(name, blob, mime):
    b = "----acornseed"
    raw = (f"--{b}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\nContent-Type: {mime}\r\n\r\n").encode() + blob + f"\r\n--{b}--\r\n".encode()
    a = api("POST", "/uploads", raw=raw, ctype=f"multipart/form-data; boundary={b}")
    return {k: a[k] for k in ("id", "name", "mimeType", "size", "url")}


def write(path, blob=b"x\n", ago=0.0):
    full = os.path.join(DATA, path)
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "wb") as f:
        f.write(blob if isinstance(blob, bytes) else blob.encode())
    if ago:
        os.utime(full, (NOW.timestamp() - ago,) * 2)


# --- words --------------------------------------------------------------------
LONG_MAIL = "bartholomew.fitzgerald@northwind-industries-holdings.example.com"
LONG_URL = "https://example.com/workspaces/acme/projects/q3-launch/docs/9f8e7d6c5b4a?tab=comments&filter=unresolved&assignee=aleksandra.wisniewska-kowalczyk"
UUID = "9f8e7d6c-5b4a-4c3d-8e2f-1a0b9c8d7e6f"
GERMAN = "Benachrichtigungseinstellungen"
FILE_PDF = "Q3 Board Deck — FINAL (revised) v12 [approved by legal].pdf"
FILE_PDF2 = "Q3 Board Deck — FINAL (revised) v13 [approved by legal].pdf"
FILE_HEIC = "IMG_20250914_183022_HDR_portrait_edited_edited.HEIC"
PARA = ("The customer moved the kickoff twice, and the second time nobody told the people in Kraków, so three of them sat in an empty room for an hour. "
        "I read the whole thread again: the invitation was changed in the old calendar, which only half of the team still sees. ")
CLAUDE = {"kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5", "options": {"effort": "high"}}
LONGBRAIN = {"kind": "api", "provider": "openrouter", "model": "nousresearch/hermes-4-llama-3.3-405b-instruct-extended-thinking:free", "options": {"effort": "xhigh"}}
PERM = {"manageBots": False, "useComputer": False, "shell": True, "network": True, "messageBots": True}
overlay = {}


# --- bots ---------------------------------------------------------------------
class Bot:
    def __init__(self, name, role="", instructions="", brain=CLAUDE, preset="balanced", handle=None, perms=None, ago=0, **more):
        body = {"name": name, "role": role, "instructions": instructions, "brain": brain, "approvalPreset": preset, "permissions": {**PERM, **(perms or {})}, **more}
        if handle:
            body["handle"] = handle
        b = api("POST", "/bots", body)
        self.id, self.thread, self.handle, self.name, self.seq = b["id"], b["threadId"], b["handle"], name, 0
        self.ago = ago
        db.execute("UPDATE bots SET created_at=?, last_activity_at=? WHERE id=?", (ms(400 * DAY), ms(ago), self.id))

    def author(self):
        return {"type": "bot", "id": self.id, "name": self.name}

    def item(self, kind, text=None, data=None, ago=None, author=None, status="done", turn=None, thread=None, reactions=None, id=None):
        self.seq += 1
        iid, at = id or new("itm_"), ms(self.ago if ago is None else ago)
        put("items", id=iid, thread_id=thread or self.thread, seq=self.seq, turn_id=turn, kind=kind, author=J(author or self.author()), status=status,
            text=text, data=J(data if data is not None else {}), created_at=at, updated_at=at, reactions=J(reactions) if reactions else None)
        db.execute("UPDATE threads SET last_seq=? WHERE id=?", (self.seq, thread or self.thread))
        return iid

    def me(self, text, ago=None, status="done", att=(), **data):
        return self.item("user_message", text, {"attachments": list(att), "voice": False, "clientId": None, **data}, ago, {"type": "user", "id": None, "name": "You"}, status)

    def says(self, text, ago=None, **data):
        return self.item("assistant_message", text, data, ago)

    def tool(self, title, kind="execute", status="completed", ago=None, turn=None, item_status=None, **d):
        base = {"toolCallId": new("c"), "title": title, "kind": kind, "status": status, "input": None, "output": None, "locations": [], "server": None, "tool": None, "diff": None}
        st = item_status or {"completed": "done", "failed": "error", "in_progress": "streaming", "pending": "streaming"}[status]
        return self.item("tool_call", None, {**base, **d}, ago, status=st, turn=turn)

    def summary(self, ago=None, ms_=48200, calls=4, tokens=(18234, 1240), turn=None, brain=CLAUDE, status="done"):
        return self.item("turn_summary", None, {"durationMs": ms_, "toolCalls": calls, "brain": brain, "usage": {"inputTokens": tokens[0], "outputTokens": tokens[1]}}, ago, turn=turn, status=status)

    def unread(self, n):
        db.execute("UPDATE bots SET last_read_seq=? WHERE id=?", (max(0, self.seq - n), self.id))

    def read(self):
        db.execute("UPDATE bots SET last_read_seq=? WHERE id=?", (self.seq, self.id))

    def status(self, state="idle", detail=None, **more):
        overlay.setdefault("status", {})[self.id] = {"state": state, "detail": detail, "queueLength": 0, "currentTurnId": None, "queue": [], "canSteer": False, **more}


OPTIONS = [{"id": "allow", "name": "Allow once", "kind": "allow_once"}, {"id": "always", "name": "Always allow", "kind": "allow_always"}, {"id": "reject", "name": "Deny", "kind": "reject_once"}]


def approval(bot, title, kind="execute", state="pending", ago=60, risk="medium", preview=None, input=None, server="", tool="", options=None, answer=None,
             decided_by=None, expires=1800, thread=None, card=True, **details):
    aid = new("apr_")
    req = {"id": aid, "botId": bot.id, "threadId": thread or bot.thread, "itemId": "", "turnId": "turn_x", "title": title, "kind": kind, "server": server, "tool": tool,
           "input": input, "preview": preview, "risk": risk, "options": OPTIONS if options is None else options, "state": state, "decidedBy": decided_by, "ruleId": None,
           "createdAt": iso(ago), "decidedAt": None if state == "pending" else iso(ago - 20), **({"answer": answer} if answer else {}), **({"expiresAt": iso(-expires)} if expires else {}), **details}
    iid = new("itm_")
    req["itemId"] = iid
    if card:
        bot.item("approval", None, req, ago, id=iid, turn="turn_x")
    put("approval_requests", id=aid, bot_id=bot.id, thread_id=thread or bot.thread, item_id=iid, turn_id="turn_x", title=title, kind=kind, server=server, tool=tool,
        input=J(input) if input else None, preview=preview, risk=risk, options=J(req["options"]), state=state, decided_by=decided_by, answer=answer,
        created_at=ms(ago), decided_at=None if state == "pending" else ms(ago - 20), expires_at=ms(-expires) if expires else 0, details=J(details))
    return aid


def note(bot, title, body, ago, read=False, **more):
    put("notifications", id=new("ntf_"), bot_id=bot.id if bot else "", title=title, body=body, created_at=ms(ago), read=int(read), **more)


def memory(bot, content, kind="fact", source="bot", pinned=False, ago=DAY, **more):
    mid = new("mem_")
    put("memories", id=mid, bot_id=bot.id if bot else None, kind=kind, content=content, pinned=int(pinned), source=source, created_at=ms(ago), updated_at=ms(ago), **more)
    return mid


def routine(bot, name, prompt, triggers=(), enabled=True, notify="always", last="ok", last_ago=HOUR, next_in=DAY, by="user", options=None, progress=None, runs=()):
    """triggers: (type, config, state-extras, paused). The server keeps a config under the name of its type."""
    rid = new("rtn_")
    sched = next((c for t, c, *_ in triggers if t == "schedule"), {})
    put("routines", id=rid, bot_id=bot.id, name=name, prompt=prompt, schedule=J(sched), enabled=int(enabled), notify=notify, created_by=by,
        last_run_at=ms(last_ago) if last else None, next_run_at=ms(-next_in) if next_in and enabled else None, last_status=last, created_at=ms(200 * DAY),
        updated_at=ms(DAY), options=J(options or {}), progress=J(progress or {}))
    for i, (typ, cfg, *rest) in enumerate(triggers):
        st = {"nextRunAt": iso(-next_in) if typ != "webhook" and next_in else None, "lastFiredAt": iso(last_ago), "pausedReason": None, **(rest[0] if rest else {})}
        put("routine_triggers", id=new("trg_"), routine_id=rid, position=i, type=typ, config=J({} if typ == "webhook" else {typ: cfg}), paused=int(rest[1]) if len(rest) > 1 else 0, state=J(st),
            key_hint="••••a1b2" if typ == "webhook" else None, created_at=ms(200 * DAY), updated_at=ms(DAY))
    for ago, dur, status, trig, detail, reason in runs:
        put("routine_runs", id=new("run_"), routine_id=rid, started_at=ms(ago), finished_at=ms(ago - dur) if dur else None, status=status, scheduled_for=ms(ago),
            trigger_type=trig, detail=detail, reason=reason)
    return rid


def cron(expr, tz="Europe/Berlin"):
    return ("schedule", {"type": "cron", "cron": expr, "timezone": tz})


def connection(name, status="ok", auth="oauth", url=None, command=None, args=None, tools=(), error=None, bots=None, env=None, headers=None):
    cid = new("con_")
    cfg = {"transport": "stdio" if command else "http"}
    cfg.update({k: v for k, v in dict(url=url, command=command, args=args, env=env, headers=headers).items() if v})
    put("connections", id=cid, name=name, config=J(cfg), bot_ids=None if bots is None else J([b.id for b in bots]), status=status, auth=auth,
        tools=J([{"name": t[0], "description": t[1], "readOnly": t[2], "destructive": t[3]} for t in tools]), last_error=error, created_at=ms(90 * DAY), updated_at=ms(HOUR))
    return cid


def page(bot, name, title, content, fmt="markdown", ago=HOUR, versions=1, by="bot"):
    pid = new("pag_")
    put("pages", id=pid, bot_id=bot.id, name=name, title=title, format=fmt, content=content, version=versions, created_at=ms(40 * DAY), updated_at=ms(ago), updated_by=by)
    for v in range(max(1, versions - 19), versions + 1):
        put("page_versions", page_id=pid, version=v, title=title, format=fmt, content=content, source="write" if v == 1 else "restore" if v % 7 == 0 else "update",
            restored_from=v - 3 if v % 7 == 0 else None, created_at=ms(ago + (versions - v) * 5 * HOUR))
    return pid


def collection(pid, bot, name, title, columns, rows, ago=HOUR):
    """columns: (id, name, type, extra)"""
    cid = new("col_")
    cols = [{"id": c[0], "name": c[1], "type": c[2], **(c[3] if len(c) > 3 else {})} for c in columns]
    put("collections", id=cid, page_id=pid, name=name, title=title, columns=J(cols), rev=1, created_at=ms(30 * DAY), updated_at=ms(ago))
    db.executemany("INSERT INTO collection_rows (collection_id,id,version,cells,cell_versions,position,created_at,updated_at,updated_by) VALUES (?,?,?,?,?,?,?,?,?)",
                   [(cid, f"row{i:06d}", 1, J({k: v for k, v in r.items() if v is not None}), "{}", float(i + 1), ms(30 * DAY), ms(ago), J(bot.author())) for i, r in enumerate(rows)])
    put("collection_changes", id=new("chg_"), collection_id=cid, rev=1, kind="create", author=J(bot.author()), via="", summary=f"Added {len(rows)} rows", row_count=len(rows), ops="[]", created_at=ms(ago))


def task(bot, title, state="done", prompt=None, batch=None, worker=None, kind="agent", ago=HOUR, dur=300, result=None, error=None, activity="", steps=3, by="bot", **more):
    tid, th = new("tsk_"), new("thr_")
    put("threads", id=th, bot_id="", task_id=tid, created_at=ms(ago))
    ended = state in ("done", "failed", "stopped")
    put("tasks", id=tid, batch_id=batch or new("bat_"), owner_id=bot.id, worker_id=(worker or bot).id, thread_id=th, kind=kind, title=title, prompt=prompt or title, started_by=by,
        report="all", state=state, result=result, error=error, activity=activity, steps=steps, created_at=ms(ago), updated_at=ms(max(0, ago - dur)),
        started_at=ms(ago) if state != "queued" else None, finished_at=ms(ago - dur) if ended else None, delivered_at=ms(ago - dur) if ended else None, **more)
    return tid, th


def tasks_card(bot, batch, ids, ago):
    iid = bot.item("tasks", None, {"batchId": batch, "taskIds": ids, "startedBy": "bot"}, ago)
    db.execute("UPDATE tasks SET card_item_id=? WHERE batch_id=?", (iid, batch))


def meeting(bot, title, state="done", ago=HOUR, minutes=42.0, people=(), source="bot", platform="meet", detail="", segments=(), notes=None, transcript=None, card=False, **more):
    mid = new("mtg_")
    live = state in ("live", "paused")
    m = {"id": mid, "botId": bot.id, "title": title, "source": source, "platform": platform, "state": state, "detail": detail, "durationMs": int(minutes * 60000),
         "startedAt": iso(ago), "speakers": [{"id": f"s{i + 1}", "name": n, "isMe": n == "You", "here": live} for i, n in enumerate(people)],
         "transcript": {"state": "final" if segments else "none", "source": "scribe" if segments else "", "language": "en", "segments": len(segments), **(transcript or {})},
         "notes": {"state": "none", "summary": "", "markdown": "", "actions": [], "chapters": [], "edited": False, **(notes or {})}, "createdAt": iso(ago + 60), "updatedAt": iso(max(0, ago - minutes * 60)), **more}
    if state in ("done", "failed"):
        m["endedAt"] = iso(ago - minutes * 60)
    if state == "done":
        m["audio"] = {"bytes": int(minutes * 480000), "contentType": "audio/mp4"}
    if state in ("scheduled", "joining", "waiting", "cancelled"):
        m.pop("startedAt")
    # Without bookkeeping of a joiner nothing on the server follows this call.
    put("meetings", id=mid, bot_id=bot.id, state=state, begin_at=ms(ago), data=J(m), work=J({"told": True}), rev=len(segments), created_at=ms(ago + 60), updated_at=ms(ago))
    for i, (who, at, dur, text) in enumerate(segments):
        put("meeting_segments", id=new("seg_"), meeting_id=mid, key=f"k{i}", speaker_id=who, start_ms=int(at * 1000), end_ms=int((at + dur) * 1000), text=text, final=1, rev=i + 1)
    if card:
        bot.item("meeting", None, {k: m[k] for k in ("title", "platform", "source", "state", "detail", "durationMs", "startedAt", "joinAt", "problem") if k in m}
                 | {"meetingId": mid, "notes": m["notes"]["state"], "summary": m["notes"]["summary"], "actions": len(m["notes"]["actions"])}, ago)
    return mid


def decision(bot, title, ago, by="review", dec="allow", summary="", reason="", outside=(), kind="execute", preview=None, risk="medium", overruled=0):
    put("auto_decisions", id=new("dec_"), at=ms(ago), bot_id=bot.id, thread_id=bot.thread, turn_id="", kind=kind, server="", tool="", title=title, summary=summary or title, preview=preview,
        risk=risk, decision=dec, decided_by=by, reason=reason, outside=J(list(outside)), overruled=overruled)


def rule(bot, match, action, description, hits=0):
    put("approval_rules", id=new("rul_"), bot_id=bot.id if bot else None, match=J(match), action=action, description=description, created_at=ms(30 * DAY), hits=hits)


def secret(name, label, desc="", bots=None, uses=0, used_ago=None):
    s = api("POST", "/secrets", {"name": name, "label": label, "value": "example-value-1234", "description": desc, "botIds": None if bots is None else [b.id for b in bots]})
    db.execute("UPDATE secrets SET use_count=?, last_used_at=? WHERE id=?", (uses, ms(used_ago) if used_ago is not None else None, s["id"]))


def usage(bot, name, days, model, tokens, cost, per_day=3, routine_name="", brain="acp", agent="claude-acp", provider=""):
    for d in range(days):
        for k in range(per_day):
            f = 0.3 + R.random()
            put("usage_records", id=new("use_"), at=ms(d * DAY + k * HOUR + 600), bot_id=bot.id if bot else "gone", bot_name=name, routine_name=routine_name, routine_id="r" if routine_name else "",
                source="turn", brain_kind=brain, agent_id=agent, provider=provider, model=model, input_tokens=int(tokens * f), output_tokens=int(tokens * f / 12),
                cache_read_tokens=int(tokens * f * 4), cost_usd=cost * f if cost is not None else None, cost_source="reported" if cost is not None else "")


def work(bot, what, owner="user", who="", due=None, day_only=False, note_="", mail_from="", state="open", closed="", claim="", claim_mail="", **more):
    source = lambda mail, other: J({"by": "others", "senders": [mail]} if mail else other)
    put("work_items", id=new("wrk_"), bot_id=bot.id, what=what, who=who, owner=owner, due_at=ms(-due) if due is not None else None, day_only=int(day_only), note=note_, source=source(mail_from, {"by": "chat"}), state=state,
        closed=closed, closed_at=ms(HOUR) if state != "open" else None, created_at=ms(5 * DAY), updated_at=ms(HOUR), claim=claim, claim_from=source(claim_mail, {}), **more)


def device(name, platform="ios", ago=0.0, computer=None):
    put("devices", id=new("dev_"), name=name, platform=platform, token_hash=uuid.uuid4().hex, created_at=ms(60 * DAY), last_seen_at=ms(ago), computer=J(computer) if computer else None)


def model(id, name, desc=None, window=1000000, efforts=("low", "medium", "high")):
    return {"id": id, "name": name, "description": desc, "contextWindow": window, "options": [{"id": "effort", "name": "Effort", "values": list(efforts), "default": efforts[0]}] if efforts else []}


def agent(id, name, desc, models=(), installed=True, installing=False, auth="ok", ready=True, featured=True, error=None, version="0.9.2", methods=()):
    return {"id": id, "name": name, "description": desc, "icon": None, "version": version, "installed": installed, "installing": installing, "auth": auth,
            "authMethods": [{"id": m[0], "name": m[1], "description": m[2]} for m in methods], "ready": ready, "featured": featured, "models": list(models), "lastError": error}


def provider(id, name, kind, configured=True, base=None, hint="sk-…a1b2", models=(), error=None, purpose="brain"):
    return {"id": id, "name": name, "kind": kind, "purpose": purpose, "configured": configured, "baseUrl": base, "keyHint": hint if configured else None, "models": list(models), "lastError": error}


def brains(agents, providers):
    overlay.update({"/api/agents": agents, "/api/providers": providers,
                    "/api/brains": {"agents": [a for a in agents if a["ready"]], "providers": [p for p in providers if p["configured"] and p["purpose"] == "brain"]}})


def account(address, name, bots, state="ok", message="", code="", sending="on", auth="password", done=0, total=0, host=None, **more):
    host = host or address.split("@")[1]
    return {"id": new("mac_"), "address": address, "name": name, "fromName": name, "user": address, "auth": auth, "imap": {"host": "imap." + host, "port": 993, "security": "tls"},
            "smtp": {"host": "smtp." + host, "port": 465, "security": "tls"}, "sending": sending, "botIds": [b.id for b in bots], "createdAt": iso(90 * DAY), "updatedAt": iso(HOUR),
            "status": {"state": state, "message": message, "code": code, "checked": iso(120), "done": done, "total": total}, **more}


def mail(accounts):
    overlay["/api/mail"] = {"accounts": accounts, "keepDays": 90, "keepChoices": [30, 90, 180, 365], "microsoft": {"ready": False, "redirect": "http://localhost/oauth/callback"}}


def window(id, label, used, resets_in=2 * HOUR, minutes=300, kind="session"):
    return {"id": id, "label": label, "kind": kind, "usedPercent": used, "resetsAt": iso(-resets_in) if resets_in else None, "windowMinutes": minutes}


def limits(id, name, status="ok", plan=None, windows=(), balances=(), error=None, hint=None, spend=None, kind="acp"):
    return {"id": id, "name": name, "kind": kind, "status": status, "plan": plan, "windows": list(windows), "balances": list(balances), "error": error, "hint": hint, "checkedAt": iso(120), "monthSpendUsd": spend}


def backup(kind, ago, size, name="column1", bots=4, messages=1200, problem=None, locked=False):
    return {"id": new("bak_"), "kind": kind, "createdAt": iso(ago), "size": size, "locked": locked, **({"problem": problem} if problem else {}), "manifest": None if locked else {
        "format": 1, "createdAt": iso(ago), "kind": kind, "serverName": name, "hostname": name, "version": "0.2.0", "schemaVersion": 40, "dataDir": "/home/sam/.acorn",
        "totals": {"bots": bots, "groups": 1, "messages": messages, "routines": 3, "memories": 40, "pages": 2, "secrets": 1}, "files": 210, "bytes": size * 2, "hasKey": True, "keyId": "k"}}


def channel(kind, name, bot, state="connected", message=None, enabled=True, telegram=None, email=None):
    return {"id": new("chn_"), "kind": kind, "name": name, "botId": bot.id, "enabled": enabled, "status": {"state": state, "message": message, "lastMessageAt": iso(HOUR), "checkedAt": iso(60)},
            **({"telegram": {"botUsername": "pip_home_bot", "botName": bot.name, "tokenSecret": "TELEGRAM_BOT_TOKEN", "chats": [], "linkUrl": None, "linkCode": None, "linkExpiresAt": None,
                             "mirrorAll": False, "sendApprovals": True, "sendNotifications": True, "notifyAllBots": False, **telegram}} if telegram is not None else {}),
            **({"email": {"provider": "zoho", "dataCenter": "eu", "accountAddress": "sam@example.com", "botAddresses": ["pip@example.com"], "matchAll": False, "watchFolder": "Inbox", "folder": "Acorn", "move": True,
                          "pollSeconds": 60, "allowedSenders": [], "clientId": "1000.X", "clientSecretSecret": "ZOHO_SECRET", "refreshTokenSecret": "ZOHO_REFRESH", "fromAddress": "pip@example.com", "fromNote": None,
                          "movedAtStart": 0, "delivered": 12, "skipped": 0, "lastSkippedFrom": None, **email}} if email is not None else {}),
            "createdAt": iso(30 * DAY), "updatedAt": iso(HOUR)}


def voice(state="ready", message="", hint="", detail="", voices=(("George", "Warm"), ("Sarah", "Soft"))):
    overlay["/api/voice"] = {"status": {"state": state, "message": message, "hint": hint, "detail": detail},
                             "settings": {"voiceId": "v1", "voiceName": voices[0][0], "model": "eleven_flash_v2_5", "language": "", "speed": 1, "interruptions": True, "talker": ""},
                             "models": [{"id": "eleven_flash_v2_5", "name": "Flash 2.5", "description": "Fastest"}], "talkers": [{"id": "t", "name": "Gemini Flash", "description": "Fast", "available": True}]}
    overlay["/api/voice/voices"] = [{"id": f"v{i}", "name": n, "category": "premade", "description": d, "previewUrl": None, "labels": {}} for i, (n, d) in enumerate(voices, 1)]


def meetings_setup(bot, joiner=None, feeds=(), cal=None, storage=(412_300_000, 9), transcriber=None, **settings):
    overlay["/api/meetings/setup"] = {
        "settings": {"botId": bot.id, "joinName": "", "autoJoin": False, "autoJoinOnly": "with_others", "writeNotes": True, "notesStyle": "", "language": "", "announce": "", "waitMinutes": 10,
                     "backUpAudio": False, "offerOnMac": True, "allBotsRead": False, **settings},
        "joiner": {"state": "ready", "own": True, "version": "1.4.0", "message": "Ready", "hint": "", "canInstall": True, "command": "acorn meetings setup", "seats": {"total": 2, "busy": 0},
                   "platforms": {"meet": True, "teams": True, "zoom": False, "webex": True}, **(joiner or {})},
        "transcriber": transcriber or {"state": "ready", "message": "ElevenLabs Scribe"}, "cal": cal or {"connected": False}, "feeds": list(feeds), "storage": {"bytes": storage[0], "meetings": storage[1]}}


def event(bot, title, in_, minutes=30, platform="meet", people=(), calendar="Work", **more):
    return {"id": new("ev_"), "title": title, "start": iso(-in_), "end": iso(-in_ - minutes * 60), "platform": platform, "url": "https://meet.example.com/x", "calendar": calendar, "people": list(people),
            "plan": "", "auto": False, "botId": bot.id, "canJoin": True, **more}


def apple(devices, bots):
    overlay["/api/apple"] = {"devices": devices, "bots": {b.id: k for b, k in bots.items()}}


KINDS = ("calendar", "reminders", "contacts", "notes", "mail", "messages")


def apple_device(name, platform="macos", online=True, ago=0.0, state="granted", on=True):
    return {"deviceId": new("dev_"), "name": name, "platform": platform, "online": online, "awake": online, "lastSeenAt": iso(ago), "kinds": {k: {"on": on, "permission": state} for k in KINDS}}


def disk(total, free, level, backups=(), every="daily", job=None, last=None, parts=None, next_in=9 * HOUR):
    d = {"total": total, "free": free, "level": level, "warnBelow": total // 20}
    overlay["/api/backups"] = {"backups": list(backups), "settings": {"every": every, "time": "03:30", "weekday": 1, "keep": 7, "maxBytes": 10737418240}, "nextAt": iso(-next_in) if every != "off" else None,
                               "disk": d, "used": sum(b["size"] for b in backups), "job": job, "last": last, "lastRestore": None}
    overlay["/api/storage"] = {"disk": d, "parts": [{"kind": k, "bytes": b} for k, b in (parts or {"agents": 1_200_000_000, "database": 40_000_000, "uploads": 90_000_000}).items()]}


if SET != "fresh":
    from data import fill  # noqa: E402
    fill(sys.modules["__main__"])
    with open(f"{DATA}/overlay.json", "w") as f:
        json.dump(overlay, f, ensure_ascii=False, indent=1)
db.close()
print(f"{SET}: {sum(1 for _ in overlay)} overlays, port {PORT}")
