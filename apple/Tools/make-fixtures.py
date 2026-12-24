#!/usr/bin/env python3
"""Writes the fixture JSON used by previews, snapshot tests and the UI-test
stub server (apple/Tools/stub-server.py). Shapes follow docs/PROTOCOL.md.

Run: python3 apple/Tools/make-fixtures.py
"""
import json, os
from datetime import datetime, timedelta, timezone

OUT = os.path.join(os.path.dirname(__file__), "..", "AcornKit", "Sources", "AcornFixtures", "Fixtures")
NOW = datetime(2026, 12, 17, 9, 41, 0, tzinfo=timezone.utc)

def t(minutes_ago=0, days=0):
    d = NOW - timedelta(minutes=minutes_ago, days=days)
    return d.strftime("%Y-%m-%dT%H:%M:%S.%fZ")

def write(name, data):
    os.makedirs(OUT, exist_ok=True)
    with open(os.path.join(OUT, name + ".json"), "w") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")

claude = {"kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5", "options": {"effort": "high"}}
codex = {"kind": "acp", "agentId": "codex-acp", "model": "gpt-5.2-codex", "options": {"effort": "medium"}}
gemini = {"kind": "acp", "agentId": "gemini-cli", "model": "gemini-3-pro"}
openrouter = {"kind": "api", "provider": "openrouter", "model": "moonshotai/kimi-k3"}
anthropic = {"kind": "api", "provider": "anthropic", "model": "claude-sonnet-5-5"}

perm = {"manageBots": False, "useComputer": False, "shell": True, "network": True, "messageBots": True}

def bot(id, handle, name, role, colors, seed, brain, state="idle", detail=None, unread=0, preview=None, minutes=5, queue=0, preset="balanced", **kw):
    return {
        "id": id, "handle": handle, "name": name, "role": role,
        "avatar": {"emoji": None, "colors": colors, "seed": seed},
        "instructions": kw.get("instructions", f"You are {name}. {role}. Be warm, brief and useful."),
        "brain": brain, "permissions": kw.get("permissions", perm), "approvalPreset": preset,
        "connectionIds": kw.get("connections", ["conn_github"]), "secretIds": kw.get("secrets", None),
        "status": {"state": state, "detail": detail, "queueLength": queue, "currentTurnId": "turn_live" if state != "idle" else None,
                   "queue": kw.get("queued", []), "canSteer": kw.get("steer", False)},
        "threadId": "thr_" + handle, "createdAt": t(days=40), "updatedAt": t(minutes),
        "unreadCount": unread, "lastItemPreview": preview, "lastActivityAt": t(minutes),
    }

bots = [
    bot("bot_pip", "pip", "Pip", "Personal assistant: mail, calendar, errands", ["#F6A66B", "#E0603F", "#FFD38A"], 4242, claude,
        state="waiting_approval", unread=2, preview="Draft is ready. Want me to send it?", minutes=1,
        permissions={**perm, "useComputer": True}, connections=["conn_github", "conn_gmail", "conn_kernel"]),
    bot("bot_scout", "scout", "Scout", "Research: reads everything, cites sources", ["#8FB8F2", "#5168D8", "#C7A6FF"], 1337, codex,
        state="working", detail="Reading 12 sources…", preview="Comparing heat pump models", minutes=3, queue=1,
        queued=["itm_scout_006"], steer=True),
    bot("bot_fern", "fern", "Fern", "Keeps the home server healthy", ["#8BC98A", "#3F8F6B", "#D8EFA0"], 77, gemini,
        preview="All 14 containers healthy. Disk at 61%.", minutes=58, preset="autonomous"),
    bot("bot_mabel", "mabel", "Mabel", "Writes, edits and keeps your voice", ["#F7A8C8", "#C2549B", "#FFD0A8"], 2024, anthropic,
        unread=1, preview="Here's a tighter version of the intro.", minutes=180),
    bot("bot_juniper", "juniper", "Juniper", "Money: budgets, bills, subscriptions", ["#F4D06F", "#E39B2D", "#FFF1B8"], 555, openrouter,
        preview="Two subscriptions renew this week.", minutes=60 * 26, preset="careful"),
]
write("bots", bots)

def item(seq, kind, author, text=None, data=None, minutes=0, status="done", turn=None, thread="thr_pip", updated=None):
    return {"id": f"itm_{thread[4:]}_{seq:03d}", "threadId": thread, "seq": seq, "turnId": turn, "kind": kind, "author": author,
            "createdAt": t(minutes), "updatedAt": t(updated if updated is not None else minutes), "status": status, "text": text, "data": data}

you = {"type": "user", "id": None, "name": "You"}
pip = {"type": "bot", "id": "bot_pip", "name": "Pip"}
scout = {"type": "bot", "id": "bot_scout", "name": "Scout"}
system = {"type": "system", "id": None, "name": None}
routine = {"type": "routine", "id": "rtn_morning", "name": "Morning briefing"}

