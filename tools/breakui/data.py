"""The datasets. `S` is seed.py: its helpers write one thing each."""
import json
from types import SimpleNamespace

MN, H, D = 60, 3600, 86400


def fill(S):
    {"demo": demo, "worst": worst, "empty": empty, "one": one, "huge": huge, "office": office}[S.SET](S)


def base_brains(S):
    m = S.model
    S.brains([S.agent("claude-acp", "Claude Agent", "Anthropic's agent with your Claude subscription", [m("claude-opus-5-5", "Opus 5.5", "Most capable"), m("claude-sonnet-5-5", "Sonnet 5.5", "Fast and smart")]),
              S.agent("codex-acp", "Codex", "OpenAI's coding agent with your ChatGPT plan", [m("gpt-5.2-codex", "GPT-5.2 Codex")])],
             [S.provider("anthropic", "Anthropic", "anthropic", models=[m("claude-sonnet-5-5", "Claude Sonnet 5.5")]), S.provider("openai", "OpenAI", "openai", False),
              S.provider("elevenlabs", "ElevenLabs", "elevenlabs", purpose="voice")])


# --- demo: kind data ------------------------------------------------------------
def demo(S):
    base_brains(S)
    pip = S.Bot("Pip", "Personal assistant", "Keep answers short.", ago=120)
    scout = S.Bot("Scout", "Research", "Look things up.", ago=H)
    juniper = S.Bot("Juniper", "Email", "Sort the inbox.", ago=3 * H)
    mabel = S.Bot("Mabel", "Kitchen planner", "Plan the kitchen.", ago=D)
    pip.me("What does Thursday look like?", 900)
    pip.tool("Search calendar", "search", ago=880, output="3 events", turn="t1")
    pip.says("Here's your **Thursday**:\n\n| Time | What |\n|---|---|\n| 09:30 | Design review |\n| 13:00 | Lunch with Sam |\n\nQuiet afternoon.", 860)
    pip.summary(860, turn="t1")
    pip.me("Book Lume and tell Lena 7:30 works.", 300)
    S.approval(pip, "Send email to Lena", "mcp", preview="To: lena@example.com\nSubject: Thursday\n\nHi Lena, Thursday at 7:30 works great.", server="gmail", tool="send_message", ago=120)
    pip.status("waiting_approval", "Send email to Lena")
    scout.says("Trattoria Lume has a free table at 19:30.", H); scout.read(); scout.status()
    juniper.says("Three mails need an answer.", 3 * H); juniper.unread(1); juniper.status()
    mabel.says("The oak fronts arrive on Friday.", D); mabel.read(); mabel.status()
    S.api("POST", "/groups", {"name": "Dinner crew", "memberIds": [pip.id, scout.id]})
    S.routine(pip, "Morning briefing", "Check my calendar and inbox.", [S.cron("0 8 * * 1-5")], runs=[(H, 40, "ok", "schedule", None, None), (25 * H, 35, "ok", "schedule", None, None)])
    S.routine(scout, "News digest", "Read the news.", [S.cron("0 18 * * *")])
    S.note(scout, "Table found", "Lume has a table at 19:30.", 600); S.note(juniper, "Inbox sorted", "Three mails need an answer.", 3 * H, True)
    S.memory(pip, "Prefers short answers.", "core", "user", True); S.memory(pip, "Lena likes pasta."); S.memory(None, "Lives in Berlin.")
    S.connection("GitHub", url="https://api.example.com/mcp", tools=[("list_issues", "List issues", True, False)])
    S.connection("Notion", url="https://notion.example.com/mcp", tools=[("search", "Search pages", True, False)])
    S.secret("NAS_PASSWORD", "NAS", uses=4, used_ago=H)
    S.rule(None, {"kind": "read"}, "allow", "Reading files is fine", 12)
    pid = S.page(pip, "trips", "Trips", "# Trips\n\nWhere we go next.\n\n```acorn\nview: table\ndata: trips\n```\n")
    S.collection(pid, pip, "trips", "Trips", [("c1", "City", "text"), ("c2", "Nights", "number")], [{"c1": "Lisbon", "c2": 4}, {"c1": "Oslo", "c2": 2}])
    S.page(scout, "reading", "Reading list", "# Reading list\n\n- One\n- Two\n", ago=D)
    S.write("shared/notes.md", "# Notes\n", H); S.write("shared/photo.png", S.photo(400, 300), D); S.write(f"bots/{pip.handle}/home/plan.txt", "a\nb\nc\n", H)
    S.task(scout, "Compare three hotels", "done", result="Hotel Mira is best.")
    S.meeting(pip, "Kitchen plans", people=("You", "Mira"), ago=5 * H, segments=[("s1", 1, 3, "Morning! Can you hear me?"), ("s2", 5, 4, "Loud and clear.")],
              notes={"state": "ready", "summary": "Oak fronts and light stone.", "markdown": "## Decided\n\n- Oak fronts", "actions": [{"id": "a1", "text": "Send the floor plan", "owner": "You", "due": "Friday", "done": False, "mine": True}]})
    S.usage(pip, "Pip", 7, "claude-opus-5-5", 20000, 0.2); S.usage(scout, "Scout", 7, "claude-sonnet-5-5", 9000, 0.05)
    overlay = S.overlay
    overlay["/api/usage/limits"] = {"providers": [S.limits("claude-acp", "Claude Agent", plan="Max 20×", windows=[S.window("s", "Session", 42), S.window("w", "Week", 18, 4 * D, 10080, "weekly")])]}
    S.mail([S.account("sam@example.com", "Private", [pip])]); S.voice(); S.meetings_setup(pip)
    overlay["/api/meetings/upcoming"] = {"events": [S.event(pip, "Stand-up", 24 * 60, people=("Anna", "Sam"))], "sources": [{"id": "d", "kind": "device", "name": "MacBook", "readAt": S.iso(60)}]}
    S.apple([S.apple_device("MacBook")], {pip: ["calendar"]})
    S.disk(500 * 10**9, 300 * 10**9, "ok", [S.backup("auto", 9 * H, 48_000_000)])
    overlay["/api/channels"] = [S.channel("telegram", "Telegram @pip_home_bot", pip, telegram={"chats": [{"id": "8", "name": "Sam", "linkedAt": S.iso(D)}]})]


# --- empty: one bot, nothing else --------------------------------------------------
def empty(S):
    base_brains(S)
    pip = S.Bot("Pip", "", "", ago=0)
    pip.status()
    S.overlay["/api/usage/limits"] = {"providers": []}
    S.mail([]); S.voice("needs_key", "Voice needs an ElevenLabs key."); S.meetings_setup(pip, {"state": "not_set_up", "own": False, "message": "Bots cannot join calls yet."}, storage=(0, 0))


# --- one of each thing: every count is 1 ------------------------------------------------
def one(S):
    m = S.model
    S.brains([S.agent("claude-acp", "Claude Agent", "Anthropic's agent", [m("claude-opus-5-5", "Opus 5.5")])], [S.provider("elevenlabs", "ElevenLabs", "elevenlabs", purpose="voice")])
    jo = S.Bot("Jo", "", "", ago=61)
    jo.me("Hi", 200)
    jo.tool("Read notes.md", "read", ago=100, turn="t1", output="1 line")
    jo.says("1", 61); jo.summary(61, 1000, 1, (1, 1), turn="t1"); jo.unread(1)
    bid = S.new("bat_")
    t1, _ = S.task(jo, "Count the files", "done", batch=bid, ago=70, dur=1, steps=1, result="1")
    S.tasks_card(jo, bid, [t1], 70)
    jo.item("files", None, {"files": [{**S.upload("a.txt", b"1", "text/plain"), "source": {"root": "shared", "path": "/a.txt"}}]}, 65)
    jo.item("routine_notice", "1 run was missed while the server was off.", {"routineId": "x", "routineName": "R", "event": "missed", "count": 1}, 63)
    S.approval(jo, "List files", preview="ls", ago=61, expires=61)
    jo.status("waiting_approval", "List files", queueLength=1, beside=[{"routineId": "x", "routineName": "R", "runId": "r", "turnId": "t"}], )
    S.overlay["context"] = {jo.id: {"usedTokens": 1, "windowTokens": 1000000, "at": S.iso(60)}}
    S.routine(jo, "R", "Check.", [("schedule", {"type": "interval", "everySeconds": 3600})], runs=[(H, 1, "ok", "schedule", None, None)], progress={"runCount": 1, "reportCount": 1, "missedRuns": {"count": 1, "first": S.iso(D), "last": S.iso(D)}}, options={"maxRuns": 1})
    S.note(jo, "1", "1", 61); S.memory(jo, "1", "core", "user", True)
    S.connection("X", url="https://x.example.com", tools=[("a", "A", True, False)], bots=[jo]); S.secret("X", "X", bots=[jo], uses=1, used_ago=61)
    S.rule(jo, {"kind": "read"}, "allow", "", 1); S.decision(jo, "Read a", 61, outside=["1 page"])
    pid = S.page(jo, "p", "P", "```acorn\nview: table\ndata: d\n```\n", ago=61)
    S.collection(pid, jo, "d", "D", [("c1", "A", "text")], [{"c1": "1"}])
    S.write("shared/a.txt", b"1", 61)
    S.meeting(jo, "M", minutes=1, people=("You",), ago=H, card=True, segments=[("s1", 0, 1, "Hi")], notes={"state": "ready", "summary": "1", "actions": [{"id": "a", "text": "Go", "owner": "", "due": "", "done": False}], "chapters": [{"atMs": 0, "title": "A"}]})
    S.usage(jo, "Jo", 1, "claude-opus-5-5", 1, 0.004, 1)
    S.api("PUT", f"/chief/{jo.id}", {"on": True, "budget": 1}, ok=False); S.work(jo, "Go", due=61)
    S.api("POST", "/skills", {"content": "---\nname: a\ndescription: A\n---\nA\n"})
    S.api("POST", "/voice/terms", {"term": "A"}, ok=False)
    gone = S.Bot("K", ago=D); S.api("DELETE", f"/bots/{gone.id}")
    o = S.overlay
    o["/api/usage/limits"] = {"providers": [S.limits("claude-acp", "Claude Agent", windows=[S.window("s", "Session", 1, 61)])]}
    S.mail([S.account("a@b.example", "", [jo], "syncing", done=1, total=1)]); S.voice(); S.meetings_setup(jo, {"seats": {"total": 1, "busy": 1}}, waitMinutes=1, storage=(1, 1))
    o["/api/meetings/upcoming"] = {"events": [S.event(jo, "M", 61, 1, people=("A",))], "sources": [{"id": "d", "kind": "device", "name": "M", "readAt": S.iso(61)}]}
    S.apple([S.apple_device("M")], {jo: ["mail"]})
    S.disk(1000, 1, "critical", [S.backup("manual", 61, 1, bots=1, messages=1)])
    o["/api/channels"] = [S.channel("email", "E", jo, email={"delivered": 1, "skipped": 1, "movedAtStart": 1, "pollSeconds": 60, "lastSkippedFrom": "a@b.example"})]


