"""Tests of the worker's own logic, without a network or a model:

    ~/.acorn/voice/venv/bin/python server/voicelab/test_agent.py
"""

import asyncio
import os
import sys
import time
import unittest
from types import SimpleNamespace
from unittest import mock

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "voice", "agent"))

import aiohttp  # noqa: E402
from aiohttp import web  # noqa: E402
from livekit.agents import Agent, AgentSession, APIStatusError, StopResponse, llm, room_io  # noqa: E402

import acorn_voice as worker  # noqa: E402
import asks as asks_mod  # noqa: E402
import talk as talk_mod  # noqa: E402
from acorn import Acorn  # noqa: E402
from acorn_voice import Call, error_text  # noqa: E402
from asks import Asks  # noqa: E402
from brain import AcornBrain, VoiceAgent  # noqa: E402
from called import Called, Names  # noqa: E402
from listen import HANDS_FREE, PUSH_TO_TALK, Conversation  # noqa: E402
from nods import hesitates, nods  # noqa: E402
from notes import Notes  # noqa: E402
from talk import LONG, SORRY, Talker, Task  # noqa: E402
from used import Used  # noqa: E402
from who import Turn  # noqa: E402
from words import spoken, written  # noqa: E402

asks_mod.GAP, asks_mod.ROOM_GAP = 0.02, 0.04


async def until(cond, limit=3.0):
    end = time.monotonic() + limit
    while not cond():
        assert time.monotonic() < end, "waited in vain"
        await asyncio.sleep(0.005)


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
    """A LiveKit session in which each speech takes a tenth of a second."""

    agent_state, user_state, current_speech = "listening", "listening", None

    def __init__(self):
        self.said, self.handle, self.options, self.hears = [], None, {}, True
        self.input = self

    def say(self, text):
        if isinstance(text, str):
            self.said.append(text)
            self.handle = Handle(0.1)
        else:
            self.handle = Handle(9)
            self.current_speech = self.handle
            asyncio.ensure_future(self._speak(text, self.handle))
        return self.handle

    async def _speak(self, words, handle):
        n = len(self.said)
        self.said.append("")
        async for w in words:
            self.said[n] += w
        self.current_speech = None
        handle._end()

    def generate_reply(self, instructions, tool_choice):
        self.said.append(instructions)
        self.handle = Handle(0)
        return self.handle

    def update_options(self, **options):
        self.options.update(options)

    def set_audio_enabled(self, on):
        self.hears = on


class Shown(dict):
    """The attributes the app sees."""

    def set(self, **kv):
        self.update(kv)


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
        if t == "yes" and body["strange"]:
            return {"verdict": "unclear", "say": "That didn't sound like you.", "listen": True}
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

    async def asked(self):
        self.server.events.put_nowait({"type": "ask", "ask": "a"})
        await until(lambda: self.s.said)
        await until(lambda: self.a._while == "")

    async def speak(self, text, turn=None):
        self.a.user_started()
        return await self.a.answer(text, turn)

    async def test_yes_after_read_back(self):
        await self.asked()
        self.assertTrue(await self.speak("yes"))
        self.assertFalse(self.server.did("commit"))
        await until(lambda: self.server.did("commit"))
        self.assertEqual(self.s.said, ["I want to do A. Yes or no?", "Okay, then I'll do it."])
        self.assertEqual(self.lines, [("user", "yes")])
        await until(lambda: self.notes == ["yes"])

    async def test_a_voice_that_turns_out_strange_stops_the_yes(self):
        await self.asked()
        turn = Turn()
        await self.speak("yes", turn)
        turn.strange = True
        await until(lambda: len(self.s.said) == 3)
        self.assertEqual(self.s.said[1:], ["Okay, then I'll do it.", "That didn't sound like you."])
        self.assertFalse(self.server.did("commit"))
        await until(lambda: self.a._while == "")
        await self.speak("yes", Turn())
        await until(lambda: self.server.did("commit"))

    async def test_a_yes_that_came_to_need_the_screen(self):
        self.server.asks[0]["marked"] = True
        await self.asked()
        await self.speak("yes")
        await until(lambda: self.notes == ["screen"])
        self.assertEqual(self.s.said[2:], ["Wait, I can't take that by voice."])
        self.assertIsNone(self.a._open)

    async def test_words_without_an_open_request_go_to_the_model(self):
        self.assertFalse(await self.speak("yes"))
        self.assertEqual(self.server.calls, [])

    async def test_yes_while_reading_does_not_count(self):
        self.server.events.put_nowait({"type": "ask", "ask": "a"})
        await until(lambda: self.s.said)
        self.s.handle.cut()
        await self.speak("yes")
        self.assertEqual(self.server.calls[0][1]["while"], "reading")
        await until(lambda: len(self.s.said) == 2)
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
            self.a._ended -= 5.2
            await asyncio.sleep(0.8)
            self.assertTrue(await self.speak("yes"))
            await until(lambda: self.server.did("commit") or self.server.did("leave"), 4)
            self.assertFalse(self.server.did("leave"))
            await until(lambda: self.a._open is None)

    async def test_objection_stops_the_yes(self):
        await self.asked()
        await self.speak("yes")
        await until(lambda: len(self.s.said) == 2)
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
        await until(lambda: len(self.s.said) == 2 and self.a._while == "readback" and self.a._ended > self.a._spoke)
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
        await until(lambda: len(self.s.said) == 2)

    async def test_answered_on_the_screen(self):
        await self.asked()
        self.server.asks.clear()
        self.server.events.put_nowait({"type": "ask_gone", "ask": "a"})
        await until(lambda: self.a._open is None)
        self.assertFalse(await self.speak("yes"))

    async def test_no_answer_leaves_it(self):
        asks_mod.LISTEN = 0.3
        self.addCleanup(setattr, asks_mod, "LISTEN", 30.0)
        await self.asked()
        self.a._ended -= 10
        await until(lambda: self.server.did("leave"))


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


