"""Whose voice was that? The user's own, another person's, or not sure.

A small model (CAM++, see voiceprint.go) turns a stretch of speech into 192
numbers: two stretches of the same voice give similar ones. The user teaches
their voice once in the settings; the server keeps those numbers (the voice
print) encrypted and gives them to this worker for the length of a call.

Short or unclear speech stays "not sure", and then a call goes on as it does
without a voice print. The voices of other people are kept in memory until the
call ends, to tell the first from the second. No numbers of a voice go into a
log.

Run as a program, it makes the voice print: a recording comes on stdin, the
print goes to stdout (see teach)."""

from __future__ import annotations

import asyncio
import json
import logging
import sys
import time
from collections import deque
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from itertools import chain
from typing import Any

import numpy as np
from livekit.agents import llm

logger = logging.getLogger("acorn-voice")

RATE = 16000
OWNER, OTHER, UNSURE = "owner", "other", ""


# For the model that talks.
VOICES = """
# Whose voice it was

The app tells voices apart. Words marked "[another person (1) speaks]" and overheard lines that begin with "another person (1):" are not from the user; each number is one person. "the user:" is the user. A line without a name can be from anybody. When you sum up what was said, say who said what, with a real name only when the talk makes it clear ("somebody else" is fine otherwise). Do not take the wishes, plans or facts of another person for the user's own. Never read out these marks.
"""


# --- the model ---

