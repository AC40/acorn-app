## Changed

- Bots work on your Mac in fewer, larger steps. A bot reads an app, then does several steps at once and hears back only what changed. The card lists every step in words, and nothing else runs. Reading a file on the Mac now asks like a command. Rules you made before keep their meaning. "Always allow" on such a card covers exactly these steps.
- A bot with "Manage bots" asks you before it makes or changes a group chat, also on Balanced. Before, only Careful asked. Autonomous does not ask, and your saved rules still count.
- Bots choose from fewer tools. Actions that belong together, such as adding and changing an event, are one tool for the bot now. For you nothing changes: each action asks as before, has its own name in the chat, and your saved rules keep their meaning. "Always Allow" for adding an event does not cover changing one.
- **Pictures and files in the quick message on the Mac:** paste them with ⌘V or drop them on the window. A picture can go out without text, also with only "@" and the name of a bot. To drag from another app, open the quick message first, then drag in one go: a click elsewhere still closes it, and what you attached is there when you open it again.

## Fixed

- A faulty mail server can no longer stop Acorn or leave a mail account stuck.
- A bot without "Manage bots" can no longer list the routines of your other bots. It could read their instructions and webhook addresses.
- A routine run that you stop while its background tasks work counts as stopped. If you pressed Stop just as the bot finished its first answer, the run could count as successful, keep that answer as its result and send you a notification with it.
- Bots on Google Antigravity and Claude Code get to work with fewer steps. Remembering something, asking you, sending a file, starting a background task and making a routine no longer begin with reading how the tool works.
- When a bot may not use your calendar, notes or other Apple data, it says where you turn that on: in the settings of the bot under Access, or first in Acorn on your Mac or iPhone.
- On the Mac, the back button has its name in the menu of the toolbar when the window is too narrow to show it.
- On the Mac, the menu with three dots of a background task no longer repeats the Stop or Try Again button beside it.
- **Menus on the Mac:** a menu that you opened with a right-click no longer changes under the pointer while an answer or a task goes on. The next time you open it, it is up to date. In rare cases Acorn quit while a menu was open, and this change is meant to prevent that.
- When a bot scrolls on your Mac, the page now moves the right way beside some apps that reverse the mouse wheel. Before, it moved the wrong way there.
- The fallback brain now takes over when Google Antigravity reaches its quota. Antigravity reports this, and other failures, as if it were its answer, so Acorn posted the warning as a message of the bot and nothing else happened.
- When you sign in to an agent with a code, the message names the code as soon as Acorn knows it. Before, it only said "Open the link and sign in" if the link came first.
- A request that ends just as it appears, for example because you press Stop, no longer leaves the bot or its task at "needs approval".
- A server on a Mac now recognizes common text files, such as Markdown, by itself. Before, that depended on what was installed on the Mac.
- A message that you send right after you drop a file on it now waits until the file is read. Before, it could leave without the file.
- When the app and your server do not fit together, the app now names the side that is really older and says what to update. Before, it always said that the server was older. An app that you have not updated yet still says so.
- When the same error comes again while it is on the screen, it stays for its full time. Before, it went away with the time of the first one.
- The app says that a chat is muted, or can notify you again, only when the server has saved it. Without a connection you see the error, and the chat stays as it was, also when several changes fail at the same time.