class FakeAsks:
    def __init__(self):
        self.open, self.reading_back, self.waiting, self.got, self.call_name = False, False, False, [], ""

    async def answer(self, text, turn=None):
        self.got.append(text)
        return "yes" in text.lower()


def an_agent(kind, acorn=None, ask=None, now=time.monotonic, on_open=lambda on: None, models=(), who=None):
    """An agent of a call as acorn_voice.py makes it, in a session of its own."""

    class InSession(kind):
        session = Session()

    how = {"turns": "the turn model", "write_like": written([]), "who": who}
    if kind is Talker:
        how |= {"prompt": "You are Pac.", "models": list(models), "session_model": None}
    agent = InSession(acorn, Shown(), Conversation(Called("Pac", ["Acorn"], ask), on_open, now), **how)
    agent.asks = FakeAsks()
    return agent


class QuietTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.odds, self.asked, self.shown = 0.9, [], []
        self.now = 1000.0

        async def ask(said, *statements):
            self.asked.append((said, statements))
            if isinstance(self.odds, Exception):
                raise self.odds
            return [1 - self.odds if "to another person in the room" in s else self.odds for s in statements]

        self.agent = an_agent(Talker, ask=ask, now=lambda: self.now, on_open=self.shown.append)
        self.l = self.agent.talk
        self.overheard = []
        self.agent.overhear = lambda text, turn: self.overheard.append(text)
        self.l.set_quiet(True)

    async def asyncTearDown(self):
        self.l.rest()

    def later(self, seconds):
        self.now += seconds

    async def turn(self, text):
        self.l.user_began()
        self.l.user_ended()
        try:
            self.said = llm.ChatMessage(role="user", content=[text])
            await self.agent.on_user_turn_completed(llm.ChatContext.empty(), self.said)
            return True
        except StopResponse:
            return False

    def bot(self, text):
        """The bot answers, and five seconds go by."""
        self.later(0.1)
        self.l.bot_began()
        self.l.line("assistant", text)
        self.l.bot_ended()
        self.later(5)

    async def test_no_name_no_answer_and_no_cost(self):
        self.assertFalse(await self.turn("What do you think?"))
        self.assertFalse(self.l.may_be_meant("What do you think?"))
        self.assertEqual(self.asked, [])
        self.assertEqual(self.overheard, ["What do you think?"])

    async def test_the_model_decides_with_what_came_before(self):
        await self.turn("Thai or pizza?")
        self.assertTrue(await self.turn("Pack, what would you do?"))
        self.assertEqual(self.asked[0][0], "user to another person: Thai or pizza?\nuser: Pac, what would you do?")
        self.bot("Thai.")
        self.odds = 0.2
        self.assertFalse(await self.turn("I told Pac that."))
        self.assertEqual(self.overheard, ["Thai or pizza?", "I told Pac that."])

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
        for odds, still in ((0.1, True), (0.45, True), (0.1, False)):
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
        self.l.look_at_clock()
        self.assertTrue(self.l.open)
        self.later(8)
        self.l.user_began()
        self.later(1)
        self.l.look_at_clock()
        self.assertTrue(self.l.open)
        self.l.user_ended()
        self.l.look_at_clock()
        self.assertTrue(self.l.open, "their words are still on the way")
        self.later(3)
        self.l.look_at_clock()
        self.assertFalse(self.l.open)
        self.assertIsNone(self.l._timer)

    async def test_told_to_be_quiet_and_other_modes(self):
        await self.turn("Pac, any good film?")
        self.l.set_quiet(True)
        self.bot("Okay.")
        self.assertFalse(self.l.open)
        self.assertFalse(await self.turn("How long is it?"))
        self.l.open_up()
        self.assertTrue(await self.turn("Nice, and who made it?"))
        self.l.set_quiet(False)
        self.assertFalse(self.l.open)
        self.l.open_up()
        self.assertFalse(self.l.open)

    async def test_a_word_that_only_sounds_like_the_name(self):
        await self.turn("Pac, any good walk?")
        self.bot("Along the river.")
        answers = iter([[0.1], [0.9, 0.1]])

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
        self.odds = 0.9
        await self.turn("Pac, how late is it?")
        self.later(20)
        self.odds = 0.1
        self.assertFalse(await self.turn("Milk, please."))

    async def test_a_yes_in_the_room_decides_nothing(self):
        a = self.agent.asks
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

    async def test_loud_mode_is_as_before(self):
        self.l.set_quiet(False)
        self.assertTrue(await self.turn("What do you think?"))
        self.assertEqual((self.asked, self.overheard, self.shown), ([], [], []))

    async def test_without_a_talking_model_the_question_is_asked_again(self):
        """...and the brain never reads words that were said to somebody else."""
        self.agent, before = an_agent(VoiceAgent, FakeAcorn([[{"type": "done"}]] * 3), ask=self.l.called.ask, now=lambda: self.now), self.l
        self.l = self.agent.talk
        self.l.set_quiet(True)
        self.assertTrue(await self.turn("Pac, how late is it?"))
        question = self.said
        self.odds = 0.1
        self.assertTrue(await self.turn("Do you want some tea?"))
        ctx = llm.ChatContext.empty()
        for heard in ([question], [question, self.said]):
            ctx.items[:] = heard
            await (await self.answer(ctx))
        self.assertEqual(self.agent.acorn.sent, ["Pac, how late is it?", "Pac, how late is it?"])
        before.rest()

    async def answer(self, ctx):
        async def read():
            async with self.agent.session_model.chat(chat_ctx=ctx) as stream:
                return "".join([c.delta.content async for c in stream if c.delta])

        return read()


