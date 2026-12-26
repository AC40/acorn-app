"""What a call uses: seconds heard, characters spoken, tokens of the talker.

The numbers come from LiveKit's metrics. The server gets the sums of the call
so far once a minute and at the end, and estimates the cost (internal/usage).
"""

from __future__ import annotations

import asyncio
import logging
from typing import Any

from livekit.agents import metrics

logger = logging.getLogger("acorn-voice")

EVERY = 60.0


class Used:
    def __init__(self, acorn: Any, *sources: Any) -> None:
        self.acorn = acorn
        self._sum = metrics.ModelUsageCollector()
        for s in sources:
            s.on("metrics_collected", self._sum.collect)
        self._task: asyncio.Task[None] | None = None

    def uses(self) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        for u in self._sum.flatten():
            if u.type == "stt_usage":
                out.append({"kind": "stt", "model": u.model, "seconds": u.audio_duration})
            elif u.type == "tts_usage":
                out.append({"kind": "tts", "model": u.model, "characters": u.characters_count})
            elif u.type == "llm_usage":
                out.append({"kind": "llm", "model": u.model, "inputTokens": u.input_tokens, "cacheReadTokens": u.input_cached_tokens,
                            "cacheWriteTokens": u.input_cache_creation_tokens, "outputTokens": u.output_tokens})
        return out

    async def report(self) -> None:
        """Also when nothing is new: the server takes a call that is silent for
        long as over (joinTime in service.go)."""
        try:
            await self.acorn.post("/usage", {"uses": self.uses()})
        except Exception as e:  # the next report has these numbers, too
            logger.warning("could not report what the call used: %s", e)

    def start(self) -> None:
        self._task = asyncio.create_task(self._run())

    async def _run(self) -> None:
        while True:
            await asyncio.sleep(EVERY)
            await self.report()

    async def close(self) -> None:
        if self._task:
            self._task.cancel()
        await self.report()
