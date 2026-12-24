"""Quiet listening: is the bot meant?

In this mode the bot hears everything and answers only when somebody says its
name (or another call word) and means it. Two steps:

1. Plain code looks for the name, also as recognition may write it ("Pack"
   for "Pac"). No name, no answer: this costs nothing and is most of a day.
2. A decision model reads the last lines and says whether the bot is spoken
   to ("Pac, what do you think?") or about ("I told Pac yesterday"). Without
   that model, or when it is late, where the name stands decides.

Once called, the bot is in a conversation (listen.py) and its name is not
needed any more. Then the model says for each line whether it is still for
the bot or for somebody else in the room.
"""

from __future__ import annotations

import asyncio
import logging
import re
import time
import unicodedata
from dataclasses import dataclass
from typing import Any, Awaitable, Callable

logger = logging.getLogger("acorn-voice")

LATE = 0.9  # seconds the decision model has
PATIENT = 2.0  # the same where there is no other way to know: late beats never
MEANT = 0.5  # odds from here on: the bot is spoken to
STILL = 0.55  # the same in an open conversation (voicelab/open_bench.py)
AWAY = 0.4  # odds below, there: clearly for somebody else


def _key(word: str) -> str:
    """How a word sounds, roughly: "Pac", "Pack" and "Park" are one."""
    w = "".join(c for c in unicodedata.normalize("NFKD", word.lower()) if c.isalnum())
    for a, b in (("ph", "f"), ("ck", "k"), ("qu", "kw"), ("ce", "se"), ("ci", "si"), ("ch", "x"), ("c", "k"), ("x", "ch"), ("y", "i")):
        w = w.replace(a, b)
    # Hardly spoken in German and British: "Pac" is written "Park".
    w = re.sub(r"(?<=[aeiou])r(?=[^aeiou])", "", w)
    return re.sub(r"(.)\1+", r"\1", w)


def _near(a: str, b: str) -> bool:
    """At most one letter apart, for names long enough that this is no accident."""
    if a == b:
        return True
    if min(len(a), len(b)) < 5 or abs(len(a) - len(b)) > 1:
        return False
    i = 0
    while i < min(len(a), len(b)) and a[i] == b[i]:
        i += 1
    return a[i + 1:] == b[i + 1:] or a[i:] == b[i + 1:] or a[i + 1:] == b[i:]


@dataclass
class Hit:
    start: int  # in the text
    end: int
    name: str
    split: bool  # written as more or fewer words than the name


_WORD = re.compile(r"[^\W_]+(?:['’][^\W_]+)?")
_GREET = {"hey", "hi", "hello", "ok", "okay", "yo", "so", "and", "but", "well", "right", "alright", "yeah", "yes", "no", "oh", "um", "uh", "ah", "please", "thanks",
          "hallo", "na", "und", "aber", "also", "ja", "nein", "gut", "du", "sag", "mal", "danke", "bitte", "ach", "äh", "ähm"}


class Names:
    def __init__(self, names: list[str]) -> None:
        self.names = [n for n in dict.fromkeys(n.strip() for n in names) if _key(n)]
        self.keys = {("".join(_key(w[0]) for w in _WORD.finditer(n)) or _key(n)): (n, len(_WORD.findall(n))) for n in self.names}

    def find(self, text: str) -> list[Hit]:
        """Where one of the names is said."""
        words, out, i = list(_WORD.finditer(text)), [], 0
        while i < len(words):
            hit = None  # (words, name, split)
            for key, (name, size) in self.keys.items():
                # One word more: "a corn" for "Acorn".
                for n in (size, size + 1, size - 1):
                    if 0 < n <= len(words) - i and _near("".join(_key(re.sub(r"['’]s$", "", w[0])) for w in words[i:i + n]), key):
                        if not hit or hit[2] and n == size:
                            hit = (n, name, n != size)
            if hit:
                out.append(Hit(words[i].start(), words[i + hit[0] - 1].end(), *hit[1:]))
                i += hit[0]
            else:
                i += 1
        return out

    def strip(self, text: str) -> str:
        """The text without the name at its start or end: "Pac, yes." -> "yes."."""
        for h in reversed(self.find(text)):
            before, after = text[:h.start], text[h.end:]
            if not _WORD.search(before) or all(w.lower() in _GREET for w in _WORD.findall(before)) and _WORD.search(after):
                text = after.lstrip(" ,.!?:;-–…") if not _WORD.search(before) else before.rstrip(" ,") + ", " + after.lstrip(" ,.!?:;-–…")
            elif not _WORD.search(after):
                text = before.rstrip(" ,;:-–…") + (after.strip() or "")
        return text.strip()

    def only(self, text: str) -> bool:
        """Nothing but the name: "Pac?", "Hey Pac"."""
        hits = self.find(text)
        if not hits:
            return False
        rest = text
        for h in reversed(hits):
            rest = rest[:h.start] + " " + rest[h.end:]
        return all(w.lower() in _GREET for w in _WORD.findall(rest))

    def placed(self, text: str) -> bool:
        """Without a model: the name stands where one calls somebody."""
        return any(self.calls(text, h) for h in self.find(text))

    @staticmethod
    def calls(text: str, h: Hit) -> bool:
        """At the start or end of a sentence and set off by a pause."""
        before, after = text[:h.start], text[h.end:]
        last = re.split(r"[.!?…]", before)[-1]
        opens = all(w.lower() in _GREET for w in _WORD.findall(last))
        if opens and re.match(r"\s*([,.!?…:–-]|$)", after):
            return True
        return bool(re.search(r",\s*$", before) and re.match(r"\s*([.!?…,]|$)", after))

    def surely(self, text: str) -> bool:
        """The name as it is spelled, or another word where only a name
        stands: enough to take a yes. "Yes, in the park" is not."""
        return any(re.sub(r"['’]s$", "", text[h.start:h.end].lower()) == h.name.lower() or self.calls(text, h) for h in self.find(text))

    def right(self, text: str) -> str:
        """Writes the name as it is spelled where recognition split it ("a
        corn") or took it for a word but it calls somebody ("Park, how long
        does it take?"). "Pack it up" stays."""
        for h in reversed(self.find(text)):
            if h.split or self.calls(text, h):
                text = text[:h.start] + h.name + text[h.end:]
        return text


