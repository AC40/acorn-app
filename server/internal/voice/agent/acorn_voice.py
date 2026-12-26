"""Acorn voice worker: one LiveKit agent per voice conversation.

The Acorn server starts this process (internal/voice/supervisor.go) and
dispatches it into a room when an app opens voice mode. The worker hears
the user (ElevenLabs Scribe, live), decides when they finished (LiveKit's
turn model plus voice detection, on this machine) and speaks (ElevenLabs;
speech.py has the other providers).
What it says comes from a fast model that knows the bot and hands real work
to the bot's brain (talk.py). Without a key for such a model, every turn
goes to the bot's brain and its reply is read aloud (brain.py).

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

import json
import logging
import os
from typing import Any

import aiohttp
from livekit import rtc
from livekit.agents import NOT_GIVEN, AgentServer, AgentSession, JobContext, JobProcess, cli, inference, llm, metrics, room_io, tokenize
from livekit.plugins import elevenlabs, openai, silero

import speech
import words
from acorn import Acorn, Status
from brain import VoiceAgent
from called import Called, jev
from listen import HANDS_FREE, NAME_ONLY, PUSH_TO_TALK, Conversation, Listener
from notes import ASIDE
from talk import Talker
from used import Used
from who import VOICES, Who

logger = logging.getLogger("acorn-voice")

ACORN_URL = os.environ.get("ACORN_URL", "http://127.0.0.1:7777").rstrip("/")
ACORN_SECRET = os.environ.get("ACORN_VOICE_SECRET", "")
AGENT_NAME = os.environ.get("ACORN_VOICE_AGENT", "acorn-voice")

# How turns are timed. The lab (server/voicelab) overrides single values with
# ACORN_VOICE_TUNE (JSON) to compare settings.
TUNE: dict[str, Any] = {
    "vad_silence": 0.25,  # quiet before the voice detector says "stopped"
    "min_delay": 0.6,  # shortest silence before the bot answers
    "unsure_delay": 1.0,  # when the user may be done
    "max_delay": 2.2,  # when the user is in the middle of a sentence
    "threshold": 0.6,  # end-of-turn odds from here on: done
    "unfinished": 0.25,  # below: in the middle of a sentence
    "early_reply": True,  # think while waiting for the end of the turn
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
    pace: speech.Pace | None = None  # when words can come late

    @property
    def min_delay(self) -> float:
        return self.pace.wait if self.pace else TUNE["min_delay"]

    def words_came(self, late: float) -> None:
        """The last words of a turn were here late seconds after it ended."""
        if self.pace and self.session:
            self.pace.heard(late + TUNE["vad_silence"])
            self.session.update_options(endpointing_opts={"min_delay": self.min_delay})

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
            self.session.update_options(endpointing_opts={"max_delay": max(wait, self.min_delay)})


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


def make_agent(cfg: dict[str, Any], acorn: Acorn, status: Status, http: aiohttp.ClientSession, turns: PatientDetector) -> Listener:
    decider = jev(http, cfg["decider"]) if cfg["decider"] else None
    called = Called(cfg["botName"], cfg["settings"]["callWords"], decider)
    # Without a decision model each line needs the name: the app says so.
    status.set(open="" if decider else "never")
    talk = Conversation(called, lambda on: status.set(open="1" if on else ""))
    taught = cfg.get("voicePrint")  # the user has taught their voice
    how: dict[str, Any] = {"turns": turns, "write_like": words.written(cfg["terms"]),
                           "who": Who(taught["model"], taught["print"], TUNE["vad_silence"]) if taught else None}
    if cfg["talker"]:
        return Talker(acorn, status, talk, cfg["prompt"] + (VOICES if taught else ""), talker_models(cfg["talker"]), talker_models(cfg["talker"])[0], **how)
    return VoiceAgent(acorn, status, talk, **how)


def make_session(cfg: dict[str, Any], agent: Listener, vad: Any, turns: PatientDetector) -> AgentSession:
    settings, key = cfg["settings"], cfg["elevenLabsKey"]
    hears, speaks = cfg.get("hear"), cfg.get("speak")  # None: ElevenLabs
    language, second = settings["language"] or NOT_GIVEN, settings["secondLanguage"]
    # The lab puts a stand-in for ElevenLabs here.
    where = {"base_url": os.environ["ACORN_ELEVENLABS_URL"]} if os.environ.get("ACORN_ELEVENLABS_URL") else {}
    stt = speech.hear(hears, [x for x in (settings["language"], second) if x], cfg["keyterms"], vad) if hears else elevenlabs.STT(
        api_key=key,
        model="scribe_v3_live",
        # The session decides when the user is done (turn model below) and
        # then asks Scribe for the final words at once. Scribe's own turn
        # prediction cut people off in the middle of a sentence.
        commit_strategy="manual",
        language_code=language,
        # Without these a short or unclear word can come out in any language.
        **({"secondary_languages": [second]} if second else {}),
        tag_audio_events=False,
        # Names Scribe should know.
        keyterms=cfg["keyterms"],
        **where,
        enable_logging=False,
    )
    tts = speech.speak(speaks, settings["speed"], agent.acorn.base + "/openai", ACORN_SECRET) if speaks else elevenlabs.TTS(
        api_key=key,
        # Raw audio: the default (MP3) has to be decoded first.
        encoding="pcm_24000",
        # A short first sentence is spoken at once, not joined to the next.
        word_tokenizer=tokenize.blingfire.SentenceTokenizer(min_sentence_len=8),
        **where,
        voice_id=settings["voiceId"],
        model=settings["model"],
        language=NOT_GIVEN if second else language,
        voice_settings=elevenlabs.VoiceSettings(stability=0.5, similarity_boost=0.75, speed=settings["speed"]),
        enable_logging=False,
    )
    say_like = words.spoken(cfg["terms"])
    session: AgentSession = AgentSession(
        stt=stt,
        vad=vad,
        llm=agent.session_model,
        tts=tts,
        turn_handling={
            # LiveKit's turn model (runs on this machine, ~70 ms) listens to
            # how the user speaks: "I'm exploring…" with a pause does not
            # end the turn, a finished sentence does.
            "turn_detection": turns,
            # Silence before the turn ends (see PatientDetector and TUNE).
            # Scribe returns the last words after ~0.5 s: a turn that ends
            # sooner would lose them to a second turn.
            "endpointing": {"min_delay": turns.min_delay, "max_delay": TUNE["max_delay"]},
            "interruption": {
                "enabled": settings["interruptions"],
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
            "preemptive_generation": {"enabled": agent.talks and TUNE["early_reply"], "preemptive_tts": False},
        },
        user_away_timeout=None,
        # The apps cancel echo on the device (WebRTC voice processing), so
        # the user can interrupt from the first word the bot says. (The
        # default ignores and drops the user for 3 s after the bot starts.)
        aec_warmup_duration=None,
        tts_text_transforms=["filter_markdown", "filter_emoji", *([say_like.stream] if say_like else [])],
    )
    turns.session = session
    return session


def error_text(kind: str, error: Any, hears: dict[str, Any] | None = None, speaks: dict[str, Any] | None = None) -> str:
    """What the app shows when a part of the session gave up; "" for a part
    that has its own way to tell. hears and speaks are the providers (None:
    ElevenLabs)."""
    part, service = {"tts_error": ("speak", speaks), "stt_error": ("hear you", hears)}.get(kind, ("", None))
    if not part:
        return ""
    if speech.used_up(error):
        return f"Your {speech.name(service)} credits are used up. Voice mode works again when they renew or you upgrade your plan."
    return f"{speech.name(service)} could not {part}: {speech.words(error)}"


class Call:
    """Ties the agent to what happens in the session and to what the app asks."""

    def __init__(self, session: AgentSession, agent: Listener, status: Status, turns: PatientDetector, cfg: dict[str, Any]) -> None:
        self.session, self.agent, self.status, self._turns = session, agent, status, turns
        self._services = cfg.get("hear"), cfg.get("speak")
        session.on("error", self._on_error)
        session.on("user_input_transcribed", self._on_words)
        session.on("agent_state_changed", self._on_agent_state)
        session.on("user_state_changed", self._on_user_state)
        session.on("conversation_item_added", self._on_item)
        session.on("metrics_collected", self._on_metrics)
        session.on("agent_false_interruption", lambda ev: logger.debug("false interruption, resumed=%s", ev.resumed))

    def _on_error(self, ev: Any) -> None:
        logger.warning("session error: %s", ev.error)
        text = error_text(ev.error.type, ev.error.error, *self._services)
        if text and not ev.error.recoverable:
            self.status.set(error=text)

    def _on_words(self, ev: Any) -> None:
        logger.debug("heard final=%s %r", ev.is_final, ev.transcript)
        if ev.is_final:
            self.status.set(error="")
            if (late := self.agent.talk.words_late()) is not None:
                self._turns.words_came(late)

    def _on_agent_state(self, ev: Any) -> None:
        logger.debug("agent %s -> %s", ev.old_state, ev.new_state)
        if ev.new_state == "speaking":
            self.agent.talk.bot_began()
        if ev.old_state == "speaking":
            self.agent.talk.bot_ended()
        self.agent.sound()

    def _on_user_state(self, ev: Any) -> None:
        logger.debug("user %s -> %s", ev.old_state, ev.new_state)
        self.agent.sound()
        if ev.new_state == "speaking":
            self.agent.asks.user_started()
            self.agent.talk.user_began()
            if self.agent.who:
                self.agent.who.began()
        if ev.old_state == "speaking":
            self.agent.talk.user_ended()
            if self.agent.who:
                self.agent.who.ended()

    def _on_item(self, ev: Any) -> None:
        item = ev.item
        if item.type != "message" or item.role not in ("user", "assistant"):
            return
        text = item.text_content or ""
        logger.debug("item %s interrupted=%s %r", item.role, item.interrupted, text[:120])
        if not text.startswith(ASIDE):  # said to somebody else: not a line of the call
            self.agent.heard(item.role, text, item.interrupted)

    def _on_metrics(self, ev: Any) -> None:
        # One line per step, to see where the time goes in worker.log.
        m = ev.metrics
        if isinstance(m, metrics.EOUMetrics):
            logger.info("timing: turn end %.2fs after speech, words %.2fs", m.end_of_utterance_delay, m.transcription_delay)
        elif isinstance(m, metrics.LLMMetrics):
            logger.info("timing: bot first words %.2fs, whole answer %.2fs", m.ttft, m.duration)
        elif isinstance(m, metrics.TTSMetrics):
            logger.info("timing: voice first audio %.2fs", m.ttfb)

    def answer_app(self, app: rtc.LocalParticipant) -> None:
        for name, method in {"acorn.interrupt": self._interrupt, "acorn.mode": self._mode, "acorn.ptt.start": self._button_down,
                             "acorn.ptt.end": self._button_up, "acorn.ptt.cancel": self._button_cancel}.items():
            app.register_rpc_method(name, method)

    async def _hush(self) -> None:
        try:
            await self.session.interrupt(force=True)
        except RuntimeError:
            pass  # the session is closing

    async def _interrupt(self, _: rtc.RpcInvocationData) -> str:
        await self._hush()
        await self.agent.interrupt()
        return "ok"

    async def _mode(self, data: rtc.RpcInvocationData) -> str:
        want = json.loads(data.payload or "{}").get("mode")
        self.agent.set_mode(want if want in (PUSH_TO_TALK, NAME_ONLY) else HANDS_FREE)
        return self.agent.mode

    async def _button_down(self, _: rtc.RpcInvocationData) -> str:
        await self._hush()
        self.session.clear_user_turn()
        self.session.input.set_audio_enabled(True)
        return "ok"

    async def _button_up(self, _: rtc.RpcInvocationData) -> str:
        self.session.input.set_audio_enabled(False)
        self.session.commit_user_turn(transcript_timeout=5.0)
        return "ok"

    async def _button_cancel(self, _: rtc.RpcInvocationData) -> str:
        self.session.input.set_audio_enabled(False)
        self.session.clear_user_turn()
        return "ok"


async def end(acorn: Acorn) -> None:
    try:
        await acorn.end()
    except Exception as e:
        logger.warning("could not end the voice session: %r", e)


@server.rtc_session(agent_name=AGENT_NAME)
async def entrypoint(ctx: JobContext) -> None:
    session_id = json.loads(ctx.job.metadata)["sessionId"]
    http = aiohttp.ClientSession()
    acorn = Acorn(http, ACORN_URL, ACORN_SECRET, session_id)
    try:
        cfg = await acorn.config()
    except Exception as e:
        logger.error("no config for voice session %s: %s", session_id, e)
        await end(acorn)
        await http.close()
        ctx.shutdown(reason=str(e))
        return

    await ctx.connect()
    status = Status(ctx.room)
    mode = NAME_ONLY if cfg["settings"]["answer"] == "name" else HANDS_FREE
    status.set(activity="", error="", mode=mode)
    turns = PatientDetector(version="v1-mini", unlikely_threshold=TUNE["threshold"])
    if cfg.get("hear"):
        turns.pace = speech.Pace(cfg["hear"], TUNE["min_delay"], TUNE["max_delay"])
    agent = make_agent(cfg, acorn, status, http, turns)
    session = make_session(cfg, agent, ctx.proc.userdata["vad"], turns)
    call = Call(session, agent, status, turns, cfg)
    used = Used(acorn, session.stt, session.tts, *agent.models)  # the turns of the bot's brain are counted by the server

    async def on_close() -> None:
        await agent.close()
        await used.close()
        await end(acorn)
        await http.close()

    ctx.add_shutdown_callback(on_close)
    await session.start(
        agent=agent,
        room=ctx.room,
        room_options=room_io.RoomOptions(close_on_disconnect=True, delete_room_on_close=True),
    )
    agent.set_mode(mode)
    agent.begin()
    used.start()
    call.answer_app(ctx.room.local_participant)


if __name__ == "__main__":
    cli.run_app(server)
