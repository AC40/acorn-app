"""Tests of the worker's own logic, without a network or a model:

    ~/.acorn/voice/venv/bin/python server/voicelab/test_agent.py
"""

import asyncio
import os
import sys
import time
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "voice", "agent"))

import asks as asks_mod  # noqa: E402
from asks import Asks  # noqa: E402
from called import Called, Names  # noqa: E402
from listen import Listener  # noqa: E402
from livekit.agents import StopResponse, llm  # noqa: E402
from words import spoken, written  # noqa: E402


class Handle:
    def __init__(self, seconds):
        self.interrupted = False
        self._f = asyncio.get_running_loop().create_future()
        asyncio.get_running_loop().call_later(seconds, self._end)

    def _end(self):
        if not self._f.done():
            self._f.set_result(None)

    def cut(self):
        self.interrupted = True
        self._end()

    def __await__(self):
        return self._f.__await__()


class Session:
    agent_state, user_state, current_speech = "listening", "listening", None

    def __init__(self):
        self.said, self.handle = [], None

    def say(self, text):
        self.said.append(text)
        self.handle = Handle(0.1)
        return self.handle


class Server:
    """Stands in for the Acorn server: answers as asks.go does."""

    def __init__(self, asks):
        self.asks, self.calls, self.events = asks, [], asyncio.Queue()

    async def get(self, path):
        if "again" in path:
            for a in self.asks:
                a.pop("left", None)
        open_ = [a for a in self.asks if not a.get("left")]
        return {"ask": open_[0] if open_ else None, "count": len(open_)}

    async def post(self, path, body):
        self.calls.append((path, body))
        _, _, id_, what = path.split("/")
        ask = next(a for a in self.asks if a["id"] == id_)
        if what == "leave":
            ask["left"] = True
            return None
        if what == "commit":
            self.asks.remove(ask)
            if ask.get("marked"):
                return {"say": "Wait, I can't take that by voice.", "note": "screen", "next": True}
            return {"verdict": "yes", "note": "yes"}
        t, w = body["text"], body["while"]
        if t == "yes" and w == "reading":
            return {"verdict": "unclear", "say": "Hear me out first.", "listen": True}
        if t == "yes":
            return {"verdict": "yes", "say": "" if w == "readback" else "Okay, then I'll do it.", "commit": True}
        if t == "no":
            self.asks.remove(ask)
            return {"verdict": "no", "say": "Okay, I won't.", "note": "no"}
        if t == "weather":
            ask["left"] = True
            return {"verdict": "other", "note": "open"}
        return {"verdict": "unclear", "say": "Yes or no?", "listen": True}

    async def stream(self, path, text):
        while True:
            yield await self.events.get()

    def did(self, what):
        return [p for p, _ in self.calls if p.endswith(what)]


class AsksTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        asks_mod.OBJECT, asks_mod.EARLY = 0.15, 0.02
        self.s, self.notes, self.lines = Session(), [], []
        self.server = Server([{"id": "a", "text": "I want to do A. Yes or no?", "byVoice": True}])

        async def note(t):
            self.notes.append(t)

        self.a = Asks(self.server, lambda: self.s, asyncio.Lock(), note=note, log=lambda r, t: self.lines.append((r, t)), talks=True)
        self.a.start()

    async def asyncTearDown(self):
        self.a.close()

    async def until(self, cond, limit=3.0):
        end = time.monotonic() + limit
        while not cond():
            self.assertLess(time.monotonic(), end, "waited in vain")
            await asyncio.sleep(0.01)

    async def asked(self):
        self.server.events.put_nowait({"type": "ask", "ask": "a"})
        await self.until(lambda: self.s.said)
        await self.until(lambda: self.a._while == "")

    async def speak(self, text):
        self.a.user_started()
        return await self.a.answer(text)

    async def test_yes_after_read_back(self):
        await self.asked()
        self.assertTrue(await self.speak("yes"))
        self.assertFalse(self.server.did("commit"))
        await self.until(lambda: self.server.did("commit"))
        self.assertEqual(self.s.said, ["I want to do A. Yes or no?", "Okay, then I'll do it."])
        self.assertEqual(self.lines, [("user", "yes")])
        await self.until(lambda: self.notes == ["yes"])

    async def test_a_yes_that_came_to_need_the_screen(self):
        self.server.asks[0]["marked"] = True
        await self.asked()
        await self.speak("yes")
        await self.until(lambda: self.notes == ["screen"])
        self.assertEqual(self.s.said[2:], ["Wait, I can't take that by voice."])
        self.assertIsNone(self.a._open)

    async def test_words_without_an_open_request_go_to_the_model(self):
        self.assertFalse(await self.speak("yes"))
        self.assertEqual(self.server.calls, [])

    async def test_yes_while_reading_does_not_count(self):
        self.server.events.put_nowait({"type": "ask", "ask": "a"})
        await self.until(lambda: self.s.said)
        self.s.handle.cut()
        await self.speak("yes")
        self.assertEqual(self.server.calls[0][1]["while"], "reading")
        await self.until(lambda: len(self.s.said) == 2)
        await asyncio.sleep(0.4)
        self.assertFalse(self.server.did("commit"))

    async def test_objection_stops_the_yes(self):
        await self.asked()
        await self.speak("yes")
        await self.until(lambda: len(self.s.said) == 2)
        self.s.handle.cut()
        self.a.user_started()
        await asyncio.sleep(0.05)
        await self.speak("no")
        await asyncio.sleep(0.5)
        self.assertFalse(self.server.did("commit"))
        self.assertEqual(self.notes, ["no"])

    async def test_objection_right_after_the_read_back(self):
        await self.asked()
        await self.speak("yes")
        await self.until(lambda: len(self.s.said) == 2 and self.a._while == "readback" and self.a._ended > self.a._spoke)
        self.a.user_started()
        self.s.user_state = "speaking"
        await asyncio.sleep(0.4)
        self.assertFalse(self.server.did("commit"))
        self.s.user_state = "listening"
        await self.speak("no")
        await asyncio.sleep(0.3)
        self.assertFalse(self.server.did("commit"))

    async def test_other_words_go_on_and_later_yes_does_nothing(self):
        await self.asked()
        self.assertFalse(await self.speak("weather"))
        self.assertFalse(await self.speak("yes"))
        self.assertFalse(self.server.did("commit"))
        self.assertEqual(await self.a.read_again(), 1)
        await self.until(lambda: len(self.s.said) == 2)

    async def test_answered_on_the_screen(self):
        await self.asked()
        self.server.asks.clear()
        self.server.events.put_nowait({"type": "ask_gone", "ask": "a"})
        await self.until(lambda: self.a._open is None)
        self.assertFalse(await self.speak("yes"))

    async def test_no_answer_leaves_it(self):
        asks_mod.LISTEN = 0.3
        self.addCleanup(setattr, asks_mod, "LISTEN", 30.0)
        await self.asked()
        self.a._ended -= 10
        await self.until(lambda: self.server.did("leave"))


class WordsTest(unittest.IsolatedAsyncioTestCase):
    TERMS = [{"term": "Kees", "say": "Case", "heard": ["kase", "case Jansen"]}, {"term": "Nguyen", "say": "Win", "heard": []},
             {"term": "C++", "say": "see plus plus"}, {"term": "Case", "say": "Kees"}]

    async def test_same_as_the_server(self):
        say = spoken(self.TERMS)
        for text, want in {"Kees and nguyen met.": "Case and Win met.", "Keeshond, KEES's": "Keeshond, Case's", "I like C++.": "I like see plus plus.",
                           "Kees_x stays": "Kees_x stays", "": "", "Grüße an Nguyen, ünguyen": "Grüße an Win, ünguyen"}.items():
            self.assertEqual(say(text), want)
            for size in (1, 2, 3, 7):

                async def pieces():
                    for i in range(0, len(text), size):
                        yield text[i:i + size]

                self.assertEqual("".join([p async for p in say.stream(pieces())]), want, (text, size))
        self.assertEqual(written(self.TERMS)("Call Kase and case jansen in this case."), "Call Kees and Kees in this case.")


