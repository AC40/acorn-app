"""How well quiet listening knows that the bot is meant.

    LAB_OPENROUTER_KEY_FILE=… python called_bench.py [--model typesafe/jev-1.13 | openai/gpt-6-luna | none]
"""
import argparse, asyncio, json, os, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]
import aiohttp  # noqa: E402
import called  # noqa: E402
import lab  # noqa: E402
from called_cases import C, H  # noqa: E402

CASES = [("Pac", *c) for c in C] + H


async def main():
    p = argparse.ArgumentParser(); p.add_argument("--model", default="typesafe/jev-1.14"); a = p.parse_args()
    key = "" if a.model == "none" else open(os.environ["LAB_OPENROUTER_KEY_FILE"]).read().strip()
    times, odds = [], {}
    async with aiohttp.ClientSession() as http:
        jev = called.jev(http, {"model": a.model, "url": lab.ROUTER.replace("/v1", "/alpha/decisions"), "apiKey": key})

        async def chat(said, statement):
            async with http.post(lab.ROUTER + "/chat/completions", headers={"Authorization": "Bearer " + key},
                    json={"model": a.model, "max_tokens": 5, "temperature": 0, "reasoning": {"enabled": False}, "provider": {"sort": "latency"},
                    "messages": [{"role": "system", "content": "Is this statement true of the transcript? Answer only yes or no.\n" + statement}, {"role": "user", "content": said}]}) as r:
                return [float("yes" in (await r.json())["choices"][0]["message"]["content"].lower())]

        async def ask(said, statement):
            t = time.monotonic()
            got = await (jev if a.model.startswith("typesafe/") else chat)(said, statement)
            times.append(time.monotonic() - t); odds[said.rsplit("user: ", 1)[1]] = got[0]
            return got
        called.LATE = 10
        gate = asyncio.Semaphore(6)
        async def one(name, before, text):
            c = called.Called(name, ["Acorn"], None if a.model == "none" else ask)
            async with gate:
                return await c.meant(text, [b.replace("user: ", called.TO_OTHERS + ": ", 1) for b in before])
        got = await asyncio.gather(*(one(n, b, t) for n, b, t, _ in CASES))
    miss = [t for (_, b, t, w), g in zip(CASES, got) if w and not g]
    false = [t for (_, b, t, w), g in zip(CASES, got) if g and not w]
    for t in miss: print("MISSED ", odds.get(t), t)
    for t in false: print("BUTTED IN", odds.get(t), t)
    times.sort()
    print(json.dumps({"model": a.model, "right": len(CASES) - len(miss) - len(false), "of": len(CASES), "missed": len(miss), "butted_in": len(false), "asked": len(times),
                      "median": times and round(times[len(times) // 2], 2), "p90": times and round(times[int(len(times) * .9)], 2)}))
    print("odds yes:", sorted(odds.get(t, -1) for (_, b, t, w) in CASES if w)[:8], " no:", sorted(odds.get(t, -1) for (_, b, t, w) in CASES if not w)[-8:])

asyncio.run(main())