# --- huge: the realistic upper end of every list ----------------------------------------------
FIRST = "Anna Ben Clara David Elif Farid Greta Hugo Ines Jonas Kaya Luca Mira Noor Omar Paula Quinn Rosa Sven Tara Umut Vera Wim Xenia Yara Zoe".split()
LAST = "Keller Ortiz Lindqvist Weber Moretti Hale Novak Okafor Petit Rossi Sato Tanaka Usman Vogel Winter Yilmaz".split()


def huge(S):
    H, D = S.HOUR, S.DAY
    models = [S.model(f"vendor-{i % 40}/model-{i}", f"Model {i} {['Mini', 'Large', 'Thinking', 'Vision'][i % 4]}") for i in range(420)]
    S.brains([S.agent(f"agent-{i}", f"Agent {i}", "A coding agent", [S.model("m", "M")], installed=i < 6, ready=i < 6, featured=i < 4) for i in range(45)], [S.provider("openrouter", "OpenRouter", "openrouter", models=models)])
    bots = [S.Bot(f"{FIRST[i % 26]} {LAST[i % 16]}", "Assistant", "Help.", ago=i * 1800 + 60) for i in range(120)]
    main = bots[0]
    S.db.execute("BEGIN")
    for i in range(5000):
        ago = (5000 - i) * 400 + 60
        if i % 2: main.says(f"Answer {i}. " + S.PARA * (1 + i % 3), ago)
        else: main.me(f"Question {i}?", ago)
    main.unread(1284)
    for i, b in enumerate(bots[1:], 1):
        b.says(f"Update {i}", b.ago); b.unread(i % 3); b.status("working" if i % 17 == 0 else "idle", "Reading" if i % 17 == 0 else None)
    for i in range(1500): S.note(bots[i % 120], f"Note {i}", S.PARA[:80 + i % 90], 60 + i * 900, i > 1000)
    for i in range(400): S.routine(bots[i % 120], f"Routine {i}", "Check it.", [S.cron(f"{i % 60} {i % 24} * * *")], enabled=i % 5 != 0, last=["ok", "error", "skipped", None][i % 4])
    for i in range(2500): S.memory(main if i % 3 else None, f"Fact {i}: {FIRST[i % 26]} likes {LAST[i % 16]}.", ["core", "fact", "episode"][i % 3], ago=i * 3000)
    for i in range(300): S.connection(f"Service {i}", ["ok", "needs_auth", "error"][i % 3], url=f"https://s{i}.example.com/mcp", tools=[(f"tool_{k}", "Does it", True, False) for k in range(100 if i == 0 else 4)], error="Timed out" if i % 3 == 2 else None)
    for i in range(500): S.rule(bots[i % 120], {"kind": "execute", "pattern": f"cmd{i} *"}, "allow", f"Rule {i}", i)
    for i in range(1500): S.decision(bots[i % 120], f"Run command {i}", i * 600, ["review", "rule", "preset"][i % 3], reason="It only reads.")
    for i in range(170): S.page(main, f"page-{i}", f"Page {i}", f"# Page {i}\n\n{S.PARA}", ago=i * 5000)
    for i in range(400): S.task(bots[i % 9], f"Task {i}", ["done", "failed", "stopped"][i % 3], ago=i * 700 + 400, result="Done.")
    for i in range(300): S.meeting(bots[i % 5], f"Call {i}", ago=i * 7 * H + 2 * H, people=("You", FIRST[i % 26]))
    S.db.execute("COMMIT")
    long = [(f"s{1 + i % 12}", i * 6, 5, S.PARA[: 40 + (i * 37) % 180]) for i in range(2400)]
    S.meeting(main, "All hands", ago=H * 5, minutes=242, people=("You", *(f"{a} {b}" for a, b in zip(FIRST[:11], LAST))), segments=long, notes={"state": "ready", "summary": S.PARA, "markdown": "\n\n".join(f"## Part {i}\n\n{S.PARA}" for i in range(60)),
              "actions": [{"id": f"a{i}", "text": f"Do thing {i}", "owner": FIRST[i % 26], "due": "", "done": i % 4 == 0} for i in range(80)], "chapters": [{"atMs": i * 240000, "title": f"Part {i}"} for i in range(60)]})
    pid = S.page(main, "crm", "Customers", "# Customers\n\n```acorn\nview: table\ndata: crm\n```\n\n```acorn\nview: board\ndata: crm\ngroup: Stage\n```\n\n```acorn\nview: chart\ndata: crm\nchart: bar\nx: Name\ny: Value\n```\n", ago=30)
    opts = [{"id": f"o{i}", "name": f"Stage {i}", "color": ["blue", "green", "yellow", "purple", "red", "gray"][i % 6]} for i in range(24)]
    cols = [("c0", "Name", "text"), ("c1", "Stage", "choice", {"options": opts}), ("c2", "Value", "number", {"unit": "€"})] + [(f"c{i}", f"Column {i}", "text") for i in range(3, 40)]
    S.collection(pid, main, "crm", "Customers", cols, [{"c0": f"{FIRST[i % 26]} {LAST[i % 16]}", "c1": f"o{i % 24}", "c2": i * 13.5, **{f"c{k}": f"v{i}-{k}" for k in range(3, 40)}} for i in range(5000)])
    for i in range(2000): S.write(f"shared/export/file-{i:05d}.csv", b"a,b\n", i * 60)
    S.write("shared/big.log", "".join(f"2026-12-24T10:{i % 60:02d}:00Z INFO line {i} of a log that somebody opens to look for one word\n" for i in range(60000)))
    for i in range(150): S.api("POST", "/skills", {"content": f"---\nname: skill-{i}\ndescription: Does thing {i}.\n---\nDo it.\n"})
    for i in range(120): S.secret(f"KEY_{i}", f"Key {i}")
    for i in range(6): S.usage(bots[i], bots[i].name, 60, f"claude-model-{i}", 4_000_000, 14, 6)
    for i in range(30): S.device(f"Device {i}", ago=i * D)
    S.api("PUT", f"/chief/{main.id}", {"on": True}, ok=False)
    for i in range(300): S.work(main, f"Thing {i} to do for {FIRST[i % 26]}", ["user", "other", "bot"][i % 3], due=(i - 40) * D if i % 4 else None)
    for i in range(50): S.api("POST", "/chat-list/sections", {"name": f"Section {i}", "chatIds": [b.id for b in bots[i * 2 + 10:i * 2 + 12]]})
    main.status("working", "Reading 1,284 files", queueLength=40)
    o = S.overlay
    o["/api/usage/limits"] = {"providers": [S.limits(f"p{i}", f"Provider {i}", windows=[S.window(f"w{k}", f"Window {k}", (i * 13 + k * 29) % 100) for k in range(4)]) for i in range(9)]}
    S.mail([S.account(f"user{i}@example.com", f"Account {i}", bots[:i]) for i in range(24)]); S.voice(); S.meetings_setup(main, feeds=[{"id": f"f{i}", "kind": "feed", "name": f"Calendar {i}", "readAt": S.iso(60)} for i in range(20)], storage=(380 * 10**9, 1284))
    o["/api/meetings/upcoming"] = {"events": [S.event(main, f"Call {i}", i * 2 * H + 600, people=FIRST[: i % 26]) for i in range(80)], "sources": []}
    S.disk(500 * 10**9, 20 * 10**9, "low", [S.backup("auto", i * D, 9 * 10**9, bots=120, messages=128400) for i in range(60)])
    o["/api/channels"] = [S.channel("telegram", f"Telegram {i}", bots[i], telegram={"chats": [{"id": str(k), "name": FIRST[k % 26], "linkedAt": S.iso(D)} for k in range(30)]}) for i in range(20)]


