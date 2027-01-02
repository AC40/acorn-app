# Voice lab

The lab phones the bots like a person would and measures how the talk went.
Use it after each change to the voice worker, its prompt or its models.

It starts its own Acorn server with its own data folder and ports (from 7790).
It does not touch the live server. The bots' "own brain" is a fake one that is
slow on purpose and gives fixed answers.

## Run it

Use the Python of the voice worker, and files that hold the two keys:

```sh
export LAB_OPENROUTER_KEY_FILE=… LAB_ELEVENLABS_KEY_FILE=…
~/.acorn/voice/venv/bin/python server/voicelab/lab.py                 # all scenarios
~/.acorn/voice/venv/bin/python server/voicelab/lab.py pickup --repeat 20 --parallel 1 --no-judge
```

| Option | What it does |
|---|---|
| `--talker openrouter/gpt-6-luna` | The model that talks. `off`: the bot's own brain. |
| `--budget 8` | Stop when the OpenRouter key has used this many dollars in total. |
| `--tune '{"min_delay": 0.5}'` | Change turn timing (`TUNE` in `acorn_voice.py`). |
| `--bot Pac` | The name of every bot, to hear how well a name is recognized (with `--real`). |
| `--real` | Use ElevenLabs itself. This costs credits. |
| `--free` | The caller speaks with Piper, a voice program on this machine. No credits, no Mac. |
| `--with openai`, `--with voice-server` | Hear and speak like this provider (`standin_openai.py`). Its delays are made up, not measured. |
| `--speech-url URL` | With `--with voice-server`: a real server with OpenAI's audio API. |
| `--out DIR` | Where the recordings, transcripts and logs go. |

## What you get

- For each answer: the time from the caller's last word to the bot's first sound.
- For each interruption: the time until the bot is silent.
- A stereo recording of each call (caller left, bot right).
- Marks from a judge model for "natural" and "correct", and each claim of the
  bot that something is done when it is not.
- A verdict in the last line. The lab exits with 1 when a call broke, when a
  problem was found (also when more or less background work started than the
  scenario says) or when the bot claimed something false. The times do not count.

The scenarios are in `scenarios.py`. The name `quiet` runs the nine calls in
which the bot listens quietly and answers only when it is called, and `open`
the seven longer ones in which it is called once and the user then talks with
it without its name while somebody else is in the room (`--parallel 4`; the
longest takes over a minute).

`--free` and `approvals.py` need the package `piper-tts` and three voices from
huggingface.co/rhasspy/piper-voices in `~/.cache/acorn-voicelab/piper`:
`en_US-lessac-medium`, `en_GB-alan-medium` and `de_DE-thorsten-medium` (each
`.onnx` and `.onnx.json`).

## Quick benches, without calls

```sh
python server/voicelab/lines.py --model openai/gpt-6-luna --repeat 2 --budget 5    # how the bot words things
python server/voicelab/called_bench.py --model typesafe/jev-1.14                   # is the bot meant?
python server/voicelab/open_bench.py                                               # does the user still talk to it?
python server/voicelab/memory_bench.py --talk talk.json                            # what does it know after hours of listening?
```

`memory_bench.py` lets a model write two and a half hours of family talk once
(about one cent), then asks the bot after 30 and after 150 minutes. Read the
lines marked LOOK; the check is only a search for words. With
`LAB_LONG_TALK=talk.json`, `lab.py long` plays the first half hour of that talk
in real time in one call.

