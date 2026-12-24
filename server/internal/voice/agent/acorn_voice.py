"""Acorn voice worker: one LiveKit agent per voice conversation.

The Acorn server starts this process (internal/voice/supervisor.go) and
dispatches it into a room when an app opens voice mode. The worker hears
the user (ElevenLabs Scribe, live), decides when they finished (LiveKit's
turn model plus voice detection, on this machine) and speaks (ElevenLabs).
What it says comes from a fast model that knows the bot and hands real work
to the bot's brain (talk.py). Without a key for such a model, every turn
goes to the bot's brain and its reply is read aloud (AcornBrain).

Environment (set by the server): LIVEKIT_URL, LIVEKIT_API_KEY,
LIVEKIT_API_SECRET, ACORN_URL, ACORN_VOICE_SECRET, ACORN_VOICE_AGENT.

Talks to the apps through the room:
- participant attributes on the agent: lk.agent.state (by LiveKit),
  acorn.activity (what the bot is doing, e.g. a tool title; "" when
  nothing), acorn.error (a problem to show; "" when none), acorn.mode
  ("hands_free", "name_only": hears everything, answers when called by name,
  or "push_to_talk").
- transcripts on the text stream topic lk.transcription (by LiveKit).
- RPC methods the app calls on the agent: acorn.interrupt, acorn.mode
  ({"mode": "hands_free"|"name_only"|"push_to_talk"}), acorn.ptt.start, acorn.ptt.end,
  acorn.ptt.cancel.
- text the app sends on the topic lk.chat is a user turn (voice memos).
"""

from __future__ import annotations

import asyncio
import json
import logging
import os
import uuid
from typing import Any

import aiohttp
from livekit import rtc
from livekit.agents import (
    NOT_GIVEN,
    Agent,
    AgentServer,
    AgentSession,
    APIConnectOptions,
    APIStatusError,
    JobContext,
    JobProcess,
    cli,
    inference,
    llm,
    metrics,
    room_io,
    tokenize,
)
from livekit.plugins import elevenlabs, openai, silero

import words
from asks import Asks
from called import Called, jev
from listen import ASIDE, Listener
from talk import GREETING, Talker

logger = logging.getLogger("acorn-voice")

ACORN_URL = os.environ.get("ACORN_URL", "http://127.0.0.1:7777").rstrip("/")
ACORN_SECRET = os.environ.get("ACORN_VOICE_SECRET", "")
AGENT_NAME = os.environ.get("ACORN_VOICE_AGENT", "acorn-voice")

# A bot turn can run for minutes (tools, approvals). Never retry: a retry
# would send the user's words to the bot a second time.
TURN_OPTIONS = APIConnectOptions(max_retry=0, timeout=30.0)


class Acorn:
    """The worker's calls to the Acorn server for one voice session."""

    def __init__(self, http: aiohttp.ClientSession, session_id: str) -> None:
        self.http = http
        self.session_id = session_id
        self.base = f"{ACORN_URL}/api/internal/voice/sessions/{session_id}"
        self.headers = {"Authorization": f"Bearer {ACORN_SECRET}"}

    async def config(self) -> dict[str, Any]:
        async with self.http.get(self.base, headers=self.headers, timeout=aiohttp.ClientTimeout(total=15)) as r:
            body = await r.json(content_type=None)
            if r.status != 200:
                err = (body or {}).get("error", {})
                raise RuntimeError(err.get("message") or f"Acorn answered {r.status}")
            return body

    async def post(self, path: str, body: dict[str, Any]) -> Any:
        async with self.http.post(self.base + path, headers=self.headers, json=body, timeout=aiohttp.ClientTimeout(total=10)) as r:
            if r.status >= 300:
                out = await r.json(content_type=None)
                raise RuntimeError(((out or {}).get("error") or {}).get("message") or f"Acorn answered {r.status}")
            return await r.json(content_type=None) if r.status == 200 else None

    async def get(self, path: str) -> Any:
        async with self.http.get(self.base + path, headers=self.headers, timeout=aiohttp.ClientTimeout(total=10)) as r:
            r.raise_for_status()
            return await r.json(content_type=None)

    async def delete(self, path: str) -> None:
        async with self.http.delete(self.base + path, headers=self.headers, timeout=aiohttp.ClientTimeout(total=10)):
            pass

    def turn(self, text: str):
        """Sends what the user said; yields the reply events (dicts)."""
        return self.stream("/turn", text)

    async def stream(self, path: str, text: str):
        async with self.http.post(
            self.base + path,
            headers=self.headers,
            json={"text": text},
            timeout=aiohttp.ClientTimeout(total=None, sock_connect=10),
        ) as r:
            if r.status != 200:
                body = await r.json(content_type=None)
                err = (body or {}).get("error", {})
                yield {"type": "error", "text": err.get("message") or f"Acorn answered {r.status}"}
                return
            async for line in r.content:
                line = line.strip()
                if line:
                    yield json.loads(line)

    async def cancel(self) -> None:
        try:
            async with self.http.post(self.base + "/cancel", headers=self.headers, timeout=aiohttp.ClientTimeout(total=10)):
                pass
        except Exception:
            logger.exception("could not cancel the bot's turn")

    async def end(self) -> None:
        try:
            async with self.http.delete(self.base, headers=self.headers, timeout=aiohttp.ClientTimeout(total=5)):
                pass
        except Exception:
            pass