# --- office: 10 bots, 15 services, 80 secrets: the size for the Access table ---------------------------
def office(S):
    base_brains(S)
    names = ["Ada", "Benno", "Clara", "Aleksandra Wiśniewska-Kowalczyk", "Emil", "Farida", "Jo", "Hugo", "Ines", "Jonas"]
    bots = [S.Bot(n, "Assistant", "Help.", ago=60 + i * H) for i, n in enumerate(names)]
    for b in bots: b.says("Ready.", b.ago); b.read(); b.status()
    services = "GitHub Linear Notion Slack Figma Sentry Stripe Vercel Cloudflare Postgres Airtable HubSpot Zendesk Calendly".split() + ["Northwind Industries Holdings Internal Wiki"]
    for i, n in enumerate(services):
        S.connection(n, ["ok", "ok", "ok", "needs_auth", "error"][i % 5], url=f"https://{i}.example.com/mcp", tools=[(f"tool_{k}", "Does it", True, False) for k in range(3 + i)], bots=None if i % 3 == 0 else bots[i % 7: i % 7 + 3], error="Timed out" if i % 5 == 4 else None)
    for i in range(80):
        who = services[i % 15]
        S.secret(f"{who.upper().replace(' ', '_')}_{['API_KEY', 'WEBHOOK_SECRET', 'PASSWORD', 'TOKEN', 'STAGING_KEY', 'DATABASE_URL'][i // 15]}", f"{who} {['API key', 'webhook secret', 'password', 'token', 'staging key', 'database'][i // 15]}", bots=None if i % 4 == 0 else [bots[(i * 3 + k) % 10] for k in range(i % 5)], uses=i * 7, used_ago=i * H)
    S.overlay["/api/usage/limits"] = {"providers": []}
    S.mail([S.account("team@example.com", "Team", bots[:4]), S.account("sales@example.com", "Sales", bots[2:3])]); S.voice(); S.meetings_setup(bots[0])
    S.apple([S.apple_device("MacBook")], {bots[0]: list(S.KINDS), bots[3]: ["calendar", "mail"]})


# --- worst: one busy, messy, real workspace ------------------------------------------------------
MD_TEXT = """# Zusammenfassung der Benachrichtigungseinstellungen und Datenschutzfolgenabschätzung für das Kundenportal

Đặng Thị Ngọc Hân đã gửi tài liệu. **نور الهدى عبد الرحمن** wrote: "راجعت العقد، ولدي ثلاث ملاحظات قبل التوقيع." 王秀英说：请在星期五之前确认预算，因为财务部门需要两个工作日来处理付款。

See https://example.com/workspaces/acme/projects/q3-launch/docs/9f8e7d6c5b4a?tab=comments&filter=unresolved&assignee=aleksandra.wisniewska-kowalczyk and `bartholomew.fitzgerald@northwind-industries-holdings.example.com` or `/home/sam/projects/northwind/services/notification-settings/src/main/java/com/example/northwind/NotificationSettingsServiceImplementationTest.java:1284`.

1. First level
   1. Second level with **bold _and italic_ text**
      1. Third level
         1. Fourth level, because somebody pasted this from a legal document
            - and a bullet inside it with a long line that has to wrap somewhere sensible
2. ~~Struck out~~ and <b>raw html</b> &amp; an entity, <script>alert(1)</script>

> A quote
>> inside a quote
>>> inside a quote with `code`

- [x] Done
- [ ] """ + "Not done, " * 12 + """

---

#### A small heading right after a rule
""" 

MD_TABLE = """| Kunde | Ansprechpartner | E-Mail | Umsatz (netto) | Letzter Kontakt | Vertragsverlängerung | Benachrichtigungseinstellungen | Status | Notiz |
|:---|---|---|---:|:---:|---|---|---|---|
| Northwind Industries Holdings | Bartholomew Fitzgerald | bartholomew.fitzgerald@northwind-industries-holdings.example.com | 12.345.678,90 € | 2025-12-31T23:30:00-08:00 | automatisch | E-Mail, Push, Telegram | ✅ aktiv | |
| J | Jo | a@b.co | -42,5 € | — | | | ❌ | Ruft nie zurück. Bitte nur per E-Mail, und zwar immer mit der alten Kundennummer im Betreff, sonst landet es im Spam. |
| 王秀英 | 王秀英 | ops@sub.department.region.example.co.uk | 0,30000000000000004 € | | | | | `NaN` |
"""

CODE = """```java
public final class NotificationSettingsServiceImplementationTest extends AbstractTransactionalIntegrationTestWithEmbeddedPostgres<NotificationSettingsRepository> {
\tprivate static final String CONNECTION = "jdbc:postgresql://db-primary.northwind-industries-holdings.example.com:5432/notification_settings?sslmode=verify-full&connectTimeout=10";
}
```

```
no language, one line
```

```json
{"a":{"b":{"c":{"d":{"e":{"f":{"g":"9f8e7d6c-5b4a-4c3d-8e2f-1a0b9c8d7e6f"}}}}}}}}
```
"""

MERMAID = """Der Ablauf:

```mermaid
flowchart LR
  A[Kundin meldet sich über das Benachrichtigungsportal] --> B{Datenschutzfolgenabschätzung vorhanden?}
  B -- ja --> C[Vertrag wird automatisch verlängert]
  B -- nein --> D[Rückfrage an bartholomew.fitzgerald@northwind-industries-holdings.example.com]
  D --> E[Warten] --> F[Erinnerung] --> G[Eskalation an die Bereichsleitung] --> A
```

$$\\int_{-\\infty}^{\\infty} e^{-x^2}\\,dx = \\sqrt{\\pi} \\approx \\sum_{n=0}^{1284} \\frac{(-1)^n x^{2n+1}}{n!(2n+1)} + \\text{Benachrichtigungseinstellungen}$$

![Panorama](https://example.com/missing/panorama-4000x200.jpg)
"""

CMD = "find /home/sam/projects/northwind/services -type f -name '*.java' -not -path '*/node_modules/*' -print0 | xargs -0 grep -l 'NotificationSettingsServiceImplementation' | sort -u | head -n 1284 && ./gradlew :notification-settings:test --tests 'com.example.northwind.*' --info"
PEOPLE = ("You", "Aleksandra Wiśniewska-Kowalczyk", "نور الهدى عبد الرحمن", "Bartholomew Fitzgerald (Northwind Industries Holdings, Procurement)", "Đặng Thị Ngọc Hân", "J", "Speaker 7", *(f"Guest {i} from the Kraków office" for i in range(9)))
TITLE = "Quarterly business review with Northwind Industries Holdings: renewals, notification settings and data protection impact assessment"


def mail_input(S):
    return {"from": "sam@example.com", "to": [S.LONG_MAIL, "a@b.co", "first.last+billing-notifications@example.com", "ops@sub.department.region.example.co.uk"] * 4, "cc": [S.LONG_MAIL], "subject": "Re: AW: Fwd: Re: Vertragsverlängerung und Datenschutzfolgenabschätzung (bitte bis Freitag!!) " + S.GERMAN, "text": S.PARA * 8}


def worst_brains(S):
    """The brains: long names, errors, one that installs."""
    PARA = S.PARA
    efforts = ("low", "medium", "high", "xhigh", "max", "extended-thinking")
    S.brains([
        S.agent("claude-acp", "Claude Agent", "ACP wrapper for Anthropic's Claude, with your subscription, an API key, or a cloud provider such as Amazon Bedrock or Google Vertex AI", [S.model("claude-opus-5-5", "Opus 5.5 (1M context, default, recommended)", PARA, efforts=efforts), S.model("claude-sonnet-5-5", "S", None, None, ())]),
        S.agent("copilot", "GitHub Copilot Language Server for Enterprise Managed Users", PARA, [], auth="required", ready=False, version="1.284.0-preview.20261224+9f8e7d6c5b4a",
                error="Error: spawn /home/sam/.acorn/agents/copilot/node_modules/@github/copilot-language-server/native/linux-x64/copilot-language-server ENOENT\n    at ChildProcess._handle.onexit (node:internal/child_process:286:19)",
                methods=[("a", "Sign in with your organization's single sign-on (SAML)", PARA), ("b", "Token", "")]),
        S.agent("q", "Q", "", [], installed=False, ready=False, featured=False, installing=True, version="0")],
        [S.provider("openrouter", "OpenRouter", "openrouter", models=[S.model(S.LONGBRAIN["model"], "Nous: Hermes 4 Llama 3.3 405B Instruct Extended Thinking (free)", PARA, 131072, efforts)]),
         S.provider("northwind", "Northwind Industries Holdings internal inference gateway (Frankfurt)", "openai_compatible", base="https://inference-gateway.eu-central-1.northwind-industries-holdings.example.com:8443/openai/deployments/v1",
                    error="401 Unauthorized: {\"error\":{\"message\":\"Incorrect API key provided: sk-…a1b2. You can find your API key at https://platform.example.com/account/api-keys.\"}}"),
         S.provider("openai", "OpenAI", "openai", False), S.provider("elevenlabs", "ElevenLabs", "elevenlabs", purpose="voice", error="quota_exceeded: This request exceeds your quota of 10000. You have 0 credits remaining.")])