class TypedTest(unittest.IsolatedAsyncioTestCase):
    async def test_typed_text_never_answers_a_request(self):
        acorn = FakeAcorn([[{"type": "done"}]])
        agent = VoiceAgent(acorn, Shown(), Conversation(Called("Pac", ["Acorn"], None), lambda on: None), turns=None, write_like=written([]), who=None)
        agent.asks = FakeAsks()
        agent.asks.open = True
        async with AgentSession(llm=agent.session_model) as session:
            await session.start(agent)
            await room_io.TextInputOptions().text_input_cb(session, SimpleNamespace(text="Yes, go ahead."))
            await until(lambda: acorn.sent)
        self.assertEqual((acorn.sent, agent.asks.got), (["Yes, go ahead."], []))


class NodsTest(unittest.IsolatedAsyncioTestCase):
    def test_which_sounds_are_no_turn(self):
        for text in ("Um", "Uh, um.", "Ähm..."):
            self.assertTrue(hesitates(text), text)
        for text in ("Mm-hm.", "Right.", "Yeah, okay.", "I see.", "Ah, got it.", "Genau.", "Ach so, ja."):
            self.assertTrue(nods(text) and not hesitates(text), text)
        for text in ("", "Stop.", "No.", "Okay, stop.", "Right, but why?", "Okay?", "Yeah do that", "Hm, wait", "Ja, aber", "I see a problem"):
            self.assertFalse(nods(text), text)

    async def heard(self, text, talking=True, asks=False, request=False, mode=HANDS_FREE):
        agent = an_agent(Talker)
        agent.mode, agent.asks.open, agent.talk.bot_asks = mode, request, asks
        if talking:
            agent.talk.bot_began()
        agent.talk.user_began()

        async def events(*_):
            yield SimpleNamespace(alternatives=[SimpleNamespace(text=text)])

        with mock.patch.object(Agent.default, "stt_node", events):
            return [ev async for ev in agent.stt_node(None, None)] != []

    async def test_a_nod_lets_the_bot_go_on(self):
        self.assertFalse(await self.heard("Right."))
        self.assertTrue(await self.heard("Right.", talking=False))
        self.assertTrue(await self.heard("Stop."))

    async def test_a_yes_to_a_question_or_a_request_counts(self):
        self.assertTrue(await self.heard("Yeah.", asks=True))
        self.assertTrue(await self.heard("Okay.", request=True))

    async def test_um_alone_is_no_turn(self):
        self.assertFalse(await self.heard("Um.", talking=False))
        self.assertTrue(await self.heard("Um, so.", talking=False))
        self.assertTrue(await self.heard("Um.", talking=False, mode=PUSH_TO_TALK))

    async def test_the_bot_remembers_that_it_asked(self):
        for words, asks in (("Which one?", True), ("On it.", False)):
            agent, ctx = an_agent(Talker, models=[FakeModel(words)] * 2), llm.ChatContext.empty()
            ctx.add_message(role="user", content="Delete the page")
            async for _ in agent.llm_node(ctx, [], None):
                pass
            self.assertEqual(agent.talk.bot_asks, asks)


class NotesTest(unittest.TestCase):
    def setUp(self):
        self.notes, self.ctx = Notes(), llm.ChatContext.empty()

    def texts(self, now=100.0):
        return [m.text_content for m in self.notes.put_into(self.ctx, now).items]

    def test_lines_stand_where_they_were_said(self):
        self.ctx.add_message(role="user", content="first", created_at=1.0)
        self.notes.add("in between", 2.0)
        self.ctx.add_message(role="user", content="last", created_at=3.0)
        self.assertEqual(self.texts(), ["first", 'Overheard, not said to you: "in between"', "last"])
        self.assertEqual(len(self.ctx.items), 2)

    def test_lines_in_a_row_make_one_note(self):
        for text, at in (("one", 1.0), ("two", 2.0), ("three", 4.0)):
            self.notes.add(text, at)
        self.ctx.add_message(role="user", content="Pac?", created_at=3.0)
        self.assertEqual(self.texts(), ['Overheard, not said to you: "one"\n"two"', "Pac?", 'Overheard, not said to you: "three"'])

    def test_two_hours_are_kept_and_a_missing_start_is_told(self):
        line, start = "x" * 100, 1000.0
        now = start + 180 * 60
        self.ctx.add_message(role="user", content="Pac, what happened?", created_at=now)

        def talk(first, minutes):
            for i in range(minutes * 9):
                self.notes.add(line, start + first * 60 + i * 60 / 9)

        talk(0, 120)
        note, clock, _ = self.texts(now)
        self.assertEqual(note.count(line), 120 * 9)
        self.assertTrue(note.startswith('Overheard, not said to you: [minute 0] "x'), note[:80])
        self.assertIn('\n[minute 119] "', note)
        self.assertTrue(clock.startswith("It is now minute 180. So these began: the last ten minutes at minute 170, the last half hour at minute 150,"), clock)
        talk(120, 60)
        note = self.texts(now)[0]
        self.assertTrue(100_000 < note.count(line) * 100 <= 120_000, note.count(line))
        first = int(note.split("[minute ")[1].split("]")[0])
        self.assertTrue(first > 30)
        self.assertIn(f"Your notes begin at minute {first}.", note)