_kept: set[asyncio.Task[Any]] = set()


def keep(coro: Any) -> None:
    """Runs coro in the background and holds on to it until it is done."""
    t = asyncio.ensure_future(coro)
    _kept.add(t)
    t.add_done_callback(_done)


def _done(t: asyncio.Task[Any]) -> None:
    _kept.discard(t)
    if not t.cancelled() and t.exception():
        logger.warning("background step failed: %s", t.exception())


class Status:
    """The agent's acorn.* attributes, set without blocking the caller."""

    def __init__(self, room: rtc.Room) -> None:
        self.room = room
        self.values: dict[str, str] = {}

    def set(self, **kv: str) -> None:
        changed = {f"acorn.{k}": v for k, v in kv.items() if self.values.get(f"acorn.{k}") != v}
        if not changed:
            return
        self.values.update(changed)
        asyncio.ensure_future(self._send(changed))

    async def _send(self, kv: dict[str, str]) -> None:
        try:
            await self.room.local_participant.set_attributes(kv)
        except Exception:
            logger.exception("could not set attributes")


class AcornBrain(llm.LLM):
    """An "LLM" that is the Acorn bot: each reply is a bot turn."""

    def __init__(self, acorn: Acorn, status: Status) -> None:
        super().__init__()
        self.acorn = acorn
        self.status = status
        # User messages already sent to the bot (chat item ids).
        self.sent: set[str] = set()
        self.session: AgentSession | None = None

    async def follow(self, events: Any) -> None:
        """Speaks the rest of an answer that stopped for the user's OK. The
        turn that asked is over for the session, so that Asks can talk."""
        first, ended = "", False
        async for ev in events:
            kind = ev.get("type")
            if kind == "activity":
                self.status.set(activity=ev.get("text", ""))
            elif kind == "delta" and ev.get("text"):
                first = ev["text"]
                break
            elif kind == "error":
                first, ended = f"Sorry, that didn't work. {ev.get('text') or ''}", True
                break
            elif kind in ("done", "cancelled"):
                break
        self.status.set(activity="")
        if not first or not self.session:
            return

        async def rest() -> Any:
            nonlocal ended
            yield first
            if ended:
                return
            async for ev in events:
                if ev.get("type") == "delta":
                    yield ev.get("text", "")
                elif ev.get("type") == "activity":
                    self.status.set(activity=ev.get("text", ""))
                elif ev.get("type") in ("done", "cancelled", "error"):
                    break
            ended = True
            self.status.set(activity="")

        handle = self.session.say(rest())
        await handle
        if handle.interrupted and not ended:
            await self.acorn.cancel()

    @property
    def model(self) -> str:
        return "acorn-bot"

    @property
    def provider(self) -> str:
        return "Acorn"

    def chat(
        self,
        *,
        chat_ctx: llm.ChatContext,
        tools: list[llm.Tool] | None = None,
        conn_options: APIConnectOptions = TURN_OPTIONS,
        **_: Any,
    ) -> llm.LLMStream:
        return BotTurn(self, chat_ctx=chat_ctx, tools=tools or [], conn_options=TURN_OPTIONS)


