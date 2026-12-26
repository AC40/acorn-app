"""Tests of telling voices apart (agent/who.py), without the model:

    ~/.acorn/voice/venv/bin/python server/voicelab/test_who.py

How well the model itself does it is measured by who_bench.py.
"""

import asyncio
import io
import json
import os
import sys
import threading
import time
import unittest
import wave
from types import SimpleNamespace

import av
import numpy as np

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "voice", "agent"))

import listen  # noqa: E402
import who  # noqa: E402
from acorn_voice import Call  # noqa: E402
from livekit.agents import StopResponse, llm  # noqa: E402
from talk import Talker  # noqa: E402
from test_agent import FakeModel, an_agent  # noqa: E402

# Made-up voices: the pitch of a tone says whose voice it is.
OWNER, ANNA, BEN = 200, 500, 900
SPACE = {OWNER: 0, ANNA: 1, BEN: 2}


def tone(pitch, seconds):
    t = np.arange(int(seconds * who.RATE)) / who.RATE
    return (np.sin(2 * np.pi * pitch * t) * 9000).astype(np.int16)


class Model:
    """Hears the pitch: each one is a voice unlike the others."""

    free = threading.Event()  # it is at work until this is set
    fails = False

    def __init__(self, path=""):
        pass

    def embed(self, x):
        self.free.wait(20)
        if self.fails:
            raise RuntimeError("broken")
        pitch = np.argmax(np.abs(np.fft.rfft(x))) * who.RATE / len(x)
        v = np.zeros(4, np.float32)
        v[SPACE[min(SPACE, key=lambda p: abs(p - pitch))]] = 1
        return v


def frames(x):
    for i in range(0, len(x), 160):
        yield SimpleNamespace(data=x[i:i + 160].tobytes(), num_channels=1, sample_rate=who.RATE)


class JudgeTest(unittest.TestCase):
    def test_short_speech_says_nothing(self):
        for like in (-0.2, 0.2, 0.9):
            self.assertEqual(who.judge(like, 0.5), who.UNSURE)
        self.assertFalse(who.strange(-0.2, 0.5))

    def test_between_the_limits_it_is_not_sure(self):
        self.assertEqual([who.judge(x, 3) for x in (0.1, 0.25, 0.6)], [who.OTHER, who.UNSURE, who.OWNER])

    def test_a_yes_needs_more_likeness_than_a_name(self):
        for s in (0.6, 1, 2, 3, 9):
            other = max(x for x in np.arange(0, 1, 0.01) if who.judge(x, s) == who.OTHER)
            self.assertTrue(who.strange(other, s))
            self.assertFalse(who.strange(0.4, s))

    def test_each_person_has_one_number(self):
        p = who.People([1, 0, 0, 0])
        a, b = np.eye(4, dtype=np.float32)[1:3]
        self.assertEqual(p.who(a, 1.0), (who.OTHER, 0))  # too short to count a person
        self.assertEqual(p.who(a, 3.0), (who.OTHER, 1))
        self.assertEqual(p.who(b, 3.0), (who.OTHER, 2))
        self.assertEqual(p.who(a, 1.0), (who.OTHER, 1))
        self.assertEqual(p.who(np.eye(4, dtype=np.float32)[0], 3.0), (who.OWNER, 0))


class CallTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.real, who.Model = who.Model, Model
        Model.fails = False
        Model.free.set()
        self.model = FakeModel("Hm.")
        self.l = an_agent(Talker, models=[self.model], who=who.Who("", [1, 0, 0, 0], 0.0))
        self.on, self.got = {}, []
        self.l.session.on = self.on.__setitem__
        Call(self.l.session, self.l, self.l.status, None, {})

        async def answer(text, turn):
            self.got.append((text, json.loads(json.dumps(turn.strange))))  # as it goes to the server
            return self.l.asks.open

        self.l.asks = SimpleNamespace(open=False, reading_back=False, waiting=False, answer=answer, user_started=lambda: None)

    async def asyncTearDown(self):
        Model.free.set()
        self.l.talk.rest()
        self.l.who.close()
        who.Model = self.real

    def user(self, old, new):
        self.on["user_state_changed"](SimpleNamespace(old_state=old, new_state=new))

    async def turn(self, pitch, text, seconds=3.0, settle=True):
        """Somebody says a line. The sound comes at once, not in real time, so
        what came before must be long ago."""
        self.l.who._sound.clear()
        self.user("listening", "speaking")
        for f in frames(tone(pitch, seconds)):
            self.l.who.hear(f)
        self.user("speaking", "listening")
        turn = self.l.who.turn
        if settle:
            await asyncio.wait([turn.work])
        self.said = llm.ChatMessage(role="user", content=[text])
        try:
            await self.l.on_user_turn_completed(llm.ChatContext.empty(), self.said)
        except StopResponse:
            pass
        return turn

    def quiet(self):
        async def ask(said, *statements):
            return [0.0 for _ in statements]

        self.l.talk.called.ask = ask
        self.l.talk.set_quiet(True)

    def notes(self):
        return "\n".join(m.text_content for m in self.l.notes.put_into(llm.ChatContext.empty(), time.time()).items)

    async def test_notes_say_who_spoke(self):
        self.quiet()
        await self.turn(OWNER, "We need milk.")
        await self.turn(ANNA, "And eggs.")
        await self.turn(BEN, "No, no eggs.")
        await self.turn(ANNA, "Why not?")
        await self.turn(OWNER, "Hm.", seconds=0.4)
        notes = self.notes()
        for line in ('the user: "We need milk."', 'another person (1): "And eggs."', 'another person (2): "No, no eggs."', 'another person (1): "Why not?"', '\n"Hm."'):
            self.assertIn(line, notes)

    async def test_a_name_that_comes_late_is_in_the_notes(self):
        self.quiet()
        Model.free.clear()
        turn = await self.turn(ANNA, "And eggs.", settle=False)
        self.assertFalse(turn.known)  # nobody waited for it
        self.assertNotIn("another person", self.notes())
        Model.free.set()
        await asyncio.wait([turn.work])
        self.assertIn('another person (1): "And eggs."', self.notes())
        self.assertEqual(turn.parts, [])  # the sound is gone

    async def test_the_model_knows_when_another_person_talks_to_it(self):
        ctx = llm.ChatContext.empty()
        for pitch, text in ((OWNER, "Hello."), (ANNA, "Hello from me too.")):
            await self.turn(pitch, text)
            ctx.items.append(self.said)
        async for _ in self.l.llm_node(ctx, [], None):
            pass
        out = [m.text_content for m in self.model.asked[0].items]
        self.assertEqual(out, ["Hello.", "[another person (1) speaks] Hello from me too."])
        self.assertEqual(ctx.items[1].text_content, "Hello from me too.")  # the call itself keeps the words

    async def test_a_strange_yes_is_told_to_the_server(self):
        self.l.asks.open = True
        await self.turn(ANNA, "Yes.", settle=False)
        await self.turn(OWNER, "Yes.", settle=False)
        await self.turn(ANNA, "Yes.", seconds=0.4, settle=False)  # too short to judge: as without a print
        self.assertEqual(self.got, [("Yes.", True), ("Yes.", False), ("Yes.", False)])

    async def test_an_answer_to_a_request_waits_for_the_voice(self):
        waits, ready = asyncio.Event(), self.l.who.ready

        async def watched(turn, wait):
            waits.set()
            await ready(turn, 20)

        self.l.who.ready = watched
        Model.free.clear()
        self.l.asks.open = True
        answered = asyncio.create_task(self.turn(ANNA, "Yes.", settle=False))
        await waits.wait()
        self.assertEqual(self.got, [])
        Model.free.set()
        await answered
        self.assertEqual(self.got, [("Yes.", True)])

    async def test_an_answer_does_not_wait_for_long(self):
        self.addCleanup(setattr, listen, "VOICE_WAIT", listen.VOICE_WAIT)
        listen.VOICE_WAIT = 0.01
        Model.free.clear()
        self.l.asks.open = True
        turn = await self.turn(ANNA, "Yes.", settle=False)
        self.assertFalse(turn.known)
        self.assertEqual(self.got, [("Yes.", False)])

    async def test_a_model_that_fails_changes_nothing(self):
        Model.fails = True
        self.l.asks.open = True
        await self.turn(ANNA, "Yes.")
        self.assertEqual(self.got, [("Yes.", False)])

    async def test_speech_with_a_pause_is_one_turn(self):
        self.quiet()
        w = self.l.who
        for _ in range(2):
            w.began()
            for f in frames(tone(ANNA, 0.9)):
                w.hear(f)
            w.ended()
        await asyncio.wait([w.turn.work])
        self.assertEqual(w.turn.name, "another person (1)")  # 0.9 s alone would not count a person


class TeachTest(unittest.TestCase):
    def setUp(self):
        self.real = who.Model, who.speech
        who.Model, who.speech = Model, lambda x: len(x) / who.RATE  # a tone is no speech
        Model.fails = False
        Model.free.set()

    def tearDown(self):
        who.Model, who.speech = self.real

    def teach(self, *parts):
        f = io.BytesIO()
        with wave.open(f, "wb") as w:
            w.setnchannels(1); w.setsampwidth(2); w.setframerate(who.RATE)
            w.writeframes(np.concatenate([tone(*p) for p in parts]).tobytes())
        f.seek(0)
        return who.teach("", f)

    def test_a_good_recording_makes_a_print(self):
        r = self.teach((OWNER, 20))
        self.assertEqual(r["print"], [1, 0, 0, 0])
        self.assertAlmostEqual(r["seconds"], 20, delta=0.2)

    def test_what_is_wrong_with_a_recording(self):
        self.assertEqual(self.teach((OWNER, 5))["error"], "short")
        self.assertEqual(self.teach((OWNER, 14), (ANNA, 6))["error"], "mixed")
        self.assertEqual(self.teach((OWNER, 10), (ANNA, 10))["error"], "mixed")
        self.assertEqual(who.teach("", io.BytesIO(b"no sound at all"))["error"], "unreadable")

    def test_only_the_beginning_of_a_long_recording_is_read(self):
        read = []
        self.addCleanup(setattr, who, "LONGEST", who.LONGEST)
        who.LONGEST = 12
        real = av.AudioResampler

        class Resampler:
            def __init__(self, **how):
                self.r = real(**how)

            def resample(self, frame):
                read.append(frame.samples if frame else 0)
                return self.r.resample(frame)

        self.addCleanup(setattr, av, "AudioResampler", real)
        av.AudioResampler = Resampler
        self.assertAlmostEqual(self.teach((OWNER, 60))["seconds"], 12, delta=0.2)
        self.assertLess(sum(read), 13 * who.RATE)

    def test_noise_is_no_voice(self):
        self.assertEqual(self.teach((OWNER, 20))["seconds"], 20)
        who.speech = self.real[1]
        self.assertEqual(self.teach((OWNER, 20))["error"], "short")


if __name__ == "__main__":
    unittest.main()