def tool(seq, title, kind, status="completed", inp=None, out=None, minutes=0, diff=None, server=None, toolname=None, locations=None, turn="turn_2"):
    return item(seq, "tool_call", pip, None, {
        "toolCallId": f"call_{seq}", "title": title, "kind": kind, "status": status, "input": inp, "output": out,
        "locations": locations or [], "server": server, "tool": toolname, "diff": diff}, minutes=minutes, turn=turn)

approval = {
    "id": "apr_send", "botId": "bot_pip", "threadId": "thr_pip", "itemId": "itm_pip_019", "turnId": "turn_3",
    "title": "Send email to Lena Hoffmann", "kind": "mcp", "server": "gmail", "tool": "send_message",
    "input": {"to": "lena@hoffmann.studio", "subject": "Thursday dinner 🍝"},
    "preview": "To: lena@hoffmann.studio\nSubject: Thursday dinner 🍝\n\nHi Lena — Thursday at 7:30 works great.\nI booked a table at Trattoria Lume for four.\nSee you there!\nSam",
    "risk": "medium",
    "options": [{"id": "allow", "name": "Allow once", "kind": "allow_once"}, {"id": "always", "name": "Always allow", "kind": "allow_always"},
                {"id": "reject", "name": "Deny", "kind": "reject_once"}],
    "state": "pending", "decidedBy": None, "ruleId": None, "createdAt": t(1), "decidedAt": None,
}

question = {
    "id": "apr_question", "botId": "bot_juniper", "threadId": "thr_juniper", "itemId": None, "turnId": None,
    "title": "Cancel the unused Figma seat before it renews on Friday?", "kind": "question", "server": None, "tool": None,
    "input": None, "preview": None, "risk": "low",
    "options": [{"id": "yes", "name": "Yes, cancel it", "kind": "answer"}, {"id": "keep", "name": "Keep it", "kind": "answer"}],
    "state": "pending", "decidedBy": None, "ruleId": None, "createdAt": t(25), "decidedAt": None,
}

shell = {
    "id": "apr_shell", "botId": "bot_scout", "threadId": "thr_scout", "itemId": None, "turnId": "turn_live",
    "title": "Run a command", "kind": "execute", "server": None, "tool": None,
    "input": {"command": "pip install pandas matplotlib"}, "preview": "pip install pandas matplotlib", "risk": "low",
    "options": [], "state": "pending", "decidedBy": None, "ruleId": None, "createdAt": t(3), "decidedAt": None,
}
write("approvals", [approval, shell, question])

answer_md = """Here's your **Thursday** at a glance:

| Time | What | Where |
|---|---|---|
| 09:30 | Design review | Zoom |
| 13:00 | Lunch with Sam | Café Fleur |
| 19:30 | Dinner with Lena | *needs a table* |

Two things need you:

1. Lena asked about dinner — I can book **Trattoria Lume** (4 people, 7:30).
2. The dentist moved you to `Fri 08:15`. Accept?

- [x] Rescheduled the 1:1 with Jonas
- [ ] Reply to the landlord about the heating"""

code_md = """Done — the script is in `~/bin/backup-photos.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail
# Nightly photo backup to the NAS
rsync -a --delete "$HOME/Pictures/" nas:/volume1/photos/ \\
  --exclude '.DS_Store'
echo "backup ok: $(date)"
```

It runs every night at **02:00**. I'll tell you only if something fails."""

