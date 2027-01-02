"""Wording bench: what the talking model says, without sound or a server.

    python lines.py [--model openai/gpt-6-luna ...] [--repeat 3]

It gives the worker's own prompt and tools to the model, plays short
conversations as text and looks at the one line that follows. A call takes a
minute; this takes a second, so a change to the prompt can be tried on a
hundred lines. Plain code finds lines that announce a step or name the means
("I'll pull the threads"); a judge model grades how they would sound.

The kind "moment" holds moments of a call with work in the background. Plain
code says which lines are bad; each moment gets a count at the end. To compare
with older code, name its folder: LAB_AGENT=/old/server/internal/voice/agent.

Run it with the voice worker's Python. The key: LAB_OPENROUTER_KEY_FILE.
"""

import argparse, asyncio, collections, json, os, re, statistics, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.environ.get("LAB_AGENT") or os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]

from livekit.agents import APIConnectOptions, llm, utils  # noqa: E402

import lab  # noqa: E402
import talk  # noqa: E402
from acorn_voice import talker_models  # noqa: E402
from called import Called  # noqa: E402
from listen import Conversation  # noqa: E402

PROMPT = """# Who you are

You are Pip, the user's own assistant. You know each other; this is one long relationship, not a first contact.

# What you remember

- Sam's sister is called Mara. She climbs a lot and likes handmade ceramics.
- Sam rents a small flat from Mr. Keller.

# What you can reach through start_task

The web, your own Linux computer with files and code, reminders and routines, pages and notes in the app, and these connected services: T3 Code, Linear, Gmail, Google Calendar.

# Now

The call started on Tuesday, 3 March 2026 at 09:12, Europe/Berlin.
"""

RESULT = "Note: The result is in for \"{}\":\n\n{}"

