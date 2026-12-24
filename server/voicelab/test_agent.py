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
from talk import Talker, Task  # noqa: E402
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

    async def test_a_yes_at_the_end_of_the_time_still_counts(self):
        self.addCleanup(setattr, asks_mod, "LISTEN", asks_mod.LISTEN)
        asks_mod.LISTEN = 0.3
        asks_mod.OBJECT = 0.5
        for self.a.call_name in ("", "Pac"):
            self.server.asks[:] = [{"id": "a", "text": "I want to do A. Yes or no?", "byVoice": True}]
            self.server.calls.clear(); self.s.said.clear()
            self.a._while = "reading"
            await self.asked()
            self.a._ended -= 5.2  # they thought about it for long
            # The time is over between the end of the read-back and the deed.
            await asyncio.sleep(0.8)
            self.assertTrue(await self.speak("yes"))
            await self.until(lambda: self.server.did("commit") or self.server.did("leave"), 4)
            self.assertFalse(self.server.did("leave"))
            await self.until(lambda: self.a._open is None)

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
            self.reading_back, self.waiting, self.got = False, False, []

        async def answer(self, text):
            self.got.append(text)
            return "yes" in text.lower()

    async def asyncSetUp(self):
        self.odds, self.asked, self.shown = 0.9, [], []  # odds: how likely the line is for the bot

        async def ask(said, *statements):
            self.asked.append((said, statements))
            if isinstance(self.odds, Exception):
                raise self.odds
            return [1 - self.odds if "to another person in the room" in s else self.odds for s in statements]

        self.l = Listener()
        self.l.called, self.l.asks = Called("Pac", ["Acorn"], ask), None
        self.l.on_open = self.shown.append
        self.l.set_quiet(True)

    async def asyncTearDown(self):
        self.l.rest()

    def later(self, seconds):
        """As if so much time had passed."""
        for a in ("_began", "_ended", "_bot_began", "_bot_ended", "_called", "_with_it"):
            setattr(self.l, a, getattr(self.l, a) - seconds)

    async def turn(self, text):
        self.l.user_began()
        self.l.user_ended()
        try:
            self.said = llm.ChatMessage(role="user", content=[text])
            await self.l.on_user_turn_completed(llm.ChatContext.empty(), self.said)
            return True
        except StopResponse:
            return False

    def bot(self, text):
        """The bot answers, and five seconds go by."""
        self.l.bot_began()
        self.l.line("assistant", text)
        self.l.bot_ended()
        self.later(5)

    async def test_no_name_no_answer_and_no_cost(self):
        self.assertFalse(await self.turn("What do you think?"))
        self.assertFalse(self.l.may_be_meant("What do you think?"))
        self.assertEqual(self.asked, [])
        self.assertEqual([m.text_content for m in self.l.overheard], ["What do you think?"])

    async def test_the_model_decides_with_what_came_before(self):
        await self.turn("Thai or pizza?")
        self.assertTrue(await self.turn("Pack, what would you do?"))
        self.assertEqual(self.asked[0][0], "user to another person: Thai or pizza?\nuser: Pac, what would you do?")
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
        self.odds = 0.1
        self.assertTrue(await self.turn("How late is it?"))
        self.bot("Ten.")
        self.assertFalse(await self.turn("Oh, already."))

    async def test_a_call_opens_a_conversation_without_the_name(self):
        self.assertTrue(await self.turn("Pac, any good film?"))
        self.assertEqual(self.shown, [True])
        self.l.line("user", "Pac, any good film?")
        self.bot("Miso the Cat.")
        self.assertTrue(self.l.may_be_meant("How long is it?"))
        self.assertTrue(await self.turn("How long is it?"))
        self.assertEqual(self.asked[-1][0], "user to Pac: Pac, any good film?\nPac: Miso the Cat.\nuser: How long is it?")
        self.assertEqual(self.shown, [True])

    async def test_two_lines_for_others_end_it(self):
        await self.turn("Pac, any good film?")
        self.bot("Miso the Cat.")
        self.odds = 0.1
        self.assertFalse(await self.turn("Ben, move over."))
        self.assertTrue(self.l.open and self.l.among_others)
        self.odds = 0.9
        self.assertTrue(await self.turn("How long is it?"), "one line does not end it")
        self.bot("Two hours.")
        self.assertFalse(self.l.among_others)
        for odds, still in ((0.1, True), (0.45, True), (0.1, False)):  # not sure: silent, but it counts for nothing
            self.odds = odds
            self.assertFalse(await self.turn("Popcorn, please."))
            self.assertEqual(self.l.open, still)
        self.assertEqual(self.shown, [True, False])
        n, self.odds = len(self.asked), 0.9
        self.assertFalse(await self.turn("Is it on tonight?"))
        self.assertEqual(len(self.asked), n)
        self.assertTrue(await self.turn("Pac, is it on tonight?"))

    async def test_half_a_minute_without_it_ends_it(self):
        await self.turn("Pac, any good film?")
        self.bot("Miso the Cat.")
        self.later(20)
        self.l._watch()
        self.assertTrue(self.l.open)
        self.later(8)
        self.l.user_began()  # speaks when the time is over
        self.later(1)
        self.l._watch()
        self.assertTrue(self.l.open)
        self.l.user_ended()
        self.l._watch()
        self.assertTrue(self.l.open, "their words are still on the way")
        self.later(3)
        self.l._watch()
        self.assertFalse(self.l.open)
        self.assertIsNone(self.l._timer)

    async def test_told_to_be_quiet_and_other_modes(self):
        await self.turn("Pac, any good film?")
        self.l.set_quiet(True)
        self.bot("Okay.")
        self.assertFalse(self.l.open)
        self.assertFalse(await self.turn("How long is it?"))
        self.l.open_up()  # it tells a result
        self.assertTrue(await self.turn("Nice, and who made it?"))
        self.l.set_quiet(False)
        self.assertFalse(self.l.open)
        self.l.open_up()
        self.assertFalse(self.l.open)

    async def test_a_word_that_only_sounds_like_the_name(self):
        await self.turn("Pac, any good walk?")
        self.bot("Along the river.")
        answers = iter([[0.1], [0.9, 0.1]])  # not called by name, but for it

        async def ask(said, *statements):
            return next(answers)

        self.l.called.ask = ask
        self.assertTrue(await self.turn("And how far is the park?"))

    async def test_when_the_model_fails_the_conversation_needs_the_name(self):
        await self.turn("Pac, can you check")
        self.odds = RuntimeError("down")
        self.assertTrue(await self.turn("the train on Friday?"), "goes on after a pause")
        self.bot("On it.")
        self.assertFalse(await self.turn("How long is it?"))
        self.assertTrue(self.l.open)

    async def test_without_a_model_there_is_no_open_conversation(self):
        self.l.called.ask = None
        self.assertTrue(await self.turn("Pac, can you check"))
        self.assertTrue(await self.turn("the train on Friday?"))
        self.bot("On it.")
        self.assertFalse(await self.turn("the early one"))
        self.assertEqual(self.shown, [])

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
        self.later(20)
        self.odds = 0.1
        self.assertFalse(await self.turn("Milk, please."))

    async def test_a_yes_in_the_room_decides_nothing(self):
        self.l.asks = a = self.FakeAsks()
        self.assertFalse(await self.turn("Yes, go ahead."))
        self.assertEqual(a.got, [])
        await self.turn("Pac, how late is it?")
        self.bot("Ten. Can I send the mail? Start with Pac, so I know it's for me.")
        n = len(a.got)
        self.assertTrue(self.l.open)
        await self.turn("Yes, go ahead.")
        self.assertEqual(len(a.got), n, "not in an open conversation, either")
        await self.turn("Pac, yes.")
        self.assertEqual(a.got[-1], "yes.")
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

    async def test_lines_in_a_row_make_one_note(self):
        ctx = llm.ChatContext.empty()
        for i, text in enumerate(("one", "two", "three")):
            await self.turn(text)
            self.l.overheard[i].created_at = float(i + 1 + (i == 2))
        ctx.add_message(role="user", content="Pac?", created_at=3.0)
        self.l._first = time.time()
        self.assertEqual([m.text_content for m in self.l.with_overheard(ctx).items],
                         ['Overheard, not said to you: "one"\n"two"', "Pac?", 'Overheard, not said to you: "three"'])

    async def test_two_hours_are_kept_and_a_missing_start_is_told(self):
        now, line = time.time(), "x" * 100
        ctx = llm.ChatContext.empty()
        ctx.add_message(role="user", content="Pac, what happened?", created_at=now)

        async def talk(minutes, ago):
            for i in range(minutes * 9):  # about 900 characters a minute
                await self.turn(line)
                self.l.overheard[-1].created_at = now - ago * 60 + i * 60 / 9
                self.l._first = self.l._first if ago < 180 else now - 180 * 60
        await talk(120, 180)
        note, clock, _ = (m.text_content for m in self.l.with_overheard(ctx).items)
        self.assertEqual(note.count(line), 120 * 9)
        self.assertTrue(note.startswith('Overheard, not said to you: [minute 0] "x'), note[:80])
        self.assertIn('\n[minute 119] "', note)
        self.assertTrue(clock.startswith("It is now minute 180. So these began: the last ten minutes at minute 170, the last half hour at minute 150,"), clock)
        await talk(60, 60)
        note = self.l.with_overheard(ctx).items[0].text_content
        kept = sum(len(m.text_content) for m in self.l.overheard)
        self.assertTrue(100_000 < kept <= 120_000, kept)
        self.assertEqual(self.l._size, kept)
        first = int((self.l.overheard[0].created_at - self.l._first) // 60)
        self.assertTrue(first > 30)
        self.assertIn(f"Your notes begin at minute {first}.", note)
        self.assertEqual(len(ctx.items), 1)

    def test_without_the_decision_model_it_knows_that_each_line_needs_the_name(self):
        for ask, want in ((None, "Only lines with your name"), (object(), "need no name")):
            t = object.__new__(Talker)
            t.quiet, t.asks, t.called = True, None, Called("Pac", [], ask)
            ctx = llm.ChatContext.empty()
            ctx.add_message(role="system", content="You are Pac.")
            self.assertIn(want, t._with_now(ctx).items[0].text_content)

    async def test_loud_mode_is_as_before(self):
        self.l.set_quiet(False)
        self.assertTrue(await self.turn("What do you think?"))
        self.assertEqual((self.asked, self.l.overheard, self.shown), ([], [], []))


class OutcomeTest(unittest.IsolatedAsyncioTestCase):
    async def tell(self, *runs):
        """Tells a result; runs: (the bot began to speak, it was interrupted)."""
        said, left = [], list(runs)

        class FakeTalker(Talker):
            def __init__(self):
                self._floor = asyncio.Lock()
                self.session_ = self

            session = property(lambda self: self.session_)
            chat_ctx = property(lambda self: llm.ChatContext.empty())

            async def _quiet(self): pass
            async def update_chat_ctx(self, ctx): said.append("note")

            def generate_reply(self, instructions, tool_choice):
                began, cut = left.pop(0)
                said.append("told")
                if began:
                    self.bot_began()
                h = Handle(0)
                h.interrupted = cut
                return h

        t = Task("look", state="done")
        await FakeTalker()._say_unasked(t, "Note: it is Thursday", "Tell it", outcome=True)
        return said, t.told, len(left)

    async def test_a_result_nobody_heard_is_told_again(self):
        self.assertEqual(await self.tell((True, False)), (["note", "told"], True, 0))
        self.assertEqual(await self.tell((False, True), (False, True), (True, False)), (["note", "told", "told", "told"], True, 0))
        self.assertEqual(await self.tell((True, True), (True, False)), (["note", "told"], True, 1), "they heard its start and went on")


if __name__ == "__main__":
    unittest.main()
