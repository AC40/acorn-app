"""The worker's line to the Acorn server, and what it shows the apps."""

from __future__ import annotations

import asyncio
import json
import logging
from typing import Any, AsyncIterator, Coroutine

import aiohttp
from livekit import rtc

logger = logging.getLogger("acorn-voice")


class Background:
    """Steps that run beside the call. asyncio forgets a task that nobody
    holds, so each is held until it is done."""

    def __init__(self) -> None:
        self._tasks: set[asyncio.Task[Any]] = set()

    def keep(self, step: Coroutine[Any, Any, Any]) -> None:
        t = asyncio.ensure_future(step)
        self._tasks.add(t)
        t.add_done_callback(self._done)

    def _done(self, t: asyncio.Task[Any]) -> None:
        self._tasks.discard(t)
        if not t.cancelled() and t.exception():
            logger.warning("background step failed: %r", t.exception())

    def cancel(self) -> None:
        for t in self._tasks:
            t.cancel()


# What must end even when the call is over.
keep = Background().keep


class Acorn:
    """The worker's calls to the Acorn server for one voice session. Each one
    raises an error with the server's words when it did not work."""

    def __init__(self, http: aiohttp.ClientSession, url: str, secret: str, session_id: str) -> None:
        self._http = http
        self.base = f"{url}/api/internal/voice/sessions/{session_id}"
        self._headers = {"Authorization": f"Bearer {secret}"}

    async def _ask(self, method: str, path: str, body: dict[str, Any] | None = None, seconds: float = 10) -> Any:
        timeout = aiohttp.ClientTimeout(total=seconds)
        async with self._http.request(method, self.base + path, headers=self._headers, json=body, timeout=timeout) as r:
            if r.status >= 300:
                raise RuntimeError(await _problem(r))
            return None if r.status == 204 else await r.json(content_type=None)

    async def config(self) -> dict[str, Any]:
        return await self._ask("GET", "", seconds=15)

    async def get(self, path: str) -> Any:
        return await self._ask("GET", path)

    async def post(self, path: str, body: dict[str, Any]) -> Any:
        return await self._ask("POST", path, body)

    async def stop_task(self, task_id: str) -> bool:
        """False when it was not stopped: it has ended, or it cannot be."""
        return (await self._ask("DELETE", "/tasks/" + task_id))["cancelled"]

    async def cancel(self) -> None:
        """Stops the bot's turn that answers this call."""
        await self._ask("POST", "/cancel")

    async def end(self) -> None:
        await self._ask("DELETE", "", seconds=5)

    async def stream(self, path: str, text: str) -> AsyncIterator[dict[str, Any]]:
        """Sends text; yields the events of the answer until it ends."""
        timeout = aiohttp.ClientTimeout(total=None, sock_connect=10)
        async with self._http.post(self.base + path, headers=self._headers, json={"text": text}, timeout=timeout) as r:
            if r.status != 200:
                yield {"type": "error", "text": await _problem(r)}
                return
            async for line in r.content:
                if line := line.strip():
                    yield json.loads(line)


async def _problem(r: aiohttp.ClientResponse) -> str:
    """What the server says went wrong."""
    try:
        return (await r.json(content_type=None))["error"]["message"]
    except (ValueError, KeyError, TypeError):
        return f"Acorn answered {r.status}"


class Status:
    """The agent's acorn.* attributes, set without blocking the caller."""

    def __init__(self, room: rtc.Room) -> None:
        self._room = room
        self._values: dict[str, str] = {}

    def set(self, **kv: str) -> None:
        changed = {f"acorn.{k}": v for k, v in kv.items() if self._values.get(f"acorn.{k}") != v}
        if changed:
            self._values.update(changed)
            keep(self._room.local_participant.set_attributes(changed))
