"""What was said near the bot, not to it: the talking model reads it as notes
at the place where it was said, so that "it" and "that" mean something when
the bot is called."""

from __future__ import annotations

from livekit.agents import llm

from who import Turn

ASIDE = "Overheard, not said to you: "
FORGOT = (
    "Your notes begin at minute {minute}. You have listened since minute 0, but what was overheard before is gone: you do not know how the talk began or what came first. "
    "So when they ask about the beginning or the first thing, about everything, the whole talk or the evening, or about something that is not in the notes, "
    "say so first, in everyday words and never with the number of a minute (\"The first quarter of an hour is gone, but after that ...\"), then tell what you do know."
)
KEEP = 120_000  # characters the bot still knows: about two hours of talk
DROP = 12_000  # so much goes at once when it is full: a start that stays the same is cheaper and faster to read again
CLOCK = 600.0  # seconds of listening from which on the bot also knows when something was said


class Notes:
    """Times are seconds since 1970, as in the messages of the talk."""

    def __init__(self) -> None:
        self._lines: list[tuple[float, str, Turn | None]] = []
        self._size = 0  # characters in them
        self._first = 0.0  # when the first line was said, also when that is forgotten
        self._forgot = False  # the beginning had to go

    def add(self, text: str, at: float, turn: Turn | None = None) -> None:
        """turn is whose voice it was; its name may come a moment later."""
        self._first = self._first or at
        self._lines.append((at, text, turn))
        self._size += len(text)
        if self._size > KEEP:
            n = 0
            while self._size > KEEP - DROP and n < len(self._lines) - 1:
                self._size -= len(self._lines[n][1])
                n += 1
            del self._lines[:n]
            self._forgot = True

    def _minute(self, at: float) -> int:
        return int((at - self._first) // 60)

    def _clock(self, at: float) -> str:
        now = self._minute(at)
        ago = ", ".join(f"{words} at minute {now - n}" for n, words in ((10, "the last ten minutes"), (30, "the last half hour"), (60, "the last hour")) if n < now)
        return f"It is now minute {now}." + (f" So these began: {ago}. Asked about such a time, leave out what came before it." if ago else "")

    def put_into(self, ctx: llm.ChatContext, now: float) -> llm.ChatContext:
        """A copy of ctx with the notes in it. Lines with nothing between them
        make one note. After a long time each new minute is marked, so that
        "the last ten minutes" means something."""
        if not self._lines:
            return ctx
        ctx = ctx.copy()
        clock = self._forgot or now - self._first > CLOCK
        groups: dict[int, list[tuple[float, str, Turn | None]]] = {}
        for line in self._lines:
            groups.setdefault(ctx.find_insertion_index(created_at=line[0]), []).append(line)
        minute, notes = -1, []
        for place, lines in sorted(groups.items()):
            out = []
            for at, text, turn in lines:
                mark = ""
                if clock and self._minute(at) != minute:
                    minute = self._minute(at)
                    mark = f"[minute {minute}] "
                if turn and turn.name:
                    mark += turn.name + ": "
                out.append(f"{mark}\"{text}\"")
            notes.append((place, llm.ChatMessage(role="system", content=[ASIDE + "\n".join(out)], created_at=lines[0][0])))
        if self._forgot:
            start = self._minute(self._lines[0][0])
            notes[0][1].content = [f"{FORGOT.format(minute=start)}\n\n{notes[0][1].text_content}"]
        for place, note in reversed(notes):
            ctx.items.insert(place, note)
        if clock:
            # Right before the user's words: what stands before stays the same.
            last = next((i for i in range(len(ctx.items) - 1, -1, -1) if ctx.items[i].type == "message" and ctx.items[i].role == "user"), len(ctx.items))
            ctx.items.insert(last, llm.ChatMessage(role="system", content=[self._clock(now)]))
        return ctx
