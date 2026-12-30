import QuickLook
import SwiftUI

struct TextLinks: Equatable {
    var bots: [String: String] = [:]
    var files: [String: FoundFile] = [:]

    var isEmpty: Bool { bots.isEmpty && files.isEmpty }

    func apply(to a: AttributedString) -> AttributedString {
        let plain = String(a.characters)
        let hasBots = !bots.isEmpty && plain.contains("@")
        guard hasBots || !files.isEmpty else { return a }
        var out = a
        func link(_ range: Range<AttributedString.Index>, _ url: URL) {
            out[range].link = url
            out[range].foregroundColor = AcornColor.accent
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
            let place = a.range(range, of: plain)
            guard out[place].runs.allSatisfy({ $0.link == nil && $0.inlinePresentationIntent?.contains(.code) != true }) else { return }
            link(place, url)
        }
        if hasBots {
            for m in plain.matches(of: /(?:^|[^\w@.\/])(@([A-Za-z0-9][\w\-]{0,31}))/) {
                if let id = bots[m.2.lowercased()] { each(m.1.startIndex..<m.1.endIndex, DeepLink.bot(id).url) }
            }
        }
        for (path, f) in files.sorted(by: { ($1.key.count, $0.key) < ($0.key.count, $1.key) }) where path.hasPrefix("/") || path.hasPrefix("~/") {
            var from = plain.startIndex
            while from < plain.endIndex, let r = plain.range(of: path, range: from..<plain.endIndex) {
                if Self.isWhole(r, in: plain) { each(r, FileLink.url(f)) }
                from = r.upperBound
            }
        }
        return out
    }

    private static func isWhole(_ r: Range<String.Index>, in text: String) -> Bool {
        func continues(_ c: Character) -> Bool { c.isLetter || c.isNumber || "/_-~".contains(c) }
        if let before = text[..<r.lowerBound].last, continues(before) || before == "." { return false }
        let after = text[r.upperBound...]
        guard let next = after.first else { return true }
        if next == ".", let ending = after.dropFirst().first { return !(ending.isLetter || ending.isNumber) }
        return !continues(next)
    }
}

extension EnvironmentValues {
    @Entry var textLinks = TextLinks()
}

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

@MainActor
enum FileLinks {
    private static var known = RecentCache<String, [String: FoundFile]>(sure: 300)

    private static func key(_ paths: [String], _ bot: String, _ api: APIClient) -> String { "\(api.baseURL.absoluteString)|\(bot)|\(paths.joined(separator: "\n"))" }

    private static var paths = RecentCache<String, [String]>(sure: 300)

    private static func paths(in text: String) async -> [String] {
        if let done = paths[text] { return done }
        let found = await Task.detached { FilePaths.candidates(in: text) }.value
        paths[text] = found
        return found
    }

    static func known(in text: String, bot: String, api: APIClient) -> [String: FoundFile]? {
        guard let paths = paths[text], !paths.isEmpty else { return nil }
        return known[key(paths, bot, api)]
    }

    static func find(in text: String, bot: String, api: APIClient) async throws -> [String: FoundFile] {
        try await find(paths(in: text), bot: bot, api: api)
    }

    static func find(_ paths: [String], bot: String, api: APIClient) async throws -> [String: FoundFile] {
        guard !paths.isEmpty else { return [:] }
        let key = key(paths, bot, api)
        if let hit = known[key] { return hit }
        let found = Dictionary(try await api.findFiles(bot: bot, paths: paths).map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        if found.count == paths.count { known[key] = found }
        return found
    }
}

struct MessageLinks: ViewModifier {
    var item: Item
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(\.threadKind) private var kind
    @State private var found: [String: FoundFile]?

    private var finished: Bool { item.status != .streaming }
    private var files: [String: FoundFile] {
        found ?? item.text.flatMap { finished ? FileLinks.known(in: $0, bot: kind.filesOwner(bot), api: store.api) : nil } ?? [:]
    }

    func body(content: Content) -> some View {
        let owner = kind.filesOwner(bot), action = focus?.opener.action(for: owner)
        content
            .environment(\.workBotId, owner)
            .transformEnvironment(\.openURL) { if let action { $0 = action } }
            .environment(\.textLinks, TextLinks(bots: focus?.handles ?? [:], files: files))
            .environment(\.drawsBlocks, true)
            .linkPreviews(for: bot, finished: finished)
            .loads(id: finished) {
                guard finished, let text = item.text else { return }
                if let now = try? await FileLinks.find(in: text, bot: kind.filesOwner(bot), api: store.api), now != files { found = now }
            }
    }
}

@MainActor
final class LinkOpener {
    weak var app: AppModel?
    weak var store: AcornStore?
    weak var previews: ThreadPreviews?
    private var actions: [String: OpenURLAction] = [:]

