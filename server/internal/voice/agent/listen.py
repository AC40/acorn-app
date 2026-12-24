"""What both kinds of voice agent do with the user's words before a model
sees them: approvals, the user's spelling, and quiet listening (called.py)."""

from __future__ import annotations

import logging
import time
from collections import deque
from typing import Any, AsyncIterable

from livekit.agents import Agent, StopResponse, llm

logger = logging.getLogger("acorn-voice")

ANSWER = 12.0  # seconds after the bot's own question in which an answer needs no name
GO_ON = 1.5  # seconds of the bot's answer in which the user may still finish their sentence
OWED = 6.0  # seconds after a call in which its answer can still be on its way
ASIDE = "Overheard, not said to you: "
KEEP = 6000  # characters of what was overheard that the bot still knows


class Listener:
    asks: Any = None  # asks.Asks
    write_like: Any = None  # words.Replacer
    called: Any = None  # called.Called
    quiet = False  # answer only when called by name

    _told_lines: deque[str] | None = None  # the last lines, whoever spoke
    _heard: list[llm.ChatMessage] | None = None  # said near the bot, not to it
    _bot_ended = 0.0  # when the bot last stopped speaking
    _began = 0.0  # when the user last began to speak
    _only_name = False  # they said just the name: what follows is for the bot
    _asked = False  # the bot's last line was a question
    _called = 0.0  # when the bot was last called
    _bot_began = 0.0  # when the bot last began to speak

    # --- who said what, when ---

    @property
    def lines(self) -> deque[str]:
        if self._told_lines is None:
            self._told_lines = deque(maxlen=12)
        return self._told_lines

    @property
    def overheard(self) -> list[llm.ChatMessage]:
        if self._heard is None:
            self._heard = []
        return self._heard

    def line(self, role: str, text: str) -> None:
        if text := " ".join(text.split()):
            self.lines.append(f"{'user' if role == 'user' else self.called.name if self.called else 'assistant'}: {text}")
            if role != "user":
                self._asked = text.rstrip("\"'”’ ").endswith("?")

    def user_began(self) -> None:
        self._began = time.monotonic()

    def bot_began(self) -> None:
        self._bot_began = time.monotonic()

    def bot_ended(self) -> None:
        self._bot_ended = time.monotonic()

    def set_quiet(self, on: bool) -> None:
        self.quiet, self._only_name, self._asked, self._called = on, False, False, 0.0

    # --- quiet listening ---

    def _may_follow(self) -> bool:
        return (self._only_name or self._asked) and self._began - self._bot_ended < ANSWER

    @property
    def _unanswered(self) -> bool:
        """The bot was called and has not said a word since."""
        return self._called > self._bot_began and self._began - self._called < OWED

    def _may_go_on(self) -> bool:
        """They called the bot and paused; its answer stopped when they went on."""
        return bool(self._called) and (self._unanswered or self._began - self._bot_began < GO_ON)

    def may_be_meant(self, text: str) -> bool:
        """Costs nothing: whether it is worth asking (and thinking ahead)."""
        return not self.quiet or not self.called or bool(self.called.names.find(text)) or self._may_go_on() or self._may_follow()

    async def _meant(self, text: str) -> bool:
        ok = await self._is_meant(text)
        if ok:
            self._called = time.monotonic()
        return ok

    async def _is_meant(self, text: str) -> bool:
        if self.called.names.find(text):
            ok = await self.called.meant(text, list(self.lines))
            self._only_name = ok and self.called.names.only(text)
            if self._only_name:
                self.bot_ended()  # they may go on before it says "Yeah?"
            return ok
        if not self._only_name and self._may_go_on() and await self.called.goes_on(text, list(self.lines), self._unanswered):
            return True
        if not self._may_follow():
            return False
        if self._only_name:  # "Pac?" "Yes?" "What's the time?"
            self._only_name = False
            return True
        self._asked = False  # only the first words after a question can be its answer
        return await self.called.follows(text, list(self.lines))

    def _overhear(self, text: str) -> None:
        self.line("user", text)
        self.overheard.append(llm.ChatMessage(role="user", content=[text]))
        size = sum(len(m.text_content or "") for m in self.overheard)
        while size > KEEP:
            size -= len(self.overheard.pop(0).text_content or "")

    def with_overheard(self, ctx: llm.ChatContext) -> llm.ChatContext:
        """ctx with what was said near the bot, where it was said."""
        if not self.overheard:
            return ctx
        ctx = ctx.copy()
        for m in self.overheard:
            ctx.insert(llm.ChatMessage(role="system", content=[f"{ASIDE}\"{m.text_content}\""], created_at=m.created_at))
        return ctx

    async def on_user_turn_completed(self, turn_ctx: llm.ChatContext, new_message: llm.ChatMessage) -> None:
        # Only live speech gets here; typed text goes another way.
        text = new_message.text_content or ""
        if not (self.quiet and self.called):
            if self.asks and await self.asks.answer(text):
                raise StopResponse()
            return
        # In a room with others a "yes" may be for them: it decides something
        # only together with the name. While a yes is read back, each word
        # counts, so that an objection never gets lost.
        if self.asks and (self.asks.reading_back or self.called.names.surely(text)) and await self.asks.answer(self.called.names.strip(text)):
            raise StopResponse()
        if not text.strip():
            raise StopResponse()
        owed = self._unanswered
        if await self._meant(text):
            return
        if owed:
            # Somebody spoke before the bot answered, and that stopped its
            # answer. It is still owed.
            self.line("user", text)
            new_message.content = [f"{ASIDE}\"{text}\" Now answer what you were asked before."]
            return
        self._overhear(text)
        raise StopResponse()

    async def stt_node(self, audio: AsyncIterable[Any], model_settings: Any) -> AsyncIterable[Any]:
        async for ev in Agent.default.stt_node(self, audio, model_settings):  # type: ignore[arg-type]
            if self.write_like:
                for a in getattr(ev, "alternatives", None) or []:
                    a.text = self.write_like(a.text)
            yield ev
