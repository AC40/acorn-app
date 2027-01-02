"""Quiet listening, and what both kinds of agent do with the user's words
before a model sees them.

Quiet listening has two states. At rest the bot answers only when it is
called by name. That opens a conversation: now each line that is still for
the bot is answered, without the name. It ends when the user says so, after
AWAY_LINES lines for somebody else, or REST seconds without a word for or
from the bot."""

from __future__ import annotations

import asyncio
import logging
import time
from collections import deque
from typing import Any, AsyncIterable, Callable

from livekit.agents import Agent, StopResponse, llm

from acorn import Acorn, Status
from asks import Asks
from called import AWAY, STILL, TO_IT, TO_OTHERS, Called
from nods import hesitates, nods
from notes import ASIDE
from who import Turn, Who
from words import Replacer

logger = logging.getLogger("acorn-voice")

REST = 30.0
AWAY_LINES = 2
ANSWER = 12.0
OWED = 6.0
VOICE_WAIT = 0.4

HANDS_FREE, NAME_ONLY, PUSH_TO_TALK = "hands_free", "name_only", "push_to_talk"


class Conversation:
    """Who said what when, and whether the bot is meant. on_open is told when
    `open` changes. now is the time in seconds, from any start."""

    def __init__(self, called: Called, on_open: Callable[[bool], None], now: Callable[[], float] = time.monotonic) -> None:
        self.called = called
        self._on_open = on_open
        self._now = now
        self.quiet = False
        self.open = False
        self.lines: deque[str] = deque(maxlen=12)
        self._began = self._ended = 0.0
        self.bot_spoke_at = 0.0
        self._bot_ended = 0.0
        self.bot_asks = True
        self._over_bot = False
        self._only_name = False
        self._called_at = 0.0
        self._with_it = 0.0
        self._away = 0
        self._timer: asyncio.TimerHandle | None = None

    def line(self, role: str, text: str, to_others: bool = False) -> None:
        if text := " ".join(text.split()):
            name = self.called.name
            who = name if role != "user" else TO_OTHERS if to_others else TO_IT.format(name=name)
            self.lines.append(f"{who}: {text}")

    def user_began(self) -> None:
        self._began = self._now()
        self._over_bot = self.bot_spoke_at > self._bot_ended

    def no_turn(self, text: str) -> bool:
        """A sound that wants no answer and must not stop the bot. After a
        question of the bot, "yeah" is an answer."""
        return hesitates(text) or self._over_bot and not self.bot_asks and nods(text)

    def user_ended(self) -> None:
        self._ended = self._now()

    def words_late(self) -> float | None:
        """Seconds since the user stopped; None while they speak."""
        return self._now() - self._ended if self._ended > self._began else None

    def bot_began(self) -> None:
        self.bot_spoke_at = self._now()

    def bot_ended(self) -> None:
        self._bot_ended = self._with_it = self._now()

    def set_quiet(self, on: bool) -> None:
        self.quiet, self._only_name, self._called_at = on, False, 0.0
        self.rest()

    def open_up(self) -> None:
        """They talk with the bot: from now on without its name. Needs the
        model that knows whom a line is for."""
        if not (self.quiet and self.called.ask):
            return
        self._with_it, self._away = self._now(), 0
        if not self.open:
            self._set_open(True)
            self.look_at_clock()

    def rest(self) -> None:
        """Back to listening, without a word."""
        if self._timer:
            self._timer.cancel()
            self._timer = None
        self._away = 0
        if self.open:
            self._set_open(False)

    def _set_open(self, on: bool) -> None:
        self.open = on
        logger.info("conversation: %s", "open" if on else "at rest")
        self._on_open(on)

    def look_at_clock(self) -> None:
        """Ends a conversation whose time is over; else looks again later."""
        now = self._now()
        left = self._with_it + REST - now
        busy = self._began > self._ended or now - self._ended < 2.0 or self.bot_spoke_at > self._bot_ended
        if left <= 0 and not busy:
            self.rest()
        else:
            self._timer = asyncio.get_running_loop().call_later(max(left, 0.5), self.look_at_clock)

    @property
    def among_others(self) -> bool:
        """The talk in the room is not with the bot right now."""
        return self.quiet and (not self.open or self._away > 0)

    @property
    def unanswered(self) -> bool:
        """The bot was spoken to and has not said a word since."""
        return self._called_at > self.bot_spoke_at and self._began - self._called_at < OWED

    @property
    def _follows_name(self) -> bool:
        return self._only_name and self._began - self._bot_ended < ANSWER

    def may_be_meant(self, text: str) -> bool:
        """Costs nothing: whether it is worth asking (and thinking ahead)."""
        return not self.quiet or self.open or bool(self.called.names.find(text)) or self.unanswered or self._follows_name

    async def meant(self, text: str) -> bool:
        ok = await self._is_meant(text)
        if ok:
            self._called_at = self._now()
            self.open_up()
        elif self._away >= AWAY_LINES:
            self.rest()
        return ok

    async def _is_meant(self, text: str) -> bool:
        names, before = self.called.names, list(self.lines)
        if names.find(text):
            if await self.called.meant(text, before):
                self._only_name = names.only(text)
                if self._only_name:
                    self.bot_ended()
                return True
            if names.surely(text):
                self._away += 1
                return False
        elif self._follows_name:
            self._only_name = False
            return True
        if not self.open:
            return self.unanswered and not self.called.ask
        odds = await self.called.still(text, before)
        if odds is None:
            return self.unanswered
        self._away += odds < AWAY
        return odds >= (AWAY if self.unanswered else STILL)