pip_items = [
    item(1, "routine_run", routine, "Check my calendar and inbox, and tell me what matters today.",
         {"routineId": "rtn_morning", "routineName": "Morning briefing", "scheduledFor": t(60 * 24 + 100)}, minutes=60 * 24 + 100, turn="turn_0"),
    item(2, "assistant_message", pip, "Good morning! Quiet day: two meetings, nothing urgent in your inbox. 🌤️", {}, minutes=60 * 24 + 99, turn="turn_0"),
    item(3, "user_message", you, "Can you set up a nightly backup of my photos to the NAS?", {"attachments": [], "voice": False}, minutes=60 * 24 + 30),
    item(4, "thinking", pip, "The user wants a nightly backup. rsync over ssh to the NAS is simplest; add a routine at 02:00 and only notify on failure.",
         {}, minutes=60 * 24 + 30, updated=60 * 24 + 29, turn="turn_1"),
    tool(5, "Read ~/.ssh/config", "read", inp={"path": "~/.ssh/config"}, out="Host nas\n  HostName 192.168.1.20\n  User sam", minutes=60 * 24 + 29, turn="turn_1",
         locations=[{"path": "~/.ssh/config"}]),
    tool(6, "Write ~/bin/backup-photos.sh", "edit", minutes=60 * 24 + 29, turn="turn_1",
         diff={"path": "~/bin/backup-photos.sh", "oldText": "", "newText": "#!/usr/bin/env bash\nset -euo pipefail\nrsync -a --delete \"$HOME/Pictures/\" nas:/volume1/photos/\necho \"backup ok: $(date)\""}),
    tool(7, "chmod +x ~/bin/backup-photos.sh && ~/bin/backup-photos.sh", "execute", inp={"command": "chmod +x ~/bin/backup-photos.sh && ~/bin/backup-photos.sh"},
         out="sending incremental file list\n2,481 files, 18.2 GB\nbackup ok: Wed Dec 16 08:13:02 CET 2026", minutes=60 * 24 + 28, turn="turn_1"),
    tool(8, "Create routine “Photo backup”", "acorn", inp={"name": "Photo backup", "schedule": {"type": "cron", "cron": "0 2 * * *"}},
         out="Routine created: every day at 02:00", minutes=60 * 24 + 28, server="acorn", toolname="routine_create", turn="turn_1"),
    item(9, "assistant_message", pip, code_md, {}, minutes=60 * 24 + 27, turn="turn_1"),
    item(10, "turn_summary", pip, None, {"durationMs": 48200, "toolCalls": 4, "brain": claude, "usage": {"inputTokens": 18234, "outputTokens": 1240}},
         minutes=60 * 24 + 27, turn="turn_1"),
    item(11, "handoff", system, "Switched from Codex to Claude Agent", {"fromBrain": codex, "toBrain": claude, "mode": "summary"}, minutes=60 * 3),
    item(12, "compaction", system, "**Summary so far.** Sam's photo backup runs nightly at 02:00 to the NAS (`nas`, 192.168.1.20). He prefers short answers, hates phone calls, and wants dinner plans handled end-to-end.",
         {"reason": "switch"}, minutes=60 * 3),
    item(13, "user_message", you, "What does Thursday look like? Lena wants to do dinner.", {"attachments": [], "voice": True}, minutes=9),
    tool(14, "Search calendar · Thursday", "mcp", inp={"date": "2026-12-18"}, out="3 events", minutes=8, server="google-calendar", toolname="list_events", turn="turn_2"),
    tool(15, "Search mail from Lena", "search", inp={"query": "from:lena newer_than:7d"}, out="2 threads", minutes=8, turn="turn_2"),
    item(16, "bot_message", scout, "Trattoria Lume has 4.7★ (212 reviews) and a free table at 19:30 on Thursday. Quiet room in the back.",
         {"fromBotId": "bot_scout", "toBotId": "bot_pip", "direction": "in", "expectsReply": False, "replyToItemId": None}, minutes=7, turn="turn_2"),
    item(17, "assistant_message", pip, answer_md, {}, minutes=6, turn="turn_2"),
    item(18, "user_message", you, "Book Lume and tell Lena 7:30 works.", {"attachments": [], "voice": False}, minutes=2),
    item(19, "approval", pip, None, approval, minutes=1, turn="turn_3"),
    item(20, "plan", pip, None, {"entries": [
        {"content": "Book Trattoria Lume for 4 at 19:30", "status": "completed", "priority": "high"},
        {"content": "Email Lena to confirm", "status": "in_progress", "priority": "high"},
        {"content": "Add dinner to the calendar", "status": "pending", "priority": "medium"}]}, minutes=1, turn="turn_3"),
]
write("items-thr_pip", {"items": pip_items, "hasMore": True})

scout_items = [
    item(1, "user_message", you, "Which heat pump should we get for the house? ~140 m², Hamburg.", {"attachments": [
        {"id": "att_plan", "name": "floor-plan.pdf", "mimeType": "application/pdf", "size": 482113, "url": "/api/uploads/att_plan"}], "voice": False},
         minutes=20, thread="thr_scout"),
    item(2, "thinking", scout, "Need heating load first, then compare air-to-water units available in DE with good cold-climate COP.", {}, minutes=19, thread="thr_scout",
         status="done", updated=18),
    item(3, "tool_call", scout, None, {"toolCallId": "c1", "title": "Fetch bafa.de · eligible heat pumps", "kind": "fetch", "status": "completed",
         "input": {"url": "https://www.bafa.de"}, "output": "412 models", "locations": [], "server": None, "tool": None, "diff": None}, minutes=17, thread="thr_scout"),
    item(4, "tool_call", scout, None, {"toolCallId": "c2", "title": "Run python heat_load.py --area 140", "kind": "execute", "status": "in_progress",
         "input": {"command": "python heat_load.py --area 140 --city Hamburg"}, "output": None, "locations": [], "server": None, "tool": None, "diff": None},
         minutes=3, thread="thr_scout", status="streaming"),
    item(5, "assistant_message", scout, "Your house needs roughly **7–8 kW** at −10 °C. So far three units stand out:\n\n1. **Vaillant aroTHERM plus 75** — quiet, R290", {},
         minutes=1, thread="thr_scout", status="streaming"),
    item(6, "user_message", you, "Also check noise limits for the neighbors", {"attachments": [], "voice": False}, minutes=0, thread="thr_scout", status="queued"),
]
write("items-thr_scout", {"items": scout_items, "hasMore": False})