class FakeModel:
    """A talking model that says these words, one piece each, after a while."""

    def __init__(self, *words, after=0.0, error=None):
        self.model, self.words, self.after, self.error, self.asked = "fake", words, after, error, []

    def chat(self, *, chat_ctx, **_):
        self.asked.append(chat_ctx)
        return self

    async def __aenter__(self): return self
    async def __aexit__(self, *_): pass

    async def __aiter__(self):
        await asyncio.sleep(self.after)
        for w in self.words:
            yield llm.ChatChunk(id="x", delta=llm.ChoiceDelta(role="assistant", content=w))
        if self.error:
            raise self.error


class TalkTest(unittest.IsolatedAsyncioTestCase):
    async def says(self, *models):
        self.t = an_agent(Talker, models=models)
        ctx = llm.ChatContext.empty()
        ctx.add_message(role="system", content="You are Pac.")
        ctx.add_message(role="user", content="Hi")
        return "".join([c.delta.content async for c in self.t.llm_node(ctx, [], None)])

    async def test_when_no_model_answers_the_user_hears_and_reads_it(self):
        for code, words in ((402, "no credit left"), (401, "key"), (503, "does not answer")):
            down = FakeModel(error=APIStatusError("no", status_code=code))
            self.assertEqual((await self.says(down, down)).strip(), SORRY)
            self.assertIn(words, self.t.status["error"])

    async def test_a_model_that_breaks_off_is_told_too(self):
        self.assertEqual(await self.says(FakeModel("It is", error=APIStatusError("gone", status_code=500))), "It is " + SORRY)

    async def test_the_next_model_steps_in(self):
        self.addCleanup(setattr, talk_mod, "HEDGE", talk_mod.HEDGE)
        talk_mod.HEDGE = 0.02
        self.assertEqual(await self.says(FakeModel("late", after=1), FakeModel("quick")), "quick")
        self.assertEqual(await self.says(FakeModel(error=APIStatusError("no", status_code=500)), FakeModel("quick")), "quick")
        self.assertNotIn("error", self.t.status)

    async def test_a_tool_call_written_as_text_is_never_spoken(self):
        self.addCleanup(setattr, talk_mod, "HEDGE", talk_mod.HEDGE)
        talk_mod.HEDGE = 0.02
        self.assertEqual(await self.says(FakeModel('{"say":', '"Which one?"}'), FakeModel("Which one?")), "Which one?")

    async def test_a_line_said_twice_is_heard_once(self):
        self.assertEqual(await self.says(FakeModel("Sure, one sec.", "Sure, one", " sec.")), "Sure, one sec.")
        self.assertEqual(await self.says(FakeModel("No,", " no,", " never.")), "No, no, never.")

    async def test_nothing_to_tell_is_silence(self):
        self.assertEqual(await self.says(FakeModel("[noth", "ing]", ".")), "")
        for marker in ("[nothing]", "[Nothing].", "[NOTHING]", "[ nothing ]", "[nothing].\n[nothing]", "[inaudible]", "(no text)"):
            self.assertEqual(await self.says(FakeModel(marker)), "")
            self.assertEqual(await self.says(FakeModel(marker[:4], marker[4:])), "")
            self.assertEqual(await self.says(FakeModel("At three.", " " + marker)), "At three.")
        self.assertEqual(await self.says(FakeModel("Nothing", " new", " from him.")), "Nothing new from him.")
        self.assertEqual(await self.says(FakeModel("Nothing.")), "Nothing.")
        self.assertEqual(await self.says(FakeModel("At three.", " [nothing].")), "At three.")
        self.assertEqual(await self.says(FakeModel("No", ".")), "No.")

    async def test_a_lecture_ends_with_a_sentence(self):
        said = await self.says(FakeModel(*["One more thing. "] * 60))
        self.assertTrue(said.endswith("thing.") and LONG < len(said) < LONG + 20, len(said))

    def test_it_knows_whether_each_line_needs_the_name(self):
        for ask, want in ((None, "Only lines with your name"), (object(), "need no name")):
            t = an_agent(Talker, ask=ask)
            t.talk.set_quiet(True)
            ctx = llm.ChatContext.empty()
            ctx.add_message(role="system", content="You are Pac.")
            self.assertIn(want, t._with_now(ctx).items[0].text_content)

    async def test_the_modes_change_what_is_heard(self):
        t = an_agent(Talker)
        await t.push_to_talk(None, "Hold the button.")
        self.assertEqual((t.session.said, t.session.options, t.session.hears, t.status["mode"]), (["Hold the button."], {"turn_detection": "manual"}, False, PUSH_TO_TALK))
        await t.listen_quietly(None, "Okay.")
        self.assertEqual((t.session.options, t.session.hears, t.talk.quiet, t.asks.call_name), ({"turn_detection": "the turn model"}, True, True, "Pac"))
        await t.talk_normally(None, "")
        self.assertEqual((t.mode, t.talk.quiet, t.asks.call_name, len(t.session.said)), (HANDS_FREE, False, "", 2))


