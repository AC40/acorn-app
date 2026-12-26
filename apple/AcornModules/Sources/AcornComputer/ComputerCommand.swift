#if os(macOS)
import Foundation

/// One action with its parameters, read and checked once, where the request of
/// a bot comes in. Models send any number and any word, so everything that can
/// be wrong about a request is said here.
enum ComputerCommand: Sendable, Equatable {
    case screenshot
    case click(ImagePoint, button: MouseButton, count: Int)
    case move(ImagePoint)
    case drag(from: ImagePoint, to: ImagePoint)
    case scroll(ImagePoint, dx: Int32, dy: Int32)
    /// `app` nil: to the app in front.
    case type(String, app: String?)
    case key([KeyCombo], app: String?)
    case open(String, background: Bool)
    case shell(String, timeout: TimeInterval)
    case applescript(String, language: ScriptLanguage, timeout: TimeInterval)
    case readFile(String)
    case writeFile(String, Data)
    case listApps
    case frontmost
    case uiTree(app: String, window: Int?, maxDepth: Int, maxNodes: Int)
    case uiPress(app: String, ElementRef, action: UIAction?)
    case uiSetValue(app: String, ElementRef, text: String)
    case windowScreenshot(app: String, WindowRef?)

    /// A place in the latest screenshot, in its pixels.
    struct ImagePoint: Sendable, Equatable { var x: Double, y: Double }
    enum MouseButton: String, Sendable { case left, right, middle }
    enum ScriptLanguage: String, Sendable { case appleScript = "AppleScript", javaScript = "JavaScript" }
    /// How a bot names an element of a window.
    enum ElementRef: Sendable, Equatable {
        /// An id from `ui_tree`, like `w0.3.1`.
        case id(String)
        case query(String, role: String?, window: Int?)
    }
    enum WindowRef: Sendable, Equatable { case title(String), index(Int) }

    static let typeLimit = 20_000
    static let writeLimit = 25 * 1024 * 1024

    init(_ action: ComputerAction, _ params: [String: JSONValue]) throws {
        let p = Params(action: action, values: params)
        switch action {
        case .screenshot: self = .screenshot
        case .click:
            let word = p.word("button") ?? "left"
            guard let button = MouseButton(rawValue: word.lowercased()) else {
                throw ComputerError.invalid("Unknown button \"\(word)\". Use left, right or middle.")
            }
            self = .click(try p.point("x", "y"), button: button, count: min(max(p.int("count") ?? 1, 1), 3))
        case .move: self = .move(try p.point("x", "y"))
        case .drag: self = .drag(from: try p.point("fromX", "fromY"), to: try p.point("toX", "toY"))
        case .scroll:
            let point = try p.point("x", "y"), dx = p.distance("dx"), dy = p.distance("dy")
            guard dx != 0 || dy != 0 else { throw ComputerError.invalid("scroll needs dx or dy (pixels; dy > 0 scrolls down).") }
            self = .scroll(point, dx: dx, dy: dy)
        case .type:
            guard let text = p.text("text") else { throw ComputerError.invalid("type needs text.") }
            self = .type(try Self.short(text), app: p.word("app"))
        case .key:
            guard let keys = p.text("keys") else { throw ComputerError.invalid("key needs keys, for example \"cmd+shift+t\".") }
            do { self = .key(try KeyCombo.parseSequence(keys), app: p.word("app")) } catch {
                throw ComputerError.invalid(error.localizedDescription)
            }
        case .open:
            self = .open(try p.needed("target", "a target: an app name, a URL or a path"), background: p.bool("background") ?? false)
        case .shell:
            self = .shell(try p.needed("command", "a command"), timeout: p.timeout)
        case .applescript:
            self = .applescript(try p.needed("script", "a script"),
                                language: p.word("language")?.lowercased() == "javascript" ? .javaScript : .appleScript, timeout: p.timeout)
        case .readFile: self = .readFile(try p.needed("path", "a path"))
        case .writeFile:
            let path = try p.needed("path", "a path")
            guard let base64 = p.text("contentBase64") else { throw ComputerError.invalid("write_file needs contentBase64.") }
            guard base64.utf8.count / 4 * 3 <= Self.writeLimit + 3 else {
                throw ComputerError(.tooLarge, "The content is larger than the \(Self.writeLimit / 1024 / 1024) MB limit.")
            }
            guard let data = Data(base64Encoded: base64, options: .ignoreUnknownCharacters) else {
                throw ComputerError.invalid("contentBase64 is not valid base64.")
            }
            self = .writeFile(path, data)
        case .listApps: self = .listApps
        case .frontmost: self = .frontmost
        case .uiTree:
            self = .uiTree(app: try p.app(), window: p.int("window"), maxDepth: min(max(p.int("maxDepth") ?? 25, 1), 60),
                           maxNodes: min(max(p.int("maxNodes") ?? 400, 10), 3000))
        case .uiPress:
            let word = p.word("action")
            let wanted = try word.map { w in
                guard let a = UIAction(word: w) else {
                    throw ComputerError.invalid("Unknown action \"\(w)\". Use one of: \(UIAction.allCases.map(\.rawValue).joined(separator: ", ")).")
                }
                return a
            }
            self = .uiPress(app: try p.app(), try p.element(), action: wanted)
        case .uiSetValue:
            guard let text = p.text("text") ?? p.text("value") else { throw ComputerError.invalid("ui_set_value needs text (the new value).") }
            self = .uiSetValue(app: try p.app(), try p.element(), text: try Self.short(text))
        case .windowScreenshot:
            self = .windowScreenshot(app: try p.app(), p.word("title").map(WindowRef.title) ?? p.int("window").map(WindowRef.index))
        }
    }