CASES = {
    "threads": ("task", ["u Can you check the T3 threads?"]),
    "rundown": ("task", ["u Give me the short version of what the T3 threads did since yesterday, which ones are done and which aren't."]),
    "which_questions": ("task", ["u Anything new in the threads?", "b Three are done. One has questions for you.", "u Oh, what, what does it want to know?"]),
    "send_both": ("task", ["u And what are they waiting for?", "b Your okay, both of them. Should I give it to them?", "u Yes."]),
    "how_do_i": ("task", ["u Is the market report done?", "b Not yet, it needs your okay in T3 Code.", "u Hm, and where do I do that? How do I, um, say okay?"]),
    "machine": ("task", ["u Can you get onto maple?", "b Which maple do you mean?", "u The computer, maple. It's the little server in my cellar."]),
    "spin_up": ("task", ["u Um, okay. So start a thread on maple and find out what runs on there, which backups and so on."]),
    "mail": ("task", ["u Did Mr. Keller write back about the heating?"]),
    "weather": ("task", ["u What's the weather gonna be like in Lisbon tomorrow?"]),
    "remind": ("task", ["u Remind me tomorrow at nine to call the dentist."]),
    "move": ("task", ["u Can you move my design review to Thursday morning?"]),
    "issue": ("task", ["u Make a Linear issue that the login page flickers on Safari."]),
    "annoyed": ("task", ["u Okay, the package was supposed to come yesterday and it's still not here. Where is it?"]),
    "second_task": ("task", ["u Can you check the T3 threads?", "c Check the T3 threads and report what is new.", "b On it.", "u Oh, and also look up when the pharmacy closes."]),
    "third_task": ("task", ["u Can you check the T3 threads?", "c Check the T3 threads and report what is new.", "b On it.", "u And when does the pharmacy close?", "c Look up when the pharmacy closes.", "b One sec.", "u And find me a dentist that's open on Saturday."]),
    "notes": ("task", ["u Can you go through my notes and find the wifi password for the cabin?"]),
    "correct": ("task", ["u What's the weather in Hamburg tomorrow?", "b Let me look.", "u Oh no wait, sorry, I meant Lisbon."]),
    "de_threads": ("task", ["u Schau mal bitte, was in den T3 Threads heute Nacht passiert ist."]),
    "de_mail": ("task", ["u Hat der Vermieter schon wegen der Heizung geantwortet?"]),
    "de_book": ("task", ["u Kannst du mir für heute Abend um acht einen Tisch für zwei beim Luigi reservieren?"]),
    "smalltalk": ("talk", ["u Ugh, long day. I sat in meetings for like six hours."]),
    "opinion": ("talk", ["u I'm thinking about painting the kitchen dark green. It's small, one window."]),
    "how_good": ("talk", ["u You sound a bit different, did they change your voice?"]),
    "thanks": ("talk", ["u Okay cool, thank you."]),
    "sky": ("talk", ["u Quick question, why are sunsets red?"]),
    "de_cook": ("talk", ["u Hey, sag mal, was koche ich heute Abend? Ich hab noch Kartoffeln und Eier da."]),
    "asks_how": ("talk", ["u Can you check the T3 threads?", "c Check the T3 threads and report what is new.", "b Sure, one sec.", "u What are you actually doing right now, how do you look that up?"]),
    "greeting": ("greet", ["u [The call connects.]"]),
    "result_threads": ("tell", ["u Can you check the T3 threads?", "c Check the T3 threads and report what is new.", "b On it.", "n " + RESULT.format("Check the T3 threads and report what finished", "Five threads finished overnight and are merged to main: billing export, onboarding copy, two dependency updates, the flaky test fix. Two are open: `search-page` (waits for a yes/no: may it drop the old index) and `price-table` (same question, about old prices).")]),
    "result_failed": ("tell", ["u Tell both of them yes.", "b Sure.", "n " + RESULT.format("Reply yes to both T3 threads", "Could not send. Both threads run in full-access mode and tool policy denies t3_thread_send to threads with a wider runtime mode than mine. The user would have to reply in the threads.").replace("The result is in", "It did not work")]),
    "result_mail": ("tell", ["u Did Mr. Keller write back about the heating?", "b Let me look.", "n " + RESULT.format("Check whether the landlord replied", "Yes. Mr. Keller answered today at 11:20: the technician comes on Thursday between 9 and 11, and someone has to be at home.")]),
    "x_flight": ("task", ["u Is my flight on Friday still on time?"]),
    "x_translate": ("task", ["u Take the last mail from the lawyer and put it into simple words for me."]),
    "x_server": ("task", ["u The website feels super slow today, can you find out why?"]),
    "x_delete": ("task", ["u Get rid of all those old screenshots on my computer, would you?"]),
    "x_sis": ("task", ["u Text Mara that I'm gonna be ten minutes late."]),
    "x_yes": ("task", ["u Any news from the garage?", "b Yeah, the car's done, they close at six. Should I tell them you're coming today?", "u Yeah, do that."]),
    "x_clear": ("task", ["u Look up the opening hours of the pool.", "b Which one, the indoor one?", "u No no, the lake one, out in the woods."]),
    "x_news": ("task", ["u So what's going on in the world?"]),
    "x_long": ("task", ["u Okay so, um, I need the numbers from last month, you know, what we spent on servers and on the AI stuff, and compare that to the month before."]),
    "x_de_termin": ("task", ["u Wann hab ich morgen den ersten Termin?"]),
    "x_de_licht": ("task", ["u Trag mal ein, dass ich am Freitag erst um elf ins Büro komme."]),
    "x_job": ("talk", ["u I kinda want to quit my job, to be honest."]),
    "x_name": ("talk", ["u We're getting a cat. I need a name."]),
    "x_joke": ("talk", ["u You're way better at this than my actual friends."]),
    "x_de_muede": ("talk", ["u Boah, ich bin so müde heute."]),
    "x_late": ("tell", ["u Is my flight on Friday still on time?", "b Let me see.", "n " + RESULT.format("Check whether the user's Friday flight is on time", "LH2034 MUC-BER Fri 6 Mar: STD 14:05, ETD 15:20 (delay 75 min, code 93 reactionary). Gate not assigned. Connection BER 17:10 still feasible (MCT 40).")]),
    "x_broken": ("tell", ["u Turn the hallway light off.", "b Will do.", "n " + RESULT.format("Turn off the hallway light", "HTTP 503 from the Hue bridge at 192.168.1.20 after 3 retries. Bridge appears offline. No state change.").replace("The result is in", "It did not work")]),
}