    func action(for botId: String) -> OpenURLAction {
        if let action = actions[botId] { return action }
        let action = OpenURLAction { [weak self] url in self?.open(url, of: botId) == true ? .handled : .systemAction }
        actions[botId] = action
        return action
    }

    func open(_ url: URL, of botId: String) -> Bool {
        if let f = FileLink.source(url) {
            previews?.open(f.source, isDir: f.isDir, line: f.line, app: app, store: store)
            return true
        }
        switch url.scheme?.lowercased() {
        case "acorn":
            switch DeepLink(url: url) {
            case .bot, .group, .page, .task, .meeting: app?.handle(url: url)
            default: break
            }
            return true
        case nil, "file":
            guard let path = FilePaths.linkPath(url.relativeString), let store else { return true }
            Task {
                do {
                    if let f = try await FileLinks.find([path], bot: botId, api: store.api)[path] {
                        previews?.open(f.source, isDir: f.file.isDir, line: f.line, app: app, store: store)
                    } else {
                        app?.notice = .init(text: String(localized: "That file is not in the bot's folder"), symbol: "questionmark.folder")
                    }
                } catch { store.report(error) }
            }
            return true
        default:
            return false
        }
    }
}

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
                Button { open(found, focus) } label: {
                    Text(text).underline(color: AcornColor.accent.opacity(0.4)).foregroundStyle(AcornColor.accent).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Open \(found.file.name)")
                .contextMenu {
                    Button("Open", systemImage: "eye") { open(found, focus) }
                    if let app, app.store?.maySetUp != false { Button("Show in Files", systemImage: "folder") { if found.file.isDir { open(found, focus) } else { app.showInFiles(found.source) } } }
                    Button("Copy Path", systemImage: "doc.on.doc") { Clipboard.copy(path) }
                }
                .accessibilityLabel("Open file \(text)")
            } else {
                Text(text).foregroundStyle(color)
            }
        }
        .font(font).lineLimit(1).truncationMode(.head)
        .loads(id: path) {
            guard let botId, let store else { return }
            found = try? await FileLinks.find([path], bot: botId, api: store.api)[path]
        }
    }

    private func open(_ found: FoundFile, _ focus: ThreadFocus) {
        focus.previews.open(found.source, isDir: found.file.isDir, line: line ?? found.line, app: app, store: store)
    }
}

extension EnvironmentValues {
    @Entry var workBotId: String? = nil
}

struct ThreadLinking: ViewModifier {
    var focus: ThreadFocus
    var bot: Bot
    var kind: ThreadKind
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    func body(content: Content) -> some View {
        @Bindable var previews = focus.previews
        let owner = kind.filesOwner(bot)
        content
            .environment(\.workBotId, owner)
            .environment(\.openURL, focus.opener.action(for: owner))
            .filePreview($previews.file)
            .gallery(isPresented: Binding(get: { previews.galleryStart != nil }, set: { if !$0 { previews.galleryStart = nil } }), start: previews.galleryStart) {
                GalleryPicture.all(in: focus.thread?.items ?? [])
            }
            .onChange(of: store.bots.reduce(into: [String: String]()) { $0[$1.handle.lowercased()] = $1.id }, initial: true) { _, handles in focus.handles = handles }
            .onChange(of: bot.id, initial: true) {
                focus.opener.app = app
                focus.opener.store = store
                focus.opener.previews = previews
            }
    }
}

extension EnvironmentValues {
    @Entry public var previewHandler: ((URL) -> Void)? = nil
}

private struct FilePreview: ViewModifier {
    @Binding var url: URL?
    @Environment(\.previewHandler) private var handler

    func body(content: Content) -> some View {
        content
            .quickLookPreview(handler == nil ? $url : .constant(nil))
            .onChange(of: url) { _, new in
                if let new, let handler { handler(new); url = nil }
            }
    }
}

extension View {
    func filePreview(_ url: Binding<URL?>) -> some View { modifier(FilePreview(url: url)) }
}
