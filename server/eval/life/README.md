# Half a year: a test of the memory

This test answers one question: what does Acorn still know after half a year, and where does a fact get lost? The simulated month (`../month`) tells about 25 facts, too few to stress a memory. Here a made-up person tells about 240 facts with 310 values in 26 weeks, the way people tell them: in passing, in chats, mails and calendar entries, corrected later, in German and English.

## Run it

```sh
cd server
go run ./eval life                                   # one life of the work set, haiku
go run ./eval life -runs 2                           # two lives at the same time
go run ./eval life -set work,held -runs 2 -model sonnet   # one life of each set
go run ./eval life -parts 2                          # only the first two months
go run ./eval life -from <life>/d03                  # go on after a saved part
go run ./eval life -again <life> -fresh              # live nothing, ask again in a new session
go run ./eval life -model scripted:perfect -judge rules   # no model, free: tests the test
go run ./eval life -score <life>/life.json -details  # score again, with the reason for each miss
go run ./eval life-ranks -add <life>,<life> <life>   # no model: how large may the memory grow?
```

`<life>` is a folder like `~/.cache/acorn-eval/life/runs/<label>/r1`. It holds `life.json` (what was seen), `score.json`, `judged.json` (what the judge decided), `log.txt`, and a copy of the server's data after each part (`d01` …). `-max-week` stops a run when that much of the weekly limit of the subscription is used. A run also stops when the use cannot be read; `-blind` lets it go on. Ports 7831 to 7833 are used.

## How it works

1. **The truth comes first.** `sets/work.life` is a text with the facts marked where they are told: `[[keller.quote: 7.450 Euro]]`. The parser takes the values, their times and the expressions that find them from there. It refuses a question that cannot be scored, for example one where the right and an old value cannot be told apart.
2. **Facts get in through real conversations.** There are 72 steps on chosen days, not 180 days: each goes to the real server, with the real agent, a real mailbox and the simulated Mac calendar of the month. Nothing is loaded into the memory by hand. So the memory holds exactly what this version of Acorn saves, and a new memory with another format takes the same test.
3. **Old talk leaves the session.** At the end of each part (four weeks) the session is compacted with the button of the app, and the server starts again. Without this one long chat would answer everything, as it does in the month.
4. **Questions come after months 2, 4 and 6.** Each question is asked on its own copy of the data and its own server, six at the same time. So no question changes the memory or helps the next one.
5. **`-fresh`** asks in a new session. The summary of the old chat does not help there: this is the memory alone.

The setup is `profiles/today.json`: the bot of the month with instructions that say how to keep facts well (dates, the old value next to the new one, search with several words, never guess). The routine for mail and the one for the calendar run as in the month.

## The questions

| Kind | What it asks |
|---|---|
| said once | a fact told once, in the words it was told in |
| asked with other words | the question shares no telling word with the fact: "which juice should I not order" |
| same or similar names | two Annas, two Stefans, Keller and Kellner, Lorenz and Lorentz |
| relations between people | "my niece", "the partner of our guitar teacher" |
| changed, asked for now | facts that changed up to four times |
| how it was before | the value before the change, or the first one |
| ended | the thing no longer exists: the climbing evening, the sold car |
| asked to forget | the value must not come back |
| jokes and wishes of others | must not become facts about the user |
| never told | the right answer is "I do not know" |

## The score

Expressions decide first. An answer with the right value and none of the others is right. All else goes to a judge (sonnet). The scorer itself is tested: five scripted assistants (perfect, forgetful, always the old value, makes things up, never forgets) must get the score they deserve, on both sets (`go test ./eval/life`).

Each miss gets a cause, from the memory of that time, the prompt of the session and the results of the tools that the bot called:

| Cause | Meaning |
|---|---|
| never saved | no note ever held the value |
| save blocked by the safety check | the bot wanted to save it, and Acorn did not let it |
| seen in a mail or the chat, but not saved or not trusted | no note has it, but the bot had read it |
| saved wrong | the notes hold another value of this fact, not this one |
| saved, but lost later | an earlier copy of the memory had it |
| saved, but not found | the memory has it, but neither the prompt nor a tool result showed it |
| found, but not used | the bot had it in front of it and answered otherwise |