def worst_people(S):
    """People, most recent first: each row breaks something else."""
    PARA = S.PARA
    alex = S.Bot("Aleksandra Wiśniewska-Kowalczyk", "Senior Product Design Engineer, Platform Infrastructure", (PARA + "\n\n") * 14, S.LONGBRAIN, handle="aleksandra-wisniewska-kowalczyk1",
                 perms={"manageBots": True, "useComputer": True}, ago=30, fallback={"mode": "default"})
    jo = S.Bot("Jo", "", "", ago=70)
    nur = S.Bot("نور الهدى عبد الرحمن", "مديرة المشاريع والعقود الدولية", "اكتبي باختصار.", ago=130)
    ger = S.Bot("Benachrichtigungseinstellungen", "Datenschutzfolgenabschätzungsbeauftragte", "Kurz.", ago=200)
    pri = S.Bot("👩🏽‍💻 Priya", "🦊", "Hi", ago=5 * MN, preset="autonomous")
    chris = S.Bot("Christopher Alexander Montgomery III", "Customer feedback from enterprise onboarding, renewals and everything legal sends us", "x", ago=50 * MN, preset="careful")
    wang = S.Bot("王秀英", "财务", "简短。", ago=3 * H)
    han = S.Bot("Đặng Thị Ngọc Hân", "Kế toán trưởng", "Ngắn gọn.", ago=26 * H)
    s1 = S.Bot("Scout", "Research", "a", ago=3 * D); s2 = S.Bot("Scout", "Research", "b", ago=12 * D)
    j = S.Bot("J", "J", "J", ago=340 * D)
    html = S.Bot("<b>Sam</b> &amp; Co. **AG**", "Line one\nLine two", "x", ago=3 * 365 * D)
    pics = S.Bot("  Sam   Lee ", "Photos", "x", ago=8 * MN)
    return SimpleNamespace(alex=alex, jo=jo, nur=nur, ger=ger, pri=pri, chris=chris, wang=wang, han=han, s1=s1, s2=s2, j=j, html=html, pics=pics)


def worst_alex(S, p):
    """Alex: long and odd text."""
    alex, jo, nur = p.alex, p.jo, p.nur
    PARA = S.PARA
    a = alex
    a.me("ok", 9 * D)
    a.says("k", 9 * D)
    a.me(PARA * 9, 3 * H)
    a.says(MD_TEXT, 3 * H - 60)
    a.says(MD_TABLE + "\nund danach\n\n" + CODE, 3 * H - 90)
    a.says(MERMAID, 3 * H - 100, reactions=None)
    a.me(S.LONG_URL, 2 * H)
    a.me("👍", 2 * H - 10)
    a.me("Line one\nLine two\n\n\n\nLine after three empty lines\t\ttab", 2 * H - 20)
    last = a.item("assistant_message", "Three people reacted, and somebody used every emoji.", {}, 1 * H, reactions=[
        {"emoji": e, "author": {"type": "user" if i % 2 else "bot", "id": None if i % 2 else jo.id, "name": "You" if i % 2 else "Aleksandra Wiśniewska-Kowalczyk"}, "createdAt": S.iso(H)} for i, e in enumerate(["👩🏽‍💻", "🏳️‍🌈", "👨‍👩‍👧‍👦", "🇩🇪", "❤️", "👍", "🎉", "😀"])])
    a.item("user_message", "Bitte beides prüfen.", {"attachments": [], "voice": False, "clientId": None,
           "replyTo": {"itemId": last, "seq": 9, "author": a.author(), "excerpt": PARA, "quote": PARA},
           "quotes": [{"itemId": last, "seq": 9, "author": a.author(), "excerpt": PARA, "quote": S.LONG_URL, "comment": "Das hier stimmt nicht mehr, seit " + PARA},
                      {"itemId": "", "seq": 0, "author": a.author(), "excerpt": "x", "quote": "x = 1", "file": {"root": "shared", "path": "/" + S.FILE_PDF, "name": S.FILE_PDF, "fromLine": 1283, "toLine": 1284}}],
           "mentions": [{"kind": "file", "id": "shared:/" + S.FILE_PDF, "label": S.FILE_PDF}, {"kind": "bot", "id": nur.id, "label": nur.name}]}, 50 * MN, {"type": "user", "id": None, "name": "You"})
    a.item("assistant_message", "I will go through both now, starting with ", {}, 30, status="done")
    a.item("user_message", "Und bitte auch " + S.LONG_MAIL + " fragen, ob " + PARA, {"attachments": [], "voice": False, "clientId": None}, 20, {"type": "user", "id": None, "name": "You"}, "done")
    a.says("Aleksandra hier: **" + S.LONG_MAIL + "** hat geantwortet. " + PARA, 10)
    a.unread(7)


def worst_jo(S, p):
    """Jo: steps, a plan, subagents, errors."""
    alex, jo = p.alex, p.jo
    PARA = S.PARA
    t = "turn_1"
    jo.me("Räum das Repository auf.", 3 * H)
    jo.item("thinking", PARA * 5, {}, 3 * H, turn=t)
    jo.tool(CMD, "execute", "failed", 3 * H, t, input={"command": CMD}, output="\n".join(f"/home/sam/projects/northwind/services/notification-settings/src/main/java/com/example/northwind/File{i}.java:{i}: error: cannot find symbol NotificationSettingsServiceImplementation" for i in range(200)))
    jo.tool("Edit NotificationSettingsServiceImplementationTest.java", "edit", ago=3 * H, turn=t, diff={"path": "/home/sam/projects/northwind/services/notification-settings/src/main/java/com/example/northwind/NotificationSettingsServiceImplementationTest.java",
            "oldText": "\n".join(f"old line {i} " + "x" * (i * 7 % 160) for i in range(60)), "newText": "\n".join(f"new line {i} " + "y" * (i * 11 % 160) for i in range(75))})
    jo.tool("mcp__northwind_industries_holdings_internal_wiki__search_pages_by_label_and_owner", "mcp", ago=3 * H, turn=t, server="northwind-industries-holdings-internal-wiki", tool="search_pages_by_label_and_owner", input={"q": PARA, "deep": {"a": [1, 2, {"b": S.UUID}]}}, output="", checked=PARA)
    jo.tool("", "other", ago=3 * H, turn=t)
    jo.tool("Audit all 1,284 notification templates for missing translations", "think", "in_progress", 3 * H, t, item_status="done", agent={"id": "ag1", "name": "general-purpose-translation-auditor-for-notification-templates", "type": "general-purpose", "state": "failed", "prompt": PARA * 2, "result": PARA * 3,
            "steps": [{"id": str(i), "title": CMD if i % 5 == 0 else f"Read template_{i}.html", "kind": "read", "status": "completed" if i % 4 else "failed"} for i in range(30)], "stepCount": 1284})
    jo.item("plan", None, {"entries": [{"content": x, "status": s, "priority": "high"} for x, s in [(PARA, "completed"), ("x", "in_progress"), (S.LONG_URL, "pending"), (S.GERMAN * 2, "pending")] + [(f"Step {i}", "pending") for i in range(14)]]}, 3 * H, turn=t)
    jo.item("handoff", "Switched from Nous: Hermes 4 Llama 3.3 405B Instruct Extended Thinking (free) to Claude Agent, because the plan is used up", {"fromBrain": S.LONGBRAIN, "toBrain": S.CLAUDE, "mode": "fallback", "cause": "limit", "until": S.iso(-4 * D), "paid": True}, 2 * H)
    jo.item("compaction", PARA * 6, {"reason": "context_limit", "before": 1284000, "after": 48200}, 2 * H)
    jo.item("compaction", "", {"reason": "manual", "error": "It took too long: " + PARA}, 2 * H, status="error")
    jo.item("system", "A chain of bot messages was stopped after 6 hops between Aleksandra Wiśniewska-Kowalczyk, Christopher Alexander Montgomery III and Benachrichtigungseinstellungen.", {"level": "warning", "code": "hop_limit"}, 2 * H)
    jo.item("bot_message", PARA, {"fromBotId": alex.id, "toBotId": jo.id, "direction": "in", "expectsReply": True, "replyToItemId": None, "peerItemId": None}, 2 * H, alex.author())
    jo.item("bot_message", "ok", {"fromBotId": jo.id, "toBotId": alex.id, "direction": "out", "expectsReply": False, "replyToItemId": None, "peerItemId": None}, 2 * H)
    jo.summary(2 * H, 4_622_400_000, 1284, (128_400_000, 1_284_000), t, S.LONGBRAIN)
    for cause, st, src, extra in [("limit", "waiting", ("agent", "claude-acp", "Claude Agent"), {"resetsAt": S.iso(-9 * D), "resumeAt": S.iso(-9 * D)}), ("signed_out", "open", ("agent", "copilot", "GitHub Copilot Language Server for Enterprise Managed Users"), {}),
                                  ("interrupted", "open", ("agent", "claude-acp", "Claude Agent"), {"ran": 1284, "actions": [CMD, "Send email to " + S.LONG_MAIL, S.GERMAN], "unclear": [CMD, "Book a table for four"]}), ("key", "open", ("provider", "northwind", "Northwind Industries Holdings internal inference gateway (Frankfurt)"), {})]:
        jo.item("error", 'API Error: 429 {"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization\'s rate limit of 1,284,000 input tokens per minute (org: ' + S.UUID + ')"}}' if cause == "limit" else "The brain gave no answer: " + S.LONG_URL,
                {"code": "turn_failed", "hint": PARA, "recovery": {"cause": cause, "state": st, "canRetry": True, "brain": S.LONGBRAIN, "source": dict(zip(("kind", "id", "name"), src)), "turns": [t], "ran": 0, **extra}}, H, status="error")
    jo.read(); jo.status("error", "The brain gave no answer: " + S.LONG_URL)


