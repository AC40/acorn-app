# The look of the apps: which part to use

Screens build nothing by hand. `DesignSystemTests` and `MenuTests` read the
source and fail with the name of the part to use. All paths are in
`apple/AcornKit/Sources/AcornUI/`.

| Need | Part |
| --- | --- |
| A box, a pill, an outline, something that floats | `acornSurface`, `acornPill`, `acornOutline`, `acornFloating` (`Design/Surfaces.swift`) |
| A page that nothing shows through (lock, share sheet, widget) | `SolidPage` (`Design/Surfaces.swift`) |
| Corners | `Radius.xs, s, m, l, panel, xl`; a box in a box: `Radius.inside` |
| The top of a page | `PageHeader`. Its text has no fixed height: on a page that does not scroll, that pushed the whole window up |
| A symbol on a tile | `SymbolTile` (soft tint), `IconTile` (settings) |
| A row or tile that is a button | `.acornRow`, `.acornRow(inset:)`, `.acornTile(radius)`; a row with other buttons in it: `.opens {}` |
| A word that does something | `.acornLink` |
| "Add …" at the end of a group | `AddRow` |
| Copy a text | `CopyButton`; one that has to ask the server first: `CopyButton { await … }` |
| Open a part of a form by its whole row | `togglesDisclosure` (`Design/Disclosure.swift`) |
| Something that happened in a chat (an email, a routine run, a message between bots) | `EventsRow` (`Thread/EventsRow.swift`): one line, several in a row are one line with their number. No pill, no rule |
| A card that asks the user for something | `acornRequest()`; a box in it: `acornWell()`. Solid in Glass, too |
| A mark between two parts of a thread ("New messages") | `LabeledRule` |
| The time in a thread, at the start, on a new day and after a pause | `TimeMark` (`Thread/MessageViews.swift`), no rule and no time under a bubble |
| The bubble of the user | `BubbleShape`; `hasTail` only for the last of a run |
| Arrows | `RowChevron`, `PopUpChevron` |
| A text that is no SwiftUI literal | `String(localized: "…")` ([Languages](TRANSLATING.md)) |
| A form that shows more than it asks | `.formStyle(.acornPage)` (`Design/PageForm.swift`); a form with fields stays `.grouped` |
| A choice in a settings row | `PopUpPicker`; a menu that is more than one list: `ChoiceMenu` (`Design/PopUpPicker.swift`). With very large text it goes below the title; one that stands beside other things in the row needs `.holdsChoice()` for that |
| A setting with a few choices, side by side under its words | `ChoiceRow` (`Design/SegmentedChoice.swift`) |
| A model for one thing, or the usual one | `OptionalBrainPicker` |
| The brain of a bot that is not made yet, as a chip that opens the models | `BrainChoiceButton`. `BrainChipLabel` alone looks like a choice and does nothing |
| A field of a form for code (an address, a command) | `MonoField` |
| An item of a menu that shows which one is chosen | `CheckedLabel` |
| A quiet control on any ground | `AcornColor.control` (a veil, not a fixed colour) |
| Colours in a list with a selected row | `Color.inRow(selected:)`, or the row is dark on the Mac's accent colour |
| A scale with a few steps (effort) | `LevelSlider` (`Thread/BrainPicker.swift`). It leaves out names that would overlap |
| The circle of a row that can be chosen | `SelectionMark` |
| Switches | `.toggleStyle(.switch).tint(AcornColor.moss)` |
| Motion | `Design/Motion.swift` |
| One symbol turns into another (copy, then a checkmark) | `.contentTransition(.symbolSwap)`: 1.6 times the speed of the system, about 0.4 s |
| A chat in the list | `ChatRow` (`.list`, `.sidebar`); the pins: `PinGrid`, tiles. With "Reorder Pins" or very large text the iPhone shows them as rows |
| A thing bots use, in a list | `AccessRow` (picture, name, state, bots); its picture alone: `AccessIcon` |
| The switch "may this bot use it" | `AccessSwitch`, `AccessPicker` (all bots), `AccessToggles` (in a form). Never a list of ids of your own |
| Bots with a switch each, chosen before it is saved | `BotSwitches` (a group of a page), `BotAccessPicker` (in a form). Both start with "All bots" |
| Which bots, at the end of a row | `BotFaces` |
| The top of a settings page | comes from `SettingsSection` (`title`, `purpose`, symbol, `parent`); a page draws no header |
| A link from one settings page to another | `SettingsPageLink` |
| "This bot differs from the setting for all" | `BotOwnNote` in the bot's group, `BotsWithOwn` on the page for all |
| A group of rows on a page | `acornGroup()`; the room in a row: `.groupRow(vertical:)`, the line between rows: `RowDivider`. Both move with the group |
| A group in a `List` | `ListGroup`; a row that opens a page: `ListPageRow`, any other row that is a button: `ListRowButton` |
| A sheet | `SheetScaffold`; one that opens at half height: `.acornPartSheet()`; one that shows a table or a result large: `ViewerSheet` |
| A pie with its legend | `PieChart` |
| One line that offers something, with its button | `HintRow` |
| How far something is | `ProgressLine`; the steps of something that takes a while: `StepLine` |
| Steps the user follows, with numbers | `NumberedSteps` |
| Chips and words that wrap | `FlowLayout`, from the left or from the right |
| A titled part of the side panel | `InspectorSection`. With a `PanelFold` its title folds it, like "Bots" in the sidebar; its `PanelLink` is one quiet icon with a tooltip on the Mac and a text link on the iPhone |
| A list in the side panel | `PanelList`: three rows, "Show 7 More" opens up to ten in place, "Show All 100" leads to the full list. Four rows are all shown: a fold never hides one row alone |
| A fact at the top of the side panel (bot, brain, session) | `PanelFact`: one column for the picture, the words, one column for the icon button. `PanelFactLine` for "Title · detail" |
| What you can do with a session | `SessionMenu`: three dots, and every item says what it does (`SessionStep`) |
| Reply, Copy, Read Aloud of a message on the Mac | `MessageActions` (`Thread/MessageChrome.swift`), in the line below the message, never over it |
| The right-click menu of a tile, where several tiles share one row of a Mac list | `.tileMenu(radius:)` (`Design/TileMenu.swift`); with `.contextMenu` the list draws its ring around the whole row |
| A bot in a menu | `BotMenuLabel`: its avatar and its name |
| Emojis in a Mac menu | `ReactionPalette` (`Thread/Reactions.swift`): pictures in color, because a palette tints texts |
| A box to write in | `.acornField(isFocused:)` |
| What a screen reads from the server when it opens | `.loads {}`, `.loads(id:) {}` (`Design/Loads.swift`), not `.task`: it reads again by itself when the server is back, if a request in it failed for the connection |
| A read that failed, as a card | `ErrorMessageView(error, reload:)`: "Try Again", and it reads again by itself when the server is back. Then the read starts with `.task`, so that it does not run twice. `retry:` is for what the user asked for (save, sign in); that never runs by itself |
| The words under a small title | `.acornPageNote()` |