class BotTurn(llm.LLMStream):
    async def _run(self) -> None:
        brain: AcornBrain = self._llm  # type: ignore[assignment]
        # The bot keeps its own history in the thread: send only what the
        # user said since the bot last spoke (more than one turn when a
        # reply was interrupted before it began).
        new: list[llm.ChatMessage] = []
        for item in reversed(self._chat_ctx.items):
            if item.type != "message":
                continue
            if item.role == "assistant":
                break
            if item.role == "user" and item.id not in brain.sent:
                new.append(item)
        new.reverse()
        text = " ".join((m.text_content or "").strip() for m in new).strip()
        if not text:
            return
        for m in new:
            brain.sent.add(m.id)

        chunk_id = f"acorn-{uuid.uuid4().hex[:12]}"
        finished = False
        spoke = False
        try:
            events = brain.acorn.turn(text)
            async for ev in events:
                kind = ev.get("type")
                if kind == "delta":
                    spoke = True
                    brain.status.set(activity="")
                    self._event_ch.send_nowait(
                        llm.ChatChunk(id=chunk_id, delta=llm.ChoiceDelta(role="assistant", content=ev.get("text", "")))
                    )
                elif kind == "activity":
                    brain.status.set(activity=ev.get("text", ""))
                elif kind == "error":
                    finished = True
                    msg = ev.get("text") or "The bot could not answer."
                    brain.status.set(activity="", error=msg)
                    if not spoke:
                        self._event_ch.send_nowait(
                            llm.ChatChunk(id=chunk_id, delta=llm.ChoiceDelta(role="assistant", content=f"Sorry, that didn't work. {msg}"))
                        )
                    return
                elif kind in ("done", "cancelled"):
                    finished = True
                    brain.status.set(activity="")
                    return
                elif kind == "approval":
                    finished = True
                    brain.status.set(activity="Waiting for your OK")
                    keep(brain.follow(events))
                    return
            finished = True
        except asyncio.CancelledError:
            # The user spoke over the bot (or ended the call): stop its turn.
            if not finished:
                asyncio.ensure_future(brain.acorn.cancel())
            brain.status.set(activity="")
            raise
        except aiohttp.ClientError as e:
            brain.status.set(activity="", error="Lost the connection to the Acorn server.")
            raise APIStatusError("Acorn server unreachable", status_code=503, retryable=False) from e


class VoiceAgent(Listener, Agent):
    def __init__(self, bot_name: str) -> None:
        super().__init__(instructions=f"You are {bot_name}, speaking through Acorn voice mode.")


# How turns are timed. The lab (server/voicelab) overrides single values with
# ACORN_VOICE_TUNE (JSON) to compare settings.
TUNE: dict[str, Any] = {
    "vad_silence": 0.25,  # quiet before the voice detector says "stopped"
    "min_delay": 0.6,  # shortest silence before the bot answers
    "unsure_delay": 1.0,  # when the user may be done
    "max_delay": 2.2,  # when the user is in the middle of a sentence
    "threshold": 0.6,  # end-of-turn odds from here on: done
    "unfinished": 0.25,  # below: in the middle of a sentence
    "stt": "manual",  # who commits words: "manual" (us) or "turn_prediction"
    "eager": 0.4,  # turn_prediction: probability to start thinking at
    "early_reply": True,  # think while waiting for the end of the turn
    "early_voice": False,  # make the audio early, too
    "min_interrupt": 0.5,  # seconds of voice that stop the bot
    **json.loads(os.environ.get("ACORN_VOICE_TUNE") or "{}"),
}


def prewarm(proc: JobProcess) -> None:
    # Loading the voice detector takes a moment; do it before a call starts.
    import openai.resources.chat.completions  # noqa: F401  (slow; else it blocks the first answer)

    proc.userdata["vad"] = silero.VAD.load(min_silence_duration=TUNE["vad_silence"])


def talker_models(t: dict[str, Any]) -> list[llm.LLM]:
    """The model that talks and the ones that step in when it is late."""
    router = "openrouter" in t["baseUrl"] or t["id"].startswith("openrouter/")
    # Thinking first would cost a second or more before each word.
    def one(m: str, hosts: list[str]) -> llm.LLM:
        how: dict[str, Any] = {"reasoning_effort": "none"}
        if router:
            # Gemini cannot stop thinking, only think little.
            think = {"effort": "minimal"} if m.startswith("google/") else {"enabled": False}
            how = {"extra_body": {"reasoning": think, "provider": {"only": hosts} if hosts else {"sort": "latency"}}}
        return openai.LLM(model=m, base_url=t["baseUrl"], api_key=t["apiKey"], max_completion_tokens=400, temperature=0.7, **how)

    return [one(t["model"], t.get("hosts") or []), *(one(m, []) for m in t.get("fallbacks") or [])]