err_items = [
    item(1, "user_message", you, "How full is the disk?", {"attachments": [], "voice": False}, minutes=62, thread="thr_fern"),
    item(2, "error", system, "Gemini CLI isn't signed in on the server.", {"code": "agent_auth_required",
         "hint": "Open Settings › Agents & API keys and sign in to Gemini CLI, or switch Fern to another brain."}, minutes=61, thread="thr_fern"),
    item(3, "system", system, "Fern switched to Gemini CLI · gemini-3-pro", {"level": "info", "code": None}, minutes=60, thread="thr_fern"),
    item(4, "assistant_message", {"type": "bot", "id": "bot_fern", "name": "Fern"}, "All 14 containers healthy. Disk at 61%.", {}, minutes=58, thread="thr_fern"),
]
write("items-thr_fern", {"items": err_items, "hasMore": False})
for b in ("thr_mabel", "thr_juniper"):
    write("items-" + b, {"items": [], "hasMore": False})

write("info", {"name": "home-server", "version": "0.1.0", "setupComplete": True, "hostname": "home-server", "os": "linux", "arch": "amd64",
               "dataDir": "/home/acorn/data", "uptimeSeconds": 412000})

def model(id, name, desc=None, ctx=None, effort=True):
    return {"id": id, "name": name, "description": desc, "contextWindow": ctx,
            "options": [{"id": "effort", "name": "Effort", "values": ["low", "medium", "high"], "default": "medium"}] if effort else []}

agents = [
    {"id": "claude-acp", "name": "Claude Agent", "description": "Anthropic's agent with your Claude subscription", "icon": None, "version": "0.9.2",
     "installed": True, "installing": False, "auth": "ok", "authMethods": [{"id": "subscription", "name": "Claude subscription", "description": "Sign in with claude.ai"}],
     "ready": True, "featured": True, "models": [model("claude-opus-5-5", "Opus 5.5", "Most capable", 1000000), model("claude-sonnet-5-5", "Sonnet 5.5", "Fast and smart", 1000000),
                                                  model("claude-haiku-5-5", "Haiku 5.5", "Fastest", 200000, effort=False)], "lastError": None},
    {"id": "codex-acp", "name": "Codex", "description": "OpenAI's coding agent with your ChatGPT plan", "icon": None, "version": "0.71.0",
     "installed": True, "installing": False, "auth": "ok", "authMethods": [{"id": "chatgpt", "name": "ChatGPT account", "description": None}],
     "ready": True, "featured": True, "models": [model("gpt-5.2-codex", "GPT-5.2 Codex", None, 400000), model("gpt-5.2", "GPT-5.2", None, 400000)], "lastError": None},
    {"id": "gemini-cli", "name": "Gemini CLI", "description": "Google's agent", "icon": None, "version": "0.21.0",
     "installed": True, "installing": False, "auth": "required", "authMethods": [{"id": "google", "name": "Google account", "description": None}],
     "ready": False, "featured": True, "models": [], "lastError": None},
    {"id": "opencode", "name": "OpenCode", "description": "Open-source agent, any model", "icon": None, "version": "",
     "installed": False, "installing": False, "auth": "unknown", "authMethods": [], "ready": False, "featured": True, "models": [], "lastError": None},
    {"id": "copilot", "name": "GitHub Copilot", "description": "Copilot coding agent", "icon": None, "version": "",
     "installed": False, "installing": False, "auth": "unknown", "authMethods": [], "ready": False, "featured": False, "models": [], "lastError": None},
]
for a in agents:
    if a["installed"]:
        a["installedVersion"], a["updateAvailable"] = a["version"], False
agents[1]["installedVersion"], agents[1]["updateAvailable"] = "0.70.2", True
write("agents", agents)

providers = [
    {"id": "anthropic", "name": "Anthropic", "kind": "anthropic", "configured": True, "baseUrl": None, "keyHint": "sk-ant-…9f2c",
     "models": [model("claude-sonnet-5-5", "Claude Sonnet 5.5", None, 1000000)], "lastError": None},
    {"id": "openrouter", "name": "OpenRouter", "kind": "openrouter", "configured": True, "baseUrl": None, "keyHint": "sk-or-…77a1",
     "models": [model("moonshotai/kimi-k3", "Kimi K3", None, 256000, effort=False), model("deepseek/deepseek-v4", "DeepSeek V4", None, 128000, effort=False)], "lastError": None},
]
write("providers", providers)
write("brains", {"agents": [a for a in agents if a["ready"]], "providers": providers,
                 "favorites": [{"kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5"}]})