class FakeAcorn:
    """A server whose streams give these events; a number is a pause, an event
    to wait for holds the stream."""

    def __init__(self, answers, stops=True):
        self.answers, self.stops, self.sent, self.stopped, self.posted, self.cancelled = list(answers), stops, [], [], [], 0

    async def stream(self, path, text):
        self.sent.append(text)
        for ev in self.answers.pop(0):
            if isinstance(ev, asyncio.Event):
                await ev.wait()
            elif isinstance(ev, Exception):
                raise ev
            else:
                yield ev

    async def post(self, path, body): self.posted.append((path, body))
    async def cancel(self): self.cancelled += 1

    async def stop_task(self, id_):
        self.stopped.append(id_)
        if isinstance(self.stops, Exception):
            raise self.stops
        if isinstance(self.stops, asyncio.Event):
            await self.stops.wait()
        return bool(self.stops)


class WorkTest(unittest.IsolatedAsyncioTestCase):
    async def work(self, stops, *events):
        self.server = FakeAcorn([events], stops)
        self.t = an_agent(Talker, self.server)
        await self.t.start_task(None, "On it.", "Send the mail")
        await asyncio.sleep(0)
        return self.t.tasks[0]

    async def asyncSetUp(self):
        self.addCleanup(setattr, talk_mod, "ACCEPT", talk_mod.ACCEPT)
        talk_mod.ACCEPT = 0.3
        self.go = asyncio.Event()

    def told(self):
        return [m.text_content for m in self.t.chat_ctx.items]

    async def test_a_question_waits_for_the_answer_and_starts_nothing(self):
        t = an_agent(Talker, FakeAcorn([]))
        await t.start_task(None, "Which one?", "Delete the page")
        self.assertEqual((t.session.said, t.tasks, t.talk.bot_asks), (["Which one?"], [], True))

    async def test_stopped_is_said_when_the_server_stopped_it(self):
        await self.work(True, {"type": "started", "text": "t1"}, self.go, {"type": "done"})
        self.assertEqual(await self.t.stop_task(None), "Stopped.")
        self.assertEqual((self.server.stopped, self.t.status["activity"]), (["t1"], ""))
        self.go.set()
        await asyncio.sleep(0.1)
        self.assertEqual(self.told(), [])
        self.assertEqual(await self.t.stop_task(None), "Nothing was running.")

    async def test_a_stop_waits_until_the_server_has_the_work(self):
        await self.work(True, self.go, {"type": "started", "text": "t1"}, asyncio.Event())
        asyncio.get_running_loop().call_later(0.05, self.go.set)
        self.assertEqual(await self.t.stop_task(None), "Stopped.")
        self.assertEqual(self.server.stopped, ["t1"])

    async def test_an_end_that_comes_while_the_stop_is_on_its_way_is_not_told(self):
        answer = asyncio.Event()
        await self.work(answer, {"type": "started", "text": "t1"}, self.go, {"type": "done"})
        stop = asyncio.ensure_future(self.t.stop_task(None))
        await until(lambda: self.server.stopped)
        self.go.set()
        await asyncio.sleep(0.05)
        answer.set()
        self.assertEqual(await stop, "Stopped.")
        await asyncio.sleep(0.05)
        self.assertEqual((self.told(), self.t.session.said), ([], ["On it."]))

    async def test_work_that_goes_on_is_not_called_stopped(self):
        for stops in (False, RuntimeError("no connection")):
            self.go.clear()
            task = await self.work(stops, {"type": "started", "text": "t1"}, self.go, {"type": "delta", "text": "Sent."}, {"type": "done"})
            self.assertTrue((await self.t.stop_task(None)).startswith('Not stopped: "Send the mail"'))
            self.assertEqual(task.state, "running")
            self.go.set()
            await until(lambda: task.told)
            self.assertEqual(self.told(), ['Note: The result is in for "Send the mail":\n\nSent.'])

    async def test_the_model_hears_that_replaced_work_goes_on(self):
        await self.work(False, {"type": "started", "text": "t1"}, self.go)
        self.server.answers.append([asyncio.Event()])
        await self.t.start_task(None, "Okay.", "Send the other mail", replaces_running=True)
        self.assertIn("could not be stopped", self.told()[0])
        self.assertEqual(len(self.t.tasks), 2)

    async def test_the_same_work_is_not_started_twice(self):
        await self.work(True, self.go)
        self.assertIn("already running", await self.t.start_task(None, "", "send the mail "))
        self.assertEqual(len(self.t.tasks), 1)

    async def test_work_that_only_started_has_no_outcome(self):
        task = await self.work(True, {"type": "started", "text": "t1"}, {"type": "activity", "text": "Start a task"}, {"type": "done", "background": True})
        await until(self.told)
        await asyncio.sleep(0.1)
        self.assertEqual((task.state, self.t.session.said), ("background", ["On it."]))
        self.assertIn("no result yet", self.told()[0])

    async def test_a_real_answer_beside_started_work_is_not_lost(self):
        task = await self.work(True, {"type": "delta", "text": "Your meeting is at three."}, {"type": "activity", "text": "Start a task"},
                               {"type": "delta", "text": "The rest runs."}, {"type": "done", "background": True})
        await until(lambda: task.told)
        self.assertIn("Your meeting is at three.\nThe rest runs.", self.told()[0])
        self.assertNotIn("The result is in", self.told()[0])
        self.assertEqual(self.t.session.said, ["On it.", talk_mod.STARTED])

    async def test_a_start_that_failed_is_told_like_any_answer(self):
        task = await self.work(True, {"type": "activity", "text": "Start a task"}, {"type": "delta", "text": "I may not start that."}, {"type": "done"})
        await until(lambda: task.told)
        self.assertEqual((task.state, self.t.session.said), ("done", ["On it.", talk_mod.OUTCOME]))

    def right_now(self):
        ctx = llm.ChatContext.empty()
        ctx.add_message(role="system", content="You are Pac.")
        return self.t._with_now(ctx).items[0].text_content

    async def test_the_model_sees_what_runs_in_the_background(self):
        ended = asyncio.Event()
        await self.work(True, {"type": "done", "background": True})
        self.server.answers.append([{"type": "started"}, {"type": "running", "text": "- Before the call (a, running)"}, self.go,
                                    {"type": "running", "text": "- Before the call (a, running)\n- Compare trains (b, queued)"}, ended, {"type": "running"}, asyncio.Event()])
        news = asyncio.ensure_future(self.t._news())
        await until(lambda: "Before the call" in self.right_now())
        self.go.set()
        await until(lambda: "Compare trains" in self.right_now())
        sent = list(self.server.sent)
        self.assertIn("Compare trains", await self.t.check_task(None))
        self.assertIn("in the background", await self.t.stop_task(None))
        ended.set()
        await until(lambda: "Before the call" not in self.right_now())
        self.assertNotIn("runs in the background", self.right_now())
        self.assertNotIn("Running in the background", await self.t.check_task(None))
        self.t.tasks.clear()
        self.assertEqual(await self.t.check_task(None), "Nothing is running.")
        self.assertEqual((self.server.sent, self.t.session.said), (sent, ["On it."]))
        news.cancel()

    async def test_a_change_to_background_work_says_so_to_the_written_side(self):
        self.server = FakeAcorn([[asyncio.Event()], [asyncio.Event()]])
        self.t = an_agent(Talker, self.server)
        self.t.background = "- Compare trains (b, running)"
        await self.t.start_task(None, "Okay.", "Compare buses")
        await self.t.start_task(None, "Okay.", "Only on Sunday", replaces_running=True)
        await until(lambda: len(self.server.sent) == 2)
        self.assertEqual(self.server.sent, ["Compare buses", "Only on Sunday"], "the work in front is meant")
        self.t.tasks.clear()
        self.server.answers.append([asyncio.Event()])
        await self.t.start_task(None, "Okay.", "Only on Sunday", replaces_running=True)
        await until(lambda: len(self.server.sent) == 3)
        self.assertIn("must not run twice", self.server.sent[2])

    async def news(self, silence):
        self.addCleanup(setattr, talk_mod, "BACKGROUND_SILENCE", talk_mod.BACKGROUND_SILENCE)
        talk_mod.BACKGROUND_SILENCE = silence
        self.server = FakeAcorn([[{"type": "started"}, {"type": "result", "text": "Three flights."}, self.go]])
        self.t = an_agent(Talker, self.server)
        news = asyncio.ensure_future(self.t._news())
        self.addCleanup(news.cancel)
        await until(lambda: self.t.tasks)
        return self.t.session

    async def test_a_background_result_waits_for_five_seconds_of_silence(self):
        self.assertEqual(talk_mod.BACKGROUND_SILENCE, 5.0)
        session = await self.news(0.3)
        await asyncio.sleep(0.2)
        session.user_state = "speaking"
        await asyncio.sleep(0.2)
        session.user_state, since = "listening", time.monotonic()
        await asyncio.sleep(0.2)
        self.assertEqual(session.said, [])
        self.assertIn("A result from the background is in.", self.right_now())
        await until(lambda: session.said)
        self.assertNotIn("A result from the background is in.", self.right_now())
        self.assertGreaterEqual(time.monotonic() - since, 0.28)
        self.assertIn("Three flights.", self.told()[0])
        self.assertEqual(session.said, [talk_mod.NEWS])

    async def test_an_answer_and_a_request_go_before_a_background_result(self):
        session = await self.news(0.4)
        await asyncio.sleep(0.1)
        began = time.monotonic()
        await self.t._tell(Task("look", state="done", reply="It is Thursday."), "The result is in")
        asks = Asks(Server([{"id": "a", "text": "I want to do A. Yes or no?", "byVoice": True}]), lambda: session, self.t.only_speaker, note=self.t.note, log=None, talks=True)
        asks.start()
        self.addCleanup(asks.close)
        asks._wake.set()
        await until(lambda: len(session.said) == 2)
        self.assertLess(time.monotonic() - began, 0.3)
        self.assertEqual(session.said, [talk_mod.OUTCOME, "I want to do A. Yes or no?"])
        await asyncio.sleep(0.9)
        self.assertEqual(len(session.said), 2, "the request still waits for its answer")
        over = time.monotonic()
        asks._done()
        await until(lambda: len(session.said) == 3)
        self.assertEqual(session.said[2], talk_mod.NEWS)
        self.assertLess(time.monotonic() - over, 1)


