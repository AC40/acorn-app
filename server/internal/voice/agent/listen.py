"""What both kinds of voice agent do with the user's words before a model
sees them: approvals, the user's spelling, and quiet listening (called.py).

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

from called import AWAY, STILL, TO_IT, TO_OTHERS

logger = logging.getLogger("acorn-voice")

REST = 30.0  # seconds a conversation stays open without a word for or from the bot
AWAY_LINES = 2  # lines in a row, clearly for somebody else, that end it
ANSWER = 12.0  # seconds after just its name in which everything is for the bot
OWED = 6.0  # seconds after a call in which its answer can still be on its way
ASIDE = "Overheard, not said to you: "
FORGOT = (
    "Your notes begin at minute {minute}. You have listened since minute 0, but what was overheard before is gone: you do not know how the talk began or what came first. "
    "So when they ask about the beginning or the first thing, about everything, the whole talk or the evening, or about something that is not in the notes, "
    "say so first, in everyday words and never with the number of a minute (\"The first quarter of an hour is gone, but after that ...\"), then tell what you do know."
)
KEEP = 120_000  # characters of what was overheard that the bot still knows: about two hours of talk
DROP = 12_000  # so much goes at once when it is full: a start that stays the same is cheaper and faster to read again
CLOCK = 600.0  # seconds of listening from which on the bot also knows when something was said


class Listener:
    asks: Any = None  # asks.Asks
    write_like: Any = None  # words.Replacer
    called: Any = None  # called.Called
    quiet = False  # answer only when called by name
    open = False  # called: they talk to the bot now and need no name
    on_open: Callable[[bool], None] | None = None  # told when `open` changes

    _told_lines: deque[str] | None = None  # the last lines, whoever spoke
    _heard: list[llm.ChatMessage] | None = None  # said near the bot, not to it
    _size = 0  # characters in it
    _first = 0.0  # when the first of it was said, also when that is forgotten
    _forgot = False  # the beginning had to go
    _began = 0.0  # when the user last began to speak
    _ended = 0.0  # when the user last stopped speaking
    _bot_began = 0.0  # the same for the bot
    _bot_ended = 0.0
    _only_name = False  # they said just the name: what follows is for the bot
    _called = 0.0  # when the bot was last spoken to
    _with_it = 0.0  # when something was last said to or by the bot
    _away = 0  # lines for somebody else since then
    _timer: asyncio.TimerHandle | None = None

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

    def line(self, role: str, text: str, to_others: bool = False) -> None:
        if text := " ".join(text.split()):
            name = self.called.name if self.called else "assistant"
            who = name if role != "user" else TO_OTHERS if to_others else TO_IT.format(name=name)
            self.lines.append(f"{who}: {text}")

    def user_began(self) -> None:
        self._began = time.monotonic()

    def user_ended(self) -> None:
        self._ended = time.monotonic()

    def bot_began(self) -> None:
        self._bot_began = time.monotonic()

    def bot_ended(self) -> None:
        self._bot_ended = self._with_it = time.monotonic()

    def set_quiet(self, on: bool) -> None:
        self.quiet, self._only_name, self._called = on, False, 0.0
        self.rest()

    # --- the conversation ---

    def open_up(self) -> None:
        """They talk with the bot: from now on without its name. Needs the
        model that knows whom a line is for."""
        if not (self.quiet and self.called and self.called.ask):
            return
        self._with_it, self._away = time.monotonic(), 0
        if not self.open:
            self._set_open(True)
            self._watch()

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
        if self.on_open:
            self.on_open(on)

    def _watch(self) -> None:
        now = time.monotonic()
        left = self._with_it + REST - now
        # Not while somebody speaks, nor before it is known what they said.
        busy = self._began > self._ended or now - self._ended < 2.0 or self._bot_began > self._bot_ended
        if left <= 0 and not busy:
            self.rest()
        else:
            self._timer = asyncio.get_running_loop().call_later(max(left, 0.5), self._watch)

    @property
    def among_others(self) -> bool:
        """The talk in the room is not with the bot right now."""
        return self.quiet and (not self.open or self._away > 0)

    @property
    def _unanswered(self) -> bool:
        """The bot was spoken to and has not said a word since."""
        return self._called > self._bot_began and self._began - self._called < OWED

    @property
    def _follows_name(self) -> bool:
        return self._only_name and self._began - self._bot_ended < ANSWER

    def may_be_meant(self, text: str) -> bool:
        """Costs nothing: whether it is worth asking (and thinking ahead)."""
        return not self.quiet or not self.called or self.open or bool(self.called.names.find(text)) or self._unanswered or self._follows_name

    async def _meant(self, text: str) -> bool:
        ok = await self._is_meant(text)
        if ok:
            self._called = time.monotonic()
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
                    self.bot_ended()  # they may go on before it says "Yeah?"
                return True
            if names.surely(text):  # they talk about it
                self._away += 1
                return False
            # A word that only sounds like the name: "how far is the park?"
        elif self._follows_name:  # "Pac?" "Yes?" "What's the time?"
            self._only_name = False
            return True
        if not self.open:
            # Without the model: "Pac, can you check … the train on Friday".
            return self._unanswered and not self.called.ask
        odds = await self.called.still(text, before)
        if odds is None:
            return self._unanswered
        self._away += odds < AWAY
        # Before its first word a line more likely goes on with theirs.
        return odds >= (AWAY if self._unanswered else STILL)

    def _overhear(self, text: str) -> None:
        self.line("user", text, to_others=True)
        m = llm.ChatMessage(role="user", content=[text])
        self._first = self._first or m.created_at
        self.overheard.append(m)
        self._size += len(text)
        if self._size > KEEP:
            n = 0
            while self._size > KEEP - DROP and n < len(self.overheard) - 1:
                self._size -= len(self.overheard[n].text_content or "")
                n += 1
            del self.overheard[:n]
            self._forgot = True

    def _minute(self, at: float) -> int:
        return int((at - self._first) // 60)

    def _now(self, at: float) -> str:
        now = self._minute(at)
        ago = ", ".join(f"{words} at minute {now - n}" for n, words in ((10, "the last ten minutes"), (30, "the last half hour"), (60, "the last hour")) if n < now)
        return f"It is now minute {now}." + (f" So these began: {ago}. Asked about such a time, leave out what came before it." if ago else "")

    def with_overheard(self, ctx: llm.ChatContext) -> llm.ChatContext:
        """ctx with what was said near the bot, where it was said. Lines with
        nothing between them make one note. After a long time each new minute
        is marked, so that "the last ten minutes" means something."""
        if not self.overheard:
            return ctx
        ctx = ctx.copy()
        now = time.time()
        clock = self._forgot or now - self._first > CLOCK
        groups: dict[int, list[llm.ChatMessage]] = {}
        for m in self.overheard:
            groups.setdefault(ctx.find_insertion_index(created_at=m.created_at), []).append(m)
        minute, notes = -1, []
        for at, lines in sorted(groups.items()):
            out = []
            for m in lines:
                mark = ""
                if clock and self._minute(m.created_at) != minute:
                    minute = self._minute(m.created_at)
                    mark = f"[minute {minute}] "
                out.append(f"{mark}\"{m.text_content}\"")
            notes.append((at, llm.ChatMessage(role="system", content=[ASIDE + "\n".join(out)], created_at=lines[0].created_at)))
        if self._forgot:
            start = self._minute(self.overheard[0].created_at)
            notes[0][1].content = [f"{FORGOT.format(minute=start)}\n\n{notes[0][1].text_content}"]
        for at, note in reversed(notes):
            ctx.items.insert(at, note)
        if clock:
            # Right before the user's words: what stands before stays the same.
            last = next((i for i in range(len(ctx.items) - 1, -1, -1) if ctx.items[i].type == "message" and ctx.items[i].role == "user"), len(ctx.items))
            ctx.items.insert(last, llm.ChatMessage(role="system", content=[self._now(now)]))
        return ctx

    async def on_user_turn_completed(self, turn_ctx: llm.ChatContext, new_message: llm.ChatMessage) -> None:
        # Only live speech gets here; typed text goes another way.
        text = new_message.text_content or ""
        if not (self.quiet and self.called):
            if self.asks and await self.asks.answer(text):
                raise StopResponse()
            return
        # In a room with others a "yes" may be for them: it decides something
        # only together with the name, also while they talk with the bot. While a yes is read back, each word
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
            self.line("user", text, to_others=True)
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