class NamesTest(unittest.TestCase):
    def test_finds_the_name_as_recognition_writes_it(self):
        n = Names(["Pac", "Acorn", "Garden guy"])
        for text in ("Pac, hi", "hey pack", "PAK?", "a corn, stop", "Akorn", "Pac's idea", "the garden guy", "Garden gui, hi", "Pac-Man", "Park, was meinst du?"):
            self.assertTrue(n.find(text), text)
        for text in ("", "?", "packing", "a pact", "corn", "guy", "garden", "popcorn", "back", "unpack it"):
            self.assertFalse(n.find(text), text)

    def test_a_word_is_the_name_only_where_one_calls(self):
        n = Names(["Pac", "Acorn"])
        for text, want in {"Park. Was meinst du?": "Pac. Was meinst du?", "Hey Park, bist du da?": "Hey Pac, bist du da?", "What do you say, Pack?": "What do you say, Pac?",
                           "Pack it up": "Pack it up", "Lass uns in den Park gehen.": "Lass uns in den Park gehen.", "a corn told me": "Acorn told me"}.items():
            self.assertEqual(n.right(text), want)
        for text in ("Pac yes", "Yes, Park.", "Park, ja.", "yes do it Pac"):
            self.assertTrue(n.surely(text), text)
        for text in ("Yes, in the park.", "Yes, pack it", "Ja, Park oder See?"):
            self.assertFalse(n.surely(text), text)

    def test_strips_only_a_call(self):
        n = Names(["Pac"])
        for text, want in {"Pac, yes.": "yes.", "Yes, Pac.": "Yes.", "Okay Pac, go ahead.": "Okay, go ahead.", "Yes": "Yes", "Pac": "",
                           "I told Pac to say yes": "I told Pac to say yes"}.items():
            self.assertEqual(n.strip(text), want)
        self.assertTrue(n.only("Hey Pac?") and n.only("Pac. Pac!") and not n.only("Pac, stop") and not n.only("Hey"))


