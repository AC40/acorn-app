"""How well quiet listening knows that the bot is meant.

    LAB_OPENROUTER_KEY_FILE=… python called_bench.py [--model typesafe/jev-1.13 | openai/gpt-6-luna | none]
"""
import argparse, asyncio, json, os, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]
import aiohttp  # noqa: E402
import called  # noqa: E402
from called_cases import C, F, G, H  # noqa: E402

CASES = [("Pac", *c) for c in C] + H + [("Pac", *f) for f in F]
MORE = [("Pac", *g) for g in G]
CASES += MORE

URL = "https://openrouter.ai/api"


async def main():
    p = argparse.ArgumentParser(); p.add_argument("--model", default="typesafe/jev-1.13"); a = p.parse_args()
    key = "" if a.model == "none" else open(os.environ["LAB_OPENROUTER_KEY_FILE"]).read().strip()
    times, odds, cost = [], {}, [0.0]
    async with aiohttp.ClientSession(headers={"Authorization": "Bearer " + key}) as http:
        async def ask(said, statement):
            t = time.monotonic()
            if a.model.startswith("typesafe/"):
                async with http.post(URL + "/alpha/decisions", json={"model": a.model, "state": said, "questions": {"q": {"type": "noul", "instructions": statement}}}) as r:
                    d = await r.json()
                    if r.status != 200: raise RuntimeError(d)
                    v = float(d["answers"]["q"]["noul"])
            else:
                async with http.post(URL + "/v1/chat/completions", json={"model": a.model, "max_tokens": 5, "temperature": 0, "reasoning": {"enabled": False}, "provider": {"sort": "latency"},
                        "messages": [{"role": "system", "content": "Is this statement true of the transcript? Answer only yes or no.\n" + statement}, {"role": "user", "content": said}]}) as r:
                    d = await r.json(); v = float("yes" in d["choices"][0]["message"]["content"].lower())
            cost[0] += (d.get("usage") or {}).get("cost") or 0
            times.append(time.monotonic() - t); odds[said.rsplit("user: ", 1)[1]] = v
            return v
        called.LATE = 10
        gate = asyncio.Semaphore(6)
        async def one(name, before, text):
            c = called.Called(name, ["Acorn"], None if a.model == "none" else ask)
            async with gate:
                if (name, before, text) in [m[:3] for m in MORE]: return await c.goes_on(text, before, False)
                return await (c.follows if before and before[-1].endswith("?") and before[-1].startswith(name + ": ") else c.meant)(text, before)
        got = await asyncio.gather(*(one(n, b, t) for n, b, t, _ in CASES))
    miss = [t for (_, b, t, w), g in zip(CASES, got) if w and not g]
    false = [t for (_, b, t, w), g in zip(CASES, got) if g and not w]
    for t in miss: print("MISSED ", odds.get(t), t)
    for t in false: print("BUTTED IN", odds.get(t), t)
    print("goes on:", " ".join(f"{odds.get(t, -1):.2f}{'+' if w else '-'}" for _, _, t, w in MORE))
    times.sort()
    print(json.dumps({"model": a.model, "right": len(CASES) - len(miss) - len(false), "of": len(CASES), "missed": len(miss), "butted_in": len(false), "asked": len(times),
                      "median": times and round(times[len(times) // 2], 2), "p90": times and round(times[int(len(times) * .9)], 2), "cost": round(cost[0], 5)}))
    print("odds yes:", sorted(odds.get(t, -1) for (_, b, t, w) in CASES if w)[:8], " no:", sorted(odds.get(t, -1) for (_, b, t, w) in CASES if not w)[-8:])

asyncio.run(main())
