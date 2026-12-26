"""Tests of speech.py against a stand-in for OpenAI's audio API:

    ~/.acorn/voice/venv/bin/python server/voicelab/test_speech.py
"""

import os
import sys
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "voice", "agent"))

import numpy as np  # noqa: E402
import speech  # noqa: E402
import standin_openai  # noqa: E402
from livekit import rtc  # noqa: E402
from livekit.agents import APIError, APIStatusError, utils  # noqa: E402
from livekit.agents.stt import SpeechEventType  # noqa: E402

RATE = 16000


class Caller:
    """Said one line a while ago."""

    def now(self):
        return 10.0

    def words(self):
        return [(i + 1.0, w) for i, w in enumerate("call Nguyen about Friday".split())]


def silence(seconds):
    return rtc.AudioFrame(np.zeros(int(RATE * seconds), np.int16).tobytes(), RATE, 1, int(RATE * seconds))


class SpeechTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        standin_openai.LATE = standin_openai.LIVE = standin_openai.VOICE = 0.01
        self.api = standin_openai.OpenAIStandIn({"Pip": Caller()})
        self.url = f"http://127.0.0.1:{await self.api.start(0)}/v1"
        self.http = utils.http_context.open()
        await self.http.__aenter__()

    async def asyncTearDown(self):
        await self.http.__aexit__(None, None, None)
        await self.api.runner.cleanup()

    def service(self, who, model, url=None):
        return {"provider": who, "baseUrl": self.url if url is None else url, "apiKey": "", "model": model, "voice": "lab_voice"}

    async def test_the_users_server_writes_down_with_names(self):
        for languages, sent in ((["de"], "de"), (["de", "en"], None), ([], None)):  # Whisper takes one language or none
            stt = speech.hear(self.service("voice-server", "whisper-lab"), languages, ["Acorn", "Pip"], None)
            self.assertFalse(stt.capabilities.streaming)  # so LiveKit cuts it with the voice detector
            self.api.done.clear()
            ev = await stt.recognize([silence(1)])
            self.assertEqual(ev.alternatives[0].text, "call Nguyen about Friday")
            asked = self.api.asked[-1][1]
            self.assertEqual((asked["prompt"], asked.get("language"), asked["model"]), ("Acorn, Pip", sent, "whisper-lab"))

    async def test_openai_hears_live_and_the_sound_is_counted(self):
        class Vad:
            """Says that the user stopped after the first piece of sound."""

            def stream(self):
                ch = utils.aio.Chan()

                class Stream:
                    push_frame = staticmethod(lambda f: ch.send_nowait(f))
                    end_input = staticmethod(ch.close)

                    async def aclose(self): pass

                    async def __aiter__(self):
                        from livekit.agents import vad

                        kinds = [vad.VADEventType.START_OF_SPEECH, vad.VADEventType.END_OF_SPEECH]
                        async for _ in ch:
                            if kinds:
                                yield vad.VADEvent(type=kinds.pop(0), samples_index=0, timestamp=1, speech_duration=1, silence_duration=0.2)

                return Stream()

        stt = speech.hear({**self.service("openai", "gpt-live-transcribe"), "apiKey": "x"}, ["de", "en"], ["Acorn", "Pip"], Vad())
        used = []
        stt.on("metrics_collected", used.append)
        async with stt.stream() as s:
            for _ in range(3):
                s.push_frame(silence(2))
            async for ev in s:
                if ev.type == SpeechEventType.FINAL_TRANSCRIPT:
                    break
        self.assertEqual(ev.alternatives[0].text, "call Nguyen about Friday")
        how = self.api.asked[0][1]["audio"]["input"]["transcription"]
        self.assertEqual((how["model"], how["languages"], how["keywords"]), ("gpt-live-transcribe", ["de", "en"], ["Acorn", "Pip"]))
        self.assertEqual([(m.audio_duration, m.metadata.model_name) for m in used if m.audio_duration], [(6.0, "gpt-live-transcribe")])

    async def say(self, tts, text):
        frames = []
        async with tts.stream() as s:
            s.push_text(text)
            s.end_input()
            async for ev in s:
                frames.append(ev.frame)
        return rtc.combine_audio_frames(frames)

    async def test_the_users_server_speaks_sentence_by_sentence(self):
        tts = speech.speak(self.service("voice-server", "kokoro-lab"), 1.1, "http://nobody", "secret")
        used = []
        tts.on("metrics_collected", used.append)
        f = await self.say(tts, "I am here now. What can I do for you?")
        self.assertEqual([d["input"] for k, d in self.api.asked if k == "speech"], ["I am here now.", "What can I do for you?"])
        # Speaches answers a request for events with samples in no known format.
        self.assertEqual({(d["stream_format"], d["response_format"], d["speed"]) for _, d in self.api.asked}, {("audio", "wav", 1.1)})
        self.assertAlmostEqual(f.duration, (14 + 22) / standin_openai.CHARS_PER_S, delta=0.3)
        self.assertEqual((sum(m.characters_count for m in used), used[0].metadata.model_name), (36, "kokoro-lab"))

    async def test_the_acorn_server_speaks_for_openai(self):
        # It has the key; the worker reaches it with its own secret.
        tts = speech.speak(self.service("openai", "gpt-realtime-2.1-mini", ""), 1.0, self.url + "/nothing", "worker-secret")
        errors = []
        tts.on("error", errors.append)
        with self.assertRaises(APIError):
            await self.say(tts, "Hello there.")
        self.assertEqual(tts._wrapped_tts._client.api_key, "worker-secret")

    def test_words_of_an_error(self):
        e = APIStatusError("Error code: 402", status_code=402, body={"code": "speech_quota", "message": "The OpenAI account has no credit left."})
        self.assertEqual((speech.words(e), speech.used_up(e)), ("The OpenAI account has no credit left.", True))
        self.assertEqual((speech.words("no connection"), speech.used_up("no connection")), ("no connection", False))
        self.assertEqual([speech.name(None), speech.name({"provider": "openai"})], ["ElevenLabs", "OpenAI"])

    def test_the_wait_follows_how_late_the_words_come(self):
        p = speech.Pace({"provider": "voice-server"}, 0.6, 2.2)
        self.assertEqual(p.wait, 1.0)
        self.assertAlmostEqual(p.heard(1.4), 1.5)  # a turn that ends sooner loses its last words
        self.assertAlmostEqual(p.heard(0.3), 1.2)
        for _ in range(9):
            p.heard(0.3)
        self.assertEqual(p.wait, 0.6)  # never shorter than with ElevenLabs
        self.assertEqual(p.heard(9), 2.2)


if __name__ == "__main__":
    unittest.main()