    private static func short(_ text: String) throws -> String {
        guard text.count <= typeLimit else {
            throw ComputerError(.tooLarge, "That text is too long (\(text.count) characters, limit \(typeLimit)).",
                                hint: "Write long text to a file with write_file, or send it in parts.")
        }
        return text
    }

    /// Actions that create real input events.
    var needsAccessibility: Bool {
        switch self {
        case .click, .move, .drag, .type, .key, .scroll: true
        default: false
        }
    }
}

/// Lenient reading of what a model wrote: numbers as text, a pid as a number.
private struct Params {
    let action: ComputerAction
    let values: [String: JSONValue]

    func text(_ key: String) -> String? {
        switch values[key] {
        case .string(let s): s
        case .number(let n): Int64(exactly: n).map { String($0) } ?? String(n)
        case .bool(let b): String(b)
        default: nil
        }
    }

    func number(_ key: String) -> Double? {
        switch values[key] {
        case .number(let n): n
        case .string(let s): Double(s.trimmingCharacters(in: .whitespaces))
        case .bool(let b): b ? 1 : 0
        default: nil
        }
    }

    /// Not empty.
    func word(_ key: String) -> String? {
        text(key).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.flatMap { $0.isEmpty ? nil : $0 }
    }

    /// Rounded. A number that no `Int` can hold becomes the nearest one.
    func int(_ key: String) -> Int? {
        guard let n = number(key), !n.isNaN else { return nil }
        return Int(exactly: n.rounded()) ?? (n < 0 ? .min : .max)
    }

    func bool(_ key: String) -> Bool? {
        switch values[key] {
        case .bool(let b): b
        case .number(let n): n != 0
        case .string(let s): ["true": true, "yes": true, "1": true, "false": false, "no": false, "0": false][s.lowercased()]
        default: nil
        }
    }

    func needed(_ key: String, _ what: String) throws -> String {
        guard let s = text(key), word(key) != nil else { throw ComputerError.invalid("\(action.rawValue) needs \(what).") }
        return s
    }

    func app() throws -> String {
        guard let app = word("app") else { throw ComputerError.invalid("Give app: the name, bundle id or pid of a running app.") }
        return app
    }

    func point(_ xKey: String, _ yKey: String) throws -> ComputerCommand.ImagePoint {
        guard let x = number(xKey), let y = number(yKey), x.isFinite, y.isFinite else {
            throw ComputerError.invalid("Missing \(xKey)/\(yKey). Coordinates are pixels in the latest screenshot.")
        }
        return .init(x: x, y: y)
    }

    /// More than any page needs, and done in a few seconds.
    func distance(_ key: String) -> Int32 { Int32(min(max(int(key) ?? 0, -20_000), 20_000)) }

    var timeout: TimeInterval { min(max(number("timeoutSeconds") ?? 60, 1), 600) }

    func element() throws -> ComputerCommand.ElementRef {
        if let id = word("element") { return .id(id) }
        if let query = word("query") { return .query(query, role: word("role"), window: int("window")) }
        throw ComputerError.invalid("Give element (an id from ui_tree, like w0.3.1) or query (text on the element, like \"Save\").")
    }
}

/// What can be done to an element, by the word that bots read and send.
enum UIAction: String, CaseIterable, Sendable {
    case press, confirm, pick, open, menu, increment, decrement

    /// The name in Accessibility.
    var name: String {
        switch self {
        case .press: "AXPress"
        case .confirm: "AXConfirm"
        case .pick: "AXPick"
        case .open: "AXOpen"
        case .menu: "AXShowMenu"
        case .increment: "AXIncrement"
        case .decrement: "AXDecrement"
        }
    }

    init?(name: String) {
        guard let a = Self.allCases.first(where: { $0.name == name }) else { return nil }
        self = a
    }

    /// Also the names of Accessibility, in any case: `showmenu`, `AXPress`.
    init?(word: String) {
        let w = word.lowercased()
        guard let a = Self.allCases.first(where: { $0.rawValue == w || $0.name.lowercased() == w || $0.name.dropFirst(2).lowercased() == w }) else { return nil }
        self = a
    }
}

extension ComputerCommand.ImagePoint: CustomStringConvertible {
    var xText: String { Self.whole(x) }
    var yText: String { Self.whole(y) }
    var description: String { "\(xText), \(yText)" }
    /// A number that no `Int` can hold is shown as it came.
    private static func whole(_ v: Double) -> String { Int(exactly: v.rounded()).map(String.init) ?? "\(v)" }
}
#endif