write("templates", [
    {"id": "assistant", "name": "Pip", "role": "Personal assistant for mail, calendar and errands", "instructions": "You help with everyday life. Be brief.",
     "avatar": {"emoji": None, "colors": ["#F6A66B", "#E0603F", "#FFD38A"], "seed": 4242}, "permissions": perm,
     "suggestedRoutines": [{"name": "Morning briefing", "prompt": "Check my calendar and inbox, and tell me what matters today.",
                            "schedule": {"type": "cron", "cron": "0 8 * * 1-5", "timezone": "Europe/Berlin"}, "enabled": True, "notify": "always"}]},
    {"id": "researcher", "name": "Scout", "role": "Researches anything and cites sources", "instructions": "Research carefully and cite.",
     "avatar": {"emoji": None, "colors": ["#8FB8F2", "#5168D8", "#C7A6FF"], "seed": 1337}, "permissions": perm, "suggestedRoutines": []},
    {"id": "ops", "name": "Fern", "role": "Keeps your servers and home network healthy", "instructions": "Watch the systems.",
     "avatar": {"emoji": None, "colors": ["#8BC98A", "#3F8F6B", "#D8EFA0"], "seed": 77}, "permissions": perm, "suggestedRoutines": []},
    {"id": "writer", "name": "Mabel", "role": "Writes and edits in your voice", "instructions": "Write well.",
     "avatar": {"emoji": None, "colors": ["#F7A8C8", "#C2549B", "#FFD0A8"], "seed": 2024}, "permissions": perm, "suggestedRoutines": []},
])

def routine_(id, bot, name, prompt, sched, human, next_min, last_status="ok", enabled=True, by="user", notify="on_findings"):
    return {"id": id, "botId": bot, "name": name, "prompt": prompt, "schedule": sched, "enabled": enabled, "notify": notify, "createdBy": by,
            "lastRunAt": t(60), "nextRunAt": (NOW + timedelta(minutes=next_min)).strftime("%Y-%m-%dT%H:%M:%SZ"), "lastStatus": last_status, "humanSchedule": human}

write("routines", [
    routine_("rtn_morning", "bot_pip", "Morning briefing", "Check my calendar and inbox, and tell me what matters today.",
             {"type": "cron", "cron": "0 8 * * 1-5", "timezone": "Europe/Berlin"}, "Weekdays at 08:00", 60 * 22, notify="always"),
    routine_("rtn_backup", "bot_pip", "Photo backup", "Run ~/bin/backup-photos.sh and tell me only if it fails.",
             {"type": "cron", "cron": "0 2 * * *", "timezone": "Europe/Berlin"}, "Every day at 02:00", 60 * 16, by="bot"),
    routine_("rtn_health", "bot_fern", "Server health", "Check containers, disk and backups.", {"type": "interval", "everySeconds": 14400}, "Every 4 hours", 95),
    routine_("rtn_bills", "bot_juniper", "Bills this week", "List bills and renewals due in the next 7 days.",
             {"type": "cron", "cron": "0 9 * * 1", "timezone": "Europe/Berlin"}, "Mondays at 09:00", 60 * 24 * 4, last_status="error"),
    routine_("rtn_papers", "bot_scout", "New papers", "Find new papers on heat pump efficiency.", {"type": "cron", "cron": "0 18 * * 5", "timezone": "Europe/Berlin"},
             "Fridays at 18:00", 60 * 24 * 2, enabled=False),
])

write("notifications", [
    {"id": "ntf_1", "botId": "bot_fern", "title": "Backup finished", "body": "Nightly backup: 2,481 photos, 18.2 GB. All good.", "itemId": None, "createdAt": t(60 * 7), "read": False},
    {"id": "ntf_2", "botId": "bot_juniper", "title": "Two renewals this week", "body": "**Figma** (€15) on Friday and **1Password** (€36) on Sunday.", "itemId": None, "createdAt": t(60 * 26), "read": True},
])

