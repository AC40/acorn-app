"""A free stand-in for ElevenLabs, for lab runs that cost no credits.

It speaks the two WebSocket protocols the voice worker uses and answers as
fast as the real service did (measured 2026-12-22). Hearing: it knows what
the caller says and when, and returns the words spoken so far; it does not
test how well speech is recognised. Speaking: a hum with the length the text
would take, so talking over the bot works like in a real call.
"""

import asyncio, base64, json

import numpy as np
from aiohttp import web

FINAL = 0.20  # commit -> final words
PARTIAL = 0.35  # word spoken -> it is in a partial
VOICE = 0.12  # text -> first audio
CHARS_PER_S = 15.0


class StandIn:
    def __init__(self):
        self.calls = {}  # bot name -> Call

    async def start(self, port):
        app = web.Application()
        app.router.add_get("/v1/speech-to-text/realtime", self.hear)
        app.router.add_get("/v1/text-to-speech/{voice}/multi-stream-input", self.speak)
        app.router.add_get("/v1/text-to-speech/{voice}", self.speak)
        self.runner = web.AppRunner(app, access_log=None)
        await self.runner.setup()
        await web.TCPSite(self.runner, "127.0.0.1", port).start()

    async def hear(self, req):
        ws = web.WebSocketResponse(); await ws.prepare(req)
        call = next((self.calls[k] for k in req.query.getall("keyterms", []) if k in self.calls), None)
        loop, done, last = asyncio.get_running_loop(), 0, ""
        lang = "de" if call and call.voice == "de" else "en"
        await ws.send_json({"message_type": "session_started", "session_id": "lab"})

        def words(until):
            return [w for t, w in call.words() if t <= until] if call else []

        async def partials():
            nonlocal last
            while not ws.closed:
                await asyncio.sleep(0.15)
                text = " ".join(words(call.now() - PARTIAL)[done:]) if call else ""
                if text and text != last:
                    last = text
                    await ws.send_json({"message_type": "partial_transcript", "text": text, "language_code": lang})

        async def final():
            nonlocal done, last
            asked = call.now() if call else 0
            await asyncio.sleep(FINAL)
            all_ = words(asked)
            text, done, last = " ".join(all_[done:]), max(done, len(all_)), ""
            for kind in ("committed_transcript", "committed_transcript_with_timestamps"):
                if not ws.closed:
                    await ws.send_json({"message_type": kind, "text": text, "language_code": lang, "words": []})

        p = loop.create_task(partials())
        try:
            async for m in ws:
                if m.type == web.WSMsgType.TEXT and json.loads(m.data).get("commit"):
                    await final()
        finally:
            p.cancel()
        return ws

    async def speak(self, req):
        ws = web.WebSocketResponse(); await ws.prepare(req)
        rate = int(req.query["output_format"].removeprefix("pcm_"))
        queues, tasks = {}, []

        async def talk(cid, q):
            buf, at = "", 0.0
            while True:
                m = await q.get()
                buf += m.get("text") or ""
                text = " ".join(buf.split())
                if text and (m.get("flush") or m.get("close_context")):
                    buf = ""
                    await asyncio.sleep(VOICE)
                    n = int(rate * len(text) / CHARS_PER_S)
                    t = np.arange(n) / rate
                    env = 0.55 + 0.45 * np.sin(2 * np.pi * 4 * t)  # syllables
                    pcm = (np.sin(2 * np.pi * 180 * t) * env * 7000).astype(np.int16)
                    step = int(1000 / CHARS_PER_S)
                    al = {"chars": list(text + " "), "charStartTimesMs": [i * step for i in range(len(text) + 1)], "charDurationsMs": [step] * (len(text) + 1)}
                    if not ws.closed:
                        await ws.send_json({"contextId": cid, "audio": base64.b64encode(pcm.tobytes()).decode(), "normalizedAlignment": al, "alignment": al})
                if m.get("close_context"):
                    if not ws.closed:
                        await ws.send_json({"contextId": cid, "isFinal": True})
                    return

        async for m in ws:
            if m.type != web.WSMsgType.TEXT:
                continue
            d = json.loads(m.data); cid = d.get("context_id")
            if cid is None:
                continue
            if cid not in queues:
                queues[cid] = asyncio.Queue(); tasks.append(asyncio.create_task(talk(cid, queues[cid])))
            queues[cid].put_nowait(d)
        for t in tasks: t.cancel()
        return ws
