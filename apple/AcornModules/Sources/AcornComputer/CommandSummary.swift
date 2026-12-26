#if os(macOS)
import Foundation

// What a person reads about an action, in the log and on the panel. The words
// for bots, in English, are in ComputerCommand.swift.

extension ComputerCommand {
    var symbol: String {
        switch self {
        case .screenshot: "camera.viewfinder"
        case .click: "cursorarrow.click"
        case .move: "cursorarrow.motionlines"
        case .drag: "hand.draw"
        case .type: "keyboard"
        case .key: "command"
        case .scroll: "scroll"
        case .open: "arrow.up.forward.app"
        case .shell: "terminal"
        case .applescript: "applescript"
        case .readFile: "doc.text.magnifyingglass"
        case .writeFile: "square.and.pencil"
        case .listApps: "square.grid.2x2"
        case .frontmost: "macwindow"
        case .uiTree: "list.bullet.indent"
        case .uiPress: "hand.tap"
        case .uiSetValue: "character.cursor.ibeam"
        case .windowScreenshot: "macwindow.on.rectangle"
        }
    }

    /// A short human sentence. Text that was typed or filled in is never in it.
    var summary: String {
        func short(_ s: String, _ max: Int = 60) -> String {
            let one = s.replacingOccurrences(of: "\n", with: " ⏎ ")
            return one.count > max ? String(one.prefix(max - 1)) + "…" : one
        }
        func path(_ s: String) -> String { (s as NSString).abbreviatingWithTildeInPath }
        switch self {
        case .screenshot: return String(localized: "Took a screenshot")
        case .click(let p, let button, let count):
            let place = p.description
            switch (button, count) {
            case (.right, _): return String(localized: "Right-clicked at \(place)")
            case (_, 2): return String(localized: "Double-clicked at \(place)")
            case (_, 3...): return String(localized: "Triple-clicked at \(place)")
            default: return String(localized: "Clicked at \(place)")
            }
        case .move(let p): return String(localized: "Moved the pointer to \(p.xText), \(p.yText)")
        case .drag(let a, let b): return String(localized: "Dragged from \(a.xText), \(a.yText) to \(b.xText), \(b.yText)")
        case .scroll(let p, let dx, let dy):
            let place = p.description
            if abs(dy) >= abs(dx) { return dy >= 0 ? String(localized: "Scrolled down at \(place)") : String(localized: "Scrolled up at \(place)") }
            return dx >= 0 ? String(localized: "Scrolled right at \(place)") : String(localized: "Scrolled left at \(place)")
        case .type(let text, _):
            return text.count == 1 ? String(localized: "Typed 1 character") : String(localized: "Typed \(text.count) characters")
        case .key(let combos, _): return String(localized: "Pressed \(combos.map(\.description).joined(separator: " "))")
        case .open(let target, _): return String(localized: "Opened \(short(target, 50))")
        case .shell(let command, _): return String(localized: "Ran \(short(command))")
        case .applescript: return String(localized: "Ran an AppleScript")
        case .readFile(let file): return String(localized: "Read \(path(file))")
        case .writeFile(let file, let data):
            return String(localized: "Wrote \(path(file)) (\(ByteCountFormatter.string(fromByteCount: Int64(data.count), countStyle: .file)))")
        case .listApps: return String(localized: "Listed the open apps")
        case .frontmost: return String(localized: "Checked the front app")
        case .uiTree(let app, _, _, _): return String(localized: "Read the window of \(short(app, 40))")
        case .uiPress(let app, let element, _):
            let what = switch element {
            case .id(let id): id
            case .query(let query, _, _): "\"\(short(query, 40))\""
            }
            return String(localized: "Pressed \(what) in \(short(app, 30))")
        case .uiSetValue(let app, _, let text):
            let app = short(app, 30)
            return text.count == 1 ? String(localized: "Filled in 1 character in \(app)") : String(localized: "Filled in \(text.count) characters in \(app)")
        case .windowScreenshot(let app, _): return String(localized: "Took a screenshot of \(short(app, 40))")
        }
    }
}
#endif