write("connections", [
    {"id": "conn_github", "name": "GitHub", "transport": "http", "url": "https://api.githubcopilot.com/mcp/", "headers": [{"name": "Authorization", "value": None, "secretRef": "GITHUB_TOKEN"}],
     "command": None, "args": None, "env": None, "botIds": None, "status": "ok", "auth": "header",
     "tools": [{"name": "search_issues", "description": "Search issues and pull requests", "readOnly": True, "destructive": False},
               {"name": "create_issue", "description": "Open a new issue", "readOnly": False, "destructive": False},
               {"name": "merge_pull_request", "description": "Merge a pull request", "readOnly": False, "destructive": True}], "lastError": None, "updatedAt": t(300)},
    {"id": "conn_gmail", "name": "Gmail", "transport": "http", "url": "https://mcp.example.com/gmail", "headers": None, "command": None, "args": None, "env": None,
     "botIds": ["bot_pip"], "status": "ok", "auth": "oauth",
     "tools": [{"name": "search", "description": "Search mail", "readOnly": True, "destructive": None},
               {"name": "send_message", "description": "Send an email", "readOnly": False, "destructive": None}], "lastError": None, "updatedAt": t(300)},
    {"id": "conn_kernel", "name": "Kernel Browser", "transport": "http", "url": "https://mcp.onkernel.com/mcp", "headers": None, "command": None, "args": None, "env": None,
     "botIds": None, "status": "needs_auth", "auth": "oauth", "tools": [], "lastError": None, "updatedAt": t(800)},
])

def tpl(id, name, desc, auth, transport, url=None, command=None, args=None, headers=None, secrets=()):
    return {"id": id, "name": name, "description": desc, "icon": None, "auth": auth, "secrets": list(secrets),
            "input": {"name": name, "transport": transport, "url": url, "headers": headers, "command": command, "args": args, "env": None, "botIds": None}}

write("catalog", [
    tpl("github", "GitHub", "Issues, pull requests and code on GitHub.", "header", "http", url="https://api.githubcopilot.com/mcp/",
        headers=[{"name": "Authorization", "secretRef": "GITHUB_TOKEN"}], secrets=["GITHUB_TOKEN"]),
    tpl("gmail", "Gmail", "Read, search and send mail.", "oauth", "http", url="https://mcp.example.com/gmail"),
    tpl("kernel", "Kernel Browser", "Cloud browsers for web tasks.", "oauth", "http", url="https://mcp.onkernel.com/mcp"),
    tpl("playwright", "Playwright", "Browse the web with a real browser on the server.", "none", "stdio", command="npx", args=["-y", "@playwright/mcp@latest"]),
    tpl("notion", "Notion", "Search, read and update pages and databases.", "oauth", "http", url="https://mcp.notion.com/mcp"),
    tpl("linear", "Linear", "Find, create and update issues and projects.", "oauth", "http", url="https://mcp.linear.app/mcp"),
    tpl("resend", "Email (Resend)", "Send email from your own domain.", "header", "http", url="https://mcp.resend.com/mcp",
        headers=[{"name": "Authorization", "secretRef": "RESEND_API_KEY"}], secrets=["RESEND_API_KEY"]),
])

write("secrets", [
    {"id": "sec_gh", "name": "GITHUB_TOKEN", "label": "GitHub personal token", "description": "Read/write on sam/*", "botIds": None, "valueHint": "••••a1f9",
     "createdAt": t(days=20), "updatedAt": t(days=20), "lastUsedAt": t(300), "useCount": 48},
    {"id": "sec_nas", "name": "NAS_PASSWORD", "label": "Synology admin", "description": "", "botIds": ["bot_pip", "bot_fern"], "valueHint": "••••77",
     "createdAt": t(days=12), "updatedAt": t(days=12), "lastUsedAt": t(60 * 7), "useCount": 9},
    {"id": "sec_ha", "name": "HOME_ASSISTANT_TOKEN", "label": "Home Assistant", "description": "", "botIds": ["bot_fern"], "valueHint": "••••0c",
     "createdAt": t(days=3), "updatedAt": t(days=3), "lastUsedAt": None, "useCount": 0},
])

write("rules", [
    {"id": "rul_1", "botId": None, "match": {"kind": "execute", "pattern": "git status*"}, "action": "allow", "description": "Let bots read git status", "createdAt": t(days=10), "hits": 112},
    {"id": "rul_2", "botId": "bot_pip", "match": {"server": "gmail", "tool": "send_*"}, "action": "ask", "description": "Always ask before Pip sends mail", "createdAt": t(days=8), "hits": 14},
    {"id": "rul_3", "botId": None, "match": {"kind": "delete"}, "action": "deny", "description": "", "createdAt": t(days=2), "hits": 1},
])

write("devices", [
    {"id": "dev_mac", "name": "Sam's MacBook Pro", "platform": "macos", "createdAt": t(days=30), "lastSeenAt": t(0), "online": True,
     "computer": {"enabled": True, "screen": True, "accessibility": True, "shell": True, "appleScript": True, "displayName": "MacBook Pro"}},
    {"id": "dev_phone", "name": "iPhone 12 mini", "platform": "ios", "createdAt": t(days=29), "lastSeenAt": t(60 * 2), "online": False, "computer": None},
])

