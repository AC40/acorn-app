"""How well the bot knows, in an open conversation, that a line is for it.

    LAB_OPENROUTER_KEY_FILE=… python open_bench.py [--held] [--repeat 2]
"""
import argparse, asyncio, json, os, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]
import aiohttp  # noqa: E402
import called  # noqa: E402
from called_cases import F, G  # noqa: E402
from open_cases import K, K2  # noqa: E402

# What called_cases.py asks about questions and pauses also comes up here.
OLD = [([("P" + b[5:]) if b.startswith("Pac: ") else ">" + b[6:] for b in before], t, w) for before, t, w in F + G]
WHO = {">": called.TO_IT.format(name="Pac"), "<": called.TO_OTHERS, "P": "Pac"}


async def main():
    called.PATIENT = 10
    p = argparse.ArgumentParser(); p.add_argument("--held", action="store_true"); p.add_argument("--repeat", type=int, default=1); a = p.parse_args()
    cases = ([("held", *k) for k in K2] if a.held else [("open", *k) for k in K] + [("old", *k) for k in OLD]) * a.repeat
    times, cost = [], [0.0]
    async with aiohttp.ClientSession() as http:
        real = called.jev(http, {"model": "typesafe/jev-1.14", "url": "https://openrouter.ai/api/alpha/decisions", "apiKey": open(os.environ["LAB_OPENROUTER_KEY_FILE"]).read().strip()})
        gate = asyncio.Semaphore(8)

        async def one(kind, before, text, want):
            async with gate:
                t = time.monotonic()
                c = called.Called("Pac", ["Acorn"], real)
                odds = await c.still(text, [f"{WHO[b[0]]}: {b[1:]}" for b in before])
                times.append(time.monotonic() - t)
                return kind, before, text, want, odds
        got = await asyncio.gather(*(one(*c) for c in cases))
    got = [g for g in got if g[3] != "?"]
    bad = [g for g in got if (g[4] >= called.STILL) != g[3]]
    for kind, before, text, want, odds in sorted(bad, key=lambda g: g[4]):
        print("BUTTED IN" if not want else "MISSED   ", f"{odds:.2f}", kind, "|", before[-1][:50], "|", text)
    away = sum(1 for g in got if g[3] and g[4] < called.AWAY); clear = sum(1 for g in got if not g[3] and g[4] < called.AWAY)
    times.sort()
    print(json.dumps({"right": len(got) - len(bad), "of": len(got), "butted_in": sum(not b[3] for b in bad), "missed": sum(b[3] for b in bad),
                      "clearly for others": f"{clear} of {sum(not g[3] for g in got)}", "wrongly so": away, "median": round(times[len(times) // 2], 2), "p90": round(times[int(len(times) * .9)], 2)}))

asyncio.run(main())
