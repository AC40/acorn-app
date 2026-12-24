import SwiftUI
import QuickLook
import UniformTypeIdentifiers

enum FileIcon {
    static func symbol(name: String, mime: String, isDir: Bool) -> String {
        if isDir { return "folder.fill" }
        let ext = (name as NSString).pathExtension.lowercased()
        if mime.hasPrefix("image/") || ["png", "jpg", "jpeg", "gif", "heic", "webp", "svg"].contains(ext) { return "photo" }
        if mime.hasPrefix("video/") || ["mp4", "mov", "m4v"].contains(ext) { return "film" }
        if mime.hasPrefix("audio/") || ["mp3", "m4a", "wav"].contains(ext) { return "waveform" }
        if ext == "pdf" { return "doc.richtext" }
        if ["md", "txt", "rtf"].contains(ext) { return "doc.text" }
        if ["json", "yaml", "yml", "toml", "xml", "csv"].contains(ext) { return "tablecells" }
        if ["swift", "go", "py", "js", "ts", "tsx", "rs", "rb", "sh", "c", "h", "java", "kt", "html", "css"].contains(ext) { return "chevron.left.forwardslash.chevron.right" }
        if ["zip", "gz", "tar", "tgz"].contains(ext) { return "archivebox" }
        return "doc"
    }
}

/// Downloads a server file to a temp location for Quick Look.
enum FilePreviewLoader {
    static func tempURL(name: String) -> URL {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("AcornPreview/\(UUID().uuidString)")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent(name)
    }

    static func load(attachment: AttachmentRef, api: APIClient) async throws -> URL {
        let data = try await api.download(serverPath: attachment.url)
        let url = tempURL(name: attachment.name)
        try data.write(to: url)
        return url
    }

    static func load(entry: FileEntry, root: FileRoot, api: APIClient) async throws -> URL {
        let data = try await api.fileContent(root: root, path: entry.path)
        let url = tempURL(name: entry.name)
        try data.write(to: url)
        return url
    }
}

/// Files of a bot or the shared folder, with Quick Look preview.
public struct FilesView: View {
    @Environment(AcornStore.self) private var store
    /// Optional: Files also shows in sheets that have only the store.
    @Environment(AppModel.self) private var app: AppModel?
    @State private var root: FileRoot
    @State private var path = "/"
    @State private var entries: [FileEntry] = []
    @State private var loading = false
    @State private var error: AcornError?
    @State private var previewURL: URL?
    /// The text file that is open with line numbers.
    @State private var reading: FileReading?
    @State private var downloading: String?
    @State private var showsImporter = false
    @State private var query = ""
    @State private var kind: FileKind?
    @AppStorage(FileListing.key) private var listing = FileListing()
    /// What the search found; nil while the folder shows.
    @State private var found: FileSearchPage?
    /// The words that `found` belongs to.
    @State private var foundFor = ""
    @State private var searching = false
    @State private var searchError: AcornError?
    @FocusState private var searchFocused: Bool
    var lockedToBot: Bool

    public init(root: FileRoot = .shared, path: String = "/", lockedToBot: Bool = false) {
        _root = State(initialValue: root)
        _path = State(initialValue: path)
        self.lockedToBot = lockedToBot
    }

