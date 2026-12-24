"""What both kinds of voice agent do with the user's words before a model
sees them."""

from __future__ import annotations

from typing import Any, AsyncIterable

from livekit.agents import Agent, StopResponse, llm


class Listener:
    asks: Any = None  # asks.Asks
    write_like: Any = None  # words.Replacer

    async def on_user_turn_completed(self, turn_ctx: llm.ChatContext, new_message: llm.ChatMessage) -> None:
        # Only live speech gets here; typed text goes another way.
        if self.asks and await self.asks.answer(new_message.text_content or ""):
            raise StopResponse()

    async def stt_node(self, audio: AsyncIterable[Any], model_settings: Any) -> AsyncIterable[Any]:
        async for ev in Agent.default.stt_node(self, audio, model_settings):  # type: ignore[arg-type]
            if self.write_like:
                for a in getattr(ev, "alternatives", None) or []:
                    a.text = self.write_like(a.text)
            yield ev
