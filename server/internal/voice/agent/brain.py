"""Voice mode without a talking model: every turn goes to the bot's brain,
and what it writes is read out."""

from __future__ import annotations

import asyncio
import uuid
from typing import Any, AsyncIterator, Callable

import aiohttp
from livekit.agents import APIConnectOptions, llm

from acorn import Acorn, Status, keep
from listen import Conversation, Listener

# A bot turn can run for minutes (tools, approvals). Never retry: a retry
# would send the user's words to the bot a second time.
TURN_OPTIONS = APIConnectOptions(max_retry=0, timeout=30.0)


class Part:
    """An answer of the brain up to where the bot must stop talking: its end,
    or a request that needs the user's OK. After such a request the same
    events go on with the next part."""

    def __init__(self, events: AsyncIterator[dict[str, Any]], status: Status) -> None:
        self._events = events
        self._status = status
        self.ended_by = ""  # "approval", "done", "cancelled" or "error"; "" while it runs

    async def words(self) -> AsyncIterator[str]:
        spoke, problem = False, ""
        try:
            async for ev in self._events:
                kind, text = ev["type"], ev.get("text", "")
                if kind == "delta":
                    self._status.set(activity="")
                    spoke = True
                    yield text
                elif kind == "activity":
                    self._status.set(activity=text)
                elif kind in ("approval", "done", "cancelled", "error"):
                    self.ended_by = kind
                    problem = text if kind == "error" else ""
                    break
            else:
                self.ended_by = "done"
        except aiohttp.ClientError:
            self.ended_by, problem = "error", "The connection to the Acorn server was lost."
        self._status.set(activity="Waiting for your OK" if self.ended_by == "approval" else "")
        if self.ended_by == "error":
            self._status.set(error=problem)
            if not spoke:
                yield f"Sorry, that didn't work. {problem}"


class AcornBrain(llm.LLM):
    """An "LLM" that is the Acorn bot: each reply is a bot turn."""

    def __init__(self, acorn: Acorn, status: Status, say: Callable[[AsyncIterator[str]], Any]) -> None:
        super().__init__()
        self.acorn = acorn
        self.status = status
        self._say = say
        self.sent: set[str] = set()  # messages the bot has got (chat item ids)
        self.instead: dict[str, str] = {}  # what it gets for a message that is not for it

    async def follow(self, events: AsyncIterator[dict[str, Any]]) -> None:
        """Speaks the rest of an answer that stopped for the user's OK. Each
        part is a speech of its own, so that Asks can talk in between."""
        while True:
            part = Part(events, self.status)
            words = part.words()
            first = await anext(words, None)
            if first is not None:
                speech = self._say(_joined(first, words))
                await speech
                if speech.interrupted and not part.ended_by:
                    self.status.set(activity="")
                    await self.acorn.cancel()
                    return
            if part.ended_by != "approval":
                return

    @property
    def model(self) -> str:
        return "acorn-bot"

    @property
    def provider(self) -> str:
        return "Acorn"

    def chat(self, *, chat_ctx: llm.ChatContext, tools: list[llm.Tool] | None = None, **_: Any) -> llm.LLMStream:
        return BotTurn(self, chat_ctx=chat_ctx, tools=tools or [], conn_options=TURN_OPTIONS)


async def _joined(first: str, rest: AsyncIterator[str]) -> AsyncIterator[str]:
    yield first
    async for text in rest:
        yield text


class BotTurn(llm.LLMStream):
    async def _run(self) -> None:
        brain: AcornBrain = self._llm  # type: ignore[assignment]
        text = self._new_words(brain)
        if not text:
            return
        chunk_id = f"acorn-{uuid.uuid4().hex[:12]}"
        events = brain.acorn.stream("/turn", text)
        part = Part(events, brain.status)
        try:
            async for said in part.words():
                self._event_ch.send_nowait(llm.ChatChunk(id=chunk_id, delta=llm.ChoiceDelta(role="assistant", content=said)))
        except asyncio.CancelledError:
            # The user spoke over the bot (or ended the call): stop its turn.
            if not part.ended_by:
                keep(brain.acorn.cancel())
            brain.status.set(activity="")
            raise
        if part.ended_by == "approval":
            keep(brain.follow(events))

    def _new_words(self, brain: AcornBrain) -> str:
        """What the user said since the bot last spoke: more than one turn
        when a reply was interrupted before it began. The bot has the rest in
        its thread."""
        new: list[str] = []
        for item in reversed(self._chat_ctx.items):
            if item.type != "message":
                continue
            if item.role == "assistant":
                break
            if item.role == "user" and item.id not in brain.sent:
                brain.sent.add(item.id)
                new.insert(0, brain.instead.pop(item.id, item.text_content or "").strip())
        return " ".join(new).strip()


class VoiceAgent(Listener):
    talks = False

    def __init__(self, acorn: Acorn, status: Status, talk: Conversation, **kw: Any) -> None:
        super().__init__(acorn, status, talk, instructions="The bot's own brain answers.", **kw)
        self.session_model = self._brain = AcornBrain(acorn, status, lambda words: self.session.say(words))

    def log(self, role: str, text: str) -> None:
        self.talk.line(role, text)
        # The thread gets the other lines with the turn.
        keep(self.acorn.post("/log", {"role": role, "text": text.strip(), "interrupted": False}))

    async def interrupt(self) -> None:
        await self.acorn.cancel()

    def owe(self, message: llm.ChatMessage) -> None:
        self._brain.instead[message.id] = self._question