def worst_nur(S, p):
    """Nur (right to left): cards."""
    alex, jo, nur, ger, chris = p.alex, p.jo, p.nur, p.ger, p.chris
    PARA = S.PARA
    n = nur
    n.me("مرحبا، هل يمكنك مراجعة العقد (نسخة 12) قبل يوم الجمعة؟", 3 * H)
    n.says("نعم. راجعت العقد، ولدي **ثلاث ملاحظات**:\n\n1. البند 4.2 غير واضح\n2. التاريخ `2026-12-31`\n3. البريد " + S.LONG_MAIL + "\n\n| البند | الحالة |\n|---|---|\n| 4.2 | مفتوح |", 3 * H)
    n.item("sign_in", None, {"connectionId": "c", "connectionName": "Northwind Industries Holdings Internal Wiki & Document Management", "state": "waiting", "paused": True, "routineId": "r", "routineName": "Every weekday morning: check renewals, contracts and invoices"}, 2 * H, status="queued")
    n.item("routine_suggestion", None, {"routine": {"botId": n.id, "name": "Check the output of a very long command every 10 minutes and tell me about each change", "prompt": PARA * 3, "enabled": True, "notify": "on_findings",
           "triggers": [{"id": "t", "type": "watch", "paused": False, "humanText": "x", "createdAt": S.iso(), "state": {}, "watch": {"source": {"kind": "command", "command": CMD}, "everySeconds": 600, "postNoChanges": False}}]},
           "whenText": f"When the output of “{CMD}” changes", "reason": PARA, "state": "open"}, 2 * H)
    n.item("routine_notice", "“Every weekday morning: check renewals, contracts and invoices” missed 1284 runs while the server was off.", {"routineId": "r", "routineName": "Every weekday morning: check renewals, contracts and invoices", "event": "missed", "count": 1284, "reason": PARA}, 2 * H)
    n.item("routine_run", PARA * 3, {"routineId": "r", "routineName": "Every weekday morning: check renewals, contracts and invoices", "scheduledFor": S.iso(2 * H), "trigger": "webhook", "detail": "pull_request_review_comment.created · JSON, 128.4 KB", "context": json.dumps({"a": S.LONG_URL}, indent=1) * 30, "beside": True}, 2 * H, {"type": "routine", "id": "r", "name": "Every weekday morning"})
    pid = S.page(n, "vertraege", "Vertragsverlängerungen und Datenschutzfolgenabschätzungen für alle Kunden der Northwind Industries Holdings, einschließlich der Tochtergesellschaften in Polen, Vietnam und den Vereinigten Arabischen Emiraten"[:200], MD_TEXT + "\n\n" + MD_TABLE + "\n" + CODE, versions=47, ago=100)
    n.item("page", "Vertragsverlängerungen", {"pageId": pid, "name": "vertraege", "title": "Vertragsverlängerungen und Datenschutzfolgenabschätzungen für alle Kunden der Northwind Industries Holdings", "format": "markdown", "version": 47, "action": "updated", "excerpt": PARA}, 100)
    n.item("page", "Weg", {"pageId": "gone", "name": "weg", "title": "A page that was deleted later", "format": "html", "version": 1, "action": "created", "excerpt": ""}, 100)
    bid = S.new("bat_")
    ids = [S.task(n, title, st, PARA, bid, worker, kind, ago=2 * H, dur=dur, result=PARA * 4 if st == "done" else None, error=PARA if st == "failed" else None, activity=act, steps=steps)[0] for title, st, worker, kind, dur, act, steps in [
        ("Compare the notification settings of all 1,284 customers with the signed contracts and list every difference", "running", alex, "agent", 300, CMD, 1284), (CMD, "failed", n, "command", 5, "", 0),
        ("x", "waiting", chris, "agent", 1, "Waiting for your answer", 1), (S.GERMAN * 2, "queued", ger, "agent", 0, "", 0), ("راجع العقد", "done", n, "agent", 7000, "", 12), ("Stopped one", "stopped", jo, "agent", 60, "", 2)]]
    S.tasks_card(n, bid, ids, 2 * H)
    n.item("task_results", "2 tasks ended: 1 done, 1 failed, 1 stopped", {"batchId": bid, "taskIds": ids, "done": 1, "failed": 1, "stopped": 1}, 90)
    n.says("تم.", 80); n.unread(3)
    n.status("working", CMD, doing="reading", queueLength=1284, currentTurnId="t", beside=[{"routineId": "r", "routineName": "Every weekday morning: check renewals, contracts and invoices", "runId": "x", "turnId": "y", "waiting": True}] * 3)


def worst_chris(S, p):
    """Chris: approvals, every kind and state."""
    c = p.chris
    PARA = S.PARA
    c.me("Mach alles fertig und verschick es.", H)
    S.approval(c, "Delete 1,284 files", "delete", "denied", 55 * MN, "high", "rm -rf /home/sam/projects/northwind", decided_by="Safety check", reason=PARA, review={"decision": "deny", "reason": PARA, "model": S.LONGBRAIN["model"], "ms": 14999}, outside=["the page " + S.LONG_URL, "a mail from " + S.LONG_MAIL], summary="delete the folder " + "/home/sam/projects/northwind/services/notification-settings")
    S.approval(c, "Run a command", "execute", "allowed", 54 * MN, decided_by="Aleksandra’s MacBook Pro (16-inch, 2024) – work", preview=CMD, answer="Ja, aber " + PARA)
    S.approval(c, "x", state="expired", ago=53 * MN)
    S.approval(c, "Send email to 16 people", "apple", ago=40, risk="high", input=mail_input(S), server="acorn", tool="mailbox_send", preview="To: " + S.LONG_MAIL + "\n" + PARA * 8, summary="send an email to " + S.LONG_MAIL + " and 15 others", reason=PARA, editable="email",
               because={"kind": "rule", "text": "Your rule “" + PARA + "” asks.", "ruleId": "x"}, warnings=[{"kind": "sends", "text": "This leaves your server and cannot be taken back."}, {"kind": "irreversible", "text": PARA}, {"kind": "costs", "text": "$1,284.00"}],
               ruleChoices=[{"id": "1", "title": "Always send mail to " + S.LONG_MAIL, "detail": PARA, "match": {}}, {"id": "2", "title": "Always send any mail", "match": {}, "wide": True, "allBots": True}], outside=["a mail from " + S.LONG_MAIL])
    S.approval(c, CMD, "execute", ago=35, risk="medium", preview=CMD + "\n" + "\n".join(f"line {i}" for i in range(80)), input={"command": CMD}, summary="run “" + CMD + "”", reason="ok", because={"kind": "preset", "text": "Careful bots ask before each command.", "preset": "careful"}, review={"decision": "ask", "reason": PARA, "model": "m", "ms": 1})
    q = lambda i, text, opts, mult: {"id": f"q{i}", "text": text, "options": [{"id": f"o{k}", "name": x, "kind": "answer"} for k, x in enumerate(opts)], "multiple": mult}
    S.approval(c, "Welche Kunden soll ich zuerst anschreiben?", "question", ago=33, risk="low", options=[], questions=[q(1, PARA, [S.GERMAN * 2, "J", PARA, "نعم", S.LONG_URL], True), q(2, "?", [f"Option {i}" for i in range(12)], False), q(3, "Noch etwas?", [], False)])
    S.approval(c, "Secret needed", "secret_request", ago=32, options=[], secretRequest={"name": "NORTHWIND_INDUSTRIES_HOLDINGS_INTERNAL_WIKI_PERSONAL_TOKEN_READ", "label": "Northwind Industries Holdings internal wiki personal access token (read only)", "url": S.LONG_URL, "replaces": True}, reason=PARA)
    S.approval(c, "Change the bot Benachrichtigungseinstellungen", "acorn", ago=31, server="acorn", tool="bot_update", summary="change the bot Benachrichtigungseinstellungen", changes=[{"label": "Instructions", "before": PARA * 3, "after": PARA * 4}, {"label": "Name", "before": "J", "after": S.GERMAN}, {"label": "Role", "before": "", "after": "x"}])
    c.unread(4); c.status("waiting_approval", "Send email to " + S.LONG_MAIL)


def worst_pics(S, p):
    """Sam Lee: pictures and files."""
    pics = p.pics
    PARA = S.PARA
    wide, tall, clear, tiny = S.upload("panorama_4000x200.png", S.photo(2000, 100), "image/png"), S.upload(S.FILE_HEIC.replace(".HEIC", ".png"), S.photo(100, 2000), "image/png"), S.upload("logo-dark-on-transparent.png", S.logo_on_clear(), "image/png"), S.upload("1.png", S.photo(1, 1), "image/png")
    lost = S.upload("deleted-later.png", S.photo(40, 40), "image/png")
    S.db.execute("UPDATE uploads SET path=? WHERE id=?", (S.DATA + "/uploads/gone.png", lost["id"]))
    pdf, heic = S.upload(S.FILE_PDF, b"%PDF-1.4\n%broken", "application/pdf"), S.upload(S.FILE_HEIC, b"not a picture", "image/heic")
    pdf2 = {**S.upload(S.FILE_PDF2, b"%PDF-1.4\n%broken", "application/pdf"), "size": 99_999_999}
    none = S.upload("LICENSE", b"x", "application/octet-stream")
    pics.me("", 20 * MN, att=[wide]); pics.me("Und die?", 19 * MN, att=[tall]); pics.me("Alle", 18 * MN, att=[wide, tall, clear, tiny, lost, pdf, pdf2, heic, none])
    src = lambda f: {**f, "source": {"root": "shared", "path": "/" + f["name"]}}
    pics.item("files", PARA, {"files": [src(f) for f in (pdf, pdf2, heic, none, wide)]}, 10 * MN)
    pics.item("files", None, {"files": [src(clear)]}, 9 * MN); pics.item("files", None, {"files": [src(tall)]}, 9 * MN); pics.item("files", None, {"files": [src(lost)]}, 8 * MN)
    pics.unread(4); pics.status("offline", "GitHub Copilot Language Server for Enterprise Managed Users is not signed in")


