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

Menus come from one list, `Root/AppMenus.swift`: the menu bar, the menu of a
chat and the title's menu read it. A new action goes into `AppAction` and into
that list, nowhere else. Order: open first, delete last after a divider.

Texts: buttons and menu items are titles ("Try Again"), American spelling, no
space before "%", no dash between words. A `confirmationDialog` always has
`titleVisibility: .visible`; without it the iPhone leaves the question out.