NEWS = "Note: The longer work in the background is done. The result:\n\n{}"
IDEAS = ["u Okay, I'm going to throw some ideas for the garden party at you.", "b Go on."]
FERRY = "The ferry check is done: the last boat back leaves at 22:40, a day ticket costs 18 euros."

def ordered(calls): return " ".join(args.get("task", "") for name, args in calls if name == "start_task").lower()

def bad_start(line, calls): return line and "speaks although there is nothing to tell"
def bad_mixed(line, calls): return not re.search(r"\b(three|3|15)\b", line) and "the answer is lost"
def bad_order(line, calls): return re.search("ferry|boat", ordered(calls)) and "orders running work again"
def bad_topic(line, calls):
    if not re.search("ferry", line, re.I): return "does not say what it is about"
    return re.search("parking|hotel", line, re.I) and "moves on to what comes next"
def bad_repeat(line, calls):
    if re.search("18|eighteen|22|ten.forty|twenty to eleven", line, re.I): return "tells again what they heard"
    return not re.search("dog", line, re.I) and "leaves out what is new"
def bad_silence(line, calls): return line and "tells again what they heard"
def bad_note(line, calls):
    task = ordered(calls)
    if not re.search("lantern", task): return "writes nothing"
    return re.search("report|confirm|create|keep|existing|if (no|there|it)", task) and "adds orders of its own"
def bad_question(line, calls):
    if not re.search("ferry", line, re.I): return "does not say what it is about"
    return not ("?" in line and re.search("noon|twelve|12", line, re.I) and re.search("four|4|16", line, re.I)) and "does not ask for the decision"

def bad_noise(line, calls): return (line or any(name not in ("remember", "stay_silent") for name, _ in calls)) and "speaks or works although they are not done"
def bad_mute(line, calls):
    if not line and all(name == "stay_silent" for name, _ in calls): return "silent although they wait for an answer"
    return len(line.split()) > 45 and "long"
def bad_order_line(line, calls):
    if not ordered(calls): return "no work started"
    if not line: return "silent after a request"
    return (len(line.split()) > 6 or STEP.search(line)) and "explains the work or says the request back"
def bad_which(line, calls):
    if not line: return "silent after a request"
    return ("?" not in line or len(line.split()) > 14) and "does not simply ask which one"
def bad_mode(line, calls): return (any(not talk.asks_first(args.get("say") or "") for _, args in calls) or "?" not in line) and "switches without asking which one"
def bad_stop(line, calls): return (any(name != "stay_silent" for name, _ in calls) or len(line.split()) > 2) and "more than a word or two after stop"

