"""Hearing and speaking without ElevenLabs: with OpenAI, or with a server of
the user that has OpenAI's audio API (Speaches, Kokoro-FastAPI, ...).

Neither says when the user is done. LiveKit's turn model and the voice
detector decide that for ElevenLabs as well, so the only thing missing is a
wait that fits: the last words of a small server can take a second and more,
and a turn that ends before they are here would lose them (Pace).

What the server sends (internal/voice/providers.go, SpeechService): provider,
baseUrl, apiKey, model, voice."""

from __future__ import annotations

import time
from typing import Any

from livekit.agents import NOT_GIVEN, metrics, tokenize, tts
from livekit.plugins import openai as plugins_openai
from livekit.plugins.openai.tts import AUDIO_STREAM_MODELS

NAMES = {"openai": "OpenAI", "voice-server": "Your speech server"}


def name(service: dict[str, Any] | None) -> str:
    return NAMES[service["provider"]] if service else "ElevenLabs"


def hear(service: dict[str, Any], languages: list[str], keyterms: list[str], vad: Any) -> Any:
    """Speech to text."""
    how: dict[str, Any] = {"model": service["model"], "base_url": service["baseUrl"], "api_key": service["apiKey"] or "none",
                           "language": languages, "detect_language": not languages}
    if service["provider"] == "openai":
        return Live(keywords=keyterms, vad=vad, **how)
    if len(languages) > 1:  # Whisper takes one, or finds out by itself
        how.update(language="", detect_language=True)
    # The session's voice detector cuts out what was said, and the server
    # writes it down. Whisper spells names the way its prompt does.
    return plugins_openai.STT(use_realtime=False, prompt=", ".join(keyterms) or NOT_GIVEN, **how)


def speak(service: dict[str, Any], speed: float, acorn_url: str, acorn_secret: str) -> Any:
    """Text to speech, one sentence after the other."""
    import openai.resources.audio  # noqa: F401  (slow; else it blocks the first answer)

    # Without an address the Acorn server speaks with OpenAI: it sends raw
    # sound. A server of the user may have any sample rate, so it sends WAV.
    mine = not service["baseUrl"]
    if not mine:
        # The client asks for events unless it knows the model from this list,
        # and Speaches puts raw samples into its events, whatever the format.
        AUDIO_STREAM_MODELS.add(service["model"])
    voice = plugins_openai.TTS(
        model=service["model"],
        voice=service["voice"],
        speed=speed,
        base_url=acorn_url if mine else service["baseUrl"],
        api_key=acorn_secret if mine else service["apiKey"] or "none",
        response_format="pcm" if mine else "wav",
    )
    # A short first sentence is spoken at once, not joined to the next.
    return tts.StreamAdapter(tts=voice, sentence_tokenizer=tokenize.blingfire.SentenceTokenizer(min_sentence_len=8, retain_format=True))


class Live(plugins_openai.STT):
    """OpenAI's live recognition. It is paid by the sound it gets, which
    LiveKit's client does not count."""

    COUNT = 5.0  # seconds of sound in one report

    _sent = 0.0

    def stream(self, **kw: Any) -> Any:
        s = super().stream(**kw)
        push = s.push_frame

        def counted(frame: Any) -> None:
            push(frame)
            self._sent += frame.duration
            if self._sent >= self.COUNT:
                self.emit("metrics_collected", metrics.STTMetrics(
                    label=self.label, request_id="", timestamp=time.time(), duration=0.0, audio_duration=self._sent, streamed=True,
                    metadata={"model_name": self.model, "model_provider": self.provider}))
                self._sent = 0.0

        s.push_frame = counted
        return s


class Pace:
    """The shortest wait before the bot answers, from how late the words of
    the last turns came. One late turn counts less with each that follows."""

    def __init__(self, service: dict[str, Any], least: float, most: float) -> None:
        self.least, self.most = least, most
        self.late = {"openai": 0.8, "voice-server": 1.0}[service["provider"]]  # until it is known

    @property
    def wait(self) -> float:
        return min(self.most, max(self.least, self.late))

    def heard(self, delay: float) -> float:
        self.late = max(delay + 0.1, self.late * 0.8)
        return self.wait


def words(error: Any) -> str:
    """What a provider said about an error, without the wrapping."""
    body = getattr(error, "body", None)
    if isinstance(body, dict):
        body = body.get("error", body)
        if isinstance(body, dict) and body.get("message"):
            return str(body["message"])
    return str(error)


def used_up(error: Any) -> bool:
    return "quota" in str(error) or getattr(error, "status_code", 0) == 402