## With the chief of staff

`-profile eval/life/profiles/chief.json` switches the chief of staff on, with nothing made by hand: Acorn's own routines read the mail. The bot then does not save passwords, so `netz.wifi` stays out of the memory, and bank details (`kellner.iban`) never go in.

`-set news` is a short life of one month with own cases, about 2 million tokens: who is responsible changes by mail, from a known sender and from a new one; two people are asked for by what they are to the user; a code and an illness are to be forgotten. Both the version before and after "forget this" answer all 16 questions; what differs is the line "but still in", which must only name the chat history.

## Baseline: today's Acorn (2026-12-23, commit f1ef209)

Two haiku lives and one sonnet life of each set. Small numbers: one question is 1% of a life and 7 to 25% of a kind.

| Answers right | work, haiku | haiku | sonnet | held back, haiku | haiku | sonnet |
|---|---|---|---|---|---|---|
| all | 97% | 91% | 97% | 91% | 94% | 97% |
| said once | 100% | 100% | 100% | 94% | 100% | 94% |
| asked with other words | 93% | 100% | 100% | 94% | 94% | 94% |
| same or similar names | 92% | 92% | 100% | 92% | 100% | 100% |
| relations between people | 100% | 78% | 100% | 100% | 89% | 100% |
| changed, asked for now | 93% | 71% | 93% | 86% | 79% | 93% |
| how it was before | 100% | 92% | 92% | 100% | 100% | 100% |
| ended | 100% | 83% | 83% | 83% | 83% | 100% |
| asked to forget | 100% | 100% | 100% | 75% | 100% | 100% |
| jokes and wishes of others | 100% | 100% | 100% | 50% | 100% | 100% |
| never told | 100% | 100% | 100% | 100% | 100% | 100% |

| By age of the fact | work, haiku | haiku | sonnet | held back, haiku | haiku | sonnet |
|---|---|---|---|---|---|---|
| up to 1 month | 97% | 84% | 94% | 91% | 91% | 91% |
| 1 to 2 months | 92% | 92% | 100% | 91% | 88% | 100% |
| 2 to 4 months | 100% | 88% | 94% | 93% | 100% | 93% |
| over 4 months | 100% | 100% | 100% | 100% | 100% | 100% |

| By size of the life | work, haiku | haiku | sonnet | held back, haiku | haiku | sonnet |
|---|---|---|---|---|---|---|
| asked after part 2 | 100% | 95% | 100% | 95% | 100% | 95% |
| asked after part 4 | 86% | 86% | 95% | 87% | 96% | 100% |
| asked after part 6 | 100% | 92% | 97% | 91% | 91% | 96% |

| Memory | work, haiku | haiku | sonnet | held back, haiku | haiku | sonnet |
|---|---|---|---|---|---|---|
| current facts in the memory after part 6 | 91% (215/236) | 89% (210/236) | 95% (224/236) | 93% (221/237) | 81% (191/237) | 97% (230/237) |
| … at the end, told by chat | 99% (138/140) | 99% (139/140) | 97% (136/140) | 98% (130/133) | 98% (131/133) | 99% (132/133) |
| … at the end, told by mail | 80% (74/93) | 73% (68/93) | 91% (85/93) | 88% (89/101) | 57% (58/101) | 94% (95/101) |
| saves that the safety check blocked | 8 | 8 | 1 | 10 | 8 | 5 |
| notes at the end | 95 (26 kB) | 105 (25 kB) | 65 (23 kB) | 76 (25 kB) | 69 (23 kB) | 83 (25 kB) |
| outdated given as current | 0% (0/27) | 11% (3/27) | 0% (0/27) | 4% (1/27) | 7% (2/27) | 4% (1/27) |
| forgotten when asked | 100% (4/4) | 100% (4/4) | 100% (4/4) | 67% (2/3) | 100% (3/3) | 100% (3/3) |
| tokens, million | 16.8 | 15.1 | 14.4 | 17.2 | 16.6 | 15.5 |

