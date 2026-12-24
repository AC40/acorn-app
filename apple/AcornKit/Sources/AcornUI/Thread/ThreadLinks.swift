import QuickLook
import SwiftUI

// What can be clicked in a message besides web links: other bots (@handle)
// and files on the server.

/// Set on the words of one message.
struct TextLinks: Equatable {
    /// Bots by handle, in small letters.
    var bots: [String: String] = [:]
    /// Files by the path as it stands in the text.
    var files: [String: FoundFile] = [:]

    var isEmpty: Bool { bots.isEmpty && files.isEmpty }

    /// Turns mentions and paths into links. `a` is parsed inline Markdown.
    func apply(to a: AttributedString) -> AttributedString {
        let plain = String(a.characters)
        let hasBots = !bots.isEmpty && plain.contains("@")
        guard hasBots || !files.isEmpty else { return a }
        var out = a
        func link(_ range: Range<AttributedString.Index>, _ url: URL) {
            out[range].link = url
            out[range].foregroundColor = AcornColor.accent
            // The accent of this theme is almost the colour of the text.
            if AcornTheme.current == .quiet { out[range].underlineStyle = .single }
        }
        for run in a.runs {
            if let url = run.link {
                if let path = FilePaths.linkPath(url.relativeString), let f = files[path] { out[run.range].link = FileLink.url(f) }
            } else if run.inlinePresentationIntent?.contains(.code) == true {
                if let f = files[String(a[run.range].characters).trimmingCharacters(in: .whitespaces)] { link(run.range, FileLink.url(f)) }
            }
        }
        func each(_ range: Range<String.Index>, _ url: URL) {
            let lo = a.characters.index(a.startIndex, offsetBy: plain.distance(from: plain.startIndex, to: range.lowerBound))
            let hi = a.characters.index(lo, offsetBy: plain.distance(from: range.lowerBound, to: range.upperBound))
            guard out[lo..<hi].runs.allSatisfy({ $0.link == nil && $0.inlinePresentationIntent?.contains(.code) != true }) else { return }
            link(lo..<hi, url)
        }
        if hasBots {
            for m in plain.matches(of: /(?:^|[^\w@.\/])(@([A-Za-z0-9][\w\-]{0,31}))/) {
                if let id = bots[m.2.lowercased()] { each(m.1.startIndex..<m.1.endIndex, DeepLink.bot(id).url) }
            }
        }
        for (path, f) in files where path.hasPrefix("/") || path.hasPrefix("~/") {
            var from = plain.startIndex
            while from < plain.endIndex, let r = plain.range(of: path, range: from..<plain.endIndex) {
                let next = r.upperBound < plain.endIndex ? plain[r.upperBound] : " "
                if !(next.isLetter || next.isNumber || next == "/" || next == "_" || next == "-") { each(r, FileLink.url(f)) }
                from = r.upperBound
            }
        }
        return out
    }
}

extension EnvironmentValues {
    @Entry var textLinks = TextLinks()
}

/// A file on the server as a link inside the app.
enum FileLink {
    static let scheme = "acorn-file"

    static func url(_ f: FoundFile) -> URL {
        var c = URLComponents()
        c.scheme = scheme
        c.host = "open"
        c.queryItems = [URLQueryItem(name: "root", value: f.root), URLQueryItem(name: "path", value: f.file.path)]
        if f.file.isDir { c.queryItems?.append(URLQueryItem(name: "dir", value: "1")) }
        if let line = f.line { c.queryItems?.append(URLQueryItem(name: "line", value: String(line))) }
        return c.url!
    }

    static func source(_ url: URL) -> (source: FileSource, isDir: Bool, line: Int?)? {
        guard url.scheme == scheme, let q = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
              let root = q.first(where: { $0.name == "root" })?.value, let path = q.first(where: { $0.name == "path" })?.value else { return nil }
        return (FileSource(root: root, path: path), q.contains { $0.name == "dir" }, q.first { $0.name == "line" }?.value.flatMap(Int.init))
    }
}

/// Which paths are files, asked from the server once per message.
@MainActor
enum FileLinks {
    private static var known: [String: [String: FoundFile]] = [:]

    private static func key(_ paths: [String], _ bot: String, _ api: APIClient) -> String { "\(api.baseURL.absoluteString)|\(bot)|\(paths.joined(separator: "\n"))" }

    static func cached(_ paths: [String], bot: String, api: APIClient) -> [String: FoundFile]? { known[key(paths, bot, api)] }

    static func find(_ paths: [String], bot: String, api: APIClient) async -> [String: FoundFile] {
        guard !paths.isEmpty else { return [:] }
        let key = key(paths, bot, api)
        if let hit = known[key] { return hit }
        guard let list = try? await api.findFiles(bot: bot, paths: paths) else { return [:] }
        let found = Dictionary(list.map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        if known.count > 400 { known.removeAll() }
        // What was not there may be made later: only a full hit is kept.
        if found.count == paths.count { known[key] = found }
        return found
    }
}

/// Gives the text of a finished bot message its links.
struct MessageLinks: ViewModifier {
    var item: Item
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var files: [String: FoundFile] = [:]

    private var finished: Bool { item.status != .streaming }

    func body(content: Content) -> some View {
        content
            .environment(\.textLinks, TextLinks(bots: focus?.handles ?? [:], files: files))
            .environment(\.drawsBlocks, true)
            .environment(\.linkPreviews, finished && bot.permissions.network)
            .task(id: finished) {
                guard finished, let text = item.text else { return }
                let paths = FilePaths.candidates(in: text)
                guard !paths.isEmpty else { return }
                let found = await FileLinks.find(paths, bot: bot.id, api: store.api)
                if found != files { files = found }
            }
    }
}

/// Opens what is clicked in a thread. One object for the whole thread: an
/// action made anew on each update would draw every row again.
@MainActor
final class LinkOpener {
    weak var app: AppModel?
    weak var store: AcornStore?
    weak var focus: ThreadFocus?
    /// Whose files a bare path means.
    var botId = ""

