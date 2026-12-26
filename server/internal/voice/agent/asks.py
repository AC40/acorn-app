"""Approvals in a call: what the bot may do is read out, and the user's own
spoken words decide.

The server writes every word that is read out and reads the answer with plain
code (server/internal/voice/asks.go). This file only knows who spoke when:

- An answer is live speech, right after the question was heard. Typed text,
  a tool's text and what a model writes never come here.
- A yes that cut the question short does not count.
- A yes is read back, and carried out only when nobody objects.
- In quiet listening an answer needs the name of the bot (listen.py).
- A yes that does not sound like the user does not count, once they have
  taught their voice (who.py). When that is known only after the yes was
  taken, it is looked at again before the yes is carried out.

No tool of the talking model decides anything; it can only ask to read the
open requests out again.
"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, Awaitable, Callable

from acorn import Background
from who import Turn

logger = logging.getLogger("acorn-voice")

LISTEN = 30.0  # how long the user has for an answer
OBJECT = 0.7  # quiet after the read-back before it is done
EARLY = 0.6  # an answer may start this much before the question ends
GAP = 0.5  # quiet before the bot says something nobody asked for
ROOM_GAP = 2.0  # the same while others talk in the room


def gap(among_others: bool) -> float:
    return ROOM_GAP if among_others else GAP


async def quiet(session: Any, hold: Callable[[], float]) -> None:
    """Returns when neither side has spoken for hold() seconds. It looks 20
    times a second: a speech that ends unheard changes no state that the
    session tells about."""
    since = None
    while True:
        if session.agent_state == "listening" and session.user_state != "speaking" and session.current_speech is None:
            since = since or time.monotonic()
            if time.monotonic() - since >= hold():
                return
        else:
            since = None
        await asyncio.sleep(0.05)


class Asks:
    def __init__(self, acorn: Any, session: Callable[[], Any], floor: asyncio.Lock, *,
                 note: Callable[[str], Awaitable[None]], log: Callable[[str, str], None], talks: bool) -> None:
        self.acorn = acorn
        self._session = session
        self._floor = floor  # held while a request is open, so that nothing talks into it
        self._note = note  # tells the talking model what happened
        self._log = log
        self._talks = talks  # a talking model can take what is no answer
        self._open: str | None = None  # the request that waits for words
        self._while = ""  # "" heard to its end, "reading", "readback"
        self._over = asyncio.Event()  # the request is settled or left
        self._ended = 0.0  # when the last words of it were heard
        self._spoke = 0.0  # when the user last started to speak
        self._wake = asyncio.Event()
        self._again = False
        self._steps = Background()
        self._strays = 0
        self._answers = 0
        self._yes: tuple[str, Turn | None] = ("", None)  # the yes that is read back, and who said it
        self.call_name = ""  # quiet listening: what an answer must start with

    @property
    def reading_back(self) -> bool:
        return bool(self._open) and self._while == "readback"

    @property
    def open(self) -> bool:
        return bool(self._open)

    @property
    def waiting(self) -> bool:
        return bool(self._open) and not self.reading_back

    def start(self) -> None:
        self._steps.keep(self._watch())
        self._steps.keep(self._work())

    def close(self) -> None:
        self._steps.cancel()

    def user_started(self) -> None:
        self._spoke = time.monotonic()

    async def read_again(self) -> int:
        """The user wants to come back to what waits. How many there are."""
        got = await self.acorn.get("/asks/next?again=1")
        n = int(got.get("count") or 0)
        if n:
            self._again = True
            self._wake.set()
        return n

    # --- what is open ---

    async def _watch(self) -> None:
        while True:
            try:
                async for ev in self.acorn.stream("/asks", ""):
                    if ev.get("type") == "ask":
                        self._wake.set()
                    elif ev.get("type") == "ask_gone" and ev.get("ask") == self._open:
                        self._done()  # answered on the screen
            except asyncio.CancelledError:
                raise
            except Exception as e:
                logger.warning("lost the approvals: %s", e)
            await asyncio.sleep(3)

    async def _work(self) -> None:
        while True:
            await self._wake.wait()
            self._wake.clear()
            again, self._again = self._again, False
            seen: set[str] = set()
            while True:
                try:
                    ask = (await self.acorn.get("/asks/next")).get("ask")
                    if not ask or ask["id"] in seen:
                        break
                    seen.add(ask["id"])
                    await self._one(ask, again and len(seen) == 1)
                except asyncio.CancelledError:
                    raise
                except Exception as e:
                    logger.warning("could not ask: %s", e)
                    break

    async def _one(self, ask: dict[str, Any], now: bool) -> None:
        async with self._floor:
            await quiet(self._session(), lambda: 0.2 if now else gap(bool(self.call_name)))
            logger.info("reads a request out, by voice: %s", ask["byVoice"])
            self._over.clear()
            self._open, self._strays, self._yes = ask["id"], 0, ("", None)
            await self._say(ask["text"] + (self._hint() if ask["byVoice"] else ""), "reading")
            if not ask["byVoice"]:
                # Told once. The screen has it; a "yes" now is answered so.
                await self._note("This request needs the user's screen; you can't decide it: " + ask["text"])
            while not self._over.is_set():
                # Among others, talk that is not for the bot keeps nothing open.
                last = self._ended if self.call_name else max(self._ended, self._spoke)
                left = last + (LISTEN if ask["byVoice"] else 6.0) - time.monotonic()
                try:
                    await asyncio.wait_for(self._over.wait(), max(left, 0.5))
                except asyncio.TimeoutError:
                    s = self._session()
                    busy = s.user_state == "speaking" or s.agent_state != "listening"
                    if not self.call_name:
                        last = max(last, self._spoke)
                    last = max(last, self._ended)  # it spoke meanwhile: their yes was read back
                    if last + 6.0 > time.monotonic() or busy and not (self.call_name and last + 2 * LISTEN < time.monotonic()):
                        continue
                    break
            self._open = None
            if not self._over.is_set():
                try:
                    await self.acorn.post(f"/asks/{ask['id']}/leave", {})
                except Exception as e:
                    logger.warning("could not leave a request: %s", e)

    def _done(self) -> None:
        self._open = None
        self._over.set()

    # --- speaking ---

    def _hint(self) -> str:
        return f" Start with {self.call_name}, so I know it's for me." if self.call_name else ""

    async def _say(self, text: str, what: str) -> bool:
        """Says it word for word; True when it was heard to its end."""
        self._while = what
        handle = self._session().say(text)
        await handle
        self._ended = time.monotonic()
        if handle.interrupted or self._session().user_state == "speaking" and self._spoke < self._ended - EARLY:
            return False
        self._while = ""
        return True

    # --- listening ---

    async def answer(self, text: str, turn: Turn | None = None) -> bool:
        """Takes the user's words. True when they belonged to a request and
        nothing else may answer them. turn: whose voice it was."""
        ask, while_ = self._open, self._while
        if not ask or not text.strip():
            return False
        self._answers += 1
        try:
            r = await self.acorn.post(f"/asks/{ask}/answer", {"text": text, "while": while_, "strange": turn is not None and turn.strange})
        except Exception as e:
            logger.warning("could not pass an answer on: %s", e)
            self._done()
            return False
        verdict = r.get("verdict")
        logger.info("answer to a request: %s", verdict)
        if verdict == "other":
            if not self._talks and self._strays == 0:
                # The bot's own brain stands still until this is answered.
                self._strays += 1
                self._log("user", text)
                self._steps.keep(self._more(ask, {"say": "I'm still waiting for your okay on this. Yes, no, or later?", "listen": True}))
                return True
            await self._told(r)
            self._done()
            return False
        self._log("user", text)
        if r.get("commit") and r.get("say"):  # a yes over its read-back only repeats it
            self._yes = text, turn
        self._steps.keep(self._more(ask, r))
        return True

    async def _told(self, r: dict[str, Any]) -> None:
        if r.get("note"):
            await self._note(r["note"])

    async def _more(self, ask: str, r: dict[str, Any]) -> None:
        heard, answers = True, self._answers
        if r.get("say"):
            heard = await self._say(r["say"] + (self._hint() if r.get("listen") else ""), "readback" if r.get("commit") else "reading" if r.get("listen") else "")
        if r.get("commit"):
            if heard and r.get("say"):
                self._while = "readback"
                since = time.monotonic()
                while time.monotonic() - since < (OBJECT if self._spoke < self._ended else 2.5):
                    if self._session().user_state == "speaking":
                        since = time.monotonic()
                    await asyncio.sleep(0.05)
            if not heard or self._open != ask or self._answers != answers:
                return  # their next words decide
            text, turn = self._yes
            try:
                if turn and turn.strange:  # known only since the yes was taken
                    logger.info("the yes was in a strange voice")
                    r = await self.acorn.post(f"/asks/{ask}/answer", {"text": text, "while": "", "strange": True})
                    return await self._more(ask, r)
                if turn and not turn.known:
                    logger.warning("a yes is carried out before it is known whose voice it was")
                r = await self.acorn.post(f"/asks/{ask}/commit", {})
            except Exception as e:
                logger.warning("the yes was not carried out: %s", e)
                await self._say("That didn't work. It's on your screen.", "")
                r = {"note": f"The request could not be answered: {e}"}
            logger.info("the yes was carried out: %s", r.get("verdict") == "yes")
            if r.get("say"):  # it turned out to need the screen
                await self._say(r["say"], "")
        elif r.get("listen"):
            return
        await self._told(r)
        self._done()
