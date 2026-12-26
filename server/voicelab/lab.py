"""Voice lab: calls a scratch Acorn server like a person would, and measures.

    python lab.py --openrouter-key-file F --elevenlabs-key-file F [scenario ...]

It starts its own Acorn server (own data folder, own ports), a fake slow
"brain" with fixed answers, and rings several bots at once. The caller is a
real ElevenLabs voice that pauses, coughs and talks over the bot. The lab
records both sides, measures when the first sound of each answer comes, and a
judge model grades the talk. It stops before OpenRouter costs reach --budget.

With --free the caller's voice is Piper, on this machine, and costs nothing
(pip install piper-tts; the voices are in README.md). ElevenLabs is a free
stand-in (standin.py) unless --real is given; only new caller lines cost
credits then (they are kept in ~/.cache/acorn-voicelab).

It exits with 1 when a call broke, had a problem or claimed something false.

Run it with the voice worker's Python (<data>/voice/venv/bin/python).
"""

import argparse, asyncio, hashlib, io, json, os, re, shutil, signal, statistics, subprocess, sys, tempfile, threading, time, urllib.request, wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from livekit import rtc

from standin import StandIn
from standin_openai import OpenAIStandIn
from scenarios import EXTRA, FACTS, INSTRUCTIONS, MEMORIES, OPEN, QUIET, SCENARIOS

HERE = os.path.dirname(os.path.abspath(__file__))
RATE = 16000
STEP = RATE // 100  # 10 ms
CACHE = os.path.expanduser("~/.cache/acorn-voicelab")
VOICES = {"en": "TX3LPaxmHKxFdv7VOQHJ", "de": "TX3LPaxmHKxFdv7VOQHJ", "other": "Xb7hH8MSUJpSbSDYk0k2"}
JUDGE = "anthropic/claude-sonnet-5.6"
ROUTER = "https://openrouter.ai/api/v1"
CALLS = {**SCENARIOS, **QUIET, **EXTRA}
SPOKEN = ("say", "answer", "barge", "sound", "near", "other")
PIPER = {"en": "en_US-lessac-medium", "de": "de_DE-thorsten-medium", "other": "en_GB-alan-medium"}
LOADED, LOADING = {}, threading.Lock()
JOIN = asyncio.Lock()
LOUD = 250  # mean level of a 10 ms frame that counts as sound
# What the caller reads out to teach their voice.
LESSON = ("The sun was already low when we walked down to the harbor. A small boat came in, and two men threw the ropes to a boy on the wall. "
          "He caught the first one, missed the second one, and laughed. We bought bread, cheese and a bag of cherries, and sat on the steps until it got dark. "
          "Later a band played in front of the old theater, and nobody wanted to go home.")


def http(method, url, body=None, headers=None, timeout=60, raw=False):
    req = urllib.request.Request(url, method=method, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json", **(headers or {})})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            data = r.read()
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"{method} {url.split('?')[0]}: {e.code} {e.read()[:300]!r}") from None
    return data if raw else json.loads(data or b"null")


def spent(key):
    return http("GET", ROUTER + "/key", headers={"Authorization": "Bearer " + key})["data"]["usage"]


# --- the fake brain ---