class QuietTest(unittest.IsolatedAsyncioTestCase):
    class FakeAsks:
        def __init__(self):
            self.reading_back, self.got = False, []

        async def answer(self, text):
            self.got.append(text)
            return "yes" in text.lower()

    async def asyncSetUp(self):
        self.odds, self.asked = 0.9, []

        async def ask(said, statement):
            self.asked.append((said, statement))
            if isinstance(self.odds, Exception):
                raise self.odds
            return self.odds

        self.l = Listener()
        self.l.called, self.l.asks = Called("Pac", ["Acorn"], ask), None
        self.l.set_quiet(True)

    async def turn(self, text):
        self.l.user_began()
        try:
            self.said = llm.ChatMessage(role="user", content=[text])
            await self.l.on_user_turn_completed(llm.ChatContext.empty(), self.said)
            return True
        except StopResponse:
            return False

    def bot(self, text, ago=5.0):
        """The bot speaks and began to so many seconds ago."""
        self.l.bot_began()
        self.l.line("assistant", text)
        self.l.bot_ended()
        self.l._bot_began -= ago
        self.l._called -= ago + 1

    async def test_no_name_no_answer_and_no_cost(self):
        self.assertFalse(await self.turn("What do you think?"))
        self.assertFalse(self.l.may_be_meant("What do you think?"))
        self.assertEqual(self.asked, [])
        self.assertEqual([m.text_content for m in self.l.overheard], ["What do you think?"])

    async def test_the_model_decides_with_what_came_before(self):
        await self.turn("Thai or pizza?")
        self.assertTrue(await self.turn("Pack, what would you do?"))
        self.assertEqual(self.asked[0][0], "user: Thai or pizza?\nuser: Pac, what would you do?")
        self.bot("Thai.")
        self.odds = 0.2
        self.assertFalse(await self.turn("I told Pac that."))
        self.assertEqual(len(self.l.overheard), 2)

    async def test_without_the_model_the_place_of_the_name_decides(self):
        self.odds = RuntimeError("down")
        self.assertTrue(await self.turn("Pac, what would you do?"))
        self.bot("Thai.")
        self.assertFalse(await self.turn("I told Pac that."))

    async def test_what_follows_the_bare_name_needs_none(self):
        self.assertTrue(await self.turn("Pac?"))
        self.bot("Yeah?")
        self.assertTrue(await self.turn("How late is it?"))
        self.bot("Ten.")
        self.assertFalse(await self.turn("Oh, already."))

    async def test_an_answer_to_its_question_needs_no_name(self):
        self.bot("Which one?")
        self.assertTrue(await self.turn("The blue one."))
        self.bot("Okay.")
        self.odds = 0.1
        self.assertFalse(await self.turn("Can you pass the salt?"))
        self.bot("Which one?")
        self.odds = 0.1
        self.assertFalse(await self.turn("Can you pass the salt?"))
        self.odds = 0.9
        self.assertFalse(await self.turn("The blue one."), "only the first words")
        self.bot("Which one?")
        self.l._bot_ended -= 60
        self.odds = 0.9
        self.assertFalse(await self.turn("The blue one."))

    async def test_a_pause_in_the_middle_of_a_call_loses_nothing(self):
        self.assertTrue(await self.turn("Pac, can you check"))
        self.assertTrue(self.l.may_be_meant("the train on Friday?"))
        self.assertTrue(await self.turn("the train on Friday?"))
        self.assertIn("goes on with", self.asked[-1][1])
        self.bot("On it.", ago=0.5)  # they talk into its first words
        self.assertTrue(await self.turn("the early one"))
        self.bot("Sure.")
        n = len(self.asked)
        self.assertFalse(await self.turn("the early one"))
        self.assertEqual(len(self.asked), n)

    async def test_a_line_to_others_does_not_swallow_the_answer(self):
        self.assertTrue(await self.turn("Pac, how late is it?"))
        self.odds = 0.1
        self.assertTrue(await self.turn("Do you want some tea?"), "the answer is still owed")
        self.assertIn('Overheard, not said to you: "Do you want some tea?"', self.said.text_content)
        self.bot("Ten.")
        self.assertFalse(await self.turn("Do you want some tea?"))
        # The answer never came: the room is not answered for ever.
        self.odds = 0.9
        await self.turn("Pac, how late is it?")
        self.l._called -= 60
        self.assertFalse(await self.turn("Milk, please."))

    async def test_a_yes_in_the_room_decides_nothing(self):
        self.l.asks = a = self.FakeAsks()
        self.assertFalse(await self.turn("Yes, go ahead."))
        self.assertEqual(a.got, [])
        await self.turn("Pac, yes.")
        self.assertEqual(a.got, ["yes."])
        a.reading_back = True
        await self.turn("Wait, stop.")
        self.assertEqual(a.got[-1], "Wait, stop.")

    async def test_overheard_lines_are_kept_in_their_place_and_limited(self):
        ctx = llm.ChatContext.empty()
        ctx.add_message(role="user", content="first", created_at=1.0)
        await self.turn("in between")
        self.l.overheard[0].created_at = 2.0
        ctx.add_message(role="user", content="last", created_at=3.0)
        self.assertEqual([m.text_content for m in self.l.with_overheard(ctx).items], ["first", 'Overheard, not said to you: "in between"', "last"])
        self.assertEqual(len(ctx.items), 2)
        for _ in range(40):
            await self.turn("x" * 400)
        self.assertLessEqual(sum(len(m.text_content) for m in self.l.overheard), 6000)

    async def test_loud_mode_is_as_before(self):
        self.l.set_quiet(False)
        self.assertTrue(await self.turn("What do you think?"))
        self.assertEqual((self.asked, self.l.overheard), ([], []))


if __name__ == "__main__":
    unittest.main()
