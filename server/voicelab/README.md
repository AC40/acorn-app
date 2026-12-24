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
| `--real` | Use ElevenLabs itself. This costs credits. |
| `--out DIR` | Where the recordings, transcripts and logs go. |

## What you get

- For each answer: the time from the caller's last word to the bot's first sound.
- For each interruption: the time until the bot is silent.
- A stereo recording of each call (caller left, bot right).
- Marks from a judge model for "natural" and "correct", and each claim of the
  bot that something is done when it is not.

The scenarios are in `scenarios.py`.

## Approvals, without keys and costs

```sh
~/.acorn/voice/venv/bin/python server/voicelab/approvals.py    # calls that need the user's OK
~/.acorn/voice/venv/bin/python server/voicelab/test_agent.py   # the worker's own logic
```

`approvals.py` needs no key: the talking model and the brain are scripts. The
talking model claims in each answer that the user said yes. The lab fails when
such a claim, an unclear answer or a yes to a request that needs the screen
decides anything. The caller's voice comes from the Mac's `say` (as files).

## Limits

- Without `--real`, `standin.py` plays ElevenLabs. It copies the measured
  delays, but the bot's voice is a hum and each word is heard correctly. So it
  does not test speech recognition or how the voice sounds.
- Run it on a quiet machine. The lab prints a warning when the machine is busy,
  because the times are then too long.
