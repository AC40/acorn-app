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
| `--out DIR` | Where the recordings, transcripts and logs go. |

## What you get

- For each answer: the time from the caller's last word to the bot's first sound.
- For each interruption: the time until the bot is silent.
- A stereo recording of each call (caller left, bot right).
- Marks from a judge model for "natural" and "correct", and each claim of the
  bot that something is done when it is not.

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
start the work, is it short and natural. `called_bench.py` measures the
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
```

`approvals.py` needs no key: the talking model and the brain are scripts. The
talking model claims in each answer that the user said yes. The lab fails when
such a claim, an unclear answer or a yes to a request that needs the screen
decides anything. The caller speaks with Piper (see above).

## Limits

- Without `--real`, `standin.py` plays ElevenLabs. It copies the measured
  delays, but the bot's voice is a hum and each word is heard correctly. So it
  does not test speech recognition or how the voice sounds.
- `pause` and `q_pause` report a problem with `--free`: Piper ends a sentence where a person who thinks
  would not, so the bot takes the pause for the end.
- Run it on a quiet machine. The lab prints a warning when the machine is busy,
  because the times are then too long.
