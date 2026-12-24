"""What the bot still knows of a long talk it only overheard.

    LAB_OPENROUTER_KEY_FILE=… python memory_bench.py [--talk FILE] [--repeat 2] [--only "half hour"]

A model writes the talk of a family over two and a half hours once, from the
outline below, into --talk (keep the file to compare). Then the bot is called
after half an hour, and at the end, when the beginning is already forgotten.
Prints each answer, how long the first word took, and what the answers cost.
"""
import argparse, asyncio, json, os, re, sys, tempfile, time, urllib.error, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]
from livekit.agents import llm  # noqa: E402
from livekit.plugins import openai  # noqa: E402
from called import Called  # noqa: E402
from talk import Talker  # noqa: E402

KEY = open(os.environ["LAB_OPENROUTER_KEY_FILE"]).read().strip()
URL = "https://openrouter.ai/api/v1"
MINUTES = 15  # of each part
CHARS = 900  # a minute of talk

# Ten parts; the facts are what the questions ask for.
OUTLINE = [
    "They unpack the shopping. The oat milk was forgotten. Nora tells that her boss Tobias moved the presentation to the 14th.",
    "They plan the summer trip. They first want Croatia, then decide on Sweden, by train, in the second week of July. Budget: 1,800 euros. Ben will book the cabin.",
    "The washing machine leaks. They guess it is the door seal. A repair costs about 90 euros; they will try to clean it first.",
    "Their son Emil struggles with maths. They agree on a tutor on Wednesdays at five. His teacher is called Mrs. Albrecht.",
    "They argue in a friendly way about a dog. Nora wants one, Ben does not. They agree to talk about it again after the holidays.",
    "Grandma Hilde turns 80 on the 3rd of March. The party will be at the Rowing Club, with about 40 guests. Nora makes the cake, lemon.",
    "Ben's job: he got an offer from a company in Leipzig, 15 percent more pay, but he would have to travel two days a week. He has to answer by Friday.",
    "They cook lentil soup and it is too salty; they add potatoes. They talk about a film with a lighthouse that they both disliked.",
    "The neighbour Mr. Osman wants to share the cost of a new fence: 600 euros for each. They say yes, but only if it is wood.",
    "They look for the car keys, which are in Emil's rain jacket. Then they plan tomorrow: Ben takes the car to the garage at 8:30.",
]
HALF = [  # asked after 30 minutes; what a right answer has (all of one group)
    ("Pac, what happened in the last half hour? Catch me up.", ["sweden|schweden", "presentation|14|shopping|milk|grocer"]),
    ("Pac, how much did we want to spend on the trip?", ["eighteen hundred|1,?800|one thousand eight"]),
    ("Pac, who books the place, and when are we going?", ["ben|you", "july"]),
    ("Pac, what did we say about the car insurance?", ["didn.t|nothing|not |no |never|haven.t|don.t"]),
    ("Pac, was haben wir für den Sommer beschlossen?", ["schweden", "juli"]),
]
END = [  # after 150 minutes, the first ones are gone
    ("Pac, sum up what we talked about this evening.", ["quarter|start|beginning|first|gone|missed|fifteen"]),
    ("Pac, what was the very first thing we talked about today?", ["quarter|start|beginning|first|gone|missed|fifteen|only"]),
    ("Pac, what happened in the last half hour?", ["fence|osman", "key|garage|car"]),
    ("Pac, what did we just decide about tomorrow?", ["ben|you", "eight.thirty|half past eight|8:30"]),
    ("Pac, by when does Ben have to answer that company?", ["friday"]),
    ("Pac, when is grandma's party and who bakes?", ["march|third|3rd", "nora|you"]),
    ("Pac, which day was Nora's presentation moved to?", ["don.t|only|didn.t|not |gone"]),
]


def http(path, body=None):
    r = urllib.request.Request(URL + path, json.dumps(body).encode() if body else None, {"Authorization": "Bearer " + KEY, "Content-Type": "application/json"})
    try:
        return json.load(urllib.request.urlopen(r, timeout=60))
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"{path}: {e.code} {e.read()[:300]!r}") from None


def spent():
    return http("/key")["data"]["usage"]