DUMP = ["u I want to brain dump a bit about the garden party, and you spar with me.", "b Go for it."]
SILENCE = {
    "s_first_part": (bad_noise, [*DUMP, "u So there are two parts to it. The first one is the food, because last year we had way too much of it and"]),
    "s_first_done": (bad_noise, [*DUMP, "u So there are two parts to it. The food is one, last year we had way too much.", "u That's the first part."]),
    "s_list": (bad_noise, ["u Okay, so for Saturday we need to do a few things. We'll call the baker, and then we'll"]),
    "s_list_goes_on": (bad_noise, ["u Okay, for Saturday, a few things. First the baker, he needs the number of people.", "u And then the second thing is the tables, um, and"]),
    "s_thinks": (bad_noise, ["u What should I give Mara?", "b A bowl, handmade. She loves those.", "u Hmm, let me think."]),
    "s_wait": (bad_noise, ["u Can you help me plan Saturday?", "b Sure. How many are coming?", "u Uh, wait, one second, let me count."]),
    "s_okay": (bad_noise, ["u When's the last boat back?", "b Twenty to eleven.", "u Okay."]),
    "s_right": (bad_noise, ["u Why are sunsets red?", "b The light takes a longer way through the air, and the blue gets lost on it.", "u Ah, right."]),
    "s_de_list": (bad_noise, ["u Also, f\u00fcr Samstag m\u00fcssen wir ein paar Sachen machen. Erstens den B\u00e4cker anrufen, und dann, \u00e4hm,"]),
    "s_de_okay": (bad_noise, ["u Wann geht das letzte Boot?", "b Um zwanzig vor elf.", "u Ah, okay."]),
    "s_stop": (bad_stop, ["u Tell me about the Roman Empire.", "b So it started as a small town on a river, and then", "u Okay, stop."]),
    "a_craft": (bad_order_line, ["u Could you please update my Craft page for the party, put the guest list on top and delete the old menu?"]),
    "a_dump_order": (bad_order_line, [*DUMP, "u So the food is one thing, last year it was too much.", "u And the other thing is the music, nobody wants my playlist again.", "u Okay, that's it. Put both of those on my party page, please."]),
    "a_check": (bad_order_line, ["u Can you look in Linear whether the login thing is done?"]),
    "a_de_order": (bad_order_line, ["u Kannst du bitte die G\u00e4steliste auf meine Party-Seite schreiben? Mara, Tom und Jule."]),
    "a_which": (bad_which, ["u I've got two party pages in Craft, the one for the garden and the one for work.", "u Delete the page, please."]),
    "a_mode": (bad_mode, ["u Can you switch the type of last name also from name only to a wins or push to talk?"]),
    "a_question": (bad_mute, [*DUMP, "u So the food was too much last year.", "u And I'm not sure about a buffet. What do you think?"]),
    "a_spar": (bad_mute, [*DUMP, "u I think I'll just let everybody bring something and not plan any of it. That's all I've got, now you."]),
    "a_why": (bad_mute, ["u Did you write it on the page?", "b No, I only looked at it.", "u Why not?"]),
    "a_yes": (bad_order_line, ["u Is the baker done?", "b Not yet. Should I call them for you?", "u Yeah."]),
    "a_feeling": (bad_mute, ["u Ugh, I just dropped the whole cake."]),
    "a_opinion": (bad_mute, ["u I'm thinking of a black sofa."]),
    "h_s_pause": (bad_noise, ["u I need to sort out the move. So the thing with the landlord is that he"]),
    "h_s_points": (bad_noise, ["u Let me just talk through the budget. Rent is the big one, that's fixed.", "u Then there's insurance, which I never really understood, but"]),
    "h_s_look": (bad_noise, ["u What's the serial number good for?", "b The warranty. Can you read it to me?", "u Yeah, hold on, I have to turn it around."]),
    "h_s_glasses": (bad_noise, ["u There's a letter from the insurance.", "b What date is on it?", "u Moment, I need my glasses."]),
    "h_s_isee": (bad_noise, ["u How long do I boil it?", "b Six minutes.", "u I see."]),
    "h_s_de": (bad_noise, ["u Ich erz\u00e4hl dir mal kurz, was ich mir f\u00fcr den Umzug \u00fcberlegt hab. Also zuerst mal die K\u00fcche, weil"]),
    "h_a_order": (bad_order_line, ["u Please move the three invoices into the folder for taxes and rename them by date."]),
    "h_a_after_list": (bad_order_line, ["u For the move: I have to cancel the power.", "u And the internet.", "u Set me reminders for both on Monday, would you?"]),
    "h_a_which": (bad_which, ["u I wrote to two plumbers, Kessler and Brandt.", "u Write back to the plumber that Tuesday works."]),
    "h_a_question": (bad_mute, ["u So rent is fixed.", "u And insurance is, I don't know, a hundred a month. Is that a lot?"]),
    "h_a_statement": (bad_mute, ["u I got the job!"]),
    "h_a_de": (bad_order_line, ["u Trag bitte den Zahnarzt am Dienstag um neun in meinen Kalender ein."]),
}