write("memories", [
    {"id": "mem_1", "botId": "bot_pip", "kind": "core", "content": "Sam prefers short answers and hates phone calls.", "pinned": True, "source": "user", "createdAt": t(days=30), "updatedAt": t(days=30)},
    {"id": "mem_2", "botId": "bot_pip", "kind": "fact", "content": "Lena Hoffmann is a close friend; dinner usually Thursdays.", "pinned": False, "source": "bot", "createdAt": t(days=5), "updatedAt": t(days=5)},
    {"id": "mem_3", "botId": "bot_pip", "kind": "fact", "content": "The NAS is `nas` (192.168.1.20), photos in /volume1/photos.", "pinned": False, "source": "bot", "createdAt": t(days=1), "updatedAt": t(days=1)},
    {"id": "mem_4", "botId": "bot_pip", "kind": "episode", "content": "Set up nightly photo backup on Dec 16.", "pinned": False, "source": "auto", "createdAt": t(days=1), "updatedAt": t(days=1)},
])

write("files", [
    {"name": "bin", "path": "/bin", "isDir": True, "size": 0, "modifiedAt": t(60 * 24), "mimeType": None},
    {"name": "notes", "path": "/notes", "isDir": True, "size": 0, "modifiedAt": t(60 * 5), "mimeType": None},
    {"name": "thursday-plan.md", "path": "/thursday-plan.md", "isDir": False, "size": 1832, "modifiedAt": t(6), "mimeType": "text/markdown"},
    {"name": "heat-pumps.csv", "path": "/heat-pumps.csv", "isDir": False, "size": 48211, "modifiedAt": t(30), "mimeType": "text/csv"},
    {"name": "receipt-lume.pdf", "path": "/receipt-lume.pdf", "isDir": False, "size": 92133, "modifiedAt": t(2), "mimeType": "application/pdf"},
])

login = {"id": "lgn_1", "agentId": "gemini-cli", "state": "waiting_user", "url": "https://accounts.google.com/o/oauth2/device", "userCode": "WDJB-MJHT",
         "needsInput": False, "inputPrompt": None, "output": "Starting Gemini CLI sign-in…\nOpen https://accounts.google.com/o/oauth2/device\nEnter code: WDJB-MJHT\nWaiting for authorization…",
         "message": None, "startedAt": t(1)}
write("login-flow", login)

# Usage (GET /api/usage?range=…, GET /api/usage/limits). Days are Europe/Berlin days.
import random
def usage_totals(inp=0, out=0, cr=0, cw=0, turns=0, cost=0.0, est=False, agent=0.0):
    return {"inputTokens": inp, "outputTokens": out, "cacheReadTokens": cr, "cacheWriteTokens": cw,
            "totalTokens": inp + out + cr + cw, "turns": turns, "costUsd": round(cost, 4), "costEstimated": est,
            "unpricedTurns": 0, "agentCostUsd": round(agent, 4)}

# (bot id, name, kind, provider, model, price in/out per 1M or None for subscription, share)
usage_bots = [
    ("bot_pip", "Pip", "acp", "claude-acp", "claude-opus-5-5", None, 0.42),
    ("bot_scout", "Scout", "acp", "codex-acp", "gpt-5.2-codex", None, 0.24),
    ("bot_mabel", "Mabel", "api", "anthropic", "claude-sonnet-5-5", (2.0, 10.0), 0.16),
    ("bot_juniper", "Juniper", "api", "openrouter", "moonshotai/kimi-k3", (0.6, 2.5), 0.12),
    ("bot_fern", "Fern", "acp", "gemini-cli", "gemini-3-pro", None, 0.06),
]
provider_names = {"claude-acp": "Claude Agent", "codex-acp": "Codex", "anthropic": "Anthropic", "openrouter": "OpenRouter", "gemini-cli": "Gemini CLI"}