Menus come from one list, `Root/AppMenus.swift`: the menu bar, the menu of a
chat and the title's menu read it. A new action goes into `AppAction` and into
that list, nowhere else. Order: open first, delete last after a divider.

Texts: buttons and menu items are titles ("Try Again"), American spelling, no
space before "%", no dash between words. A `confirmationDialog` always has
`titleVisibility: .visible`; without it the iPhone leaves the question out.

## iPhone: with the system

The iPhone app uses the bar, the list, the search field, the tab bar and the
sheet of the system. The parts are in `Design/PhoneNative.swift`.

- **Titles.** The first page of a tab and the pages of the Library have a large
  title that folds into the bar. A page under them has a small one from the
  start: `acornInlineTitle()`. A page with a big face and name in its content
  (bot, group) uses `titleUnderHero`: the name fades into the bar at the point
  where it goes under it. A chat has `ThreadTitle`, a button to the page of the bot.
- **Bars.** Buttons of a page are `ToolbarItem`s, never glass in the content. A bar
  under the title is a `safeAreaBar`, so that text fades out behind it. The tab
  bar does not shrink: it carries the number of the Inbox.
- **Search.** `.searchable` on the first page of a tab, `acornSearch` on a pushed
  page. The system hides the field there, and the page then jumps at the first drag.
  A page that is only sometimes long: `PageSearch(isOn:)`. `SearchField` stays for a list
  inside a page or a panel.
- **Rows.** A row turns gray from edge to edge under the finger, stays gray while
  its page is open and fades on the way back. `listRowBackground` turns this off
  in a `List`, so rows go through `ListRowButton`.
- **Glass** is for what floats: bars, the composer, a sheet at half height. A page, a
  group and a row are solid, and so is the sheet once it is pulled up. Nothing is
  blurred because it was tapped.
- **Dictation** happens in the message field, not in a bar above it: `+` becomes ✕
  (cancel), the last button becomes ✓ (done), and one line under the words shows the
  sound, the microphone and the language. Undo stands in the field for a moment after.
  The Mac has room and keeps its bar (`DictationBar`).