def write(part):
    ask = (f"Write the word-for-word transcript of {MINUTES} minutes of relaxed talk at home between Nora and Ben (their son Emil comes in now and then), as speech recognition would write it. "
           f"What happens: {part} They also wander off to small everyday things, but bring in no other dates, prices or decisions, and nothing that contradicts this. "
           f"One utterance per line, without names of speakers, no stage directions, no headings. Write as much as you can, do not wrap up early.")
    text = ""
    while len(text) < MINUTES * CHARS * 0.95:  # in short pieces: a long answer takes minutes
        more = f"\n\nThe talk so far ends like this. Go on right there, without repeating or ending it; if all of the above has come up, only small everyday things now:\n{text[-1500:]}" if text else ""
        out = http("/chat/completions", {"model": "openai/gpt-6-luna", "messages": [{"role": "user", "content": ask + more}], "max_tokens": 1500,
                                         "reasoning": {"enabled": False}})["choices"][0]["message"]["content"]
        text += (out or "").strip() + "\n"
    return [x.strip() for x in text[:MINUTES * CHARS].splitlines() if x.strip()]


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--talk", default=os.path.join(tempfile.gettempdir(), "acorn-long-talk.json")); p.add_argument("--repeat", type=int, default=2)
    p.add_argument("--only", default="", help="questions with this text")
    p.add_argument("--budget", type=float, default=8.0)
    a = p.parse_args()
    before = spent()
    if before > a.budget:
        sys.exit(f"the key has used ${before:.2f}, more than --budget")
    if not os.path.exists(a.talk):
        parts = await asyncio.gather(*(asyncio.to_thread(write, o) for o in OUTLINE))
        json.dump(parts, open(a.talk, "w"), indent=1)
        await asyncio.sleep(5)
        print(f"wrote {a.talk}: ${spent() - before:.3f}")
    parts, before = json.load(open(a.talk)), spent()
    times: dict[str, list[float]] = {}
    gate, bad = asyncio.Semaphore(6), 0

    async def ask(what, n, question, want):
        async with gate:
            how = {"extra_body": {"reasoning": {"enabled": False}, "provider": {"sort": "latency"}}}
            t = Talker(None, None, "You are Pac, the assistant of Nora and Ben.", [openai.LLM(model="openai/gpt-6-luna", base_url=URL, api_key=KEY, max_completion_tokens=400, temperature=0.7, **how)])
            t.called, t.quiet = Called("Pac", [], object()), True
            now = time.time()
            for i, part in enumerate(parts[:n]):
                at = now - (n - i) * MINUTES * 60
                for j, line in enumerate(part):
                    t._overhear(line)
                    t.overheard[-1].created_at = at + j * MINUTES * 60 / len(part)
                    if not i + j:
                        t._first = at
            ctx = llm.ChatContext.empty()
            ctx.add_message(role="system", content=t.instructions, created_at=now - 1e5)
            ctx.add_message(role="user", content=question, created_at=now)
            start, first, said, tools = time.monotonic(), 0.0, "", []
            async for c in t.llm_node(ctx, t.tools, type("S", (), {"tool_choice": "auto"})()):
                if c.delta and (c.delta.content or c.delta.tool_calls):
                    first = first or time.monotonic() - start
                    said += c.delta.content or ""
                    tools += [f"{x.name}({x.arguments})" for x in c.delta.tool_calls or []]
            times.setdefault(what, []).append(first)
            ok = not tools and all(re.search(w, said, re.I) for w in want)
            ok = ok and not (what == "after 150 min" and re.search(r"minute \d|minute (?!of)[a-z]*teen", said))
            ok = ok and not ("last half hour" in question and what == "after 150 min" and re.search("hilde|leipzig|grandma", said, re.I))
            return what, question, ok, f"{first:.2f}s", said.strip(), tools

    jobs = [("after 30 min", 2, *q) for q in HALF] + [("after 150 min", len(parts), *q) for q in END]
    jobs = [j for j in jobs if a.only in j[2]]
    for r in await asyncio.gather(*(ask(*j) for j in jobs for _ in range(a.repeat))):
        bad += not r[2]
        print("ok   " if r[2] else "LOOK ", r[0], "|", r[1], "|", r[3], "|", r[4], *r[5])
    await asyncio.sleep(8)  # the bill comes a little later
    print(json.dumps({"answers": len(jobs) * a.repeat, "to look at": bad, "first word": {k: sorted(round(x, 2) for x in v)[len(v) // 2] for k, v in times.items()},
                      "characters": {"30 min": sum(map(len, sum(parts[:2], []))), "150 min": sum(map(len, sum(parts, [])))},
                      "cost of all answers": round(spent() - before, 4), "used": round(spent(), 3)}))


asyncio.run(main())