    public var body: some View {
        page
        .background(AcornColor.canvas)
        .task(id: "\(root.queryValue)|\(path)") { await load() }
        .task(id: SearchKey(root: root, path: path, query: words, text: listing.searchesText)) { await search() }
        .onChange(of: app?.filesSearchToken) { searchFocused = true }
        #if os(macOS)
        // "Show in Files" on a file a bot sent: open its folder.
        .onAppear { takeTarget() }
        .onChange(of: app?.filesTarget) { takeTarget() }
        #endif
        .filePreview($previewURL)
        .sheet(item: $reading) { TextFileView(file: $0, target: quoteTarget) }
        .fileImporter(isPresented: $showsImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case .success(let urls) = result { Task { await upload(urls) } }
        }
        .navigationTitle("Files")
        #if os(iOS)
        // Adding files is the page's action, in the floating bar as on the
        // other pages; refreshing is a pull on the list.
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button { showsImporter = true } label: { Label("Upload Files", systemImage: "plus") }
            }
        }
        #endif
        #if os(macOS)
        // No scroll view reaches the top of this page, so the window would
        // draw its toolbar band over the canvas.
        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        #endif
    }

    /// On the Mac, Files is a page like Routines and Secrets: a title, one
    /// line of explanation, and the browser in a card of the same width.
    @ViewBuilder private var page: some View {
        if PageMetrics.showsDisplayTitle && !lockedToBot {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader("Files", "What your bots make, and what you give them. Every bot has its own folder; all bots can use Shared.")
                browser
                    .background(AcornColor.surface)
                    .acornClipped()
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .top))
        } else {
            browser
        }
    }

    private var browser: some View {
        VStack(spacing: 0) {
            toolbar
            FileFindBar(query: $query, listing: $listing, kind: $kind, focus: $searchFocused)
            RowDivider(inset: 0)
            if words.isEmpty { content } else { results }
        }
    }

    private var toolbar: some View {
        HStack(spacing: 8) {
            if !lockedToBot {
                Menu {
                    Button { root = .shared; path = "/"; found = nil } label: { Label("Shared", systemImage: "person.2") }
                    Divider()
                    ForEach(store.bots) { bot in
                        Button { root = .bot(bot.id); path = "/"; found = nil } label: { Text(bot.name) }
                    }
                } label: {
                    HStack(spacing: 6) {
                        rootIcon
                        Text(rootName).font(.acornCallout.weight(.semibold))
                        Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold))
                    }
                    .foregroundStyle(AcornColor.ink)
                }
                .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
            }
            if path != "/" {
                // Also the way out of an empty folder, which has no ".." row.
                Button { path = parentPath } label: { Image(systemName: "chevron.left") }
                    .buttonStyle(.acornIcon(size: 24))
                    .help("Back")
                    .accessibilityLabel("Back")
            }
            breadcrumbs
            Spacer()
            #if os(macOS)
            Button { showsImporter = true } label: { Image(systemName: "square.and.arrow.up") }
                .buttonStyle(.acornIcon())
                .help("Upload files here")
                .accessibilityLabel("Upload")
            Button { Task { await load() } } label: { Image(systemName: "arrow.clockwise") }
                .buttonStyle(.acornIcon())
                .help("Refresh")
                .accessibilityLabel("Refresh")
            #endif
        }
        #if os(iOS)
        .frame(minHeight: textScaled(32))
        #endif
        .padding(.horizontal, 14).padding(.vertical, 8)
    }

    @ViewBuilder private var rootIcon: some View {
        if case .bot(let id) = root, let bot = store.bot(id) {
            BlobView(avatar: bot.avatar, animated: false).frame(width: 18, height: 18)
        } else {
            Image(systemName: "person.2.fill").font(.system(size: 11)).foregroundStyle(AcornColor.accent)
        }
    }

    private var rootName: String {
        if case .bot(let id) = root { return store.bot(id)?.name ?? "Bot" }
        return "Shared"
    }

    private var breadcrumbs: some View {
        let parts = path.split(separator: "/").map(String.init)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 3) {
                ForEach(Array(parts.enumerated()), id: \.offset) { i, part in
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    Button(part) { path = "/" + parts.prefix(i + 1).joined(separator: "/") }
                        .buttonStyle(.plain)
                        .font(.acornCallout)
                        .foregroundStyle(i == parts.count - 1 ? AcornColor.ink : AcornColor.inkSecondary)
                }
            }
        }
    }

    #if os(macOS)
    private static let emptyWords = "Files your bots make show up here. Drop files to share them with your bots."
    #else
    private static let emptyWords = "Files your bots make show up here. Tap + to share files with your bots."
    #endif

    @ViewBuilder private var content: some View {
        if loading && entries.isEmpty {
            SkeletonRows(count: 6, avatar: true)
            Spacer()
        } else if let error, entries.isEmpty {
            ErrorMessageView(error) { Task { await load() } }.padding()
            Spacer()
        } else if entries.isEmpty {
            EmptyStateView(symbol: "folder", title: "Nothing here yet", message: Self.emptyWords)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            List {
                if path != "/" {
                    Button { path = parentPath } label: {
                        Label("..", systemImage: "arrow.turn.left.up").foregroundStyle(AcornColor.inkSecondary)
                    }
                    .buttonStyle(.plain)
                    #if os(iOS)
                    .listRowBackground(Color.clear)
                    #endif
                }
                let shown = listing.sorted(entries.filter { $0.isDir || kind?.contains($0) ?? true })
                ForEach(shown) { row($0) }
                if let kind, !shown.contains(where: { !$0.isDir }) {
                    noneOfKind("No \(kind.title.lowercased()) in this folder.")
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            #if os(iOS)
            .refreshable { await load() }
            #endif
            .dropDestination(for: URL.self) { urls, _ in
                Task { await upload(urls) }
                return true
            }
        }
    }

    private func row(_ entry: FileEntry, hit: FileHit? = nil) -> some View {
        Button { open(entry, line: hit?.line) } label: { FileRow(entry: entry, downloading: downloading == entry.path, hit: hit, query: words) }
            .buttonStyle(.acornRow(inset: -5))
            .contextMenu {
                if TextFiles.isText(name: entry.name, mime: entry.mimeType ?? "", size: entry.size), !entry.isDir {
                    Button("Open", systemImage: "doc.text") { open(entry) }
                }
                if !entry.isDir { Button("Quick Look", systemImage: "eye") { quickLook(entry) } }
                if hit != nil { Button("Show in Its Folder", systemImage: "folder") { query = ""; path = entry.folder } }
                Button("Copy Path", systemImage: "doc.on.doc") { Clipboard.copy(entry.path) }
                Divider()
                Button("Delete", systemImage: "trash", role: .destructive) { Task { await delete(entry) } }
            }
            .swipeActions {
                Button("Delete", systemImage: "trash", role: .destructive) { Task { await delete(entry) } }
            }
            #if os(iOS)
            .listRowBackground(Color.clear)
            #endif
    }

    private func noneOfKind(_ text: String) -> some View {
        HStack(spacing: 10) {
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            Button("Show All Files") { kind = nil }.buttonStyle(.acornLink(.acornCallout))
        }
        .padding(.vertical, 6)
        #if os(iOS)
        .listRowBackground(Color.clear)
        #endif
    }

    // MARK: Search

    private struct SearchKey: Hashable {
        var root: FileRoot
        var path: String
        var query: String
        var text: Bool
    }

    private var words: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var folderName: String { path == "/" ? rootName : (path as NSString).lastPathComponent }

    /// What was found, in this folder and the folders in it.
    @ViewBuilder private var results: some View {
        if let searchError {
            ErrorMessageView(searchError) { Task { await search() } }.padding()
            Spacer()
        } else if let found {
            let hits = listed(found.hits)
            if hits.isEmpty {
                EmptyStateView(symbol: "magnifyingglass", title: "Nothing found",
                               message: found.hits.isEmpty
                                   ? "No file in \(folderName) has “\(foundFor)” in its name\(listing.searchesText ? " or its text" : "")."
                                   : "\(found.hits.count == 1 ? "1 file fits" : "\(found.hits.count) files fit"), but none of the kind you chose.") {
                    if found.hits.isEmpty, path != "/" { Button("Search All of \(rootName)") { path = "/" }.buttonStyle(.acornSecondary(small: true)) }
                    if !found.hits.isEmpty { Button("Show All Files") { kind = nil }.buttonStyle(.acornSecondary(small: true)) }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    HStack(spacing: 8) {
                        Text("\(hits.count == 1 ? "1 result" : "\(hits.count)\(found.truncated ? "+" : "") results") in \(folderName)")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        if searching { ProgressView().controlSize(.mini) }
                        Spacer(minLength: 0)
                        if path != "/" {
                            Button("Search All of \(rootName)") { path = "/" }.buttonStyle(.acornLink)
                        }
                    }
                    #if os(iOS)
                    .listRowBackground(Color.clear)
                    #endif
                    ForEach(hits) { row($0.entry, hit: $0) }
                    if found.truncated {
                        Text("There is more. Type another word to narrow it down.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                            #if os(iOS)
                            .listRowBackground(Color.clear)
                            #endif
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
            }
        } else {
            SkeletonRows(count: 4, avatar: true)
            Spacer()
        }
    }

    /// Found files in the chosen order, those with the words in their name first.
    private func listed(_ hits: [FileHit]) -> [FileHit] {
        let by = Dictionary(hits.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let order = listing.sorted(hits.map(\.entry).filter { kind?.contains($0) ?? true }).compactMap { by[$0.path] }
        return order.filter { $0.snippet == nil } + order.filter { $0.snippet != nil }
    }

    private func search() async {
        let text = words
        guard !text.isEmpty else { found = nil; searchError = nil; searching = false; return }
        searching = true
        // While someone types, only the last word is searched.
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled else { return }
        do {
            let page = try await store.api.searchFiles(root: root, text, contents: listing.searchesText, path: path)
            guard !Task.isCancelled else { return }
            found = page
            foundFor = text
            searchError = nil
        } catch {
            guard !Task.isCancelled else { return }
            searchError = AcornError.from(error)
        }
        searching = false
    }

    private var parentPath: String {
        var parts = path.split(separator: "/")
        _ = parts.popLast()
        return "/" + parts.joined(separator: "/")
    }

    private func open(_ entry: FileEntry, line: Int? = nil) {
        if entry.isDir { query = ""; path = entry.path; return }
        // Text opens with line numbers, so that lines can be quoted.
        if TextFiles.isText(name: entry.name, mime: entry.mimeType ?? "", size: entry.size) {
            reading = FileReading(root: root, path: entry.path, name: entry.name, lines: line.flatMap { $0 > 0 ? $0...$0 : nil })
            return
        }
        quickLook(entry)
    }

    /// The thread these files are open over (a bot's own Files, `/files`),
    /// else nil: a quote then goes to the bot the file belongs to.
    private var quoteTarget: String? { app?.selectedBot?.id ?? app?.selectedGroup?.id }

    private func quickLook(_ entry: FileEntry) {
        downloading = entry.path
        Task {
            do { previewURL = try await FilePreviewLoader.load(entry: entry, root: root, api: store.api) } catch { self.error = AcornError.from(error); store.report(error) }
            downloading = nil
        }
    }

    #if os(macOS)
    private func takeTarget() {
        guard !lockedToBot, let app, let t = app.filesTarget else { return }
        app.filesTarget = nil
        root = t.root
        path = t.path
        query = ""
    }
    #endif

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            // Like Finder: names that start with a dot (an agent's settings
            // and caches in a bot's folder) are not shown.
            entries = try await store.api.files(root: root, path: path).filter { !$0.name.hasPrefix(".") }
            error = nil
        } catch {
            self.error = AcornError.from(error)
        }
    }

    private func upload(_ urls: [URL]) async {
        for url in urls {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            guard let data = try? Data(contentsOf: url) else { continue }
            let target = (path == "/" ? "" : path) + "/" + url.lastPathComponent
            do { try await store.api.putFile(root: root, path: target, data: data) } catch { store.report(error) }
        }
        await load()
    }

    private func delete(_ entry: FileEntry) async {
        do {
            try await store.api.deleteFile(root: root, path: entry.path)
            entries.removeAll { $0.path == entry.path }
            found?.hits.removeAll { $0.entry.path == entry.path }
        } catch { store.report(error) }
    }
}

struct FileRow: View {
    var entry: FileEntry
    var downloading: Bool
    /// Found by a search: its folder and the line show too.
    var hit: FileHit?
    var query = ""

    var body: some View {
        HStack(spacing: 10) {
            SymbolTile(FileIcon.symbol(name: entry.name, mime: entry.mimeType ?? "", isDir: entry.isDir),
                       tint: entry.isDir ? AcornColor.accent : AcornColor.inkSecondary, ground: entry.isDir ? AcornColor.accentSoft : AcornColor.control)
            VStack(alignment: .leading, spacing: 1) {
                Text(entry.name.isolatedFileName).font(.acornBody).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                HStack(spacing: 6) {
                    if !entry.isDir { Text(ByteCountFormatter.string(fromByteCount: Int64(entry.size), countStyle: .file)) }
                    if let m = entry.modifiedAt {
                        // The time goes first when there is little room.
                        ViewThatFits(in: .horizontal) {
                            Text(m.formatted(date: .abbreviated, time: .shortened))
                            Text(m.formatted(date: .abbreviated, time: .omitted))
                        }
                    }
                    if hit != nil, entry.folder != "/" { Text("in \(entry.folder.dropFirst())").lineLimit(1).truncationMode(.head) }
                }
                .font(.acornMicro).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                if let hit { FileSnippet(hit: hit, query: query) }
            }
            Spacer()
            if downloading { ProgressView().controlSize(.small) }
            else if entry.isDir { RowChevron() }
        }
        .padding(.vertical, 3)
        .contentShape(Rectangle())
    }
}
