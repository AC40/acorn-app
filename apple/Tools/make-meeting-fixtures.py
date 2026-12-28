#!/usr/bin/env python3
"""Writes the fixture JSON of Meetings (docs/PROTOCOL.md, Meetings).

Run: python3 apple/Tools/make-meeting-fixtures.py

All times count from NOW. AcornFixtures moves them to the real now, so that
"live" is live and "tomorrow" is tomorrow.
"""
import json, os
from datetime import datetime, timedelta, timezone

OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "AcornKit", "Sources", "AcornFixtures", "Fixtures")
NOW = datetime(2026, 12, 17, 9, 41, 0, tzinfo=timezone.utc)


def t(minutes_ago=0.0, days=0):
    return (NOW - timedelta(minutes=minutes_ago, days=days)).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def write(name, data):
    with open(os.path.join(OUT, name + ".json"), "w") as f:
        json.dump(data, f, indent=1, ensure_ascii=False)
        f.write("\n")


def meeting(id, title, ago, state="done", minutes=0.0, days=0, bot="bot_pip", source="bot", platform="meet", people=(), detail="",
            transcript=None, notes=None, audio=True, **more):
    m = {
        "id": id, "botId": bot, "title": title, "source": source, "platform": platform, "state": state, "detail": detail,
        "startedAt": t(ago, days), "durationMs": int(minutes * 60000),
        "speakers": [{"id": f"s{i + 1}", "name": n, "isMe": n == "You", "here": state in ("live", "paused")} for i, n in enumerate(people)],
        "transcript": {"state": "final", "source": "scribe", "language": "en", "segments": 40, **(transcript or {})},
        "notes": {"state": "ready", "summary": "", "markdown": "", "actions": [], "chapters": [], "edited": False, "updatedAt": t(ago - minutes - 1, days), **(notes or {})},
        "createdAt": t(ago + 1, days), "updatedAt": t(max(ago - minutes - 1, 0), days),
    }
    if state in ("done", "failed"):
        m["endedAt"] = t(ago - minutes, days)
    if audio and state == "done":
        m["audio"] = {"bytes": int(minutes * 480000), "contentType": "audio/mp4"}
    m.update(more)
    return m


NOTHING = {"transcript": {"state": "none", "source": "", "language": "", "segments": 0}, "notes": {"state": "none", "updatedAt": None}}
LIVE = {"transcript": {"state": "live", "source": "scribe", "language": "en", "segments": 14}, "notes": {"state": "none", "updatedAt": None}}

kitchen = """## What was decided

- The **oak fronts** stay. The worktop will be light stone, 20 mm.
- The sink moves under the window. Jonas checks the pipe before anything is ordered.
- Budget: **14,500 €** with everything, 1,000 € of it as a reserve.

## Open questions

1. Does the old extractor fit the new cupboard? Mira measures it.
2. Induction or gas? Everybody leans to induction, but the fuse box is old.

## Timeline

| Step | When |
|---|---|
| Final drawing | 8 January |
| Order | 15 January |
| Installation | mid February |

> "If the pipe is where I think it is, we save two days." (Jonas)
"""