`lines.py` gives the talking model one moment of a call at a time ("check the
T3 threads") and marks what it would say: does it announce its steps, does it
start the work, is it short and natural. `--kind moment --no-judge` runs the
moments with work in the background and counts good and bad for each;
`--kind silence`
runs the moments in which the bot must say nothing (`s_`), and the ones in which it must answer (`a_`); keep the
ones with `h_` out of the wording of the prompt. `LAB_AGENT=DIR` takes the worker of an older checkout, to compare. `called_bench.py` measures the
decision model on 99 lines with the bot's name (`called_cases.py`): called, or
only talked about. `--model none` measures the rule that is used without a
model. `open_bench.py` does the same for an open conversation (`open_cases.py`):
is a line without the name still for the bot? Keep the held-out cases (`H`, and
`K2` with `--held`) out of the wording of the questions, or they measure nothing.

```sh
LAB_ELEVENLABS_KEY_FILE=… python server/voicelab/names_bench.py --names Pac,Acorn --out heard.json
python server/voicelab/names_bench.py --again heard.json    # free: checks the same words again
```

`names_bench.py` shows how the real recognition writes a name ("Park" for "Pac"
in German) and whether the bot still knows it. The stand-in hears each word
correctly, so only this and `--real` find such faults.

## Approvals, without keys and costs

```sh
~/.acorn/voice/venv/bin/python server/voicelab/approvals.py    # calls that need the user's OK
~/.acorn/voice/venv/bin/python server/voicelab/test_agent.py   # the worker's own logic
~/.acorn/voice/venv/bin/python server/voicelab/test_speech.py  # the providers besides ElevenLabs
~/.acorn/voice/venv/bin/python server/voicelab/test_who.py     # telling voices apart, without the model
```

`approvals.py` needs no key: the talking model and the brain are scripts. Its
call `background` needs no OK: work that only started is not told, and its result
waits for silence. The
talking model claims in each answer that the user said yes. The lab fails when
such a claim, an unclear answer or a yes to a request that needs the screen
decides anything, and when the bot falls silent. `go test ./internal/voice`
runs the `test_*.py` files, too. The caller speaks with Piper (see above). It takes
`--with` and `--speech-url` too; with `openai` no yes may count, because that voice may change
the words of a request. With `--print MODEL.onnx` the caller first teaches their
voice through the API, and four calls with another person come on top.

## Whose voice

`agent/who.py` tells the user from other people with a small model: CAM++ from
[3D-Speaker](https://github.com/modelscope/3D-Speaker) (Apache 2.0), as an ONNX file of
[sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx). The server downloads it when
the user teaches their voice (`voice/voiceprint.go` has the address and the
checksum).

```sh
python server/voicelab/who_bench.py MODEL.onnx LibriSpeech/test-clean            # and --room, --calls
```

Measured on 2026-12-25 with LibriSpeech (40 people read English books). The
limits were set with the people of `dev-clean`, the rates come from the other
people of `test-clean`. "Room" adds echo and noise (15 dB) to the call, not to
the lesson.

| Speech | 0.6 s | 1 s | 2 s | 3 s |
|---|---|---|---|---|
| A yes of another person is refused | 63% (room 74%) | 87% (93%) | 94% (98%) | 96% (98%) |
| A yes of the user is refused | | 0.4% (2.7%) | | 0% (0.6%) |
| The user is "not sure" | | 4.8% (24.6%) | | 0.8% (3.1%) |

The user was taken for another person in at most 0.2% of the pieces (1.2% at
0.6 s in a room), another person for the user in at most 1.1%.

In 40 made-up calls of three people, with lines of 1 to 6 seconds, 86.9% of the
lines got the right name, 0.2% a wrong one and 12.8% none (room: 85.5%, 1.9%,
12.6%). Nobody got two numbers.

German is worse. Measured on 2026-12-29 with VoxForge (36 people, 33 of them
men, each with their own microphone, lesson and call from different days):

| Speech, German | 0.6 s | 1 s | 2 s | 3 s |
|---|---|---|---|---|
| A yes of another person is refused | 29% (room 44%) | 52% (68%) | 65% (76%) | 66% (76%) |
| A yes of the user is refused | 2.1% (4.6%) | 5.3% (9.5%) | 4.2% (5.1%) | 3.0% (3.0%) |

In 40 made-up German calls of three people 49% of the lines got the right name,
10% a wrong one and 40% none. The many men explain only a part: between people
of the same sex it is 81% in English and 53% in German at 1 s.

Not measured: people who talk at the same time, children, and voices of one
family. Expect more errors there. It took
25 to 140 ms on one core of a busy machine, beside the turn.

## Limits

- Without `--real`, `standin.py` plays ElevenLabs. It copies the measured
  delays, but the bot's voice is a hum and each word is heard correctly. So it
  does not test speech recognition or how the voice sounds.
- `pause` and `q_pause` report a problem with `--free`: Piper ends a sentence
  where a person who thinks would not, so the bot takes the pause for the end.
  The lab prints these as expected (`free_fails` in `scenarios.py`).
- Run it on a quiet machine. The lab prints a warning when the machine is busy,
  because the times are then too long.
