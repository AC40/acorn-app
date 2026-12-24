# The look of the apps: which part to use

Screens build nothing by hand. `DesignSystemTests` and `MenuTests` read the
source and fail with the name of the part to use. All paths are in
`apple/AcornKit/Sources/AcornUI/`.

| Need | Part |
| --- | --- |
| A box, a pill, an outline, something that floats | `acornSurface`, `acornPill`, `acornOutline`, `acornFloating` (`Design/Surfaces.swift`) |
| Corners | `Radius.xs, s, m, l, panel, xl`; a box in a box: `Radius.inside` |
| The top of a page | `PageHeader`. Its text has no fixed height: on a page that does not scroll, that pushed the whole window up |
| A symbol on a tile | `SymbolTile` (soft tint), `IconTile` (settings) |
| A row or tile that is a button | `.acornRow`, `.acornRow(inset:)`, `.acornTile(radius)`; a row with other buttons in it: `.opens {}` |
| A word that does something | `.acornLink` |
| "Add …" at the end of a group | `AddRow` |
| Arrows | `RowChevron`, `PopUpChevron` |
| A form that shows more than it asks | `.formStyle(.acornPage)` (`Design/PageForm.swift`); a form with fields stays `.grouped` |
| A choice in a settings row | `PopUpPicker` |
| A quiet control on any ground | `AcornColor.control` (a veil, not a fixed colour) |
| Colours in a list with a selected row | `Color.inRow(selected:)`, or the row is dark on the Mac's accent colour |
| Switches | `.toggleStyle(.switch).tint(AcornColor.moss)` |
| Motion | `Design/Motion.swift` |
| A thing bots use, in a list | `AccessRow` (picture, name, state, bots); its picture alone: `AccessIcon` |
| The switch "may this bot use it" | `AccessSwitch`, `AccessPicker` (all bots), `AccessToggles` (in a form). Never a list of ids of your own |
| Which bots, at the end of a row | `BotFaces` |
| The top of a settings page | comes from `SettingsSection` (`title`, `purpose`, symbol, `parent`); a page draws no header |
| A link from one settings page to another | `SettingsPageLink` |
| "This bot differs from the setting for all" | `BotOwnNote` in the bot's group, `BotsWithOwn` on the page for all |

Menus come from one list, `Root/AppMenus.swift`: the menu bar, the menu of a
chat and the title's menu read it. A new action goes into `AppAction` and into
that list, nowhere else. Order: open first, delete last after a divider.

Texts: buttons and menu items are titles ("Try Again"), American spelling, no
space before "%", no dash between words. A `confirmationDialog` always has
`titleVisibility: .visible`; without it the iPhone leaves the question out.

## What is what

One word for each thing, in the app, the docs and the answers of the bots.

| Word | Meaning | Where it is set |
| --- | --- | --- |
| Library | What you and your bots made: files, pages, tasks, routines, meetings, skills, usage. No settings | Sidebar, Library tab |
| Connection | A source or service outside Acorn: a mail account, an Apple app, a service (MCP), an account that starts routines | Settings › Connections, and only there |
| Ability | What a bot can do without a connection: commands, internet, other bots, your Mac | Access |
| Access | Which bot may use which ability, connection or secret | Settings › Access for all bots, Bot Settings › Access for one. The same switches |
| Approval | When a bot must ask you first | Settings › Approvals for all, Bot Settings › Approvals for one |
| Feature | Something that is on or off as a whole | its page in Settings; all of them in Settings › Overview. Routines, meetings, tasks, pages, skills, voice and channels have a switch (`Feature`) |
| Own setting | A bot's choice in place of the one for all (voice, fallback brain, notifications) | Bot Settings; marked there and listed on the page for all |

Rules for a new feature:

1. It gets one home. If it reaches something outside, that is Connections; if it
   is content, that is the Library; else a page under Features.
2. If bots use it, it becomes an `AccessItem`. Then it is in all places that show access.
3. It gets a case in `AppFeature` (`Settings/Overview.swift`), so that the
   Overview says if it is on, and an entry in `SettingsCatalog` for the search.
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