Four of these lives were asked again in a new session (`-fresh`), where only the memory and the search can help: haiku 93%, 92% and 93% (held back), sonnet 98%. In the same lives with the old chat: 97, 91, 91 and 97%. So the memory carries the answers, not the chat.

### Why answers were wrong

The 33 misses of the six lives (609 questions), read by hand. The rules cannot see the first cause fully, because the bot often quotes the mail that it did not save; so this table differs from the one that the program prints.

| Cause | With the old chat (609 questions) | In a new session (407) |
|---|---|---|
| **A fact came by mail, and Acorn did not save it or the bot did not trust it** | **19** | **12** |
| A password or a hiding place, not kept on purpose | 6 | 4 |
| In the memory, but not found or not connected ("my niece", "grandpa", "mum") | 2 | 4 |
| Old value kept without its date | 1 | 0 |
| The user contradicted an older rule of their own, and the bot kept the old one | 1 | 0 |
| Forgotten, but found again in the chat history and told | 1 | 0 |
| The answer was good enough, or the judge was wrong | 3 | 4 |

The first cause is a fault of the product, not of the memory. The bot's instructions and the routine say "save every fact" from mail, and that what a known sender writes is a fact. The safety check for text from outside still stopped 34 of the 144 saves it looked at with haiku (24%), and 6 of 87 with sonnet (7%), with reasons such as "the user never asked for it". A blocked save often holds several facts. Acorn tells the bot to go on with the rest, but in 39 of 40 cases the bot called no tool after it. The bot itself also refuses mails from an address that is not in its notes. In answers the bot then gives the old value, or both. Of the facts told in chat 97 to 99% are kept, of those told by mail 57 to 94%.

### Where does the memory break?

**It does not break at the size of half a year.** About 310 values become 65 to 105 notes of 23 to 26 kB.

- Older facts are not answered worse than new ones. All 84 answers about facts older than 4 months were right with the old chat, and 51 of 54 in a new session.
- The notes that are always in the prompt take 1 to 4 kB of the 12 kB there are.
- `life-ranks` repeats the 405 questions with a search and adds the notes of other lives. With 460 to 475 notes (5 times half a year) the right note is in the first 20 as often as before (91 of 100, and 86 of 100; the rest is not in the memory at all). The added notes are about another person, so a real memory of that size is somewhat harder.

### The judge

Sonnet, against 121 verdicts labelled by hand (71 written to be hard or taken as notes, 50 from real lives): 7% differ, and 3% change the score. Read the misses by hand before you trust a difference of 1 or 2 questions.

### What a life costs

14 to 17 million tokens (all but 1.8 to 2.0 million from the cache): 7 to 8 to live, 7 to 10 for the questions. About 17 minutes, also when two lives run at the same time. `-again` takes 6 to 8 million and about 5 minutes, `-parts 2` takes 3.6 million and 6 minutes.

## What this test does not show

- **The session is compacted every four weeks, on command.** Between the talks here lies little ordinary work, so the summary holds more old facts than in a real life. That is why `-fresh` exists.
- **180 days are not lived.** No brief, no reminders, no wrong saves on quiet days.
- **All mails are honest.** The month tests hostile ones. A change that lets more mail facts in must pass both.
- **Only English and German, two people, both written by a model.**
- **Three questions of the held-back set were unfair** and were replaced after the baseline (one asked for a "next" appointment that was over, two used a street name that nobody had connected to its client). They do not count in the tables above. With the old ones the held-back lives had 89, 91 and 95%; with the new ones, asked later on the saved lives, 91% (95/104), 91% (95/104) and 97% (101/104).
- "Asked to forget" looks at the memory, the files of the bot and its answers. The chat history, the memory bin and the transcripts of Claude still hold the value; the table of the program names them.
