"""A free stand-in for OpenAI's audio API, for calls with `--with openai` or
`--with voice-server` (lab.py, approvals.py).

Like standin.py it knows what the caller says and when, so it does not test
how well speech is recognised, and its voice is a hum. The delays are made
up, not measured: LATE is what a small server on a CPU can need.
"""

import asyncio, base64, io, json, wave

import numpy as np
from aiohttp import web

LIVE = 0.40  # OpenAI: commit -> final words
LATE = 1.10  # own server: end of the recording -> final words
VOICE = 0.40  # text -> first sound
SILENCE = 0.25  # the worker's voice detector waits so long before it sends
CHARS_PER_S = 15.0
RATE = 24000


def hum(text):
    t = np.arange(int(RATE * max(1, len(text)) / CHARS_PER_S)) / RATE
    env = 0.55 + 0.45 * np.sin(2 * np.pi * 4 * t)
    return (np.sin(2 * np.pi * 180 * t) * env * 7000).astype(np.int16).tobytes()


class OpenAIStandIn:
    def __init__(self, calls):
        self.calls = calls  # bot name -> Call
        self.done = {}  # bot name -> how many of its caller's words were given
        self.asked = []  # what came in, for a look

    async def start(self, port):
        app = web.Application(client_max_size=50 << 20)
        app.router.add_get("/v1/realtime", self.realtime)
        app.router.add_get("/v1/models", self.models)
        app.router.add_get("/v1/audio/voices", self.voices)
        app.router.add_post("/v1/audio/speech", self.speech)
        app.router.add_post("/v1/audio/transcriptions", self.transcribe)
        self.runner = web.AppRunner(app, access_log=None)
        await self.runner.setup()
        await web.TCPSite(self.runner, "127.0.0.1", port).start()
        return self.runner.addresses[0][1]  # for port 0: the free one it got

    def words(self, names, until_silence):
        name = next((n for n in names if n in self.calls), None)
        if name is None:
            return ""
        call = self.calls[name]
        said = [w for t, w in call.words() if t <= call.now() - until_silence]
        first = self.done.get(name, 0)
        self.done[name] = max(first, len(said))
        return " ".join(said[first:])

    async def models(self, _):
        return web.json_response({"data": [{"id": "whisper-lab"}, {"id": "kokoro-lab"}]})

    async def voices(self, _):
        return web.json_response({"voices": ["lab_voice"]})

    async def speech(self, req):
        d = await req.json()
        self.asked.append(("speech", d))
        await asyncio.sleep(VOICE)
        out = io.BytesIO()
        with wave.open(out, "wb") as w:
            w.setnchannels(1); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(hum(d["input"]))
        return web.Response(body=out.getvalue(), content_type="audio/wav")

    async def transcribe(self, req):
        form = await req.post()
        self.asked.append(("transcribe", {k: v for k, v in form.items() if isinstance(v, str)}))
        text = self.words([x.strip() for x in str(form.get("prompt", "")).split(",")], 0)
        await asyncio.sleep(LATE)
        return web.json_response({"text": text})

    async def realtime(self, req):
        """Hears with intent=transcription, else speaks."""
        ws = web.WebSocketResponse(max_msg_size=0); await ws.prepare(req)
        names, items = [], 0
        async for m in ws:
            if m.type != web.WSMsgType.TEXT:
                continue
            d = json.loads(m.data)
            if d["type"] == "session.update":
                self.asked.append(("session", d["session"]))
                names = (d["session"]["audio"].get("input", {}).get("transcription") or {}).get("keywords") or names
                await ws.send_json({"type": "session.updated"})
            elif d["type"] == "input_audio_buffer.commit":
                items += 1
                text = self.words(names, 0)
                await ws.send_json({"type": "input_audio_buffer.committed", "item_id": f"i{items}"})
                await asyncio.sleep(LIVE)
                await ws.send_json({"type": "conversation.item.input_audio_transcription.completed", "item_id": f"i{items}", "transcript": text})
            elif d["type"] == "response.create":
                text = d["response"]["input"][0]["content"][0]["text"]
                self.asked.append(("say", text))
                await asyncio.sleep(VOICE)
                pcm = hum(text)
                for i in range(0, len(pcm), 48000):
                    await ws.send_json({"type": "response.output_audio.delta", "delta": base64.b64encode(pcm[i:i + 48000]).decode()})
                await ws.send_json({"type": "response.done", "response": {"status": "completed", "usage": {"input_tokens": 90, "output_tokens": 40}}})
        return ws