- **Questions** ("Delete?") hang on the button or the row they are about, because the
  iPhone points at it: `.confirmationDialog` there, never on the page. For a list:
  `isPresented: $deleting.holds(row)`. What has no button of its own is an `.alert`.
- **Folders** are pushed pages, so the swipe from the left edge goes one up.
- **Colours.** `AcornColor.page` is the ground under groups, `AcornColor.canvas` the ground of
  chats and plain lists. On the Mac both are the same.
- **Sizes.** Rows are at least 52 points high, text starts 16 points inside a group
  (`PageMetrics`), and what can be tapped is at least 44 points.

## The top of a Mac window

- No band, no line and no second bar at the top of any page. The main window hides the
  toolbar's own background once, for the whole page column (`noToolbarBand`), never page by page.
- Back, a switch between two parts and the menu of a page are `ToolbarItem`s, on the Mac
  too. A page never builds a header row with a line under it.
- A button of the toolbar lights up when the pointer is anywhere in its rectangle, but macOS
  gives the click only to the round shape inside it. The label of every such button has
  `.clickableWhereItsBarButtonLightsUp()`, so that the four corners take the click too.
  `ToolbarBackButton` has it already.

## The side panel of a chat

- It is the sidebar's twin: the same pane (`acornSidePane`), the same folding titles, rows
  that light up from edge to edge, no boxes around the parts.
- Top: the bot, its brain and its session, one `PanelFact` each. The three pictures stand on
  one axis, the three icon buttons too. No text buttons: an action is an icon with a
  tooltip, or an item of a menu that says what it does.
- A bot is configured ("Configure Pac"). "Settings" is the Settings window.
- Order below: Tasks (only while some run), Open Work, Routines, Memory, Files. Each is a `PanelList`.
- A title folds its part with a motion. A stored setting (`@AppStorage`) alone changes
  without one, so the fold keeps a state of its own beside it (`InspectorSection`).
- A background task and a side question are pages of the same pane (`PanePages`), at the
  same width. They start with a `PaneHead`: a back arrow to the bot (an ✕ when no details
  lie under it), the words, icon buttons. The bot's page stays alive under them, so that
  nothing loads again on the way back.
- A thread in the pane has no ground of its own. Its text fades out with a mask
  (`ThreadGround`), never into a color: the pane is glass, and no color matches it.
- A window too narrow for the panel floats it over the chat (`floatingDetails`). A task
  takes the page there. Escape, a
  click beside it or the same shortcut closes it. It becomes the real panel when the
  window gets wide.
- macOS draws a rim of glass around an inspector on a Retina screen, which is a line
  between the chat and the panel. `withoutSystemPaneRim` cuts it. A picture taken off
  screen at 1x never shows that line.

## Number keys

⌘1–9 and ⌥1–9 belong to what is in front (`NumberKeys`):

- Nothing open: ⌘1–9 opens a bot. ⌥1–9 opens a tab of the page, unless you are writing.
- A menu that Acorn draws itself is open (brain picker, search, suggestions above the message
  field, options of a table, reactions): ⌘1–9 chooses a row of what it shows now, ⌥1–9 a tab of
  the menu, such as a provider. A number without a row does nothing; it never opens a bot behind.
- Settings and sheets have no numbers. A menu that opens from them has.

A new menu takes `.numberedMenu`, a page with a `SegmentedChoice` as its tabs takes
`.numberedTabs`, and both show the number of each choice while the key is held
(`NumberKeyHints`).

## What is what

One word for each thing, in the app, the docs and the answers of the bots.

| Word | Meaning | Where it is set |
| --- | --- | --- |
| Library | What you and your bots made: files, pages, tasks, routines, meetings, skills, usage. No settings | Sidebar, Library tab |
| Connection | A source or service outside Acorn: a mail account, an Apple app, a service (MCP), an account that starts routines | Settings › Connections, and only there |
| Ability | What a bot can do without a connection: commands, internet, other bots, your Mac | Access |
| Access | Which bot may use which ability, connection or secret | Settings › Access for all bots, Configure Bot › Access for one. The same switches |
| Approval | When a bot must ask you first | Settings › Approvals for all, Configure Bot › Approvals for one |
| Feature | Something that is on or off as a whole | its page in Settings; all switches together in Settings › Features. Routines, meetings, tasks, pages, skills, voice and channels have a switch (`Feature`) |
| Own setting | A bot's choice in place of the one for all (voice, fallback brain, spending limit, notifications, limits) | Configure Bot; marked there and listed on the page for all |
| Configure Bot | The sheet with everything of one bot. "Settings" is only the Settings window of the app | Its icon in the side panel, the command "Configure Bot…" |
| Chat | The messages with one bot or group. Never "thread" in a text of the app | |
| Session | What the brain has in mind of a chat. Compact sums up its older part; Start Fresh empties it | The session line of the side panel |
| Side question | A question beside the chat that stays out of it until you move it there. Never "side chat" | "Ask on the Side…" |
| Task | Work that a bot does in the background. A line of Open Work is an item (German: Punkt), not a task | Library › Tasks |