class PatientDetector(inference.TurnDetector):
    """LiveKit's turn model with three waits instead of two.

    It gives the odds that the user is done. Finished sentences score 0.3 to
    1, a pause in the middle of one 0 to 0.45. So: sure -> min_delay, unsure
    -> a second, clearly unfinished -> max_delay.
    """

    session: AgentSession | None = None

    def stream(self, **kw: Any) -> Any:
        s = super().stream(**kw)
        predict = s.predict

        def watched(*a: Any, **k: Any) -> Any:
            fut = predict(*a, **k)
            fut.add_done_callback(self._odds)
            return fut

        s.predict = watched  # type: ignore[method-assign]
        return s

    def _odds(self, fut: Any) -> None:
        if self.session is None or fut.cancelled() or fut.exception():
            return
        p = getattr(fut.result(), "end_of_turn_probability", None)
        if p is not None:
            wait = TUNE["max_delay"] if p < TUNE["unfinished"] else TUNE["unsure_delay"]
            self.session.update_options(endpointing_opts={"max_delay": wait})


server = AgentServer(
    # The health page is for this machine only.
    host="127.0.0.1",
    port=int(os.environ.get("ACORN_VOICE_WORKER_PORT", "7883")),
    num_idle_processes=int(os.environ.get("ACORN_VOICE_IDLE", "1")),
    setup_fnc=prewarm,
    # The default refuses calls while the machine is busy (CPU over 70 %):
    # the user would hear nothing. There is no other worker to take the
    # call, so always answer.
    load_fnc=lambda: 0.0,
    log_level=os.environ.get("ACORN_VOICE_LOG", "info"),
)


