"""Sounds of a listener and of somebody who looks for words. They are no turn:
"mm-hm" while the bot speaks lets it go on, and "um" alone asks for nothing."""

from __future__ import annotations

import re

HESITATIONS = {"um", "umm", "uhm", "uh", "er", "erm", "äh", "ähm", "öhm", "ehm"}
NODS = HESITATIONS | {"mm", "mmm", "hm", "hmm", "mhm", "mmhm", "mm-hm", "mm-hmm", "uh-huh", "aha", "ah", "oh", "yeah", "yep", "okay", "ok", "right", "sure", "cool", "nice",
                      "ja", "genau", "stimmt", "klar", "achso", "verstehe", "gut"}
PHRASES = re.compile(r"\b(i see|got it|all right|ach so|alles klar)\b")
MOST = 4


def _words(text: str) -> list[str]:
    return re.findall(r"[^\W\d_]+(?:-[^\W\d_]+)*", PHRASES.sub("okay", text.lower()))


def hesitates(text: str) -> bool:
    words = _words(text)
    return bool(words) and "?" not in text and all(w in HESITATIONS for w in words)


def nods(text: str) -> bool:
    words = _words(text)
    return 0 < len(words) <= MOST and "?" not in text and all(w in NODS for w in words)