meetings = [
    meeting("mtg_live", "Weekly product call", 12.4, "live", people=("You", "Anna Keller", "Sam Ortiz", "Priya N."), detail="Live", url="https://meet.google.com/abc-defg-hij", **LIVE),
    meeting("mtg_waiting", "Design review", 1, "waiting", bot="bot_scout", platform="teams", detail="Waiting to be let in", url="https://teams.microsoft.com/l/meetup-join/x", **NOTHING),
    meeting("mtg_processing", "Talk with the architect", 74, "processing", minutes=31, source="room", platform="", people=("You",), detail="Writing down who said what",
            transcript={"state": "working", "source": "", "segments": 0}, notes={"state": "none", "updatedAt": None}),
    meeting("mtg_kitchen", "Kitchen plans with Mira and Jonas", 195, minutes=42.3, people=("You", "Mira Lindqvist", "Jonas Weber", "Speaker 3"),
            url="https://meet.google.com/kit-chen-xyz", transcript={"segments": 46}, cardItemId="itm_card",
            notes={"summary": "You agreed on oak fronts with a light stone worktop and a budget of 14,500 €. The sink moves under the window if the pipe allows it. The order goes out on 15 January.",
                   "markdown": kitchen,
                   "actions": [{"id": "a1", "text": "Send Mira the floor plan with the new sink", "owner": "Speaker 1", "due": "Friday", "done": False, "mine": True},
                               {"id": "a2", "text": "Check where the water pipe runs", "owner": "Jonas", "due": "8 January", "done": False, "given": True},
                               {"id": "a3", "text": "Ask two shops for a price on 20 mm stone", "owner": "You", "due": "", "done": True}],
                   "chapters": [{"atMs": 0, "title": "Hello and small talk"}, {"atMs": 214000, "title": "Fronts and worktop"}, {"atMs": 905000, "title": "Moving the sink"},
                                {"atMs": 1610000, "title": "Budget"}, {"atMs": 2210000, "title": "Who does what"}]}),
    meeting("mtg_captions", "Supplier call", 60 * 21, minutes=18, bot="bot_juniper", platform="zoom", people=("You", "Luca Moretti"),
            transcript={"source": "captions", "segments": 22, "problem": {"code": "scribe_credits", "message": "ElevenLabs has no credits left. The transcript is from the call's own captions.",
                                                                           "hint": "Add credits, then write it down again.", "canRetry": True}},
            notes={"state": "writing", "updatedAt": None}),
    meeting("mtg_failed", "Quarterly numbers", 60 * 25, "failed", minutes=0, platform="teams", people=(), detail="Nobody let the bot in",
            problem={"code": "not_admitted", "message": "Nobody let the bot in.", "hint": "It waited 10 minutes. Ask the host to let “Pip · notetaker” in, then try again.", "canRetry": True}, **NOTHING),
    meeting("mtg_file", "Interview with grandma", 60 * 3, days=2, minutes=67, source="file", platform="", people=("You", "Speaker 2"), transcript={"segments": 180},
            notes={"state": "failed", "updatedAt": None, "problem": {"code": "brain_failed", "message": "Pip could not write the notes.", "hint": "Its agent is not signed in.", "canRetry": True}}),
    meeting("mtg_slack", "Huddle with Priya", 60 * 5, days=2, minutes=9, source="mac", platform="other", app="Slack", people=("You", "Priya N."),
            notes={"summary": "Priya takes over the release notes. The beta starts on Monday.",
                   "actions": [{"id": "b1", "text": "Give Priya access to the wiki", "owner": "You", "due": "", "done": False}]}),
    meeting("mtg_cal", "Intro call with Tom", 60 * 2, days=6, minutes=26, source="cal", platform="cal", bot="bot_mabel", people=("You", "Tom Hale"),
            notes={"summary": "Tom wants a first draft by the end of the month and prefers email."}),
    meeting("mtg_cancelled", "Lunch talk", 60 * 3, "cancelled", days=7, detail="You took the bot out before it was in", **NOTHING),
    meeting("mtg_planned", "Parents' evening", -60 * 29, "scheduled", platform="zoom", detail="Pip joins one minute before", joinAt=t(-60 * 29), url="https://zoom.us/j/123456789", **NOTHING),
]
for m in meetings:
    if m["state"] == "scheduled":
        del m["startedAt"]
        m["createdAt"] = m["updatedAt"] = t(30)
write("meeting-clock", {"writtenFor": t()})
write("meetings", {"meetings": meetings, "more": False})

talk = [
    ("s1", "Morning, both. Can you hear me?"), ("s2", "Loud and clear. Jonas is on his way, he had a flat tyre."),
    ("s3", "I'm here, I'm here. Sorry about that."), ("s1", "No problem. So, the kitchen. I looked at your drawings last night and I like the second one a lot."),
    ("s2", "The one with the oak fronts? I hoped you would say that. It is warmer, and it goes with the floor you already have."),
    ("s1", "Exactly. What I don't know is the worktop. Dark stone looks great in the picture, but the room only has one window."),
    ("s2", "Then take the light one. Twenty millimetres is enough, and you save about four hundred euros compared to thirty."),
    ("s3", "And it is easier to carry up the stairs, believe me."), ("s4", "Is that the one from the shop in the old town?"),
    ("s2", "No, from the quarry directly. I can ask them for a sample, that takes about a week."), ("s1", "Please do. And the sink?"),
    ("s3", "If we move it under the window we have to move the water too. I think the pipe runs along that wall anyway, but I want to look first."),
    ("s3", "If the pipe is where I think it is, we save two days."), ("s1", "When can you look?"), ("s3", "In the first week of January. Say, the eighth at the latest."),
    ("s2", "Good. I will finish the drawing on the same day, then you can order on the fifteenth."),
    ("s1", "And what does the whole thing cost now? The last number I have is from October."),
    ("s2", "Thirteen and a half thousand with the light stone. I would plan one thousand more, because old houses always have a surprise."),
    ("s1", "So fourteen and a half with everything. That works for me."), ("s4", "Does that include the oven?"),
    ("s2", "It does. Only the extractor is not in there. The old one may still fit, I measure it when I come by."),
    ("s1", "Induction or gas? I would like induction."), ("s3", "Me too, but your fuse box is from the eighties. An electrician should see it."),
]
segs, at = [], 1200
for n in range(2):
    for who, text in talk:
        d = 1400 + len(text) * 62
        segs.append({"id": f"g{len(segs) + 1}", "speakerId": who, "startMs": at, "endMs": at + d, "text": text, "final": True})
        at += d + (52000 if len(segs) % 3 == 0 else 700)
