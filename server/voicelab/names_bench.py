"""How live recognition writes a bot's name, and whether the bot still knows it.

    LAB_ELEVENLABS_KEY_FILE=… python names_bench.py [--names Pac,Acorn] [--out heard.json]

Piper speaks lines with the name (English, British, German); ElevenLabs Scribe
writes them down with the same settings as in a call. Costs only recognition:
about 5 minutes of sound for four names.
"""
import argparse, asyncio, json, os, sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
sys.path[:0] = [os.path.join(HERE, "..", "internal", "voice", "agent"), HERE]
import aiohttp  # noqa: E402
import numpy as np  # noqa: E402
from livekit import rtc  # noqa: E402
from livekit.agents import stt as agents_stt  # noqa: E402
from livekit.plugins import elevenlabs  # noqa: E402

import lab  # noqa: E402
from called import Names  # noqa: E402

RATE = lab.RATE
EN = ["{n}, what do you think?", "{n}?", "Hey {n}, are you there?", "So we could also take the train. {n}, how long does that take?", "What do you say, {n}?",
      "{n}, put milk on the list.", "I told {n} about it yesterday."]
DE = ["{n}, was meinst du?", "{n}?", "Hey {n}, bist du da?", "Wir könnten auch den Zug nehmen. {n}, wie lange dauert das?", "Was sagst du dazu, {n}?",
      "{n}, was ziehe ich da am besten an?", "Das habe ich {n} gestern schon gesagt."]
VOICES = {"en": EN, "other": EN, "de": DE}


async def hear(http, key, name, voice, lines):
    stt = elevenlabs.STT(api_key=key, model="scribe_v3_live", commit_strategy="manual", tag_audio_events=False,
                         keyterms=list(dict.fromkeys(["Acorn", name])), enable_logging=False, http_session=http)
    out = []
    async with stt.stream() as s:
        async def push(pcm):
            for i in range(0, len(pcm), RATE // 20):
                part = pcm[i:i + RATE // 20]
                s.push_frame(rtc.AudioFrame(part.tobytes(), RATE, 1, len(part)))
                await asyncio.sleep(0.02)  # 2.5 times as fast as speech
        for line in lines:
            text = line.format(n=name)
            await push(np.concatenate([np.zeros(RATE // 3, np.int16), lab.speech(key, text, voice), np.zeros(RATE // 2, np.int16)]))
            s.flush()
            got = ""
            try:
                async with asyncio.timeout(6):
                    async for ev in s:
                        if ev.type == agents_stt.SpeechEventType.FINAL_TRANSCRIPT and ev.alternatives[0].text.strip():
                            got = ev.alternatives[0].text.strip()
                            break
            except TimeoutError:
                pass
            out.append((name, voice, text, got))
    return out


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--names", default="Pac,Acorn"); p.add_argument("--out"); p.add_argument("--again", help="a file from --out: no recognition, only the check")
    a = p.parse_args()
    if a.again:
        rows = json.load(open(a.again))
    else:
        lab.FREE = True
        key = open(os.environ["LAB_ELEVENLABS_KEY_FILE"]).read().strip()
        gate = asyncio.Semaphore(4)
        async with aiohttp.ClientSession() as http:
            async def one(n, v):
                async with gate:
                    return await hear(http, key, n, v, VOICES[v])
            parts = await asyncio.gather(*[one(n, v) for n in a.names.split(",") for v in VOICES], return_exceptions=True)
        rows = []
        for r in parts:
            if isinstance(r, BaseException): print("failed:", type(r).__name__, str(r)[:200])
            else: rows += r
        if a.out: json.dump(rows, open(a.out, "w"), ensure_ascii=False, indent=0)
    missed = 0
    for name, voice, said, got in rows:
        ok = bool(Names([name, "Acorn"]).find(got)); missed += not ok
        if not ok or name.lower() not in got.lower():
            print("ok    " if ok else "MISSED", voice.ljust(5), said, "->", got or "(nothing)")
    print(f"{len(rows) - missed} of {len(rows)} names found")

asyncio.run(main())