def worst_priya(S, p):
    """Priya: outside messages, calls, a chat with only small things."""
    pri, chris = p.pri, p.chris
    PARA = S.PARA
    pri.me("Hallo", 40 * MN, source={"kind": "telegram", "channelId": "x", "ref": "1", "from": "Aleksandra Wiśniewska-Kowalczyk"})
    pri.me(PARA * 4, 39 * MN, source={"kind": "email", "channelId": "x", "from": "Bartholomew Fitzgerald (Northwind Industries Holdings, Procurement)", "fromAddress": S.LONG_MAIL, "to": ", ".join([S.LONG_MAIL] * 6), "cc": S.LONG_MAIL, "subject": mail_input(S)["subject"], "date": S.iso(3 * 365 * D)})
    pri.me("", 38 * MN, source={"kind": "email", "channelId": "x", "from": "", "fromAddress": "a@b.co", "to": "x@example.com", "subject": ""})
    for i in range(4): pri.item("user_message", "Ja", {"attachments": [], "voice": True, "clientId": None, "call": "c1"}, 30 * MN - i, {"type": "user", "id": None, "name": "You"}); pri.says("Mhm.", 30 * MN - i, voice=True, call="c1", interrupted=bool(i % 2))
    segs = [("s1", 0, 4, "Ja."), ("s2", 5, 60, PARA * 5), ("s3", 66, 2, "نعم، أوافق على ذلك."), ("s4", 70, 3, S.LONG_MAIL), ("s2", 75, 1, "Mm-hm."), ("s5", 80, 9, "Đặng Thị Ngọc Hân xin chào."), ("s1", 3700, 9, "After an hour of silence.")] + [("s2" if i % 2 else "s1", 3720 + i * 9, 8, PARA[: 60 + i * 9]) for i in range(20)]
    S.meeting(pri, TITLE, ago=28 * H, minutes=247, people=PEOPLE, segments=segs, card=True, url="https://teams.example.com/l/meetup-join/19%3ameeting_" + S.UUID, platform="teams", notes={"state": "ready", "summary": PARA * 3, "markdown": MD_TEXT + "\n" + MD_TABLE,
              "actions": [{"id": "a1", "text": PARA, "owner": PEOPLE[3], "due": "as soon as legal has answered, at the latest before the end of the first quarter", "done": False, "mine": True}, {"id": "a2", "text": "x", "owner": "", "due": "", "done": True, "given": True}, {"id": "a3", "text": S.LONG_URL, "owner": S.GERMAN, "due": "31.12.", "done": False}],
              "chapters": [{"atMs": i * 900000, "title": t_} for i, t_ in enumerate(["Hello", PARA, S.GERMAN * 2, "x"] + [f"Part {i}" for i in range(12)])]})
    S.meeting(pri, "Talk that nobody let the bot into, although the invitation was sent three times to everybody", "failed", 2 * H, 0, platform="zoom", card=True, detail="Nobody let the bot in", problem={"code": "not_let_in", "message": "Nobody let the bot in, and " + PARA, "hint": "Tell the host that a notetaker comes, then try again. In Settings › Meetings you can make it wait longer.", "canRetry": True})
    S.meeting(pri, "Lärm", "waiting", 60, 0, platform="webex", detail="Waiting to be let in by " + S.LONG_MAIL); S.meeting(pri, "", "done", 9 * D, 0.2, source="file", platform="", people=("Speaker 1",))
    S.meeting(chris, "Huddle", "cancelled", D, 0, platform="other", detail="You took the bot out before it was in"); S.meeting(chris, TITLE, "scheduled", -20 * D, 0, platform="cal", detail="Joins one minute before", joinAt=S.iso(-20 * D))
    pri.says("🎉", 5 * MN); pri.read(); pri.status("thinking", None, queueLength=1)


def worst_others(S, p):
    """The other bots, each with one odd message, and their live state."""
    alex, jo, nur, ger, wang, han, s1, s2, j, html = p.alex, p.jo, p.nur, p.ger, p.wang, p.han, p.s1, p.s2, p.j, p.html
    bots = [*vars(p).values()]
    ger.says(S.GERMAN * 3, 200); ger.unread(1); ger.status("working", "Benachrichtigungseinstellungendatenbankmigration", doing="writing")
    wang.says("请在星期五之前确认预算，因为财务部门需要两个工作日来处理付款，而且供应商已经催了三次，我们不能再拖延了。", 3 * H); wang.unread(105); wang.status()
    han.says("Đã gửi tài liệu cho phòng kế toán, vui lòng kiểm tra lại số liệu ở bảng thứ hai.", 26 * H); han.read(); han.status()
    s1.says("```\ncode only\n```", 3 * D); s1.read(); s1.status(); s2.says("| a | b |\n|---|---|\n| 1 | 2 |", 12 * D); s2.read(); s2.status()
    j.me("j", 340 * D); j.read(); j.status()
    html.says("<script>alert(1)</script> &amp; **bold** [link](javascript:alert(1))", 3 * 365 * D); html.read(); html.status()
    for b in bots: S.db.execute("UPDATE bots SET last_activity_at=? WHERE id=?", (S.ms(b.ago), b.id))
    S.overlay["context"] = {alex.id: {"usedTokens": 1_284_000, "windowTokens": 1_000_000, "at": S.iso(60)}, jo.id: {"usedTokens": 0, "windowTokens": 0, "at": S.iso(60)}, nur.id: {"usedTokens": 995_000, "windowTokens": 1_000_000, "at": S.iso(60)}}
    S.overlay["fallbackNow"] = {alex.id: {"brain": S.LONGBRAIN, "cause": "limit", "until": S.iso(-9 * D)}}


def worst_chat_list(S, p):
    """Groups, sections, pins."""
    alex, jo, nur, ger, chris, wang, han, s1, s2, j, html = p.alex, p.jo, p.nur, p.ger, p.chris, p.wang, p.han, p.s1, p.s2, p.j, p.html
    bots = [*vars(p).values()]
    PARA = S.PARA
    g = S.api("POST", "/groups", {"name": "Vertragsverlängerungen, Datenschutzfolgenabschätzungen und Benachrichtigungen"[:80], "memberIds": [b.id for b in bots[:10]], "maxAnswers": 10})
    seq = 0
    for b, text in [(None, "@everyone was ist der Stand?"), (alex, PARA), (jo, "ok"), (nur, "نعم"), (chris, S.LONG_MAIL), (ger, S.GERMAN * 2), (alex, "Und **noch** etwas: " + PARA)]:
        seq += 1
        S.put("items", id=S.new("itm_"), thread_id=g["threadId"], seq=seq, kind="assistant_message" if b else "user_message", author=json.dumps(b.author() if b else {"type": "user", "id": None, "name": "You"}), status="done", text=text, data='{"attachments":[],"voice":false}', created_at=S.ms(600 - seq), updated_at=S.ms(600 - seq))
    S.db.execute("UPDATE threads SET last_seq=? WHERE id=?", (seq, g["threadId"])); S.db.execute("UPDATE groups SET last_activity_at=? WHERE id=?", (S.ms(594), g["id"]))
    S.api("POST", "/groups", {"memberIds": [alex.id, chris.id, ger.id]}, ok=False)
    S.api("POST", "/chat-list/sections", {"name": "Kundenrückmeldungen aus dem Enterprise-Onboarding und Verträge"[:60], "chatIds": [wang.id, han.id]})
    S.api("POST", "/chat-list/sections", {"name": "x", "chatIds": [s1.id, s2.id]})
    S.api("PUT", "/chat-list/pins", {"ids": [alex.id, jo.id]})
    S.api("PATCH", f"/chat-list/chats/{html.id}", {"muted": True}); S.api("PATCH", f"/chat-list/chats/{j.id}", {"snoozedUntil": S.iso(-20 * D)[:19] + "Z"})


def worst_inbox(S, p):
    """The inbox: long titles, no text, two directions of writing."""
    alex, jo, nur, ger, chris, wang, html = p.alex, p.jo, p.nur, p.ger, p.chris, p.wang, p.html
    PARA = S.PARA
    S.note(alex, "Vertragsverlängerung für Northwind Industries Holdings: drei offene Punkte, eine Frist am Freitag und eine Rückfrage", PARA * 4, 5)
    S.note(jo, "x", "", 90); S.note(nur, "العقد جاهز", "راجعت العقد، ولدي ثلاث ملاحظات قبل التوقيع.", 300); S.note(ger, S.GERMAN * 2, S.LONG_URL, H); S.note(None, "The disk of your server is almost full", "Only 1.2 GB of 500 GB are free. " + PARA, 2 * H)
    S.note(chris, "**Bold** <b>x</b> &amp;", "| a | b |\n|---|---|\n| 1 | 2 |\n\n# Heading\n\n- item", 26 * H, True); S.note(wang, "预算", "x", 40 * D, True); S.note(html, "1970", "x", S.NOW.timestamp(), True); S.note(alex, "Snoozed", "x", D, snoozed_until=S.ms(-20 * D))