STATEMENT = (
    'The last line is spoken TO {name}, the voice assistant{also}: the speaker calls {name} by name and wants {name} itself to answer or do something now. '
    'Not true when the speaker talks ABOUT {name} to somebody else, tells another person to ask {name}, repeats what was once said to {name}, '
    'or means another thing, action or person with that word. The text comes from speech recognition: {name} can be spelled another way that sounds the same, '
    'but an everyday word that fits the sentence as it is ("pack the bags") is not the name.'
)


Ask = Callable[..., Awaitable[list[float]]]

# Two views of the same thing: their mean is right more often than either.
FOR_IT = (
    'The last line is said to {name}, a voice assistant that knows a lot and can look up, write, remind and set timers, but has no hands or body and knows nobody in the room. '
    'Said to {name}: a question about what it just said, a new question for information, a correction, a job, a thank-you, telling it to stop or be quiet, '
    'the rest of a sentence that broke off, or the answer to its question. '
    'Not said to {name}: calling somebody else; asking for a hand at home (to open, close, pass, peel or fetch something); asking what "we" have at home, telling where something is; offering food or drink; '
    'telling others what {name} said; talking about shared plans, family or what somebody did or said earlier; telling where the speaker has to be; answering another person.'
)
FOR_OTHERS = (
    'The last line is said to another person in the room, not to {name}. {name} is a voice assistant without hands or a body. '
    'Said to another person: calling somebody else; asking for a hand at home (to open, close, pass, peel or fetch something); asking what "we" have at home, telling where something is; offering or asking what somebody wants to eat or drink; '
    'telling what {name} said, or talking about it; talking about shared plans, family or what somebody did or said earlier; telling where somebody has to be; answering another person. '
    'Said to {name}: a question about what it just said, a new question for information, a correction, a job such as looking up, writing, reminding or setting a timer, a thank-you, '
    'the rest of a sentence that broke off, or the answer to its question.'
)

# Who a line of the transcript was said to.
TO_IT, TO_OTHERS = "user to {name}", "user to another person"


class Called:
    """Decides for each turn; ask: (transcript, *statements) -> their odds."""

    def __init__(self, name: str, words: list[str], ask: Ask | None) -> None:
        self.name, self.names, self.ask = name, Names([name, *words]), ask
        more = [n for n in self.names.names if n != name]
        self.also = f" (who also answers to {', '.join(more)})" if more else ""

    async def meant(self, text: str, before: list[str]) -> bool:
        if not self.names.find(text):
            return False
        if self.names.only(text) and not (self.ask and before):
            return True  # "Pac?"; after a question it can be the answer to it
        placed = self.names.only(text) or self.names.placed(text)
        odds = await self._odds(self.names.right(text), before, STATEMENT.format(name=self.name, also=self.also))
        return placed if odds is None else odds[0] >= MEANT

    async def still(self, text: str, before: list[str]) -> float | None:
        """In an open conversation, without the name: the odds that the line
        is for the bot. None: nobody knows."""
        odds = await self._odds(text, before, FOR_IT.format(name=self.name), FOR_OTHERS.format(name=self.name), late=PATIENT)
        return None if odds is None else (odds[0] + 1 - odds[1]) / 2

    async def _odds(self, text: str, before: list[str], *statements: str, late: float = 0.0) -> list[float] | None:
        if not self.ask:
            return None
        start = time.monotonic()
        try:
            odds = await asyncio.wait_for(self.ask("\n".join([*before[-6:], "user: " + text]), *statements), late or LATE)
        except Exception as e:
            logger.warning("could not ask whether the bot is meant: %s", type(e).__name__)
            return None
        logger.info("timing: meant %s after %.2fs", " ".join(f"{o:.2f}" for o in odds), time.monotonic() - start)
        return odds


def jev(http: Any, d: dict[str, str]) -> Ask:
    """Asks a decision model through OpenRouter: how likely is each statement
    true of the transcript?"""

    async def ask(transcript: str, *statements: str) -> list[float]:
        questions = {f"q{i}": {"type": "noul", "instructions": s} for i, s in enumerate(statements)}
        async with http.post(d["url"], headers={"Authorization": "Bearer " + d["apiKey"]}, json={"model": d["model"], "state": transcript, "questions": questions}) as r:
            if r.status != 200:
                raise RuntimeError(f"the decision model answered {r.status}")
            answers = (await r.json())["answers"]
            return [float(answers[q]["noul"]) for q in questions]

    return ask
