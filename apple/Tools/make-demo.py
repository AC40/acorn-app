#!/usr/bin/env python3
"""Writes the data of the demo ("Look Around First") that ships in the app:
AcornUI/Resources/Demo/demo.json. It takes the fixtures of the tests, leaves out
their odd cases, and adds chats and pages. DemoServer.swift serves it.

Run after a change to the fixtures: python3 apple/Tools/make-demo.py
"""
import copy, json, os
from datetime import datetime, timedelta, timezone

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "AcornKit", "Sources")
FIX = os.path.join(ROOT, "AcornFixtures", "Fixtures")
OUT = os.path.join(ROOT, "AcornUI", "Resources", "Demo")
# The time the fixtures were written for; the app moves all times to now.
NOW = datetime(2026, 12, 17, 9, 41, 0, tzinfo=timezone.utc)


def fix(name):
    with open(os.path.join(FIX, name + ".json")) as f:
        return json.load(f)


def t(minutes=0):
    return (NOW - timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%SZ")


get, replies, decided, plans = {}, {}, {}, {}

# Bots: nobody works for ever, and what a script cannot answer is not promised.
bots = fix("bots")
by = {b["handle"]: b for b in bots}
idle = {"state": "idle", "detail": None, "queueLength": 0, "currentTurnId": None, "queue": [], "canSteer": False}
for b in bots:
    b["connectionIds"] = ["conn_github"]
    if b["handle"] != "pip":
        b["status"] = idle
by["pip"]["status"] = {**idle, "state": "waiting_approval"}
by["juniper"]["status"] = {**idle, "state": "waiting_approval"}
by["scout"]["lastItemPreview"] = "I put the comparison on a page."
by["mabel"]["lastItemPreview"] = "Here is a tighter version of the intro."
get["/api/bots"] = bots


def item(bot, seq, kind, text=None, data=None, minutes=0, user=False, id=None):
    return {"id": id or f"itm_{bot}_d{seq}", "threadId": "thr_" + bot, "seq": seq, "turnId": None if user else f"turn_{bot}", "kind": kind,
            "author": {"type": "user", "id": None, "name": "You"} if user else {"type": "bot", "id": "bot_" + bot, "name": by[bot]["name"]},
            "createdAt": t(minutes), "updatedAt": t(minutes), "status": "done", "text": text, "data": data or {}}


def ask(bot, seq, text, minutes):
    return item(bot, seq, "user_message", text, {"attachments": [], "voice": False}, minutes, user=True)


def tool(bot, seq, title, kind, minutes, output=None, server=None):
    return item(bot, seq, "tool_call", None, {"toolCallId": f"{bot}{seq}", "title": title, "kind": kind, "status": "completed", "input": None, "output": output,
                                              "locations": [], "server": server, "tool": None, "diff": None}, minutes)


def thread(bot, items):
    get[f"/api/threads/thr_{bot}/items"] = {"items": items, "hasMore": False}


# Pages.
heat = """<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><style>
body{font:15px/1.5 -apple-system,sans-serif;margin:0;padding:28px;color:#2b2622;background:#fbf8f3;max-width:720px}
h1{font-size:26px;margin:0 0 4px}p.sub{color:#7a7068;margin:0 0 22px}
.row{display:grid;grid-template-columns:150px 1fr 60px;gap:12px;align-items:center;margin:10px 0}
.bar{height:14px;border-radius:7px;background:#5168d8}.best .bar{background:#3f8f6b}.best b{color:#3f8f6b}
table{border-collapse:collapse;width:100%;margin-top:26px}td,th{text-align:left;padding:9px 6px;border-bottom:1px solid #e8e0d6}
@media(prefers-color-scheme:dark){body{background:#1e1b19;color:#ece5dc}td,th{border-color:#3a3430}p.sub{color:#a89d92}}
</style></head><body><h1>Heat pumps for the house</h1><p class="sub">140 m², needs 7 to 8 kW at minus 10 °C</p>
<div class="row best"><b>Alder 75</b><div class="bar" style="width:96%"></div>4.9</div>
<div class="row"><b>Nordic S8</b><div class="bar" style="width:88%"></div>4.5</div>
<div class="row"><b>Quiet One</b><div class="bar" style="width:80%"></div>4.1</div>
<p>Heat for each unit of electricity over a year.</p>
<table><tr><th>Model</th><th>Price with work</th><th>Noise at 3 m</th></tr>
<tr><td>Alder 75</td><td>€ 24,800</td><td>38 dB</td></tr><tr><td>Nordic S8</td><td>€ 21,900</td><td>43 dB</td></tr><tr><td>Quiet One</td><td>€ 26,400</td><td>33 dB</td></tr></table>
<p><b>My pick:</b> Alder 75. The neighbor's window is 5 m away, so all three stay under the night limit.</p></body></html>"""
trip = """# Weekend in Copenhagen

Three days, two people, **€ 640** in all.

## Friday
- 14:10 train, arrive 18:55
- Dinner at the food market, no booking needed

## Saturday
- Morning: harbor bath and coffee
- Afternoon: Louisiana museum (train, 35 minutes)

## Sunday
- Bikes until noon, train at 15:20

| What | Price |
|---|---|
| Trains | € 218 |
| Hotel, 2 nights | € 296 |
| Food and tickets | € 126 |

## Open
- [x] Hold the hotel room
- [ ] Ask Lena about the cat
"""
budget = """# Subscriptions

What renews, and what nobody used for 60 days.

| Name | Per month | Renews | Used |
|---|---|---|---|
| Music | € 10.99 | in 3 days | daily |
| Design tool, second seat | € 15.00 | Friday | **not since October** |
| Password manager | € 3.00 | Sunday | daily |
| Cloud storage | € 9.99 | in 12 days | weekly |

Canceling the unused seat saves **€ 180** a year.
"""
pages = []
for id, bot, name, title, fmt, content, excerpt, minutes in [
    ("pg_heat", "scout", "heat-pumps", "Heat Pumps Compared", "html", heat, "Three models for 140 m², with price, noise and yearly efficiency.", 12),
    ("pg_trip", "pip", "copenhagen", "Weekend in Copenhagen", "markdown", trip, "Three days, two people, € 640 in all.", 60 * 22),
    ("pg_subs", "juniper", "subscriptions", "Subscriptions", "markdown", budget, "What renews, and what nobody used for 60 days.", 60 * 26),
]:
    p = {"id": id, "botId": "bot_" + bot, "name": name, "title": title, "format": fmt, "version": 1, "excerpt": excerpt, "size": len(content.encode()),
         "createdAt": t(minutes + 30), "updatedAt": t(minutes), "updatedBy": "bot"}
    pages.append(p)
    get["/api/pages/" + id] = {**p, "content": content}
get["/api/pages"] = pages


def page(bot, seq, id, minutes):
    p = next(p for p in pages if p["id"] == id)
    return item(bot, seq, "page", None, {"pageId": id, "name": p["name"], "title": p["title"], "format": p["format"], "version": 1, "excerpt": p["excerpt"], "action": "created"}, minutes)


# Chats. Pip's comes from the fixtures, without the change of its brain.
def plain(text):
    return text.replace(" — ", ", ") if text else text


pip = [i for i in fix("items-thr_pip")["items"] if i["seq"] not in (11, 12)]
for i in pip:
    i["text"] = plain(i["text"])
    if i["kind"] == "user_message":
        i["data"]["voice"] = False
thread("pip", pip)

thread("scout", [
    ask("scout", 1, "Which heat pump should we get for the house? About 140 m².", 32),
    item("scout", 2, "thinking", "First the heating load, then the models that fit it, with price and noise.", None, 31),
    tool("scout", 3, "Search the web · heat pumps 7 to 8 kW", "search", 30, "38 results"),
    tool("scout", 4, "Run python heat_load.py --area 140", "execute", 24, "Heating load at -10 °C: 7.4 kW"),
    page("scout", 5, "pg_heat", 12),
    item("scout", 6, "assistant_message", "Your house needs about **7 to 8 kW** at minus 10 °C. Three models fit:\n\n1. **Alder 75**: the most efficient, 38 dB\n2. **Nordic S8**: the cheapest, but louder\n3. **Quiet One**: the quietest and the most expensive\n\nI put the comparison on a page. I would take the Alder 75.", None, 11),
])
thread("fern", [
    ask("fern", 1, "How full is the disk?", 62),
    tool("fern", 2, "df -h /", "execute", 61, "Filesystem  Size  Used  Avail  Use%\n/dev/sda1   476G  290G  186G   61%"),
    item("fern", 3, "assistant_message", "All 14 containers healthy. Disk at 61%, so there is room for about eight months of photos.", None, 58),
])
thread("mabel", [
    ask("mabel", 1, "Can you tighten this? \"I am writing to you today because I wanted to ask whether it might be possible to move our meeting.\"", 186),
    item("mabel", 2, "assistant_message", "Here is a tighter version of the intro:\n\n> Could we move our meeting?\n\nSame request, 5 words instead of 20. If you want it softer: \"Would another day work for our meeting?\"", None, 180),
])

# Approvals.
send, question = [copy.deepcopy(a) for a in fix("approvals") if a["id"] in ("apr_send", "apr_question")]
send["preview"] = plain(send["preview"])
for i in pip:
    if i["kind"] == "approval":
        i["data"] = send
question.update(itemId="itm_juniper_d4", title="Cancel the unused design seat before it renews on Friday?", createdAt=t(25))
get["/api/approvals"] = [send, question]
thread("juniper", [
    ask("juniper", 1, "Do I pay for anything I don't use?", 60 * 26 + 4),
    page("juniper", 2, "pg_subs", 60 * 26 + 1),
    item("juniper", 3, "assistant_message", "One thing: the second seat of the design tool, **€ 15** a month. Nobody opened it since October. The full list is on the page.", None, 60 * 26),
    item("juniper", 4, "approval", None, question, 25),
])
decided["apr_send"] = {"yes": "Sent. Lena knows about 7:30, and dinner is in your calendar.", "no": "Okay, I did not send it. Tell me what to change."}
decided["apr_question"] = {"yes": "Canceled. That saves **€ 180** a year.", "no": "I leave it as it is. I will ask again before the next renewal."}

replies.update({
    "bot_pip": ["This is the demo, so I only have a few lines to say. On your own server I read your mail and calendar, book tables, and ask you before I send anything.",
                "You could tell me \"check my inbox every morning at 8\". I would make a routine of it and write to you only when something matters."],
    "bot_scout": ["In the demo I cannot look anything up. On your own server I search the web, read the sources, and put what I found on a page you can keep."],
    "bot_fern": ["There is no server to look after in the demo. On yours I check disks, backups and updates, and tell you before something breaks."],
    "bot_mabel": ["I answer from a script here. On your own server, paste any text and I make it shorter, warmer or clearer, in your voice."],
    "bot_juniper": ["The numbers in this demo are made up. On your own server I go through your bills and tell you what renews and what you no longer use."],
    "": ["That is all this demo can say. Set up your server, and I answer for real, with the brain you choose."],
})

# Routines: `plans` says when they run (minutes of the day, weekdays with
# 1 = Sunday); the app works out the times in the zone of the device.
routines = []
for r in fix("routines"):
    r["triggers"] = [x for x in r["triggers"] if x["type"] == "schedule"]
    r.update(enabled=True, running=False, humanSchedule=r["triggers"][0]["humanText"], lastStatus="ok")
    routines.append(r)
health = next(r for r in routines if r["id"] == "rtn_health")
health["schedule"] = health["triggers"][0]["schedule"] = {"type": "interval", "everySeconds": 900}
health["humanSchedule"] = health["triggers"][0]["humanText"] = "Every 15 minutes"
get["/api/routines"] = routines
every_day = [1, 2, 3, 4, 5, 6, 7]
plans.update({
    "rtn_morning": {"minutes": [480], "days": [2, 3, 4, 5, 6]},
    "rtn_backup": {"minutes": [120], "days": every_day},
    "rtn_health": {"minutes": list(range(0, 1440, 15)), "days": every_day},
    "rtn_bills": {"minutes": [540], "days": [2]},
    "rtn_papers": {"minutes": [1080], "days": [6]},
})

# Meetings that are over, with their transcript, and what comes up.
kitchen = next(m for m in fix("meetings")["meetings"] if m["id"] == "mtg_kitchen")
for k in ("audio", "url", "cardItemId"):
    kitchen.pop(k, None)
huddle = next(m for m in fix("meetings")["meetings"] if m["id"] == "mtg_slack")
huddle.pop("audio", None)
huddle["notes"]["markdown"] = "## Decided\n\n- Priya takes over the release notes.\n- The beta starts on Monday.\n"
get["/api/meetings"] = {"meetings": [kitchen, huddle], "more": False}
said = fix("meeting-transcript")
get["/api/meetings/mtg_kitchen/transcript"] = said
get["/api/meetings/mtg_slack/transcript"] = {"segments": [
    {"id": "h1", "speakerId": "s2", "startMs": 900, "endMs": 5200, "text": "Quick one. I can take the release notes from here.", "final": True},
    {"id": "h2", "speakerId": "s1", "startMs": 5600, "endMs": 9100, "text": "Great. Then the beta can start on Monday.", "final": True},
    {"id": "h3", "speakerId": "s2", "startMs": 9500, "endMs": 13800, "text": "I still need access to the wiki.", "final": True},
    {"id": "h4", "speakerId": "s1", "startMs": 14200, "endMs": 16000, "text": "I'll ask Pip to do that.", "final": True}], "removed": [], "rev": 4}
huddle["transcript"]["segments"] = 4
for m in (kitchen, huddle):
    get["/api/meetings/" + m["id"]] = m
coming = fix("meetings-upcoming")
coming["events"] = [{k: v for k, v in e.items() if k not in ("url", "why")} | {"plan": ""} for e in coming["events"][:3]]
get["/api/meetings/upcoming"] = coming
get["/api/meetings/setup"] = fix("meeting-setup")

# The rest, as in the fixtures.
notes = fix("notifications")
notes[1]["body"] = "The **design tool** (€ 15) on Friday and the **password manager** (€ 36) on Sunday."
get["/api/notifications"] = notes
get["/api/info"] = {**fix("info"), "name": "Demo", "hostname": "demo"}
get["/api/features"] = {"off": ["voice", "channels"]}
get["/api/chat-list"] = {"pins": ["bot_pip"], "sections": [], "chats": {}}
get["/api/groups"] = []
get["/api/tasks"] = []
get["/api/channels"] = []
get["/api/secrets"] = []
get["/api/approval-rules"] = fix("rules")
get["/api/devices"] = []
for name, path in [("agents", "agents"), ("brains", "brains"), ("templates", "bot-templates"), ("catalog", "connection-catalog"),
                   ("usage-7d", "usage?range=7d"), ("usage-30d", "usage?range=30d"), ("usage-month", "usage?range=month"), ("usage-today", "usage?range=today")]:
    get["/api/" + path] = fix(name)
get["/api/providers"] = []
get["/api/usage/limits"] = {"providers": []}
get["/api/connections"] = [c for c in fix("connections") if c["status"] == "ok"]
skills = fix("skills")
get["/api/skills"] = skills
for s in skills:
    get["/api/skills/" + s["name"]] = {**s, "content": f"---\nname: {s['name']}\ndescription: {s['description']}\n---\n\n# Steps\n\n1. Ask what is not clear.\n2. Do the work.\n3. Say what you did, in three lines.\n"}
memories = fix("memories")
for b in bots:
    get[f"/api/bots/{b['id']}/memories"] = [m for m in memories if m["botId"] == b["id"]]
    get[f"/api/bots/{b['id']}/commands"] = []
plan = "# Thursday\n\n- 09:30 Design review\n- 13:00 Lunch with Sam\n- 19:30 Dinner at Trattoria Lume, table for four\n"
get["/api/files?path=/&root=bot:bot_pip"] = [
    {"name": "notes", "path": "/notes", "isDir": True, "size": 0, "modifiedAt": t(300), "mimeType": None},
    {"name": "thursday-plan.md", "path": "/thursday-plan.md", "isDir": False, "size": len(plan), "modifiedAt": t(6), "mimeType": "text/markdown"}]
get["/api/files?path=/notes&root=bot:bot_pip"] = [
    {"name": "copenhagen.md", "path": "/notes/copenhagen.md", "isDir": False, "size": len(trip.encode()), "modifiedAt": t(60 * 22), "mimeType": "text/markdown"}]
get["/api/files"] = []
# Parts nobody has set up or changed yet.
get["/api/apple"] = {"devices": [], "bots": {}}
get["/api/turn-settings"] = {"fallback": None, "autoResume": False}
get["/api/agent-settings"] = {"autoUpdate": False}
get["/api/calendars"] = {"accounts": [], "providers": []}
get["/api/mail"] = {"accounts": []}
get["/api/usage/spending"] = {"spentUsd": 0, "bots": []}
get["/api/usage/prices"] = {"refresh": False}
get["/api/device-settings"] = {"signOutAfterDays": 0}
get["/api/log"] = {"detailed": False}
get["/api/update"] = {"version": get["/api/info"]["version"], "latest": get["/api/info"]["version"], "newer": False, "can": False, "busy": [], "state": "idle"}
get["/api/doctor"] = {"checks": [{"id": id, "name": name, "state": "ok", "message": message} for id, name, message in [
    ("data", "Data", "The demo keeps nothing."), ("disk", "Disk", "There is room.")]]}
get["/api/bot-limits"] = {"kind": "systemd", "can": ["memory", "processes", "cpu", "disk"], "machine": {"memory": 16 << 30, "processors": 8, "disk": 512 << 30},
                          "defaults": {"memory": 10 << 30, "processes": 4096, "cpu": 0, "disk": 128 << 30, "diskStop": False}, "all": {}, "usage": {}}
for b in bots:
    get[f"/api/bots/{b['id']}/side"] = {"side": None}
    get[f"/api/chief/{b['id']}"] = {"botId": b["id"], "on": False}
    get[f"/api/chief/{b['id']}/work"] = {"open": [], "closed": []}
    get[f"/api/chief/{b['id']}/told"] = {"told": []}
# Words are not looked for in the demo beyond what the app holds itself.
get["/api/search"] = {"hits": [], "hasMore": False}
get["/api/meetings?q"] = {"hits": [], "more": False}
get["/api/files/search"] = {"hits": [], "truncated": False}
get["/api/memories/search"] = {"memories": [], "hasMore": False}
files = {"/thursday-plan.md": plan, "/notes/copenhagen.md": trip}

os.makedirs(OUT, exist_ok=True)
out = os.path.join(OUT, "demo.json")
with open(out, "w") as f:
    json.dump({"writtenFor": t(), "get": get, "files": files, "replies": replies, "decided": decided, "plans": plans}, f, ensure_ascii=False, separators=(",", ":"))
    f.write("\n")
print(f"{out}: {os.path.getsize(out) // 1024} KB")