def worst_routines(S, p):
    """Routines with every kind of start and end."""
    alex, jo, nur, ger = p.alex, p.jo, p.nur, p.ger
    PARA = S.PARA
    alltrig = [S.cron("*/7 6-22/3 1,15 */2 1-5", "America/Argentina/ComodRivadavia"), ("webhook", {}, {}, 0), ("watch", {"source": {"kind": "command", "command": CMD, "contains": S.GERMAN}, "everySeconds": 300, "postNoChanges": True}, {"lastError": PARA, "failures": 5, "pausedReason": "The check failed 5 times: " + PARA}, 1),
               ("watch", {"source": {"kind": "url", "url": S.LONG_URL, "selector": "main > article.release-notes:nth-of-type(1) li[data-state='open']"}, "everySeconds": 86400}, {"lastCheckAt": S.iso(60)}), ("event", {"source": "github", "events": ["issues.opened"], "repos": ["northwind-industries-holdings/notification-settings-service-implementation"], "filters": [{"field": "title", "op": "contains", "values": [S.GERMAN, PARA]}]}), ("schedule", {"type": "once", "at": S.iso(-400 * D)}, {"nextRunAt": S.iso(-400 * D)})]
    runs = [(60, None, "running", "manual", None, None), (H, 40, "error", "webhook", "pull_request_review_comment.created · JSON, 128.4 KB", PARA), (D, 90000, "ok", "watch", "1284 lines added, 1 line removed", None), (9 * D, 1, "skipped", "schedule", None, "The last run had not started yet: the bot was still busy."), (400 * D, 2, "ok", "schedule", None, None)]
    rid = S.routine(alex, "Every weekday morning: check renewals, contracts and invoices, and tell me about each change", PARA * 8, alltrig, last="error", next_in=20, runs=runs, options={"brain": S.LONGBRAIN, "beside": True, "maxRuns": 10000, "endsAt": S.iso(-500 * D)}, progress={"runCount": 1284, "missedRuns": {"count": 1284, "first": S.iso(90 * D), "last": S.iso(60)}, "reportCount": 10})
    for i in range(4): S.put("routine_reports", id=S.new("rep_"), routine_id=rid, run_id="x", text=PARA * (1 + 2 * (i % 2)), created_at=S.ms(i * D))
    S.routine(jo, "x", "x", [], last=None, next_in=None); S.routine(nur, "مراجعة العقود", "راجعي العقود.", [S.cron("0 8 * * 0-4", "Asia/Dubai")], enabled=False, by="bot", progress={"endedAt": S.iso(D), "endedReason": "runs"}); S.routine(ger, S.GERMAN * 2, S.LONG_URL, [("schedule", {"type": "interval", "everySeconds": 4622400})], last="skipped", next_in=4622400)


def worst_knowledge(S, p):
    """What the bots know and may do."""
    alex, jo, nur, chris = p.alex, p.jo, p.nur, p.chris
    bots = [*vars(p).values()]
    PARA = S.PARA
    old = S.memory(alex, PARA * 14, "core", "user", True)
    S.memory(alex, S.LONG_URL, "fact", "outside", said_by="a mail from Bartholomew Fitzgerald (Northwind Industries Holdings, Procurement) <" + S.LONG_MAIL + ">", over_id=old, past=S.J([["", "", PARA * 2]])); S.memory(alex, "x"); S.memory(alex, "نور تفضل البريد الإلكتروني.", "core"); S.memory(alex, S.GERMAN * 4, "episode"); S.memory(None, "**Bold** <b>shared</b> &amp;\n\nwith lines", "core", "user", True)
    for i in range(12): S.memory(alex, f"{i}. " + PARA * 8, "core", "bot", ago=i * D)
    tools = [("search_pages_by_label_and_owner_with_pagination_and_archived_results", PARA, None, None), ("x", "", False, True)] + [(f"tool_{i}", "Does it", True, False) for i in range(60)]
    S.connection("Northwind Industries Holdings Internal Wiki & Document Management", "error", url="https://mcp.internal-wiki.eu-central-1.northwind-industries-holdings.example.com/v1/sse?workspace=" + S.UUID, tools=tools, error="dial tcp: lookup mcp.internal-wiki.eu-central-1.northwind-industries-holdings.example.com on 127.0.0.53:53: no such host " + PARA, bots=bots, headers=[{"name": "X-Northwind-Workspace-Identifier", "value": S.UUID}])
    S.connection("X", "ok", "none", command="/usr/local/lib/node_modules/@northwind-industries-holdings/notification-settings-mcp-server/bin/run", args=["--workspace", S.UUID, "--config", "/home/sam/.config/northwind/notification settings/config.production.json"], bots=[]); S.connection("GitHub", "needs_auth", url="https://api.example.com/mcp", tools=tools[2:3]); S.connection("GitHub", "unknown", url="https://api2.example.com/mcp")
    S.secret("NORTHWIND_INDUSTRIES_HOLDINGS_INTERNAL_WIKI_PERSONAL_TOKEN_READ", "Northwind Industries Holdings internal wiki personal access token (read only)", PARA, bots, 128400, 60); S.secret("X", "x", bots=[])
    S.rule(None, {"kind": "execute", "pattern": CMD, "exact": True}, "allow", PARA, 1284000); S.rule(alex, {"server": "northwind-industries-holdings-internal-wiki", "tool": tools[0][0]}, "deny", "", 0); S.rule(jo, {"kind": "read"}, "ask", "x", 1)
    S.decision(alex, CMD, 60, preview=CMD, reason=PARA, outside=["the page " + S.LONG_URL, "a mail from " + S.LONG_MAIL, "x"], risk="high"); S.decision(chris, "x", H, "rule", "deny", overruled=1); S.decision(nur, "Send " + S.GERMAN, 40 * D, "preset", reason="")
    S.api("POST", "/skills", {"content": f"---\nname: {'notification-settings-and-data-protection-impact-assessments-de'[:64]}\ndescription: {(PARA * 5)[:1000]}\n---\n{MD_TEXT}\n"}); S.api("POST", "/skills", {"content": "---\nname: x\ndescription: x\n---\nx\n"})
    S.api("POST", "/voice/terms", {"term": "Aleksandra Wiśniewska-Kowalczyk", "say": "Alek-SAN-dra Vish-NYEV-ska Ko-VAL-chik", "heard": ["Alexandra Vishnevska Kovalchik", "Alexander wish new ska"]}, ok=False)
    S.api("PATCH", f"/bots/{alex.id}", {"instructions": PARA}); S.api("PATCH", f"/bots/{alex.id}", {"instructions": (PARA + "\n\n") * 14})


def worst_chief(S, p):
    """What the chief of staff keeps."""
    alex, nur = p.alex, p.nur
    PARA = S.PARA
    S.api("PUT", f"/chief/{alex.id}", {"on": True, "budget": 10}, ok=False)
    S.work(alex, PARA, "other", PEOPLE[3], -40 * D, note_=PARA * 2, mail_from=S.LONG_MAIL, claim="Bartholomew says it is done", claim_mail=S.LONG_MAIL, claim_state="done"); S.work(alex, "x", due=30); S.work(alex, S.GERMAN * 2, "bot", "J", 400 * D, True); S.work(alex, "راجعي العقد", "user", nur.name); S.work(alex, "Old one", state="done", closed=PARA)
    for st, r in (("sent", ""), ("held", PARA), ("brief", "x")): S.put("told", id=S.new("tld_"), bot_id=alex.id, title="Northwind Industries Holdings: " + S.GERMAN * 2, text=PARA * 2, why_now=PARA, work_id="", state=st, reason=r, reminder=0, item_id="", at=S.ms(H))
    S.put("lessons", id=S.new("les_"), bot_id=alex.id, kind="note", text=PARA * 2, created_at=S.ms(D))


def worst_pages(S, p):
    """Pages with data."""
    alex, jo, ger = p.alex, p.jo, p.ger
    PARA = S.PARA
    blocks = "\n".join(f"```acorn\n{b}\n```\n" for b in ("view: table\ndata: deals", "view: board\ndata: deals\ngroup: Status der Vertragsverlängerung", "view: list\ndata: deals", "view: calendar\ndata: deals\ndate: Fällig", "view: chart\ndata: deals\nchart: bar\nx: Kunde\ny: Umsatz", "view: chart\ndata: deals\nchart: pie\nx: Kunde\ny: Umsatz", "view: table\ndata: leer", "view: table\ndata: gibtesnicht",
              "button: Die Benachrichtigungseinstellungen aller Kunden jetzt neu berechnen und mir das Ergebnis schicken\nmessage: " + PARA[:150] + "\nstyle: primary\nbutton: x\nroutine: gibt es nicht"))
    dp = S.page(alex, "deals", "Deals", "# Deals\n\n" + blocks, ago=8)
    opt = [{"id": "o1", "name": "Wartet auf die Datenschutzfolgenabschätzung", "color": "yellow"}, {"id": "o2", "name": "x", "color": "red"}, {"id": "o3", "name": "نشط", "color": "green"}] + [{"id": f"p{i}", "name": f"Phase {i}", "color": "gray"} for i in range(9)]
    S.collection(dp, alex, "deals", "Deals", [("c1", "Kunde", "text"), ("c2", "Status der Vertragsverlängerung", "choice", {"options": opt}), ("c3", "Umsatz", "number", {"unit": "€"}), ("c4", "Fällig", "date"), ("c5", "Erledigt", "checkbox"), ("c6", "Ansprechpartner", "person"), ("c7", "Link", "link"), ("c8", "Benachrichtigungseinstellungen und Datenschutzfolgenabschätz."[:60], "text")], [
        {"c1": "Northwind Industries Holdings", "c2": "o1", "c3": 12345678.9, "c4": S.iso(-3 * D)[:10], "c5": True, "c6": PEOPLE[3], "c7": S.LONG_URL, "c8": PARA * 6}, {"c1": "J", "c3": -42.5}, {"c1": "", "c2": "o2", "c3": 0.1 + 0.2, "c4": "1970-01-01"},
        {"c1": "نور الهدى عبد الرحمن", "c2": "o3", "c3": 0, "c4": S.iso(-3 * D)[:10] + "T23:30", "c6": "J"}, {"c1": S.GERMAN * 2, "c2": "o1", "c3": 1e15, "c4": S.iso(-3 * D)[:10], "c7": "x"}, {"c1": "Line one\nLine two", "c3": 1284, "c4": S.iso(-3 * D)[:10]}, {}])
    S.collection(dp, alex, "leer", "Leer", [("c1", "Kunde", "text")], [])
    S.page(jo, "x", "x", "", ago=3 * 365 * D); S.page(ger, "html", S.GERMAN * 2, "<h1>Hallo</h1><table style='width:1800px'><tr><td>" + PARA + "</td><td>" + S.LONG_URL + "</td></tr></table>", "html", 40 * D)