Rules for a new feature:

1. It gets one home. If it reaches something outside, that is Connections; if it
   is content, that is the Library; else a page under Features.
2. If bots use it, it becomes an `AccessItem`. Then it is in all places that show access.
3. It gets a case in `AppFeature` (`Settings/Features.swift`), so that the
   Features page has it, and an entry in `SettingsCatalog` for the search.
4. A setting for all that a bot can replace is a case of `BotOwn`.
5. At most two levels: a page, and pages with a `parent`.
6. If somebody could do without it, it can be turned off: a name in the server's
   `features` package and a case of `Feature`. Off means gone: no tool, no menu
   item, no page (`FeatureGate`), no work by itself; nothing is deleted.
7. Every list of bots with switches starts with "All bots" (`AllBotsToggle`; for
   an `AccessItem` it is there by itself).
8. A list that can grow long shows the first rows and "Show 72 More"
   (`AccessPart`, `FoldRow`), and gets a search field from about 12 rows on.
   Try it with 10 bots, 15 services and 80 secrets.
9. An ability that can be given in part ("Use the internet": only some websites)
   keeps its switch in the lists of bots, with a note of what the bot has
   (`accessNote`). The choice itself is on the bot's Access page. Turning the
   switch off and on again brings the part back, never more.

How a page of Settings looks:

- The page starts with its first group. Only a feature that needs a word of
  explanation has a `purpose`: then the icon, the name and that one sentence
  stand in the middle at the top and scroll away with the page (`SettingsHero`).
  No other icons beside titles, no subtitle in the toolbar.
- The Settings window on the Mac has no band under its toolbar: the page fades out
  below the title (`FadesUnderToolbar`). Never give it a background or a line again.
- The toolbar has back, forward and the name of the page. A page below another
  page is a row with an arrow on it (`SettingsPageLink`), not a path of names.
- What people change often stands first; what they need once a year stands on a
  page of its own. Setup steps and repair tools never stand between switches.
- A row has a title. It gets a second line only when the title alone leaves a
  real question open, and that line is one short sentence. A footer is for what
  counts for the whole group. Do not say how it works inside.
- The app does not warn about something the user chose. Backups that are off are
  a choice, a backup that failed is a problem. Only a problem gets a dot in the
  sidebar (`troubledPages`).
- Search shows each hit below its page, with the letters marked. A page with a
  search of its own (Shortcuts) has it in the toolbar.

## A new version

`UpdateNotice` is the only place that says a new version is there: the footer of
the Mac sidebar, a row above the bots on the iPhone. It opens a list of what is old:
the server, this Mac, and the iPhone that this Mac set up, each with its new
version and its own button, and **Update All** for everything, server first. A button
of one row updates only that one, in any order. The notice is hidden per
version, and an iPhone itself speaks only when its Mac did not update it within a day.
Settings › Server has the switch for updates at night; it is asked once in the setup
and never turns itself on.

Nightly versions are one choice for the server and one for each Mac. When they
differ, the Mac asks once (`AppUpdate.question`) and remembers the answer for that
server. An iPhone has no choice: its app comes from a Mac. Because of the two choices,
a server and a Mac can be offered different versions; when they differ, the notice lets
the server look for its own.

## Size of the apps

- `AcornCore` (`apple/project.yml`) holds AcornUI once, for the app, the share sheet
  and the widgets. What AcornUI is made of (AcornKit, AcornWire, AcornBlob,
  AcornTangram, AcornSpeech) is in one framework each; Xcode makes those by itself.
- So no app or extension names AcornKit, AcornUI, AcornWire, AcornBlob, AcornTangram
  or AcornSpeech as a package product, only `AcornCore`. Named a second time, a module is
  built into the app twice, and the app crashes seconds after the start. An app or
  extension target can still `import` all of them.
- `apple/Tools/slim-app.sh` takes out what only a debugger or a compiler needs, and
  stops when a module is in the app twice. The release and both install scripts call it.
- New icons go through `go run apple/Tools/calm-icons.go <png>…` before the commit.
  It takes the random noise out of the gradients; no color moves by more than 2 of 255.