    private(set) lazy var action = OpenURLAction { [weak self] url in self?.open(url) == true ? .handled : .systemAction }

    /// False: the system opens it (web links, mail).
    func open(_ url: URL) -> Bool {
        if let f = FileLink.source(url) {
            focus?.open(file: f.source, isDir: f.isDir, line: f.line, app: app, store: store)
            return true
        }
        switch url.scheme?.lowercased() {
        case "acorn":
            // Text a bot wrote may lead to a chat, a page or a task, never
            // to pairing with a server or into a sign-in.
            switch DeepLink(url: url) {
            case .bot, .group, .page, .task, .meeting: app?.handle(url: url)
            default: break
            }
            return true
        case nil, "file":
            // A path on the server, never a file of this device.
            guard let path = FilePaths.linkPath(url.relativeString), let store else { return true }
            Task {
                if let f = await FileLinks.find([path], bot: botId, api: store.api)[path] {
                    focus?.open(file: f.source, isDir: f.file.isDir, line: f.line, app: app, store: store)
                } else {
                    app?.notice = .init(text: "That file is not in the bot's folder", symbol: "questionmark.folder")
                }
            }
            return true
        default:
            return false
        }
    }
}

extension ThreadFocus {
    /// Shows a file of a bot's folder or the shared one: text with its line
    /// numbers (so that lines can be quoted), others in Quick Look, a folder
    /// on the Files page.
    func open(file: FileSource, isDir: Bool, line: Int? = nil, app: AppModel?, store: AcornStore?) {
        guard let root = file.fileRoot, let store else { return }
        if isDir {
            app?.showInFiles(FileSource(root: file.root, path: file.path == "/" ? "/x" : file.path + "/x"))
            return
        }
        Task {
            do {
                let name = (file.path as NSString).lastPathComponent
                if TextFiles.isText(name: name) {
                    openFile = FileReading(root: root, path: file.path, name: name, lines: line.map { max(1, $0)...max(1, $0) })
                    return
                }
                let data = try await store.api.fileContent(root: root, path: file.path)
                let url = FilePreviewLoader.tempURL(name: name)
                try data.write(to: url)
                preview = url
            } catch { store.report(error) }
        }
    }
}

/// A path in a tool call: a button when the file is there, else plain text.
struct FilePathLabel: View {
    var path: String
    var line: Int?
    var font: Font = .acornMono
    var color: Color = AcornColor.inkSecondary
    @Environment(\.workBotId) private var botId
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AcornStore.self) private var store: AcornStore?
    @Environment(AppModel.self) private var app: AppModel?
    @State private var found: FoundFile?

    private var text: String { ToolTitle.shortPath(path) + (line.map { ":\($0)" } ?? "") }

    var body: some View {
        Group {
            if let found, let focus {
                Button { focus.open(file: found.source, isDir: found.file.isDir, line: line ?? found.line, app: app, store: store) } label: {
                    Text(text).underline(color: AcornColor.accent.opacity(0.4)).foregroundStyle(AcornColor.accent).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Open \(found.file.name)")
                .contextMenu {
                    Button("Open", systemImage: "eye") { focus.open(file: found.source, isDir: found.file.isDir, line: line ?? found.line, app: app, store: store) }
                    if let app { Button("Show in Files", systemImage: "folder") { app.showInFiles(found.source) } }
                    Button("Copy Path", systemImage: "doc.on.doc") { Clipboard.copy(path) }
                }
                .accessibilityLabel("Open file \(text)")
            } else {
                Text(text).foregroundStyle(color)
            }
        }
        .font(font).lineLimit(1).truncationMode(.head)
        .task(id: path) {
            guard let botId, let store else { return }
            found = await FileLinks.find([path], bot: botId, api: store.api)[path]
        }
    }
}

extension EnvironmentValues {
    /// The bot whose work is shown: paths in it are its files.
    @Entry var workBotId: String? = nil
}

/// What a thread needs so that links, mentions and paths in it open.
struct ThreadLinking: ViewModifier {
    @Bindable var focus: ThreadFocus
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    func body(content: Content) -> some View {
        content
            .environment(\.openURL, focus.opener.action)
            .filePreview($focus.preview)
            .gallery(isPresented: Binding(get: { focus.galleryStart != nil }, set: { if !$0 { focus.galleryStart = nil } }), start: focus.galleryStart) {
                GalleryPicture.all(in: focus.thread?.items ?? [])
            }
            .onChange(of: store.bots.reduce(into: [String: String]()) { $0[$1.handle.lowercased()] = $1.id }, initial: true) { _, handles in focus.handles = handles }
            .onChange(of: bot.id, initial: true) {
                focus.opener.app = app
                focus.opener.store = store
                focus.opener.focus = focus
                focus.opener.botId = bot.id
            }
    }
}

/// Quick Look, except in the picture tool: its panel comes forward on the real
/// screen and takes the keyboard from the person who works there.
public enum FilePreviewPanel {
    @MainActor public static var instead: ((URL) -> Void)?
}

extension View {
    func filePreview(_ url: Binding<URL?>) -> some View {
        quickLookPreview(Binding(get: { FilePreviewPanel.instead == nil ? url.wrappedValue : nil }, set: { url.wrappedValue = $0 }))
            .onChange(of: url.wrappedValue) { _, new in
                if let new, let instead = FilePreviewPanel.instead { instead(new); url.wrappedValue = nil }
            }
    }
}