class Listener(Agent):
    """What the call needs of an agent. Talker has a talking model, VoiceAgent
    (brain.py) reads out what the bot's own brain says."""

    talks: bool
    session_model: llm.LLM
    models: list[llm.LLM] = []

    def __init__(self, acorn: Acorn, status: Status, talk: Conversation, *, turns: Any, write_like: Replacer, who: Who | None, instructions: str) -> None:
        super().__init__(instructions=instructions)
        self.acorn = acorn
        self.status = status
        self.talk = talk
        self.mode = HANDS_FREE
        self.only_speaker = asyncio.Lock()
        self.asks = Asks(acorn, lambda: self.session, self.only_speaker, note=self.note, log=self.log, talks=self.talks)
        self._turns = turns
        self._write_like = write_like
        self.who = who
        self.voices: dict[str, Turn] = {}
        self._question = ""

    def begin(self) -> None:
        """The call is connected."""
        self.asks.start()

    async def close(self) -> None:
        self.asks.close()
        if self.who:
            self.who.close()

    def set_mode(self, want: str) -> None:
        if want == PUSH_TO_TALK:
            self.session.update_options(turn_detection="manual")
            self.session.input.set_audio_enabled(False)
        elif self.mode == PUSH_TO_TALK:
            self.session.update_options(turn_detection=self._turns)
            self.session.input.set_audio_enabled(True)
        self.mode = want
        self.talk.set_quiet(want == NAME_ONLY)
        self.asks.call_name = self.talk.called.name if want == NAME_ONLY else ""
        self.status.set(mode=want)
        logger.info("mode: %s", want)

    def heard(self, role: str, text: str, interrupted: bool) -> None:
        """A line of the talk, once it was said."""
        self.talk.line(role, text)

    def log(self, role: str, text: str) -> None:
        """The same for words that Asks took: no model gets to see them."""
        raise NotImplementedError

    async def note(self, text: str) -> None:
        """Tells the talking model what happened beside the talk."""

    def sound(self) -> None:
        """Somebody began or stopped speaking."""

    async def interrupt(self) -> None:
        """The user pressed stop."""

    def overhear(self, text: str, turn: Turn | None) -> None:
        """Said near the bot, not to it."""

    def owe(self, message: llm.ChatMessage) -> None:
        """Words for somebody else stopped the answer to self._question. This
        is their message: it has to bring that answer once more."""
        raise NotImplementedError

    async def _whose(self, message: llm.ChatMessage) -> Turn | None:
        """Who said it. Only an answer to a request waits until that is known."""
        if not self.who:
            return None
        turn = self.voices[message.id] = self.who.take()
        if self.asks.open:
            await self.who.ready(turn, VOICE_WAIT)
        return turn

    async def on_user_turn_completed(self, turn_ctx: llm.ChatContext, new_message: llm.ChatMessage) -> None:
        text, names = new_message.text_content or "", self.talk.called.names
        turn = await self._whose(new_message)
        if not self.talk.quiet:
            if await self.asks.answer(text, turn):
                raise StopResponse()
            return
        if (self.asks.reading_back or names.surely(text)) and await self.asks.answer(names.strip(text), turn):
            raise StopResponse()
        if not text.strip():
            raise StopResponse()
        owed = self.talk.unanswered
        if await self.talk.meant(text):
            self._question = text
            return
        self.talk.line("user", text, to_others=True)
        if owed:
            new_message.content = [f"{ASIDE}\"{text}\""]
            self.owe(new_message)
            return
        self.overhear(text, turn)
        raise StopResponse()

    async def stt_node(self, audio: AsyncIterable[Any], model_settings: Any) -> AsyncIterable[Any]:
        async for ev in Agent.default.stt_node(self, self._listened(audio) if self.who else audio, model_settings):  # type: ignore[arg-type]
            for a in ev.alternatives:
                a.text = self._write_like(a.text)
            if ev.alternatives and not self.asks.open and self.mode != PUSH_TO_TALK and self.talk.no_turn(ev.alternatives[0].text):
                continue
            yield ev

    async def _listened(self, audio: AsyncIterable[Any]) -> AsyncIterable[Any]:
        async for frame in audio:
            self.who.hear(frame)
            yield frame