def usage_report(rng, ndays, start):
    rnd = random.Random(7)
    days, per = [], {b[0]: usage_totals() for b in usage_bots}
    def add(t, o):
        for k in o:
            if k != "costEstimated":
                t[k] = round(t[k] + o[k], 4) if isinstance(o[k], float) else t[k] + o[k]
        t["costEstimated"] = t["costEstimated"] or o["costEstimated"]
    day0 = datetime(2026, 12, 17) - timedelta(days=ndays - 1)
    for i in range(ndays):
        d = day0 + timedelta(days=i)
        weekend = d.weekday() >= 5
        load = rnd.uniform(0.3, 0.7) if weekend else rnd.uniform(0.7, 1.4)
        if i == ndays - 1: load *= 0.45
        tot = usage_totals()
        for bid, name, kind, prov, model, price, share in usage_bots:
            turns = max(0, int(round(38 * share * load * rnd.uniform(0.6, 1.4))))
            if turns == 0: continue
            inp = turns * rnd.randint(2200, 5200); out = turns * rnd.randint(500, 1600)
            cr = turns * rnd.randint(9000, 26000) if prov in ("claude-acp", "codex-acp", "anthropic") else 0
            cw = turns * rnd.randint(600, 2400) if prov in ("claude-acp", "anthropic") else 0
            cost, agent = 0.0, 0.0
            if price:
                cost = (inp * price[0] + out * price[1] + cr * price[0] * 0.1 + cw * price[0] * 1.25) / 1e6
            elif prov == "claude-acp":
                agent = (inp * 4 + out * 20 + cr * 0.2 + cw * 5) / 1e6
            o = usage_totals(inp, out, cr, cw, turns, cost, prov == "anthropic", agent)
            add(tot, o); add(per[bid], o)
        days.append(dict(date=d.strftime("%Y-%m-%d"), **tot))
    total = usage_totals()
    for d in days: add(total, {k: v for k, v in d.items() if k != "date"})
    def order(gs): return sorted(gs, key=lambda g: (-g["costUsd"], -g["totalTokens"]))
    by_bot = order([dict(id=b[0], name=b[1], kind=b[2], provider=b[3], **per[b[0]]) for b in usage_bots if per[b[0]]["turns"]])
    by_model = order([dict(id=b[4], name=b[4], kind=b[2], provider=b[3], **per[b[0]]) for b in usage_bots if per[b[0]]["turns"]])
    by_provider = order([dict(id=b[3], name=provider_names[b[3]], kind=b[2], **per[b[0]]) for b in usage_bots if per[b[0]]["turns"]])
    routine = usage_totals(); add(routine, {k: (v // 5 if isinstance(v, int) and not isinstance(v, bool) else (v / 5 if isinstance(v, float) else v)) for k, v in per["bot_pip"].items()})
    routine["totalTokens"] = routine["inputTokens"] + routine["outputTokens"] + routine["cacheReadTokens"] + routine["cacheWriteTokens"]
    return {"range": rng, "from": start, "to": "2026-12-17T09:41:00Z", "timeZone": "Europe/Berlin", "totals": total, "days": days,
            "byBot": by_bot, "byModel": by_model, "byProvider": by_provider,
            "byRoutine": [dict(id="rtn_backup", name="Nightly photo backup", **routine)], "pricesAsOf": "2026-12-18"}

write("usage-today", usage_report("today", 1, "2026-12-16T23:00:00Z"))
write("usage-7d", usage_report("7d", 7, "2026-12-10T23:00:00Z"))
write("usage-30d", usage_report("30d", 30, "2026-11-17T23:00:00Z"))
write("usage-month", usage_report("month", 17, "2026-11-30T23:00:00Z"))
write("usage-limits", {"providers": [
    {"id": "claude-acp", "name": "Claude Agent", "kind": "acp", "status": "ok", "plan": "Max 20×", "windows": [
        {"id": "five_hour", "label": "Session", "kind": "session", "usedPercent": 42, "resetsAt": "2026-12-17T13:30:00Z", "windowMinutes": 300},
        {"id": "seven_day", "label": "Week", "kind": "weekly", "usedPercent": 18, "resetsAt": "2026-12-21T23:00:00Z", "windowMinutes": 10080},
        {"id": "seven_day_opus", "label": "Opus week", "kind": "weekly", "usedPercent": 87, "resetsAt": "2026-12-21T23:00:00Z", "windowMinutes": 10080}],
     "balances": [], "error": None, "hint": None, "checkedAt": t(1), "monthSpendUsd": None},
    {"id": "codex-acp", "name": "Codex", "kind": "acp", "status": "ok", "plan": "Plus", "windows": [
        {"id": "primary", "label": "Session", "kind": "session", "usedPercent": 9, "resetsAt": "2026-12-17T11:12:00Z", "windowMinutes": 300},
        {"id": "secondary", "label": "Week", "kind": "weekly", "usedPercent": 64, "resetsAt": "2026-12-19T06:00:00Z", "windowMinutes": 10080}],
     "balances": [], "error": None, "hint": None, "checkedAt": t(1), "monthSpendUsd": None},
    {"id": "gemini-cli", "name": "Gemini CLI", "kind": "acp", "status": "not_reported", "plan": None, "windows": [], "balances": [],
     "error": None, "hint": "Gemini CLI does not report plan limits.", "checkedAt": t(1), "monthSpendUsd": None},
    {"id": "openrouter", "name": "OpenRouter", "kind": "api", "status": "ok", "plan": None, "windows": [], "balances": [
        {"currency": "USD", "remaining": 13.62, "limit": 25.0, "used": 11.38, "label": "Account credits"}],
     "error": None, "hint": None, "checkedAt": t(1), "monthSpendUsd": 2.71},
    {"id": "anthropic", "name": "Anthropic", "kind": "api", "status": "not_reported", "plan": None, "windows": [], "balances": [],
     "error": None, "hint": "Balance not available: Anthropic shows it only to admin keys.", "checkedAt": t(1), "monthSpendUsd": 6.48},
]})
print("fixtures written to", os.path.normpath(OUT))