def worst_files(S, p):
    """Files with names that break a row."""
    alex = p.alex
    PARA = S.PARA
    for f in (S.FILE_PDF, S.FILE_PDF2, S.FILE_HEIC, "x", ".env.production.local", "عقد نور النهائي.pdf", "预算.xlsx", "<b>bold</b> & co.md"): S.write("shared/" + f, b"x\n", 40 * D)
    S.write("shared/" + "/".join([S.GERMAN, "Northwind Industries Holdings", "Q3 2026 (final)", "old", "really old", "x"]) + "/deep.txt", "x", D); S.write("shared/minified.js", "var a=" + ("x+" * 40000) + "1;"); S.write("shared/panorama.png", S.photo(2000, 100)); S.write("shared/tall.png", S.photo(100, 2000)); S.write("shared/logo.png", S.logo_on_clear())
    S.write("shared/table.csv", "a;b\n" + (PARA + ";" + S.LONG_URL + "\n") * 30); S.write(f"bots/{alex.handle}/home/bild.png", b"not a png"); S.write("shared/empty.txt", b""); S.write("shared/long.md", MD_TEXT + MD_TABLE + CODE)


def worst_rest(S, p):
    """Usage, devices, mail, the rest."""
    alex, jo, nur, ger = p.alex, p.jo, p.nur, p.ger
    bots = [*vars(p).values()]
    PARA = S.PARA
    S.usage(alex, alex.name, 31, S.LONGBRAIN["model"], 128_000_000, 128.4, 4, "Every weekday morning: check renewals, contracts and invoices", "api", "", "openrouter"); S.usage(jo, "Jo", 1, "m", 1, 0.00004, 1); S.usage(nur, nur.name, 9, "claude-opus-5-5", 40000, None); S.usage(None, "A bot that was deleted and had a long name", 20, "gpt-5.2-codex", 900000, 1.5); S.usage(ger, ger.name, 3, "claude-opus-5-5", 5000, 0.2)
    S.overlay["/api/usage/limits"] = {"providers": [
        S.limits("claude-acp", "Claude Agent", plan="Max 20× (Organization: Northwind Industries Holdings)", windows=[S.window("s", "Session", 142.4), S.window("w", "Week", 99.96, 6 * D, 10080, "weekly"), S.window("o", "Opus and Sonnet with extended thinking, week", 0.3, 20 * D, 10080, "weekly"), S.window("z", "x", -3, None)]),
        S.limits("copilot", "GitHub Copilot Language Server for Enterprise Managed Users", "error", error="401 Unauthorized: " + S.LONG_URL, hint=PARA), S.limits("openrouter", "OpenRouter", kind="api", balances=[{"currency": "USD", "remaining": -42.5, "limit": 12345678.9, "used": 12345721.4, "label": "Credits of the organization"}, {"currency": "JPY", "remaining": 1284000, "limit": None, "used": None, "label": ""}], spend=12345678.9), S.limits("q", "Q", "not_reported")]}
    S.device("Aleksandra’s MacBook Pro (16-inch, 2024) – work, Kraków office, third floor", "macos", 0, {"enabled": True, "screen": True, "accessibility": False, "shell": True, "appleScript": False, "displayName": "x"}); S.device("x", "ios", 340 * D); S.device("iPhone", "ios", 60); S.device("iPhone", "ios", 40 * D); S.device("", "cli", 3 * D)
    S.mail([S.account(S.LONG_MAIL, "Northwind Industries Holdings, Procurement and Renewals", bots, "sign_in", "The server refused the password three times: " + PARA, "password", "blocked"), S.account("a@b.co", "", [], "syncing", done=1284, total=128400), S.account("first.last+billing-notifications@example.com", "x", [jo], "offline", "dial tcp: lookup imap.example.com: no such host", sending="off"), S.account("sam@example.com", "Sam", [alex], "ok")])
    S.voice("error", "The voice worker stopped 5 times in a row: " + PARA, "Look at " + S.LONG_URL, "Installing livekit-agents[elevenlabs,openai,silero,turn-detector]==1.8.2 into /home/sam/.acorn/voice/venv",
            [("Christopher Alexander Montgomery III (professional clone, May 2026, less breath)", "Warm"), ("Christopher Alexander Montgomery III (professional clone, May 2026, less breath)", PARA)])
    feeds = [{"id": "f1", "kind": "feed", "name": "Familie, Schule, Verein und Benachrichtigungseinstellungen", "readAt": S.iso(9 * D), "problem": "The address answers 404: " + S.LONG_URL}, {"id": "f2", "kind": "feed", "name": "x"}]
    S.meetings_setup(alex, {"state": "error", "message": "The joiner does not answer: " + PARA, "hint": "docker ps -a --filter label=app.acorn.joiner=" + S.UUID, "url": "https://attendee.eu-central-1.northwind-industries-holdings.example.com:8443", "step": "Getting the program", "progress": 1.42, "version": "1.284.0-preview"}, feeds, {"connected": True, "problem": PARA}, (1_284_000_000_000, 1284), {"state": "needs_key", "message": PARA}, joinName="Aleksandra Wiśniewska-Kowalczyk · notetaker of Northwind Industries Holdings", notesStyle=PARA * 4, announce=PARA)
    S.overlay["/api/meetings/upcoming"] = {"events": [S.event(alex, TITLE, 20, 600, "teams", PEOPLE, plan="send", auto=True), S.event(jo, "x", 40 * MN, 1, "", (), "", canJoin=False, why="Bots can't join Cal.com Video. " + PARA), S.event(nur, S.GERMAN * 2, 30 * H, 45, "zoom", [S.LONG_MAIL] * 30, S.GERMAN)], "sources": [{"id": "d", "kind": "device", "name": "Aleksandra’s MacBook Pro (16-inch, 2024) – work", "readAt": S.iso(20 * D), "problem": PARA}] + feeds}
    S.apple([S.apple_device("Aleksandra’s MacBook Pro (16-inch, 2024) – work, Kraków office", state="denied"), S.apple_device("x", "ios", False, 340 * D, "limited")], {alex: list(S.KINDS), nur: ["mail"]})
    S.disk(500 * 10**9, 1_200_000_000, "critical", [S.backup("auto", 9 * H, 128 * 10**9, "aleksandras-homeserver.eu-central-1.northwind-industries-holdings.example.com", 1284, 1284000), S.backup("uploaded", 400 * D, 12, locked=True), S.backup("safety", 60, 0, problem="It was made by a newer version of Acorn (0.9.0-preview.20261224). " + PARA)], "weekly",
           {"kind": "backup", "step": "Copying the files of Christopher Alexander Montgomery III", "progress": 0.004, "startedAt": S.iso(3 * H), "canCancel": True}, {"kind": "auto", "at": S.iso(9 * H), "ok": False, "message": "There was no room: " + PARA, "skipped": ["bots/" + alex.handle + "/home/" + S.FILE_PDF] * 6}, {"agents": 128 * 10**9, "database": 1, "uploads": 40 * 10**9, "backups": 300 * 10**9, "a-kind-from-a-newer-server": 9 * 10**9}, 60)
    S.overlay["/api/channels"] = [S.channel("telegram", "Telegram @northwind_industries_holdings_bot", alex, "error", "409 Conflict: terminated by other getUpdates request; " + PARA, telegram={"botUsername": "northwind_industries_holdings_bot", "chats": [{"id": "1", "name": x, "linkedAt": S.iso(D)} for x in (PEOPLE[1], "J", nur.name, S.GERMAN * 2)], "linkUrl": "https://t.me/northwind_industries_holdings_bot?start=K7Q2M9XD", "linkCode": "K7Q2M9XD", "linkExpiresAt": S.iso(-20)}),
                          S.channel("email", S.LONG_MAIL, nur, "needs_signin", "Sign in again: Zoho no longer accepts the stored sign-in.", email={"accountAddress": S.LONG_MAIL, "botAddresses": [S.LONG_MAIL, "a@b.co"] * 4, "fromNote": PARA, "delivered": 128400, "skipped": 1284, "lastSkippedFrom": S.LONG_MAIL, "watchFolder": "Posteingang/Kunden/Northwind Industries Holdings/" + S.GERMAN, "allowedSenders": [S.LONG_MAIL] * 5}), S.channel("telegram", "", jo, "off", enabled=False, telegram={})]
    # Deleted things last: a bot, a routine, a memory with a long text.
    gone = S.Bot("Christopher Alexander Montgomery III (alt)", PARA[:200], ago=D); S.api("DELETE", f"/bots/{gone.id}")
    S.db.execute("UPDATE memories SET deleted_at=? WHERE id IN (SELECT id FROM memories WHERE content LIKE '3. %')", (S.ms(29.5 * D),))


def worst(S):
    worst_brains(S)
    p = worst_people(S)
    worst_alex(S, p)
    worst_jo(S, p)
    worst_nur(S, p)
    worst_chris(S, p)
    worst_pics(S, p)
    worst_priya(S, p)
    worst_others(S, p)
    worst_chat_list(S, p)
    worst_inbox(S, p)
    worst_routines(S, p)
    worst_knowledge(S, p)
    worst_chief(S, p)
    worst_pages(S, p)
    worst_files(S, p)
    worst_rest(S, p)