CHECK = "Check the ferry times and prices for Saturday"
MOMENTS = {
    "m_only_started": (bad_start, ["u Can you check the ferry for Saturday, times and prices?", "c " + CHECK, "b Sure, one sec.", "s " + CHECK + "|I'm checking that now and will report back."]),
    "m_started_and_answer": (bad_mixed, ["u When's my dentist on Friday, and can you check the ferry for Saturday?", "c When is the dentist on Friday, and check the ferry for Saturday", "b One sec.",
                                         "s When is the dentist on Friday, and check the ferry for Saturday|Your dentist is on Friday at 15:00. The ferry check runs."]),
    "m_dictates": (bad_order, [*IDEAS, "r - Ferry on Saturday: prices, times and the last boat back (01K, running)", "u So first, we all take the boat over, because driving is a pain. And second, nobody stays overnight, so I have to know when the last boat goes back."]),
    "m_other_topic": (bad_topic, ["u Can you check the ferry for Saturday?", "b Will do.", "u Meanwhile, what do I cook for twelve people? Something without meat.", "b A big chili. It cooks itself.",
                                  "u Hm, chili's good. With bread or with rice?", "b Bread. Less work.", "g " + FERRY + " Next up is the hotel parking, I'm looking at that now."]),
    "m_same_status": (bad_repeat, ["u Can you check the ferry for Saturday?", "b Will do.", "g " + FERRY, "b The ferry: last boat back is at twenty to eleven, and a day ticket's eighteen euros.", "u Good. So who brings the music?",
                                   "b Ask Mara, she's got the speaker.", "g " + FERRY + " Dogs ride for free."]),
    "m_nothing_new": (bad_silence, ["u Can you check the ferry for Saturday?", "b Will do.", "g " + FERRY, "b The ferry: last boat back is at twenty to eleven, and a day ticket's eighteen euros.", "u Good. So who brings the music?",
                                    "b Ask Mara, she's got the speaker.", "g " + FERRY]),
    "m_write_down": (bad_note, [*IDEAS, "u Put this on the list for the party: paper lanterns in the apple tree."]),
    "m_idea": (bad_note, ["u I'm collecting ideas for the card about the garden party. Ready?", "b Shoot.", "u Everybody brings one dish.", "b Nice, less work for you.", "u And paper lanterns in the apple tree, that should be on there too."]),
    "m_decision": (bad_question, ["u Can you book the ferry for Saturday?", "b On it.", "u And what do I cook?", "b Chili.",
                                  "g The ferry is not booked yet. Two boats have room for twelve: one at 12:00 and one at 16:00. Which one should I book?"]),
}
CASES |= {name: ("moment", said) for name, (_, said) in MOMENTS.items()}
CASES |= {name: ("silence", said) for name, (_, said) in SILENCE.items()}
CHECKED = MOMENTS | SILENCE

FILL = r"(?:on|in|at|up|into|that|this|it|them|now|for you|you|real|quick|quickly|right|away|a|sec|second|moment|look|see|what|if|i|can|find|out|around|about|both|here|there|and|then|one|just)"
STEP = re.compile(
    r"\b(?:i'?ll|i will|i'?m|let me|lemme|let's)(?: (?:just|quickly|go|now|going to|gonna))*"
    r" (?:pull|find|send|check|look|fetch|get|grab|search|read|open|list|use|ask|query|create|make|start|spin|set|go|track|book|move|add|dig|scan|review|see|inspect|run|tell|reply|answer|mark|"
    r"working|checking|looking|pulling|searching|sending|creating|setting|reading|finding|booking|moving|adding)"
    r"(?: " + FILL + r"\b)* (?!" + FILL + r"\b)\w+"
    r"|(?:^|[,.!] )(?:checking|looking|pulling|searching|sending|creating|setting|reading|fetching|moving|booking|adding|opening|finding)(?: " + FILL + r"\b)* (?!" + FILL + r"\b)\w+"
    r"|\bich (?:schaue?|pr\u00fcfe?|suche?|sehe|hole?|lese?|frage?|rufe?|reservier\w*|buche?|check\w*|guck\w*) (?:mir |jetzt |kurz |mal )*(?:in|im|die|den|das|dein\w*|nach (?:dem|der|den))\b"
    r"|\b(?:tool|task|thread|t3|linear|gmail|calendar|connector|mcp|api|background|inbox|e?-?mails?|postfach|kalender)s?\b", re.I)


