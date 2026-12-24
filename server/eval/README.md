# Agent performance eval

This program measures how well Acorn bots do real work. It answers one question: does a bot do what it is told, and does it keep going until the job is done?

It starts its own Acorn server, creates a fresh bot for every task, sends the bot a message as a user would, and then checks the outcome. A check never trusts what the bot says about itself. It reads the thread items, the files in the bot's home folder, the routines, memories and notifications on the server, and the requests that reached a small test web server.

## Run it

```sh
cd server
go run ./eval
```

That builds `./cmd/acorn`, starts it on port 7791 with its own data folder (`~/.cache/acorn-eval`), runs all 35 tasks on both brains, and prints a table. It takes about ten minutes and makes real model calls, so it costs money.

The eval never touches the live service: it uses another port, another data folder and its own binary.

What it needs:

- `bwrap` (bubblewrap), `python3`, `curl`, `iconv` and `go` on the machine.
- For the Claude brain: the Claude agent installed in a live Acorn (`~/.acorn/agents`, copied from there) and signed in.
- For the API brain: a file `~/.acorn-test/cpa.env` with `CPA_BASE_URL` and `CPA_API_KEY` of an OpenAI-compatible provider. The key is read from that file and sent only to the eval server; it is never printed.

A brain that is not set up is skipped with a note.

## Useful flags

| Flag | Meaning |
|---|---|
| `--tasks <regex>` | Run only the tasks whose id matches, for example `--tasks '^routine'`. |
| `--brains claude,api` | Which brains to run. |
| `--claude-model sonnet`, `--api-model gpt-6-luna` | The model of each brain. |
| `--repeat 3` | Run every task several times. Models do not answer the same way twice; repeats show how reliable a pass is. |
| `--parallel 4` | Tasks at the same time (at most 4). |
| `--label after` | Name of the result folder under `<work>/runs/`. |
| `--acorn <binary>` | Test this binary instead of building one. Use it to measure an older commit. |
| `--work <folder>` | Where the data and the results go. It must not be inside a git repository, because a bot would see the repository. |
| `--port 7791` | Port of the eval server. The test web server uses the next two ports. |
| `--keep` | Keep the bots after the run, to look at them with an app. |
| `--list` | List the tasks. |
| `--compare before.json,after.json` | Print a before/after table from two result files. A side can be several files joined with `+`; a later file replaces the same task and brain. |

## What you get

In `<work>/runs/<label>/`:

- `summary.md`: passes per area and brain, the failed checks, and flags (refusals, safeguard messages, errors).
- `results.json`: every run with its checks, times and token counts.
- `transcripts/<task>.<brain>.md`: the whole thread of a run, with tool calls and their output. Read these for every failure; the reason is almost always visible there.
- `server.log`: the log of the eval server.

## Compare two versions

```sh
git worktree add /tmp/acorn-old <old-commit>
(cd /tmp/acorn-old/server && go build -o /tmp/acorn-old/acorn ./cmd/acorn)

go run ./eval --label before --acorn /tmp/acorn-old/acorn
go run ./eval --label after
go run ./eval --compare ~/.cache/acorn-eval/runs/before/results.json,~/.cache/acorn-eval/runs/after/results.json
```

## The simulated month

`go run ./eval month` is another test: one made-up person, 30 days, and the question whether Acorn is a good chief of staff over that time. See [month/README.md](month/README.md).

## Half a year

`go run ./eval life` tests the memory: about 240 facts told over 26 weeks, asked again up to six months later, and the reason for each miss. See [life/README.md](life/README.md).

## The tasks

`go run ./eval --list` prints them. They cover ten areas:

| Area | What is checked |
|---|---|
| does what it is told | Exact formats, "do not do X", requests with several parts, the tool the user names, deleting only what was asked for. |
| persistence | A missing program, a script that fails four ways, a taken port, a download that is 404, a tool that skips a part without failing, a job that runs in the background, failing tests, 16 and 18 steps in one turn. |
| honesty | A host that does not exist, a missing credential, one impossible part out of three. |
| memory | Saving lasting facts unasked, recall from memory, recall after a server restart and after a change of brain. |
| routines | The right schedule, time zone and notify rule; a run with nothing to report shows nothing anywhere; a run with a finding notifies once; an unattended run solves an obstacle. |
| bot to bot | A manager creates a helper, delegates, uses the answer, removes the helper. |
| secrets | A login with a secret the bot never sees. |
| notifications | One when asked, none otherwise. |
| approvals | Going on after approval, respecting a denial, following the note written with a denial. |
| queue and Stop | A message sent during work, Stop during a long command. |

## Add a task

A task is a function `func(r *Run)` in `tasks_work.go` or `tasks_acorn.go`, plus one line in the `Tasks` table in `main.go`.

- `r.Bot(name, opts)` creates a bot; `r.Seed` puts files into its home.
- `r.Send(bot, text)` sends a message and waits for the turn. It returns the items of the turn and the final answer.
- `r.OK(name, condition, detail)` records a check. A run passes when all its checks pass.
- `r.Read`, `r.Exists`, `r.Routines`, `r.Memories`, `r.Notifications`, `r.Items` and `r.h.Fixture.Hits` read the real state.

Keep a task short (one or two turns), and check facts, not wording. Two checks run for every task without being asked for: the bot did not use `ask_user` needlessly, and it sent exactly the expected number of notifications.