class BrainTest(unittest.IsolatedAsyncioTestCase):
    """A call without a talking model."""

    async def turn(self, *events):
        self.server = FakeAcorn([events])
        self.agent = an_agent(VoiceAgent, self.server)
        ctx = llm.ChatContext.empty()
        ctx.add_message(role="user", content="Tidy up")
        async with asyncio.timeout(3), self.agent.session_model.chat(chat_ctx=ctx) as stream:
            return "".join([c.delta.content async for c in stream if c.delta])

    async def test_each_request_ends_the_speech_so_that_it_can_be_read_out(self):
        first, second = asyncio.Event(), asyncio.Event()
        said = await self.turn({"type": "delta", "text": "Let me see. "}, {"type": "approval"}, first,
                               {"type": "delta", "text": "The first is gone. "}, {"type": "approval"}, second,
                               {"type": "delta", "text": "Both are gone."}, {"type": "done"})
        self.assertEqual((said, self.agent.status["activity"]), ("Let me see. ", "Waiting for your OK"))
        first.set()
        await until(lambda: self.agent.session.said == ["The first is gone. "] and self.agent.session.current_speech is None)
        self.assertEqual(self.agent.status["activity"], "Waiting for your OK")
        second.set()
        await until(lambda: self.agent.session.said == ["The first is gone. ", "Both are gone."])
        self.assertEqual((self.agent.status["activity"], self.server.cancelled), ("", 0))

    async def test_a_failure_is_said_and_shown(self):
        failed = {"type": "error", "text": "The model is overloaded."}
        for events in ((failed,), ({"type": "approval"}, failed)):
            said = await self.turn(*events)
            await until(lambda: said or self.agent.session.said)
            self.assertEqual(said or self.agent.session.said[0], "Sorry, that didn't work. The model is overloaded.")
            self.assertEqual(self.agent.status["error"], "The model is overloaded.")

    async def test_a_lost_connection_is_said(self):
        self.assertIn("connection to the Acorn server was lost", await self.turn(aiohttp.ClientPayloadError("gone")))

    async def test_speaking_over_the_rest_of_an_answer_stops_the_bot(self):
        await self.turn({"type": "approval"}, {"type": "delta", "text": "Well, "}, asyncio.Event())
        await until(lambda: self.agent.session.said == ["Well, "])
        self.agent.session.handle.cut()
        await until(lambda: self.server.cancelled == 1)

    async def test_each_message_is_sent_once(self):
        self.server = FakeAcorn([[{"type": "done"}]] * 2)
        brain = AcornBrain(self.server, Shown(), None)
        ctx = llm.ChatContext.empty()
        for text in ("one", "two"):
            ctx.add_message(role="user", content=text)
            async with brain.chat(chat_ctx=ctx) as stream:
                async for _ in stream:
                    pass
        self.assertEqual(self.server.sent, ["one", "two"])