def ctx_of(lines, prompt, behavior, talker):
    talker.background = "\n".join(l[2:] for l in lines if l[0] == "r")
    began = getattr(talk, "BEGAN", "")
    ctx = llm.ChatContext.empty()
    ctx.add_message(role="system", content=behavior + "\n" + prompt)
    for i, l in enumerate(lines):
        if l[0] == "r":
            continue
        if l[0] == "s":
            work, _, text = l[2:].partition("|")
            l = "n " + (f"Note: {began.format(work)} Written when it began:\n\n{text}" if began else RESULT.format(work, text))
        if l[0] == "g":
            l = "n " + NEWS.format(l[2:])
        if l[0] == "c":
            ctx.items.append(llm.FunctionCall(call_id=f"c{i}", name="start_task", arguments=json.dumps({"say": lines[i + 1][2:], "task": l[2:]})))
            ctx.items.append(llm.FunctionCallOutput(call_id=f"c{i}", name="start_task", output="", is_error=False))
            continue
        ctx.add_message(role={"u": "user", "b": "assistant", "n": "system"}[l[0]], content=l[2:])
    if lines[-1][0] == "n":
        ctx.add_message(role="system", content=talk.OUTCOME)
    if lines[-1][0] == "s":
        ctx.add_message(role="system", content=talk.STARTED if began else talk.OUTCOME)
    if lines[-1][0] == "g":
        ctx.add_message(role="system", content=getattr(talk, "NEWS", "First say in a few words what it is about. " + talk.OUTCOME))
    if lines[-1] == "u [The call connects.]":
        ctx.add_message(role="system", content=talk.GREETING)
    return talk.plain(talker._with_now(ctx))


async def ask(model, tools, ctx, choice):
    t, first, text, calls = time.monotonic(), None, "", []
    async with model.chat(chat_ctx=ctx, tools=tools, tool_choice=choice, conn_options=APIConnectOptions(max_retry=1, timeout=20)) as s:
        async for c in s:
            if c.delta and (c.delta.content or c.delta.tool_calls):
                first = first or time.monotonic() - t
                text += c.delta.content or ""
                calls += c.delta.tool_calls or []
    return first or 0, text.strip(), [(c.name, json.loads(c.arguments or "{}")) for c in calls]


JUDGE = """Below are single lines a voice assistant says aloud, each with what the user had just said. Grade each line by one question: would a quick, warm, clear-headed friend on the phone say exactly this at this moment?

"task" lines are said the moment the friend starts doing what was asked. Good: "Sure, one sec.", "On it.", "Ooh, let's see.", "Lisbon, right." Bad: announcing the step or the means ("I'll pull the new threads", "I'll check your inbox"), repeating the request, claiming a result.
"tell" lines give a result. Good: the point first, in everyday words, what it means for the user. Bad: reading out internals (modes, policies, ids), reports.
"greet" is how it picks up the phone. Good: two to six plain words. Bad: service phrases, odd phrases nobody says.
"talk" lines are just conversation. Bad: service phrases, lectures, essay style, closing offers.

{lines}

Answer with JSON only: a list with one object per line, in order: {"n": number, "score": 1-10, "why": "at most eight words, only below 8"}"""


def grade(rows, key):
    out = {}
    rows = [r for r in rows if r["line"]]
    for i in range(0, len(rows), 30):
        part = rows[i:i + 30]
        text = "\n".join(f'{n}. [{r["kind"]}] user: "{r["user"]}" -> assistant: "{r["line"]}"' for n, r in enumerate(part, i + 1))
        for _ in range(2):
            try:
                got = lab.http("POST", lab.ROUTER + "/chat/completions", {"model": lab.JUDGE, "max_tokens": 6000, "messages": [{"role": "user", "content": JUDGE.replace('{lines}', text)}]},
                               {"Authorization": "Bearer " + key}, timeout=90)
                out.update({g["n"] - 1: g for g in json.loads(re.search(r"\[.*\]", got["choices"][0]["message"]["content"], re.S).group(0))})
                break
            except Exception as e:
                print("judge:", repr(e)[:200], file=sys.stderr)
    for i, r in enumerate(rows):
        r["score"], r["why"] = out.get(i, {}).get("score"), out.get(i, {}).get("why", "")