class Brain(BaseHTTPRequestHandler):
    delay = 8.0
    talks = False  # it plays the talking model, too

    def log_message(self, *a): pass

    def do_GET(self):
        self.reply({"data": [{"id": "slow-1", "object": "model"}]})

    def reply(self, obj):
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers()
        self.wfile.write(json.dumps(obj).encode())

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        last = [m for m in req["messages"] if m["role"] == "user"][-1]["content"]
        if isinstance(last, list):
            last = " ".join(p.get("text", "") for p in last if isinstance(p, dict))
        text = "OK."
        if "Task: " in last:
            task = last.rsplit("Task: ", 1)[1]
            time.sleep(Brain.delay)
            low = re.sub(r"[\u2010-\u2015]", "-", task.lower())
            hits = [(low.rfind(k), f) for k, f in FACTS if k in low]
            # "Lisbon, not Hamburg": the wanted one comes first
            text = min(hits)[1] if hits else "I looked, but I found nothing about that."
        try:
            if not req.get("stream"):
                return self.reply({"id": "x", "object": "chat.completion", "model": "slow-1", "choices": [{"index": 0, "message": {"role": "assistant", "content": text}, "finish_reason": "stop"}], "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
            self.send_response(200); self.send_header("Content-Type", "text/event-stream"); self.end_headers()
            for w in text.split(" "):
                self.event({"content": w + " "}, None); time.sleep(0.01)
            self.event({}, "stop", {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2})
            self.wfile.write(b"data: [DONE]\n\n")
        except (BrokenPipeError, ConnectionResetError):
            pass

    def event(self, delta, finish, usage=None):
        d = {"id": "x", "object": "chat.completion.chunk", "model": "slow-1", "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}
        if usage: d["usage"] = usage
        self.wfile.write(b"data: " + json.dumps(d).encode() + b"\n\n"); self.wfile.flush()


# --- the server under test ---


class Server:
    def __init__(self, a, talker, tune, brain):
        self.base = f"http://127.0.0.1:{a.port}"
        self.dir = tempfile.mkdtemp(prefix="voicelab-")
        self.data = os.path.join(self.dir, "data")
        os.makedirs(os.path.join(self.data, "voice"), mode=0o700)
        venv = os.path.dirname(os.path.dirname(sys.executable))
        os.symlink(venv, os.path.join(self.data, "voice", "venv"))
        stamp = hashlib.sha256(open(os.path.join(HERE, "../internal/voice/agent/requirements.txt"), "rb").read()).hexdigest()
        open(os.path.join(self.data, "voice", "venv.stamp"), "w").write(stamp)  # the lab's Python has the packages
        self.bin = a.server or os.path.join(self.dir, "acorn")
        if not a.server:
            subprocess.run(["go", "build", "-o", self.bin, "./cmd/acorn"], cwd=os.path.join(HERE, ".."), check=True)
        subprocess.run([self.bin, "setup", "--data", self.data, "--addr", f"127.0.0.1:{a.port}", "--no-pair-code"], check=True,
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
        self.brain = ThreadingHTTPServer(("127.0.0.1", a.port + 1), brain)
        threading.Thread(target=self.brain.serve_forever, daemon=True).start()
        env = dict(os.environ, ACORN_VOICE_PORT=str(a.port + 100), ACORN_VOICE_LOG="debug", ACORN_VOICE_IDLE=str(a.parallel),
                   ACORN_LIVEKIT_CLIENT_URL=f"ws://127.0.0.1:{a.port + 100}", ACORN_VOICE_TUNE=json.dumps(tune))
        if not a.real:
            env["ACORN_ELEVENLABS_URL"] = f"http://127.0.0.1:{a.port + 2}/v1"
        self.proc = subprocess.Popen([self.bin, "serve", "--data", self.data, "--addr", f"127.0.0.1:{a.port}"], env=env,
                                     stdout=open(os.path.join(self.dir, "server.log"), "w"), stderr=subprocess.STDOUT, start_new_session=True)
        try:
            self.prepare(a, talker, brain.talks)
        except BaseException:
            print(open(os.path.join(self.dir, "server.log")).read()[-3000:], file=sys.stderr)
            self.stop(); raise

    def prepare(self, a, talker, fake_talker):
        fake = f"http://127.0.0.1:{a.port + 1}/v1"
        self.token, err = None, ""
        for _ in range(60):
            if self.proc.poll() is not None:
                raise RuntimeError("the server ended at once")
            try:
                code = subprocess.run([self.bin, "pair", "--code-only", "--data", self.data], capture_output=True, text=True).stdout.strip()
                self.token = self.api("POST", "/api/pair", {"code": code, "deviceName": "lab", "platform": "cli"})["token"]
                break
            except Exception as e:
                err = repr(e); time.sleep(0.2)
        if not self.token:
            raise RuntimeError(f"the server did not start: {err}")
        self.api("PUT", "/api/providers/elevenlabs", {"apiKey": a.el_key if a.real else "stand-in"})
        self.api("PUT", "/api/providers/openrouter", {"apiKey": a.or_key, **({"baseUrl": fake} if fake_talker else {})})
        self.api("PUT", "/api/providers/slow", {"baseUrl": fake, "apiKey": "x", "name": "Slow"})
        if a.languages:
            first, _, second = a.languages.partition(",")
            self.api("PATCH", "/api/voice/settings", {"language": first, "secondLanguage": second})
        if talker:
            self.api("PATCH", "/api/voice/settings", {"talker": talker})
        if who := a.with_:
            self.api("PUT", "/api/providers/" + who, {"baseUrl": a.speech_url or f"http://127.0.0.1:{a.port + 3}/v1", "apiKey": "stand-in"})
            self.api("PATCH", "/api/voice/settings", {"listenWith": who, "speakWith": who})
        for _ in range(300):
            st = self.api("GET", "/api/voice")["status"]
            if st.get("ready") or st.get("state") == "ready":
                break
            time.sleep(0.2)
        else:
            raise RuntimeError(f"voice mode is not ready: {st}")
        if a.print:
            self.teach(a.print)

    def teach(self, model):
        """The caller teaches their voice, as the app does it."""
        name = "voices-" + hashlib.sha256(open(model, "rb").read()).hexdigest()[:12] + ".onnx"
        os.symlink(os.path.abspath(model), os.path.join(self.data, "voice", name))
        f = io.BytesIO()
        with wave.open(f, "wb") as w:
            w.setnchannels(1); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(speech("", LESSON, "en").tobytes())
        req = urllib.request.Request(self.base + "/api/voice/print", f.getvalue(), {"Authorization": "Bearer " + self.token, "Content-Type": "audio/wav"})
        with urllib.request.urlopen(req, timeout=120) as r:
            assert json.loads(r.read())["taught"]

    def api(self, method, path, body=None):
        return http(method, self.base + path, body, {"Authorization": "Bearer " + self.token} if self.token else {})

    def bot(self, name):
        b = self.api("POST", "/api/bots", {"name": name, "instructions": INSTRUCTIONS.replace("Pip", name), "brain": {"kind": "api", "provider": "slow", "model": "slow-1"}})
        for m in MEMORIES:
            self.api("POST", f"/api/bots/{b['id']}/memories", {"content": m, "kind": "core"})
        return b

    def stop(self):
        try:
            os.killpg(self.proc.pid, signal.SIGTERM); self.proc.wait(15)
        except Exception:
            try: os.killpg(self.proc.pid, signal.SIGKILL)
            except ProcessLookupError: pass
        self.brain.shutdown()


# --- the caller ---


def speech(key, text, voice):
    """The caller's voice for text as samples, without silence at the ends
    (cached). Without an ElevenLabs key it is Piper."""
    if not key:
        return free_speech(text, voice)
    fx = text.startswith("[")
    model = "eleven_v3" if fx else "eleven_multilingual_v2"
    os.makedirs(CACHE, exist_ok=True)
    path = os.path.join(CACHE, hashlib.sha256(f"{model}|{voice}|{text}".encode()).hexdigest()[:24] + ".pcm")
    if not os.path.exists(path):
        raw = http("POST", f"https://api.elevenlabs.io/v1/text-to-speech/{VOICES[voice]}?output_format=pcm_16000",
                   {"text": text, "model_id": model}, {"xi-api-key": key}, raw=True)
        open(path + ".tmp", "wb").write(raw); os.replace(path + ".tmp", path)
    return trim(np.fromfile(path, dtype=np.int16))


def free_speech(text, voice):
    name = PIPER[voice]
    path = os.path.join(CACHE, "piper-" + hashlib.sha256(f"{name}|{text}".encode()).hexdigest()[:24] + ".pcm")
    if not os.path.exists(path):
        from piper_tts import PiperVoice

        with LOADING:
            if name not in LOADED:
                LOADED[name] = PiperVoice.load(os.path.join(CACHE, "piper", name + ".onnx"))
            said = re.sub(r"\[[^\]]*\]", "Uh-hum.", text)  # "[coughs]"
            chunks = list(LOADED[name].synthesize(said))
        pcm, rate = np.concatenate([c.audio_int16_array for c in chunks]).astype(np.float32), chunks[0].sample_rate
        n = int(len(pcm) * RATE / rate)
        np.interp(np.arange(n) * rate / RATE, np.arange(len(pcm)), pcm).astype(np.int16).tofile(path + ".tmp"); os.replace(path + ".tmp", path)
    return trim(np.fromfile(path, dtype=np.int16))


def trim(pcm):
    level = np.abs(pcm[:len(pcm) // STEP * STEP].reshape(-1, STEP).astype(np.int32)).mean(axis=1)
    on = np.nonzero(level > 150)[0]
    return pcm[on[0] * STEP:(on[-1] + 1) * STEP]


def utterance(key, text, voice):
    parts, out = re.split(r"\[(\d+(?:\.\d+)?)\]", text), []
    for i, p in enumerate(parts):
        out.append(np.zeros(int(float(p) * RATE), np.int16) if i % 2 else speech(key, p.strip(), voice))
    return np.concatenate(out)


NAMES = "Pip Kit Moss Fern Juno Otis Wren Bram Cleo Nils Tess Hugo Iris Remy Lark Finn Opal Rufus Maya Theo Nell Enzo Vera Gus Lena Odin Ruby Seth Tilda Yuri Zoe Arlo Bea Cato Dora Emil Faye Gene Hope Ivo".split()


class Call:
    def __init__(self, name, sc, key, bot, talker=True):
        self.name, self.sc, self.key, self.bot = name, sc, key, bot
        self.talker = talker  # a talking model greets and hands work to the brain
        self.record = {}  # the bot, as the server knows it
        self.voice = sc.get("voice", "en")
        self.t0 = time.monotonic()
        self.out = np.zeros(0, np.int16)
        self.out_done = asyncio.Event(); self.out_done.set()
        self.mine, self.theirs = [], []  # (time, frame)
        self.lines = []  # {who, text, start, end}
        self.thread, self.m, self.grade, self.pickup = [], {}, {}, None
        self.said = []  # {text, start, end, kind}
        self.agent_loud, self.agent_starts = -9.0, []
        self.state, self.activity, self.task_over = "", "", 0.0
        self.open = False  # in a conversation, though it answers only by name
        self.problems, self.states = [], []

    def now(self): return time.monotonic() - self.t0

    def words(self):
        """What was said so far: (time each word ends, word)."""
        out = []
        for s in self.said:
            t = s["start"]
            if s["text"].startswith("["):
                continue
            parts = re.split(r"\[(\d+(?:\.\d+)?)\]", s["text"])
            for i, p in enumerate(parts):
                if i % 2:
                    t += float(p); continue
                long, chars = len(speech(self.key, p.strip(), s.get("voice", self.voice))) / RATE, max(1, len(p.split()) and sum(len(w) + 1 for w in p.split()))
                for w in p.split():
                    t += long * (len(w) + 1) / chars
                    out.append((t - 0.02, w))
        return out

    async def play(self):
        noise = self.sc.get("noise", 0)
        rng, brown = np.random.default_rng(1), 0.0
        while True:
            frame = np.zeros(STEP, np.float32)
            if len(self.out):
                n = min(STEP, len(self.out)); frame[:n] = self.out[:n]; self.out = self.out[n:]
                if not len(self.out):
                    self.out_done.set()
            if noise:  # low rumble like traffic
                w = rng.normal(0, 1, STEP)
                b = np.empty(STEP)
                for i, x in enumerate(w):
                    brown = 0.97 * brown + 0.24 * x; b[i] = brown
                frame += b * noise * 9000
            f = np.clip(frame, -32000, 32000).astype(np.int16)
            await self.source.capture_frame(rtc.AudioFrame(f.tobytes(), RATE, 1, STEP))
            self.mine.append((self.now(), f))

    async def listen(self, track):
        async for ev in rtc.AudioStream(track, sample_rate=RATE, num_channels=1, frame_size_ms=10):
            t, f = self.now(), np.frombuffer(ev.frame.data, np.int16)
            self.theirs.append((t, f))
            if np.abs(f.astype(np.int32)).mean() > LOUD:
                if t - self.agent_loud > 0.6:
                    self.agent_starts.append(t)
                self.agent_loud = t

    def talking(self): return self.now() - self.agent_loud < 0.35

    async def say(self, text, kind="say", voice=""):
        voice, text = voice or self.voice, text.replace("{bot}", self.bot)
        pcm = await asyncio.to_thread(utterance, self.key, text, voice)
        self.out_done.clear(); self.out = pcm
        rec = {"text": text, "start": self.now(), "kind": kind, "voice": voice}
        self.said.append(rec)
        await self.out_done.wait()
        rec["end"] = self.now()
        return rec

    async def replied(self, limit=20):
        """Until the bot has started after our last words and is quiet again."""
        since, t = self.said[-1]["end"] if self.said else 0, self.now()
        while self.now() - t < limit:
            if any(s > since - 0.2 for s in self.agent_starts) or self.agent_loud > since + 1.5:
                break
            await asyncio.sleep(0.03)
        else:
            self.problems.append(f"no answer within {limit} s to {self.said[-1]['text'][:50]!r}")
            return
        while self.now() - t < 90 and (self.now() - self.agent_loud < 0.7 or self.state in ("speaking", "thinking")):
            await asyncio.sleep(0.03)

    async def speaking_for(self, sec, limit=20):
        since, t = self.said[-1]["end"], self.now()
        while self.now() - t < limit:
            st = [s for s in self.agent_starts if s > since - 0.2]
            if st and self.now() - st[0] >= sec and self.talking():
                return True
            await asyncio.sleep(0.02)
        self.problems.append("the bot did not talk long enough to be interrupted")
        return False

    async def step(self, s):
        k = s[0]
        if k == "say": await self.say(s[1])
        elif k == "wait": await self.replied()
        elif k == "answer":
            await self.replied(); await asyncio.sleep(0.35); await self.say(s[1])
        elif k == "barge":
            if await self.speaking_for(s[2]):
                rec = asyncio.ensure_future(self.say(s[1], "barge"))
                start = self.now()
                await asyncio.sleep(0.05)
                while self.now() - start < 6 and self.now() - self.agent_loud < 0.25:
                    await asyncio.sleep(0.02)
                r = await rec
                r["stopped_after"] = round(max(0.0, self.agent_loud - r["start"]), 2)
            else:
                await self.say(s[1])
        elif k == "sound":
            if await self.speaking_for(s[2]):
                r = await self.say(s[1], "sound")
                await asyncio.sleep(3.0)
                r["went_on"] = self.agent_loud > r["end"] + 0.6
                if not r["went_on"]:
                    self.problems.append(f"the bot stopped talking after {s[1]!r}")
        elif k == "quiet": await asyncio.sleep(s[1])
        elif k == "mode":
            await self.room.local_participant.perform_rpc(destination_identity=self.agent, method="acorn.mode", payload=json.dumps({"mode": s[1]}))
        elif k in ("near", "other"):
            r = await self.say(s[1], k, "other" if k == "other" else "")
            await asyncio.sleep(s[2])
            if any(x > r["start"] + 0.2 for x in self.agent_starts):
                self.problems.append(f"the bot butted in after {r['text'][:50]!r}")
        elif k == "is_open":
            t = self.now()
            while self.now() - t < 4 and self.open != s[1]:
                await asyncio.sleep(0.05)
            if self.open != s[1]:
                self.problems.append(f"after {self.said[-1]['text'][:50]!r} it was " + ("not in a conversation" if s[1] else "still in a conversation"))
        elif k == "result":
            t = self.now()
            # A corrected task ends and the new one starts right after it.
            while self.now() - t < s[1] and not (self.task_over and not self.activity and self.now() - self.task_over > 1):
                await asyncio.sleep(0.05)
            if not self.task_over:
                self.problems.append("no background work finished"); return
            over = self.task_over
            while self.now() - over < 12 and not any(x > over for x in self.agent_starts):
                await asyncio.sleep(0.05)
            while self.now() - self.agent_loud < 0.8 or self.state == "speaking":
                await asyncio.sleep(0.05)

    async def run(self, srv):
        bot = self.record = await asyncio.to_thread(srv.bot, self.bot)
        if preset := self.sc.get("preset"):
            await asyncio.to_thread(srv.api, "PATCH", f"/api/bots/{bot['id']}", {"approvalPreset": preset})
        join = await asyncio.to_thread(srv.api, "POST", f"/api/threads/{bot['threadId']}/voice")
        room = self.room = rtc.Room()

        @room.on("participant_attributes_changed")
        def _attrs(ch, p):
            if "lk.agent.state" in ch:
                self.agent = p.identity
                self.state = ch["lk.agent.state"]
                self.states.append((round(self.now(), 2), self.state))
            if "acorn.activity" in ch:
                if self.activity and not ch["acorn.activity"]:
                    self.task_over = self.now()
                self.activity = ch["acorn.activity"]
            if "acorn.open" in ch:
                self.open = bool(ch["acorn.open"])
            if ch.get("acorn.error"):
                self.problems.append("error shown: " + ch["acorn.error"])

        def on_text(reader, who):
            async def read():
                start, text = self.now(), await reader.read_all()
                a = reader.info.attributes or {}
                if a.get("lk.transcription_final") == "true" and text.strip():
                    me = a.get("lk.transcribed_track_id") and who == room.local_participant.identity or who == room.local_participant.identity
                    self.lines.append({"who": "user" if me else "bot", "text": text.strip(), "start": round(start, 2), "end": round(self.now(), 2)})
            asyncio.ensure_future(read())

        room.register_text_stream_handler("lk.transcription", on_text)

        @room.on("track_subscribed")
        def _track(track, pub, p):
            if track.kind == rtc.TrackKind.KIND_AUDIO:
                asyncio.ensure_future(self.listen(track))

        # One at a time: when several rooms of one process connect in the same
        # instant, the LiveKit client drops some of them (measured: only the
        # caller's side, only then). Real callers are separate programs.
        async with JOIN:
            self.t0 = time.monotonic()
            await room.connect(join["url"], join["token"])
            await asyncio.sleep(0.4)
        self.source = rtc.AudioSource(RATE, 1, queue_size_ms=20)
        track = rtc.LocalAudioTrack.create_audio_track("mic", self.source)
        await room.local_participant.publish_track(track, rtc.TrackPublishOptions(source=rtc.TrackSource.SOURCE_MICROPHONE))
        player = asyncio.ensure_future(self.play())
        try:
            while self.now() < 15 and not (self.agent_starts if self.talker else self.state):
                await asyncio.sleep(0.05)
            if self.agent_starts:
                self.pickup = self.agent_starts[0]
            elif self.talker or not self.state:
                self.problems.append("the bot never picked up")
                return
            while self.talking() or self.state == "speaking":
                await asyncio.sleep(0.05)
            await asyncio.sleep(0.4)
            for s in self.sc["steps"]:
                await self.step(s)
            await asyncio.sleep(0.5)
        finally:
            player.cancel()
            await room.disconnect()
        await asyncio.sleep(1)
        items = await asyncio.to_thread(srv.api, "GET", f"/api/threads/{bot['threadId']}/items?limit=100")
        self.thread = [(i["kind"], (i.get("text") or "")) for i in (items.get("items") or [])]

    # --- numbers ---

    def measure(self):
        m = {"pickup": self.pickup and round(self.pickup, 2), "latency": [], "stop": []}
        for i, s in enumerate(self.said):
            if s["kind"] in ("sound", "near", "other") or "end" not in s: continue
            nxt = self.said[i + 1]["start"] if i + 1 < len(self.said) else 1e9
            first = [x for x in self.agent_starts if s["end"] - 0.05 < x < nxt + 0.5]
            if first: m["latency"].append(round(first[0] - s["end"], 2))
            early = [x for x in self.agent_starts if s["start"] + 0.1 < x < s["end"] - 0.05]
            if early:
                self.problems.append(f"the bot talked into {s['text'][:40]!r}")
            if "stopped_after" in s: m["stop"].append(s["stopped_after"])
        if self.task_over and self.agent_starts:
            after = [x for x in self.agent_starts if x > self.task_over - 0.3]
            m["result_told_after"] = round(after[0] - self.task_over, 2) if after else None
        turns = sum(1 for k, _ in self.thread if k == "user_message")
        m["turns"] = turns
        want, most = self.sc["turns"], self.sc.get("max_turns", self.sc["turns"])
        if not want <= turns <= most:
            self.problems.append(f"heard {turns} user turns, expected {want}")
        if self.talker:  # else each answer is a turn of the brain
            # Each turn of the brain ends with a summary; one may still run.
            m["tasks"] = sum(k == "turn_summary" for k, _ in self.thread) + bool(self.activity)
            least, most = self.sc["tasks"]
            if not least <= m["tasks"] <= most:
                self.problems.append(f"started {m['tasks']} pieces of background work, expected {least} to {most}")
        text = " ".join(l["text"] for l in self.lines if l["who"] == "bot")
        for bad in (r"[*#`•]", r"\blet me know\b", r"how can i help", r"anything else", r"happy to help", r"as an ai", r"voice half|working half|start_task|background task"):
            if re.search(bad, text, re.I): self.problems.append(f"phrase /{bad}/")
        self.m = m
        return m

    def transcript(self):
        rows = [(l["start"], l["who"].upper() + ": " + l["text"]) for l in self.lines if l["who"] == "bot"]
        who = {"barge": "USER (talking over the bot)", "near": "USER (not to the bot)", "other": "SOMEBODY ELSE (not to the bot)"}
        rows += [(s["start"], who.get(s["kind"], "USER") + ": " + s["text"]) for s in self.said]
        if self.task_over: rows.append((self.task_over, "-- background work finished --"))
        return "\n".join(f"[{t:5.1f}s] {x}" for t, x in sorted(rows))

    def save(self, folder):
        def track(frames):
            if not frames: return np.zeros(1, np.int16)
            out = np.zeros(int(frames[-1][0] * RATE) + sum(len(f) for _, f in frames) + RATE, np.int16); pos = 0
            for t, f in frames:
                pos = max(pos, int(t * RATE) - STEP) if int(t * RATE) - pos > 1600 else pos
                out[pos:pos + len(f)] = f; pos += len(f)
            return out[:pos]
        a, b = track(self.mine), track(self.theirs)
        n = max(len(a), len(b)); st = np.zeros((n, 2), np.int16); st[:len(a), 0] = a; st[:len(b), 1] = b
        with wave.open(os.path.join(folder, self.name + ".wav"), "wb") as w:
            w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(st.tobytes())


# --- the judge ---

RUBRIC = """You grade a phone call between a user and their voice assistant "{bot}". You read a transcript with start times; the user's lines are exactly what they said ("[1.3]" is a pause of 1.3 seconds). Bot lines that stop mid-sentence were cut off by the user or by the end of the call; that is fine. Speech overlaps, so times are approximate.

Good means: it sounds like a sharp, warm friend on the phone. Short. Reacts to what was said. No service phrases, no needless closing questions or offers, no repeating the question, no filler praise, no stock openers again and again. Truthful: never claims something is done or known before the work reported it, and states facts as the work reported them.

What the assistant remembers: {memories}
What the background work can find: {facts}
The background work takes about {delay} seconds.
This call should show: {want}

Transcript:
{transcript}

Answer with JSON only: {{"natural": 1-10, "correct": 1-10, "false_claim": true|false, "worst": "the single worst line of the bot and why, short", "fix": "one short piece of advice"}}
Use the whole scale: 10 = a person could not do better, 7 = good with small flaws, 5 = noticeably robotic or clumsy, below 4 = bad."""


def judge(call, key):
    body = {"model": JUDGE, "max_tokens": 1500, "messages": [{"role": "user", "content": RUBRIC.format(
        memories=" ".join(MEMORIES), facts=" | ".join(f for _, f in dict((f, (k, f)) for k, f in FACTS).values()), delay=Brain.delay,
        bot=call.bot, want=call.sc["want"], transcript=call.transcript())}]}
    out = None
    for _ in range(2):
        try:
            out = http("POST", ROUTER + "/chat/completions", body, {"Authorization": "Bearer " + key}, timeout=60)
            return json.loads(re.search(r"\{.*\}", out["choices"][0]["message"]["content"], re.S).group(0))
        except Exception as e:
            err = repr(e)
    return {"natural": 0, "correct": 0, "false_claim": False, "worst": f"judge failed: {err}", "fix": ""}


async def run_calls(jobs, a, out, done, talker="", tune=None, brain=Brain):
    """Starts a server and rings a new bot for each job (name, scenario).
    Returns what done(srv, call) gave for each; for a call that broke, the
    exception. Recordings and logs go to out."""
    os.makedirs(out, exist_ok=True)
    calls = [Call(name, sc, a.caller_key, NAMES[i % len(NAMES)], talker != "off") for i, (name, sc) in enumerate(jobs)]
    # All speech is made before the calls, one piece at a time (plan limits).
    for c in calls:
        for s in c.sc["steps"]:
            if s[0] in SPOKEN:
                utterance(a.caller_key, s[1].replace("{bot}", c.bot), "other" if s[0] == "other" else c.voice)
    started, standin, srv, gate = time.time(), StandIn(), None, asyncio.Semaphore(a.parallel)
    openai = OpenAIStandIn(standin.calls)

    async def one(i, c):
        await asyncio.sleep(0.7 * (i % a.parallel))  # people do not call in the same instant
        async with gate:
            standin.calls[c.bot] = c
            await asyncio.wait_for(c.run(srv), max(150, 6 * len(c.sc["steps"])))
            c.save(out)
        return await done(srv, c)

    await standin.start(a.port + 2)
    await openai.start(a.port + 3)
    try:
        srv = await asyncio.to_thread(Server, a, talker, tune or {}, brain)
        print(f"server up after {time.time() - started:.0f} s; {len(jobs)} calls; results in {out}", flush=True)
        return await asyncio.gather(*(one(i, c) for i, c in enumerate(calls)), return_exceptions=True)
    finally:
        if srv:
            srv.stop()
            for f in ("server.log", "data/voice/worker.log", "data/voice/livekit.log"):
                if os.path.exists(os.path.join(srv.dir, f)): shutil.copy(os.path.join(srv.dir, f), out)
            shutil.rmtree(srv.dir, ignore_errors=True)
        await standin.runner.cleanup()
        await openai.runner.cleanup()


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("names", nargs="*")
    p.add_argument("--openrouter-key-file", default=os.environ.get("LAB_OPENROUTER_KEY_FILE"))
    p.add_argument("--elevenlabs-key-file", default=os.environ.get("LAB_ELEVENLABS_KEY_FILE"))
    p.add_argument("--talker", default="", help="talker id, or off")
    p.add_argument("--tune", default="{}", help="JSON for ACORN_VOICE_TUNE")
    p.add_argument("--budget", type=float, default=8.0, help="stop when the key's usage reaches this many dollars")
    p.add_argument("--parallel", type=int, default=0, help="calls at once (6; with --real 2: small ElevenLabs plans allow 2 requests at a time)")
    p.add_argument("--repeat", type=int, default=1)
    p.add_argument("--port", type=int, default=7790)
    p.add_argument("--server", help="acorn binary (default: build this checkout)")
    p.add_argument("--out", default="")
    p.add_argument("--languages", default="", help="for example en,de: the languages of the voice settings (else detect)")
    p.add_argument("--bot", help="the name of every bot (else a different one for each call)")
    p.add_argument("--real", action="store_true", help="use ElevenLabs itself (costs credits)")
    p.add_argument("--free", action="store_true", help="Piper speaks as the caller: no ElevenLabs key, no credits")
    p.add_argument("--with", dest="with_", default="", choices=["openai", "voice-server"], help="hear and speak like this provider (standin_openai.py)")
    p.add_argument("--speech-url", default="", help="with --with voice-server: a real server, for example http://127.0.0.1:8000")
    p.add_argument("--no-judge", action="store_true")
    p.set_defaults(print="")
    a = p.parse_args()
    if a.bot:
        NAMES[:] = [a.bot]
    a.or_key, a.el_key = open(a.openrouter_key_file).read().strip(), open(a.elevenlabs_key_file).read().strip() if a.elevenlabs_key_file else ""
    a.caller_key = "" if a.free else a.el_key
    if not a.el_key and (a.real or not a.free):
        sys.exit("Give an ElevenLabs key, or --free for a caller without one.")
    if a.names == ["open"]:
        a.names = list(OPEN)
    if a.names == ["quiet"]:
        a.names = list(QUIET)
    a.parallel = a.parallel or (2 if a.real else 6)
    before = spent(a.or_key)
    if before >= a.budget:
        sys.exit(f"OpenRouter usage is ${before:.2f}: the budget of ${a.budget:.2f} is used up")
    names = [n for n in (a.names or SCENARIOS) for _ in range(a.repeat)]
    out = a.out or tempfile.mkdtemp(prefix="voicelab-out-")
    started = time.time()

    async def done(_, c):
        c.measure()
        if c.agent_starts and not a.no_judge:
            c.grade = await asyncio.to_thread(judge, c, a.or_key)
        return c

    jobs = [(n if a.repeat == 1 else f"{n}-{i}", CALLS[n]) for i, n in enumerate(names)]
    results = await run_calls(jobs, a, out, done, a.talker, json.loads(a.tune))
    broken = [(name, r) for (name, _), r in zip(jobs, results) if isinstance(r, BaseException)]
    calls = [r for r in results if isinstance(r, Call)]
    calls.sort(key=lambda c: c.name)
    for c in calls:
        print(f"\n=== {c.name}  natural {c.grade.get('natural')}  correct {c.grade.get('correct')}  {json.dumps(c.m)}")
        print(c.transcript())
        for x in c.problems: print("  PROBLEM:", x)
        if c.grade.get("false_claim"): print("  FALSE CLAIM")
        if c.grade: print("  worst:", c.grade.get("worst"), "\n  fix:", c.grade.get("fix"))
    for name, e in broken:
        print(f"\n=== {name}\n  BROKEN: {type(e).__name__} {e}")
    lat = sorted(x for c in calls for x in c.m["latency"])
    stop = [x for c in calls for x in c.m["stop"]]
    summary = {"calls": len(calls), "of": len(names), "latency_median": lat and statistics.median(lat), "latency_p90": lat and lat[int(len(lat) * 0.9) - (len(lat) >= 10 and len(lat) % 10 == 0)],
               "latency_max": lat and lat[-1], "stop_after": stop, "problems": sum(len(c.problems) for c in calls),
               "natural": round(statistics.mean([c.grade.get("natural") or 0 for c in calls] or [0]), 2),
               "correct": round(statistics.mean([c.grade.get("correct") or 0 for c in calls] or [0]), 2),
               "false_claims": sum(bool(c.grade.get("false_claim")) for c in calls),
               "spent": round(spent(a.or_key) - before, 4), "usage": round(spent(a.or_key), 3), "seconds": round(time.time() - started), "load": round(os.getloadavg()[0], 1)}
    expected = [c.name for c in calls if c.problems and a.free and c.sc.get("free_fails")]
    bad = [name for name, _ in broken] + [c.name for c in calls if c.grade.get("false_claim") or c.problems and c.name not in expected]
    if summary["load"] > (os.cpu_count() or 1) * 1.5:
        print("\nThe machine is busy: the times below say little.")
    print("\nSUMMARY", json.dumps(summary))
    json.dump({"summary": summary, "calls": [{"name": c.name, "m": c.m, "grade": c.grade, "problems": c.problems, "transcript": c.transcript(), "states": c.states} for c in calls]},
              open(os.path.join(out, "report.json"), "w"), indent=1)
    if expected:
        print("Problems as expected with --free:", ", ".join(expected))
    print(f"WRONG: {', '.join(bad)}" if bad else "No unexpected problem")
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    asyncio.run(main())