class WorkerTest(unittest.IsolatedAsyncioTestCase):
    def test_what_the_app_shows_when_elevenlabs_gives_up(self):
        self.assertIn("credits are used up", error_text("tts_error", "quota_exceeded"))
        self.assertEqual(error_text("stt_error", "timed out"), "ElevenLabs could not hear you: timed out")
        self.assertEqual(error_text("llm_error", "timed out"), "")
        self.assertEqual(error_text("tts_error", "timed out", None, {"provider": "openai"}), "OpenAI could not speak: timed out")
        self.assertIn("Your speech server credits", error_text("stt_error", APIStatusError("no", status_code=402), {"provider": "voice-server"}, None))

    async def test_other_providers_hear_and_speak_and_may_be_late(self):
        self.addCleanup(setattr, worker, "ACORN_SECRET", worker.ACORN_SECRET)
        worker.ACORN_SECRET = "worker-secret"
        settings = {"language": "de", "secondLanguage": "", "voiceId": "v", "model": "eleven_flash_v2_5", "speed": 1.0, "interruptions": True}
        cfg = {"elevenLabsKey": "k", "terms": [], "keyterms": ["Acorn"], "settings": settings}
        service = {"provider": "voice-server", "baseUrl": "http://127.0.0.1:1/v1", "apiKey": "", "model": "whisper-1", "voice": "v"}
        for more, heard_with, wait, later in (({}, worker.elevenlabs.STT, 0.6, 0.6), ({"hear": service, "speak": service}, worker.openai.STT, 1.0, 1.85)):
            turns = worker.PatientDetector(version="v1-mini", unlikely_threshold=0.6)
            if more:
                turns.pace = worker.speech.Pace(service, 0.6, 2.2)
            session = worker.make_session(cfg | more, an_agent(Talker, SimpleNamespace(base="http://127.0.0.1:1")), None, turns)
            self.assertIsInstance(session.stt, heard_with)
            self.assertEqual(session.options.endpointing["min_delay"], wait)
            turns.words_came(1.5)
            self.assertAlmostEqual(session.options.endpointing["min_delay"], later)

    async def test_the_detector_learns_how_late_words_come(self):
        agent, on, late = an_agent(Talker, now=iter((1.0, 5.0, 5.7)).__next__), {}, []
        agent.session.on = on.__setitem__
        Call(agent.session, agent, agent.status, SimpleNamespace(words_came=late.append), {})
        agent.talk.user_began()
        on["user_input_transcribed"](SimpleNamespace(is_final=True, transcript="call"))
        agent.talk.user_ended()
        on["user_input_transcribed"](SimpleNamespace(is_final=True, transcript="call Kees"))
        self.assertEqual([round(x, 3) for x in late], [0.7])

    async def test_only_what_was_said_in_the_call_becomes_a_line_of_it(self):
        agent, on = an_agent(Talker), {}
        agent.session.on = on.__setitem__
        Call(agent.session, agent, agent.status, None, {})
        for role, text in (("user", "Pac, how late is it?"), ("user", 'Overheard, not said to you: "Tea?"'), ("assistant", "Ten."), ("system", "Note: x")):
            on["conversation_item_added"](SimpleNamespace(item=llm.ChatMessage(role=role, content=[text], interrupted=role == "assistant")))
        self.assertEqual(list(agent.talk.lines), ["user to Pac: Pac, how late is it?", "Pac: Ten."])
        self.assertEqual([agent._log.get_nowait()["interrupted"] for _ in range(2)], [False, True])

    async def test_a_call_that_cannot_begin_ends(self):
        asked = []

        async def answer(req):
            asked.append((req.method, req.path))
            return web.json_response({"error": {"message": "Voice mode needs a key."}}, status=409)

        app = web.Application()
        app.router.add_route("*", "/{path:.*}", answer)
        runner = web.AppRunner(app)
        await runner.setup()
        self.addAsyncCleanup(runner.cleanup)
        await web.TCPSite(runner, "127.0.0.1", 0).start()
        self.addCleanup(setattr, worker, "ACORN_URL", worker.ACORN_URL)
        worker.ACORN_URL = f"http://127.0.0.1:{runner.addresses[0][1]}"
        why = []
        await worker.entrypoint(SimpleNamespace(job=SimpleNamespace(metadata='{"sessionId": "vs_1"}'), shutdown=lambda reason: why.append(reason)))
        path = "/api/internal/voice/sessions/vs_1"
        self.assertEqual((asked, why), ([("GET", path), ("DELETE", path)], ["Voice mode needs a key."]))

    async def test_the_server_says_what_went_wrong(self):
        async def answer(req):
            if req.method == "DELETE":
                return web.json_response({"cancelled": req.path.endswith("/t1")})
            if req.path.endswith("/remember"):
                return web.Response(status=204)
            if req.path.endswith("/broken"):
                return web.Response(status=502, text="<html>")
            return web.json_response({"error": {"message": "This voice session has ended."}}, status=404)

        app = web.Application()
        app.router.add_route("*", "/{path:.*}", answer)
        runner = web.AppRunner(app)
        await runner.setup()
        self.addAsyncCleanup(runner.cleanup)
        site = web.TCPSite(runner, "127.0.0.1", 0)
        await site.start()
        async with aiohttp.ClientSession() as http:
            a = Acorn(http, f"http://127.0.0.1:{runner.addresses[0][1]}", "secret", "vs_1")
            self.assertEqual((await a.stop_task("t1"), await a.stop_task("t2"), await a.post("/remember", {})), (True, False, None))
            for call in (a.config(), a.cancel(), a.post("/log", {})):
                with self.assertRaisesRegex(RuntimeError, "This voice session has ended."):
                    await call
            with self.assertRaisesRegex(RuntimeError, "Acorn answered 502"):
                await a.get("/broken")
            self.assertEqual([e async for e in a.stream("/turn", "hi")], [{"type": "error", "text": "This voice session has ended."}])


