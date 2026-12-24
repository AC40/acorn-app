"""The user's names and terms: spelled the way they sound for the voice, and
written the way the user writes them after recognition. The Go twin is
Pronounce and Correct in server/internal/voice/terms.go."""

from __future__ import annotations

import re
from typing import Any, AsyncIterable


class Replacer:
    """Replaces whole words, whatever their case, longest first, in one pass."""

    def __init__(self, pairs: dict[str, str]) -> None:
        self.to = {k.lower(): v for k, v in pairs.items() if k}
        keys = sorted(self.to, key=lambda k: (-len(k), k))
        self.re = re.compile("|".join(re.escape(k) for k in keys), re.IGNORECASE) if keys else None

    def __bool__(self) -> bool:
        return self.re is not None

    def __call__(self, text: str, before: str = "") -> str:
        if not self.re:
            return text

        def one(m: re.Match[str]) -> str:
            left = text[m.start() - 1] if m.start() else before
            right = text[m.end()] if m.end() < len(text) else ""
            if _joined(left, m[0][0]) or _joined(m[0][-1], right):
                return m[0]
            return self.to.get(m[0].lower(), m[0])

        return self.re.sub(one, text)

    async def stream(self, text: AsyncIterable[str]) -> AsyncIterable[str]:
        """The same for text that comes in pieces. Only what may still become
        a term is held back, so the first words are not late."""
        buf, before = "", ""
        async for piece in text:
            buf += piece
            cut = self._safe(buf, before)
            if cut:
                yield self(buf[:cut], before)
                before, buf = buf[cut - 1], buf[cut:]
        if buf:
            yield self(buf, before)

    def _safe(self, buf: str, before: str) -> int:
        longest = max((len(k) for k in self.to), default=0)
        for i in range(max(0, len(buf) - longest), len(buf)):
            left = buf[i - 1] if i else before
            tail = buf[i:].lower()
            if not _joined(left, buf[i]) and any(k.startswith(tail) for k in self.to):
                return i
        return len(buf)


def _joined(a: str, b: str) -> bool:
    return bool(a and b) and (a.isalnum() or a == "_") and (b.isalnum() or b == "_")


def spoken(terms: list[dict[str, Any]] | None) -> Replacer:
    return Replacer({t["term"]: t["say"] for t in terms or [] if t.get("say")})


def written(terms: list[dict[str, Any]] | None) -> Replacer:
    return Replacer({h: t["term"] for t in terms or [] for h in t.get("heard") or []})
