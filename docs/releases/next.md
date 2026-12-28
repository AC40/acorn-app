## New

- Settings has a General page: open Acorn at login, show or hide it in the menu bar, and set the quick message key.
- Search in Settings finds single settings, shortcuts, connections and secrets. Results sit under their page, with the match highlighted.
- Make your own avatar for a bot. Say what it should be, such as a dragon or a snail, and the brain of the bot draws three shapes to pick from. You can ask for a change, too.
- Use a picture as the avatar of a bot. While the bot works, tiles in the colors of the picture show what it does.
- See everything that needs an update in one list: the server, this Mac and your iPhone, with the new version. Update All does it in the right order, or update any one of them on its own.
- Bring a bot from another app. "Import a Bot…" also takes the export of a Hermes agent, the link of a Grok Bot (from the marketplace, or one that somebody shared) and the link of a Hermes agent on GitHub. For any other bot, copy a prompt, send it to the bot and paste its answer. You review everything before the bot is added, and what it knew can come along as memories.
- Search the agents on the Brains page of Settings. The field is at the top of the list and finds every agent, also those behind "Show All".
- Add a custom ElevenLabs voice. The voice lists in Settings and of a bot end with "Add Custom Voice…": paste the ID or the link of any public voice. Your ElevenLabs account stays as it is.
- Connect an endpoint that speaks the Anthropic format. "Add Custom Endpoint" on the Brains page of Settings asks for the format: OpenAI-compatible or Anthropic-compatible. Save tests the connection and says what is wrong. If the endpoint has no list of its models, you type the model ids.
- On the Mac, ⌘1–9 works in the menu that is open. In the brain picker it chooses a model, and ⌥1–9 switches to the favorites or a provider. It also works in search, in the suggestions above the message field, in the options of a table and in the reactions. Hold ⌘ or ⌥ to see the numbers. With no menu open, ⌘1–9 opens your bots as before.
- On the Mac, ⌥1–9 switches the tabs of a page: Notes and Transcript of a meeting, the time on the Usage page, and the list and week of Routines.

## Changed

- On the Mac, nothing covers a message any more when you point at it. Reply, Copy, Read Aloud and the time stand in a quiet line below it.
- Your messages look calmer. A bubble is only as wide as its text, messages you send right after each other stand close together, and the last one has a tail.
- The time stands in the middle of the chat after a pause of an hour or more, not under every message. For one message, point at it on the Mac or hold it on the iPhone.
- Icons that change, such as Copy to a checkmark, change faster.
- On the Mac, the reactions stand directly in the menu of a right-click on a message, without a submenu.
- New Bot starts with the bot itself. The templates are behind "Start from a Template".
- Dictation on the iPhone happens in the message field itself. Your words, the sound and the microphone have the whole width, with ✕ to cancel and ✓ when you are done.
- The server and each Mac choose nightly versions on their own. When you turn them on for the server, your Mac asks whether it should follow.
- Sign In on a brain goes straight to the sign-in with your account. Other ways are folded away, and those that cannot work are gone. Google Antigravity works this way, too.
- Settings is simpler, with shorter texts and fewer options on each page. Server, Devices, Backups and Storage are now separate pages. Features has every switch in one place.
- Devices you have not used for a week are folded away. Acorn can also sign out unused devices by itself.
- Backups are your choice. Acorn no longer warns you when automatic backups are off.
- The bars of plan limits and spending limits show what is left. They start full and get shorter as you use them up, on the Usage page and in Settings.
- A bot keeps what it remembers in Acorn only. The own memory of Claude Code and of Codex is off for bots, so nothing is remembered where you cannot see or forget it.
- Pinned bots and groups are tiles now, as many beside each other as fit. On the Mac, drag one onto another to change the order.
- The recording bar stands only in the chat of the bot that takes the notes. Everywhere else, a red dot beside its name in the list shows that Acorn records.
- The bot you choose for a recording is chosen again the next time.
- The live transcript finds out the language of a call by itself, among the languages of your device, and downloads one that is missing. On the page of the meeting you can change the language while it records.
- Menus that list your bots show their avatars.
- The panel beside a chat on the Mac is new. It looks like the sidebar, without boxes and without the line beside it. Bot, brain and session are three lines at the top. Open Work, Routines, Memory and Files show three entries each and "Show More", and every title folds its part.
- Compact, Start Fresh and Ask on the Side are in a menu with three dots beside the session. Each one says what it does. On the iPhone and iPad, too.
- Everything of one bot is called "Configure Bot" now: the command in the menu bar and in the search, the title of its sheet, and the hints in Settings that point to it. "Settings" means the settings of the app.
- Words are the same everywhere now: "chat" in place of "thread", "side question" in place of "side chat". Start Fresh says what it does: the bot forgets the earlier messages; memory, files and the chat stay.
- A background task and a side question open inside that panel on the Mac, with an arrow back to the bot. Before, they had a wider panel of their own that looked different, and the bot's panel loaded again afterwards.
- In a window too narrow for the panel, the panel now floats over the chat. Before, the shortcut opened the settings of the bot.

## Fixed

- In the Inbox on the Mac, Reply and Open in Chat look the same. Open in Chat had no frame, and turned into a pill under the pointer.
- When the Library in the sidebar is folded, its number counts meetings that run now, too. It counted only the open tasks before.
- On the Mac, a right-click on a pinned bot marks only that bot. The blue frame went around all pins before.
- A quiet microphone is made louder while Acorn records. Before, the level bars and the live transcript could miss your voice, and you were hard to hear in the recording.
- Acorn on the Mac no longer gets slow after a bot used your Mac. The glow around the screen kept running unseen until you restarted the app.
- A click on "Waiting for your approval" beside the name of a bot goes to the approval. It opened the details of the bot before.
- On the Mac, the sidebar slides in smoothly in a narrow window. Before, it stopped halfway and then jumped to its place.
- The Mac app no longer hangs. In nightly 1871 it stopped answering soon after the start.
- The empty gray band at the top of the Mac window is gone from every page. An open meeting, page, background task or side question no longer has a second bar below it: back, the title or Notes and Transcript, and the menu are at the top of the window.
- The Settings window on the Mac has no gray band at the top any more. The page fades out below the title when you scroll.
- Updating the Mac app while a dialog was open installed the new version but did not restart Acorn, and the next try said that the version was "not signed by the maker of this one". Acorn now waits until the dialog is closed, says so, and then restarts.
- "Reopen Acorn" in the dialog about screenshots now reopens Acorn. It did nothing before.
- When the Mac app loses the server, the yellow bar stays below the title bar. Its color no longer runs up behind the name of the chat.
- Acorn no longer quits when you remove a quote from your message right after you wrote a comment on it.
- When the server is back after a lost connection, every place shows it at once. Before, the yellow bar could stay after a retry that worked, and some pages kept their error or stayed empty until you opened them again.
- When the connection is lost, the yellow bar comes within a few seconds of the first error. It could take half a minute before.
- On the Mac, a button at the top of the window takes your click everywhere it lights up. Before, the corners of the chat title lit up but did nothing.