@server.rtc_session(agent_name=AGENT_NAME)
async def entrypoint(ctx: JobContext) -> None:
    meta = json.loads(ctx.job.metadata or "{}")
    session_id = meta.get("sessionId", "")
    http = aiohttp.ClientSession()
    acorn = Acorn(http, session_id)
    try:
        cfg = await acorn.config()
    except Exception as e:
        logger.error("no config for voice session %s: %s", session_id, e)
        await http.close()
        ctx.shutdown(reason=str(e))
        return

    settings = cfg["settings"]
    key = cfg["elevenLabsKey"]
    language, second = settings.get("language") or NOT_GIVEN, settings.get("secondLanguage") or ""
    vad = ctx.proc.userdata.get("vad") or silero.VAD.load(min_silence_duration=TUNE["vad_silence"])

    await ctx.connect()
    status = Status(ctx.room)
    mode = {"value": "name_only" if settings.get("answer") == "name" else "hands_free"}
    status.set(activity="", error="", mode=mode["value"], open="")

    bot_name = cfg.get("botName") or "the bot"
    # The lab puts a stand-in for ElevenLabs here.
    where = {"base_url": os.environ["ACORN_ELEVENLABS_URL"]} if os.environ.get("ACORN_ELEVENLABS_URL") else {}
    stt = elevenlabs.STT(
        api_key=key,
        model="scribe_v3_live",
        # The session decides when the user is done (turn model below) and
        # then asks Scribe for the final words at once. Scribe's own turn
        # prediction cut people off in the middle of a sentence.
        commit_strategy=TUNE["stt"],
        **({"eager_end_of_turn_threshold": TUNE["eager"], "vad": vad} if TUNE["stt"] == "turn_prediction" else {}),
        language_code=language,
        # Without these a short or unclear word can come out in any language.
        **({"secondary_languages": [second]} if second else {}),
        tag_audio_events=False,
        # Names Scribe should know.
        keyterms=cfg.get("keyterms") or [w for w in ["Acorn", bot_name[:20]] if w],
        **where,
        enable_logging=False,
    )
    tts = elevenlabs.TTS(
        api_key=key,
        # Raw audio: the default (MP3) has to be decoded first.
        encoding="pcm_24000",
        # A short first sentence is spoken at once, not joined to the next.
        word_tokenizer=tokenize.blingfire.SentenceTokenizer(min_sentence_len=8),
        **where,
        voice_id=settings["voiceId"],
        model=settings.get("model") or "eleven_flash_v2_5",
        language=NOT_GIVEN if second else language,
        voice_settings=elevenlabs.VoiceSettings(
            stability=0.5, similarity_boost=0.75, speed=max(0.8, min(1.2, float(settings.get("speed") or 1)))
        ),
        enable_logging=False,
    )
    say_like, write_like = words.spoken(cfg.get("terms")), words.written(cfg.get("terms"))
    interruptions = bool(settings.get("interruptions", True))
    turn_model = PatientDetector(version="v1-mini", unlikely_threshold=TUNE["threshold"])
    models = talker_models(cfg["talker"]) if cfg.get("talker") else []
    talker = Talker(acorn, status, cfg.get("prompt") or "", models) if models else None
    agent = talker or VoiceAgent(bot_name)
    agent.write_like = write_like
    agent.called = Called(bot_name, settings.get("callWords") or [], jev(http, cfg["decider"]) if cfg.get("decider") else None)
    # The talker asks its models itself (Talker.llm_node). The session gets one
    # that is never asked: it counts the errors of its own model and ends the
    # call after a few, even when another model answered.
    spare = talker_models(cfg["talker"])[0] if talker else None
    brain = None if talker else AcornBrain(acorn, status)
    session: AgentSession = AgentSession(
        stt=stt,
        vad=vad,
        llm=spare if talker else brain,
        tts=tts,
        turn_handling={
            # LiveKit's turn model (runs on this machine, ~70 ms) listens to
            # how the user speaks: "I'm exploring…" with a pause does not
            # end the turn, a finished sentence does.
            "turn_detection": turn_model,
            # Silence before the turn ends (see PatientDetector and TUNE).
            # Scribe returns the last words after ~0.5 s: a turn that ends
            # sooner would lose them to a second turn.
            "endpointing": {"min_delay": TUNE["min_delay"], "max_delay": TUNE["max_delay"]},
            "interruption": {
                "enabled": interruptions,
                # "adaptive" needs LiveKit Cloud; voice detection runs here.
                "mode": "vad",
                # Half a second of voice pauses the bot at once...
                "min_duration": TUNE["min_interrupt"],
                "min_words": 0,
                # ...and when no words follow (a cough, "mm-hm", noise) it
                # goes on after 1.5 s of quiet.
                "resume_false_interruption": True,
                "false_interruption_timeout": 1.5,
            },
            # The talker may think ahead: a reply to words that change is
            # thrown away unheard. The bot's brain never gets guesses.
            "preemptive_generation": {"enabled": bool(talker) and TUNE["early_reply"], "preemptive_tts": TUNE["early_voice"]},
        },
        user_away_timeout=None,
        # The apps cancel echo on the device (WebRTC voice processing), so
        # the user can interrupt from the first word the bot says. (The
        # default ignores and drops the user for 3 s after the bot starts.)
        aec_warmup_duration=None,
        tts_text_transforms=["filter_markdown", "filter_emoji", *([say_like.stream] if say_like else [])],
    )

    turn_model.session = session
    if brain:
        brain.session = session

    async def note(text: str) -> None:
        if talker:  # the bot's own brain hears of it from its tool
            await talker.note(text)

    def log(role: str, text: str) -> None:
        if not talker:
            agent.line(role, text)
        if talker:
            talker.heard(role, text, False)
        else:
            keep(acorn.post("/log", {"role": role, "text": text.strip(), "interrupted": False}))

    agent.on_open = lambda on: status.set(open="1" if on else "")
    if not agent.called.ask:  # each line needs the name: the app says so
        status.set(open="never")
    asks = Asks(acorn, lambda: session, talker._floor if talker else asyncio.Lock(), note=note, log=log, talks=talker is not None)
    agent.asks = asks

    def set_mode(want: str) -> str:
        if want == "push_to_talk":
            session.update_options(turn_detection="manual")
            session.input.set_audio_enabled(False)
        elif mode["value"] == "push_to_talk":
            session.update_options(turn_detection=turn_model)
            session.input.set_audio_enabled(True)
        mode["value"] = want
        agent.set_quiet(want == "name_only")
        asks.call_name = bot_name if want == "name_only" else ""
        status.set(mode=want)
        logger.info("mode: %s", want)
        return want

    if talker:
        talker.set_mode = set_mode

    @session.on("error")
    def _on_error(ev: Any) -> None:
        err = getattr(ev, "error", ev)
        logger.warning("session error: %s", err)
        recoverable = getattr(err, "recoverable", True)
        if not recoverable:
            source = type(getattr(ev, "source", None)).__name__
            if "quota" in str(getattr(err, "error", err)):
                status.set(error="Your ElevenLabs credits are used up. Voice mode works again when they renew or you upgrade your plan.")
                return
            if "TTS" in source:
                status.set(error="ElevenLabs could not speak: " + str(getattr(err, "error", err)))
            elif "STT" in source:
                status.set(error="ElevenLabs could not hear you: " + str(getattr(err, "error", err)))

    @session.on("user_input_transcribed")
    def _on_heard(ev: Any) -> None:
        logger.debug("heard final=%s %r", getattr(ev, "is_final", None), getattr(ev, "transcript", ""))
        if getattr(ev, "is_final", False) and status.values.get("acorn.error"):
            status.set(error="")

    @session.on("agent_state_changed")
    def _on_agent_state(ev: Any) -> None:
        logger.debug("agent %s -> %s", ev.old_state, ev.new_state)
        if ev.new_state == "speaking":
            agent.bot_began()
        if ev.old_state == "speaking":
            agent.bot_ended()
        if talker:
            talker.sound()

    @session.on("user_state_changed")
    def _on_user_state(ev: Any) -> None:
        logger.debug("user %s -> %s", ev.old_state, ev.new_state)
        if talker:
            talker.sound()
        if ev.new_state == "speaking":
            asks.user_started()
            agent.user_began()
        if ev.old_state == "speaking":
            agent.user_ended()

    @session.on("metrics_collected")
    def _on_metrics(ev: Any) -> None:
        # One line per step, to see where the time goes in worker.log.
        m = ev.metrics
        if isinstance(m, metrics.EOUMetrics):
            logger.info("timing: turn end %.2fs after speech, words %.2fs", m.end_of_utterance_delay, m.transcription_delay)
        elif isinstance(m, metrics.LLMMetrics):
            logger.info("timing: bot first words %.2fs, whole answer %.2fs", m.ttft, m.duration)
        elif isinstance(m, metrics.TTSMetrics):
            logger.info("timing: voice first audio %.2fs", m.ttfb)

    @session.on("agent_false_interruption")
    def _on_false_interruption(ev: Any) -> None:
        logger.debug("false interruption, resumed=%s", getattr(ev, "resumed", None))

    @session.on("conversation_item_added")
    def _on_item(ev: Any) -> None:
        item = ev.item
        logger.debug("item %s interrupted=%s %r", getattr(item, "role", "?"), getattr(item, "interrupted", None),
                     (getattr(item, "text_content", "") or "")[:120])
        if (getattr(item, "text_content", "") or "").startswith(ASIDE):
            return  # said to somebody else: not a line of the call
        if talker and getattr(item, "role", "") in ("user", "assistant"):
            talker.heard(item.role, item.text_content or "", bool(getattr(item, "interrupted", False)))
        elif not talker and getattr(item, "role", "") in ("user", "assistant"):
            agent.line(item.role, item.text_content or "")

    async def on_close() -> None:
        asks.close()
        if talker:
            await talker.close()
        await acorn.end()
        await http.close()

    ctx.add_shutdown_callback(on_close)

    await session.start(
        agent=agent,
        room=ctx.room,
        room_options=room_io.RoomOptions(close_on_disconnect=True, delete_room_on_close=True),
    )

    set_mode(mode["value"])
    asks.start()
    if talker:
        talker.start_log()
        if mode["value"] == "hands_free":  # among others, do not speak up first
            session.generate_reply(instructions=GREETING, tool_choice="none")

    lp = ctx.room.local_participant

    @lp.register_rpc_method("acorn.interrupt")
    async def _interrupt(_: rtc.RpcInvocationData) -> str:
        try:
            await session.interrupt(force=True)
        except RuntimeError:
            pass
        if not talker:  # work in the background goes on
            await acorn.cancel()
        return "ok"

    @lp.register_rpc_method("acorn.mode")
    async def _mode(data: rtc.RpcInvocationData) -> str:
        want = json.loads(data.payload or "{}").get("mode", "hands_free")
        return set_mode(want if want in ("push_to_talk", "name_only") else "hands_free")

    @lp.register_rpc_method("acorn.ptt.start")
    async def _ptt_start(_: rtc.RpcInvocationData) -> str:
        try:
            await session.interrupt(force=True)
        except RuntimeError:
            pass
        session.clear_user_turn()
        session.input.set_audio_enabled(True)
        return "ok"

    @lp.register_rpc_method("acorn.ptt.end")
    async def _ptt_end(_: rtc.RpcInvocationData) -> str:
        session.input.set_audio_enabled(False)
        session.commit_user_turn(transcript_timeout=5.0)
        return "ok"

    @lp.register_rpc_method("acorn.ptt.cancel")
    async def _ptt_cancel(_: rtc.RpcInvocationData) -> str:
        session.input.set_audio_enabled(False)
        session.clear_user_turn()
        return "ok"


if __name__ == "__main__":
    cli.run_app(server)