class OutcomeTest(unittest.IsolatedAsyncioTestCase):
    async def tell(self, *runs):
        """Tells a result; runs: (the bot began to speak, it was interrupted)."""
        said, left = [], list(runs)

        agent = an_agent(Talker)

        def generate_reply(instructions, tool_choice):
            began, cut = left.pop(0)
            said.append("told")
            if began:
                agent.talk.bot_began()
            h = Handle(0)
            h.interrupted = cut
            return h

        agent.session.generate_reply = generate_reply
        t = Task("look", state="done", reply="It is Thursday")
        await agent._tell(t, "The result is in")
        self.assertEqual([m.text_content for m in agent.chat_ctx.items], ["Note: The result is in:\n\nIt is Thursday"])
        return said, t.told, len(left)

    async def test_a_result_nobody_heard_is_told_again(self):
        self.assertEqual(await self.tell((True, False)), (["told"], True, 0))
        self.assertEqual(await self.tell((False, True), (False, True), (True, False)), (["told", "told", "told"], True, 0))
        self.assertEqual(await self.tell((True, True), (True, False)), (["told"], True, 1), "they heard its start and went on")


class UsedTest(unittest.IsolatedAsyncioTestCase):
    """What a call uses, from the metrics of the models themselves."""

    async def test_reports_sums_and_tries_again(self):
        from livekit import rtc
        from livekit.agents import metrics

        class Acorn:
            def __init__(self):
                self.got, self.broken = [], True

            async def post(self, path, body):
                if self.broken:
                    raise RuntimeError("no server")
                self.got.append((path, body["uses"]))

        class Source(rtc.EventEmitter):
            pass

        meta = metrics.base.Metadata(model_name="m", model_provider="p")
        same = {"label": "x", "request_id": "1", "timestamp": 0.0, "duration": 1.0, "metadata": meta}
        acorn, stt, tts, model = Acorn(), Source(), Source(), Source()
        used = Used(acorn, stt, tts, model)
        await used.report()
        for _ in range(2):
            stt.emit("metrics_collected", metrics.STTMetrics(audio_duration=5.0, streamed=True, **same))
        tts.emit("metrics_collected", metrics.TTSMetrics(ttfb=0.1, audio_duration=2.0, cancelled=False, characters_count=40, streamed=True, **same))
        model.emit("metrics_collected", metrics.LLMMetrics(ttft=0.1, cancelled=False, completion_tokens=7, prompt_tokens=100, prompt_cached_tokens=60,
                                                           total_tokens=107, tokens_per_second=1.0, **same))
        await used.report()
        acorn.broken = False
        await used.report()
        await used.close()
        self.assertEqual(len(acorn.got), 2)
        self.assertEqual(acorn.got[0], acorn.got[1])
        path, uses = acorn.got[0]
        self.assertEqual(path, "/usage")
        self.assertEqual({u["kind"]: u for u in uses}, {
            "stt": {"kind": "stt", "model": "m", "seconds": 10.0},
            "tts": {"kind": "tts", "model": "m", "characters": 40},
            "llm": {"kind": "llm", "model": "m", "inputTokens": 100, "cacheReadTokens": 60, "cacheWriteTokens": 0, "outputTokens": 7},
        })


if __name__ == "__main__":
    unittest.main()