segs[8]["edited"] = True
write("meeting-transcript", {"segments": segs, "rev": 46, "removed": []})

live = [
    ("s2", "Okay, everybody is here. Let's start with the release."), ("s3", "The build is ready since yesterday. Two small bugs are open, both have a fix."),
    ("s1", "Can we ship on Monday then?"), ("s3", "Yes, if the tests are green on Friday evening."),
    ("s4", "I would like to have the release notes one day earlier. Last time it was a rush."), ("s1", "Fair. I send you a draft tomorrow."),
    ("s2", "Good. Next one: the new onboarding. Priya, you had numbers?"), ("s4", "I do. Seven out of ten people finish it now, it was five before."),
    ("s4", "Most of the others stop at the step with the calendar."), ("s3", "That step can come later. Nobody needs it on the first day."),
    ("s1", "I agree. Let's move it to the settings and show it after a week."), ("s2", "Who takes that?"), ("s3", "I do. It is a small change."),
    ("s2", "Perfect. Then there is only one point left, the budget for"),
]
lsegs, at = [], 4000
for i, (who, text) in enumerate(live):
    lsegs.append({"id": f"l{i + 1}", "speakerId": who, "startMs": at, "endMs": at + 5000, "text": text, "final": i < len(live) - 1})
    at += 52000
write("meeting-live", {"segments": lsegs, "rev": 14, "removed": []})


def event(id, title, inmin, mins, platform, people, **more):
    return {"id": id, "title": title, "start": t(-inmin), "end": t(-inmin - mins), "platform": platform, "url": "https://example.com/" + id,
            "calendar": more.pop("calendar", "Work"), "people": people, "plan": "", "auto": False, "botId": "bot_pip", "canJoin": True, **more}


write("meetings-upcoming", {"events": [
    event("ev1", "Stand-up", 24, 15, "meet", ["Anna Keller", "Sam Ortiz"], plan="send"),
    event("ev2", "Budget with Luca", 170, 45, "zoom", ["Luca Moretti"], canJoin=False, why="Zoom needs keys of your own. Add them in Settings › Meetings."),
    event("ev3", "Book club", 60 * 26, 90, "teams", ["Mira Lindqvist", "Tom Hale", "Eva", "Noor", "Jonas Weber"], calendar="Private", botId="bot_scout"),
    event("ev4", "Coaching", 60 * 50, 60, "cal", ["Dr. Reyes"], canJoin=False, why="Bots can't join Cal.com Video. Record it on the Mac."),
], "sources": [{"id": "dev_mac", "kind": "device", "name": "MacBook", "readAt": t(3)},
               {"id": "feed1", "kind": "feed", "name": "Family", "readAt": t(9)}]})

write("meeting-setup", {
    "settings": {"botId": "bot_pip", "joinName": "", "autoJoin": False, "autoJoinOnly": "with_others", "writeNotes": True, "notesStyle": "Short. Decisions first, then open questions.",
                 "language": "", "announce": "", "waitMinutes": 10, "backUpAudio": False, "offerOnMac": True, "allBotsRead": False},
    "joiner": {"state": "ready", "own": True, "version": "1.4.0", "message": "Ready", "hint": "", "canInstall": True, "command": "acorn meetings setup",
               "seats": {"total": 2, "busy": 1}, "platforms": {"meet": True, "teams": True, "zoom": False, "webex": True}},
    "transcriber": {"state": "ready", "message": "ElevenLabs Scribe"}, "cal": {"connected": False},
    "feeds": [{"id": "feed1", "kind": "feed", "name": "Family", "readAt": t(9)}], "storage": {"bytes": 412_300_000, "meetings": 9}})
print("meeting fixtures written")