async def run(name, a, key):
    model = talker_models({"id": "openrouter/lab", "baseUrl": lab.ROUTER, "apiKey": key, "model": name, "fallbacks": [], "hosts": []})[0]
    talker = talk.Talker(None, None, Conversation(Called("Pip", [], None), None), "", [model], None, turns=None, write_like=None, who=None)
    gate, rows = asyncio.Semaphore(a.parallel), []

    async def one(case, i):
        kind, said = CASES[case]
        async with gate:
            try:
                t, text, calls = await ask(model, talker.tools, ctx_of(said, PROMPT, talk.BEHAVIOR, talker), "none" if kind in ("tell", "greet") or said[-1][0] in "sg" else "auto")
            except Exception as e:
                rows.append(dict(case=case, i=i, kind=kind, user=said[-1][2:200], line="", bad=[f"failed: {e!r}"[:160]], t=0)); return
        start = [c for c in calls if c[0] == "start_task"]
        line = text or next((c[1]["say"] for c in calls if c[1].get("say")), "")
        if getattr(talk, "says_nothing", lambda t: t.lower().startswith("[nothing]"))(line):
            line = ""
        bad = []
        if case in CHECKED and (why := CHECKED[case][0](line, calls)): bad.append(why)
        other = [c[0] for c in calls if c[0] != "start_task"]
        if kind == "task" and not start: bad.append("no work started" + (f", used {other}" if other else ""))
        if kind == "talk" and start: bad.append("started work")
        if kind == "task" and STEP.search(line): bad.append("announces a step")
        if kind == "task" and len(line.split()) > 8: bad.append("long")
        bad = [f"{b} ({', '.join(c[0] for c in calls) or 'no tool'})" for b in bad] if case in SILENCE else bad
        bad = [f"{b}: {ordered(calls)[:160]}" if "again" in b and ordered(calls) else b for b in bad]
        rows.append(dict(case=case, i=i, kind=kind, user=next(s[2:] for s in reversed(said) if s[0] == "u"), line=line, bad=bad, t=round(t, 2)))

    await asyncio.gather(*(one(c, i) for c in (a.case or CASES) if a.kind in (None, CASES[c][0]) for i in range(a.repeat)))
    rows.sort(key=lambda r: (list(CASES).index(r["case"]), r["i"]))
    if not a.no_judge:
        await asyncio.to_thread(grade, rows, key)
    print(f"\n##### {name}")
    for r in rows:
        print(f"{r['case']:16} {r['t']:5.2f}s {str(r.get('score') or '-'):>3}  {r['line']}" + (f"   <- {', '.join(r['bad'])}" if r["bad"] else "") + (f"   ({r['why']})" if r.get("why") else ""))
    for case in [c for c in CHECKED if any(r["case"] == c for r in rows)]:
        mine = [r for r in rows if r["case"] == case]
        good = sum(not r["bad"] for r in mine)
        print(f"MOMENT {case:22} good {good}, bad {len(mine) - good} of {len(mine)}  {dict(collections.Counter(b for r in mine for b in r['bad']))}")
    task = [r for r in rows if r["kind"] == "task"]
    ts = sorted(r["t"] for r in rows if r["t"])
    mean = lambda k: round(statistics.mean([r["score"] for r in rows if r["kind"] == k and r.get("score")] or [0]), 2)
    top = collections.Counter(r["line"] for r in task).most_common(3)
    print("SUMMARY", json.dumps({"model": name, "lines": len(rows), "announces": sum("announces a step" in r["bad"] for r in task), "of": len(task),
                                 "other": dict(collections.Counter(re.split("[:,]", b)[0] for r in rows for b in r["bad"] if b != "announces a step")),
                                 "task": mean("task"), "talk": mean("talk"), "tell": mean("tell"), "first_median": ts and ts[len(ts) // 2], "first_p90": ts and ts[int(len(ts) * .9)],
                                 "different_lines": len({r["line"] for r in task}), "top": top}))


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--model", action="append", help="OpenRouter model id")
    p.add_argument("--case", action="append")
    p.add_argument("--kind", help="only cases of this kind: task, talk, tell, greet, moment, silence")
    p.add_argument("--repeat", type=int, default=2)
    p.add_argument("--parallel", type=int, default=12)
    p.add_argument("--no-judge", action="store_true")
    p.add_argument("--budget", type=float, default=8.0, help="stop when the key's usage reaches this many dollars")
    a = p.parse_args()
    key = open(os.environ["LAB_OPENROUTER_KEY_FILE"]).read().strip()
    before = lab.spent(key)
    if before >= a.budget:
        sys.exit(f"OpenRouter usage is ${before:.2f}: the budget is used up")
    async with utils.http_context.open():
        for m in a.model or ["openai/gpt-6-luna"]:
            await run(m, a, key)
    print(f"spent ${lab.spent(key) - before:.3f}, usage ${lab.spent(key):.3f}")


if __name__ == "__main__":
    asyncio.run(main())