def _mel_bank(bins: int = 80, size: int = 512, low: float = 20.0) -> np.ndarray:
    mel = lambda f: 1127.0 * np.log(1.0 + np.asarray(f) / 700.0)  # noqa: E731
    points = np.linspace(mel(low), mel(RATE / 2), bins + 2)
    at = mel(np.arange(size // 2) * RATE / size)[None, :]
    left, mid, right = points[:-2, None], points[1:-1, None], points[2:, None]
    bank = np.maximum(0.0, np.minimum((at - left) / (mid - left), (right - at) / (right - mid)))
    return np.pad(bank, ((0, 0), (0, 1))).astype(np.float32)


_WINDOW = (0.5 - 0.5 * np.cos(2 * np.pi * np.arange(400) / 399)).astype(np.float32) ** 0.85
_BANK = _mel_bank()


def features(x: np.ndarray) -> np.ndarray:
    """The features the model was trained on: Kaldi's log mel filter bank (80
    bands, 25 ms, every 10 ms), less the mean of each band."""
    n = 1 + (len(x) - 400) // 160
    f = np.lib.stride_tricks.sliding_window_view(x, 400)[::160][:n].astype(np.float32)
    f = f - f.mean(axis=1, keepdims=True)
    f = np.concatenate([f[:, :1] * 0.03, f[:, 1:] - 0.97 * f[:, :-1]], axis=1) * _WINDOW
    power = np.abs(np.fft.rfft(f, 512, axis=1)).astype(np.float32) ** 2
    out = np.log(np.maximum(power @ _BANK.T, np.finfo(np.float32).eps))
    return out - out.mean(axis=0, keepdims=True)


class Model:
    def __init__(self, path: str) -> None:
        import onnxruntime as ort

        o = ort.SessionOptions()
        o.intra_op_num_threads = o.inter_op_num_threads = 1  # the call itself needs the processors
        self._run = ort.InferenceSession(path, o, providers=["CPUExecutionProvider"])
        self._in = self._run.get_inputs()[0].name

    def embed(self, x: np.ndarray) -> np.ndarray:
        """Speech (16 kHz, -1 to 1) as one voice, of length 1."""
        e = self._run.run(None, {self._in: features(x)[None]})[0][0]
        return e / np.linalg.norm(e)


# --- how sure ---

# Likeness (cosine) of speech of this length to the voice print: up to OTHER it
# is another person, from OWNER on the user, between them it is not sure.
# Measured with server/voicelab/who_bench.py; see server/voicelab/README.md.
SECONDS = (0.6, 1.0, 1.5, 2.0, 3.0, 5.0)
OTHERS = (0.03, 0.08, 0.10, 0.14, 0.17, 0.18)
OWNERS = (0.34, 0.34, 0.35, 0.36, 0.36, 0.36)
# Up to here a "yes" to a request does not count. This is stricter: a mistake
# only costs the user a second "yes".
STRANGE = (0.08, 0.18, 0.22, 0.25, 0.27, 0.28)
LEAST = 0.6  # less speech than this says nothing
NEW = 1.5  # so much speech it takes to count a new person
MOST = 8.0  # more than this makes it no better


def judge(like: float, seconds: float) -> str:
    if seconds < LEAST:
        return UNSURE
    if like >= np.interp(seconds, SECONDS, OWNERS):
        return OWNER
    return OTHER if like <= np.interp(seconds, SECONDS, OTHERS) else UNSURE


def strange(like: float, seconds: float) -> bool:
    return bool(seconds >= LEAST and like <= np.interp(seconds, SECONDS, STRANGE))  # it goes into JSON


class People:
    """The user and who else speaks in this call."""

    def __init__(self, owner: Any) -> None:
        self.owner = np.asarray(owner, np.float32)
        self.owner /= np.linalg.norm(self.owner)
        self.others: list[np.ndarray] = []  # the sum of what each of them said

    def like(self, voice: np.ndarray) -> float:
        return float(voice @ self.owner)

    def who(self, voice: np.ndarray, seconds: float) -> tuple[str, int]:
        """OWNER, OTHER or UNSURE, and the number of another person (0: not
        sure which one)."""
        what = judge(self.like(voice), seconds)
        if what != OTHER:
            return what, 0
        like = [float(voice @ o) / float(np.linalg.norm(o)) for o in self.others]
        best = int(np.argmax(like)) if like else -1
        same = judge(like[best], seconds) if like else OTHER
        if same == OWNER:  # the same voice as before
            self.others[best] = self.others[best] + voice * seconds
            return OTHER, best + 1
        if same == OTHER and seconds >= NEW:
            self.others.append(voice * seconds)
            return OTHER, len(self.others)
        return OTHER, 0


# --- in a call ---

@dataclass(eq=False)
class Turn:
    """What was said until the bot answers or lets it pass."""

    parts: list[tuple[np.ndarray, int]] = field(default_factory=list)  # speech and its rate
    what: str = UNSURE
    person: int = 0
    strange: bool = False  # too unlike the user to say yes for them
    work: asyncio.Task[None] | None = None

    @property
    def known(self) -> bool:
        """False while the model is still at work on it."""
        return not self.work or self.work.done()

    @property
    def name(self) -> str:
        if self.what == OWNER:
            return "the user"
        if self.what == OTHER:
            return f"another person ({self.person})" if self.person else "another person"
        return ""


class Who:
    """Listens beside the call: it never holds up the sound, and a turn waits
    for it only when a request is being answered."""

    BEFORE = 0.4  # speech begins about this much before it is noticed

    def __init__(self, path: str, owner: Any, tail: float) -> None:
        self._path, self._model = path, None
        self._people = People(owner)
        self._tail = tail  # silence before the end of speech is noticed
        self._sound: deque[tuple[float, np.ndarray, int]] = deque()
        self._began = 0.0
        self._pool = ThreadPoolExecutor(1, "who")
        self.turn = Turn()
        self._pool.submit(self._load)

    def _load(self) -> Model:
        if self._model is None:
            self._model = Model(self._path)
        return self._model

    def hear(self, frame: Any) -> None:
        now = time.monotonic()
        x = np.frombuffer(frame.data, np.int16)
        self._sound.append((now, x[:: frame.num_channels].copy(), frame.sample_rate))
        while self._sound[0][0] < now - 30:
            self._sound.popleft()

    def began(self) -> None:
        self._began = time.monotonic() - self.BEFORE

    def ended(self) -> None:
        if not self._began:
            return
        end = time.monotonic() - self._tail + 0.1
        frames = [(x, rate) for at, x, rate in self._sound if self._began <= at <= end]
        self._began = 0.0
        if frames:
            self.turn.parts.append((np.concatenate([x for x, _ in frames]), frames[0][1]))
            # What was found for less speech is not needed any more.
            if self.turn.work:
                self.turn.work.cancel()
            self.turn.work = asyncio.create_task(self._find(self.turn))

    def take(self) -> Turn:
        """The turn that just ended. A new one begins."""
        t, self.turn = self.turn, Turn()
        if t.known:
            t.parts.clear()  # the sound is not needed any more
        return t

    @staticmethod
    async def ready(turn: Turn, wait: float) -> None:
        if not turn.known:
            await asyncio.wait([turn.work], timeout=wait)

    def close(self) -> None:
        self._pool.shutdown(wait=False, cancel_futures=True)

    async def _find(self, turn: Turn) -> None:
        try:
            began = time.monotonic()
            voice, seconds = await asyncio.get_running_loop().run_in_executor(self._pool, self._embed, list(turn.parts))
            if voice is not None:
                turn.what, turn.person = self._people.who(voice, seconds)
                turn.strange = strange(self._people.like(voice), seconds)
            logger.debug("voice of %.1fs of speech: %s, after %.2fs", seconds, turn.name or "not sure", time.monotonic() - began)
        except Exception as e:
            logger.warning("could not tell who spoke: %s", e)
        if turn is not self.turn:
            turn.parts.clear()

    def _embed(self, parts: list[tuple[np.ndarray, int]]) -> tuple[np.ndarray | None, float]:
        x = np.concatenate([resample(p, rate) for p, rate in parts])
        x = spoken(x.astype(np.float32) / 32768)
        seconds = len(x) / RATE
        if seconds < LEAST:
            return None, seconds
        return self._load().embed(x[-int(MOST * RATE):]), seconds


def mark(ctx: Any, voices: dict[str, Turn], now: Turn) -> Any:
    """A copy of ctx in which a line to the bot says so when another person
    spoke it. voices are the turns by the id of their message."""
    ctx = ctx.copy()
    said = [i for i, m in enumerate(ctx.items) if m.type == "message" and m.role == "user"]
    for i in said:
        m = ctx.items[i]
        # Thinking ahead, before the turn is over: it is the one that runs.
        turn = voices.get(m.id) or (now if i == said[-1] else None)
        if turn and turn.what == OTHER:
            ctx.items[i] = llm.ChatMessage(id=m.id, role="user", content=[f"[{turn.name} speaks] {m.text_content}"], created_at=m.created_at)
    return ctx


def resample(x: np.ndarray, rate: int) -> np.ndarray:
    if rate == RATE:
        return x
    from livekit import rtc

    r = rtc.AudioResampler(rate, RATE)
    out = [*r.push(bytearray(x.tobytes())), *r.flush()]
    return np.concatenate([np.frombuffer(f.data, np.int16) for f in out]) if out else x[:0]


def spoken(x: np.ndarray) -> np.ndarray:
    """x without its pauses."""
    n = len(x) // 160
    if n < 20:
        return x[:0]
    x = x[: n * 160].reshape(n, 160)
    loud = np.convolve((x**2).mean(axis=1), np.ones(20) / 20, "same")
    return x[loud > max(loud.max() * 0.002, 1e-7)].ravel()


# --- learning the user's voice ---

ENOUGH = 10.0  # seconds of speech for a voice print
LONGEST = 120  # seconds of a recording that are looked at
ALIKE = 0.4  # one person's recording is at least so much like itself (see unlike)


def unlike(voices: np.ndarray) -> float:
    """How alike the two halves of a recording are when its pieces are put
    into two heaps that differ as much as possible: two people end up in one
    heap each, also when both spoke for equally long."""
    like = voices @ voices.T
    a, b = np.unravel_index(int(np.argmin(like)), like.shape)
    if a == b:
        return 1.0
    first = like[a] >= like[b]
    x, y = voices[first].sum(axis=0), voices[~first].sum(axis=0)
    return float(x @ y) / float(np.linalg.norm(x) * np.linalg.norm(y))


def speech(x: np.ndarray) -> float:
    """Seconds of x in which the voice detector of the calls hears speech. A
    fan is one steady voice for the model; its print would shut the user out."""
    from livekit.plugins.silero import onnx_model

    vad = onnx_model.OnnxModel(onnx_session=onnx_model.new_inference_session(True), sample_rate=RATE)
    n = vad.window_size_samples
    return sum(vad(x[i:i + n]) > 0.5 for i in range(0, len(x) - n + 1, n)) * n / RATE


def teach(path: str, sound: Any) -> dict[str, Any]:
    """The voice print of a recording (any format), or what is wrong with it:
    "short", "mixed" (more than one voice) or "unreadable"."""
    import av

    try:
        with av.open(sound) as f:
            to = av.AudioResampler(format="s16", layout="mono", rate=RATE)
            frames, left = [], LONGEST * RATE
            for i in chain(f.decode(audio=0), [None]):  # None: what is left in the resampler
                for o in to.resample(i):
                    frames.append(o.to_ndarray()[0])
                    left -= len(frames[-1])
                if left <= 0:
                    break  # a small file can hold hours of sound
    except (av.FFmpegError, IndexError, ValueError):
        return {"error": "unreadable"}
    x = np.concatenate(frames)[: LONGEST * RATE].astype(np.float32) / 32768 if frames else np.zeros(0, np.float32)
    heard = speech(x)
    x = spoken(x)
    seconds = round(min(heard, len(x) / RATE), 1)
    if seconds < ENOUGH:
        return {"error": "short", "seconds": seconds}
    model, step = Model(path), 4 * RATE
    voices = np.stack([model.embed(x[i:i + step]) for i in range(0, len(x) - step + 1, step // 2)])
    if unlike(voices) < ALIKE:
        return {"error": "mixed", "seconds": seconds}
    owner = voices.sum(axis=0)
    return {"print": [round(float(v), 5) for v in owner / np.linalg.norm(owner)], "seconds": seconds}


if __name__ == "__main__":
    import io

    print(json.dumps(teach(sys.argv[1], io.BytesIO(sys.stdin.buffer.read()))))
