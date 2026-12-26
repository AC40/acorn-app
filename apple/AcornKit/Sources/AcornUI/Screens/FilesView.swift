import SwiftUI
import QuickLook
import UniformTypeIdentifiers

enum FileIcon {
    static func symbol(name: String, mime: String, isDir: Bool) -> String {
        if isDir { return "folder.fill" }
        switch FileKind(name: name, mime: mime) {
        case .documents where name.fileExtension == "pdf" || mime == "application/pdf": return "doc.richtext"
        case .media: return FileKind.isSound(name: name, mime: mime) ? "waveform" : "film"
        case let kind?: return kind.symbol
        case nil: return "doc"
        }
    }
}

/// Downloads a server file to a temp location for Quick Look.
enum FilePreviewLoader {
    private static let folder = FileManager.default.temporaryDirectory.appendingPathComponent("AcornPreview")

    /// The copies of the last time the app was open: files and mail
    /// attachments should not stay readable outside of Acorn.
    static func removeOld() { try? FileManager.default.removeItem(at: folder) }

    static func tempURL(name: String) -> URL {
        let dir = folder.appendingPathComponent(UUID().uuidString)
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
    @Environment(\.undoHost) private var undoHost
    @State private var tidy = FileTidy()
    #if os(macOS)
    @FocusState private var listFocused: Bool
    #endif
    @State private var root: FileRoot
    @State private var path = "/"
    @State private var entries: [FileEntry] = []
    /// The folder that `entries` belongs to.
    @State private var entriesOf: Folder?
    @State private var loading = false
    @State private var deleting: FileEntry?
    @State private var upload: FileUpload?
    /// An upload that would replace files, until the user says what to do.
    @State private var asking: FileUpload?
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
    @Environment(\.pageVisit) private var visit
    #if os(iOS)
    /// A folder that was opened from the list: a page of its own, so that a
    /// swipe back goes one folder up.
    private var isPushed = false
    @State private var opened: Folder?
    /// "Search All of …": the search looks in the whole place, not only here.
    @State private var searchesAll = false

    private init(folder: Folder, lockedToBot: Bool) {
        self.init(root: folder.root, path: folder.path, lockedToBot: lockedToBot)
        isPushed = true
    }
    #endif
    /// The file to open first (a search hit).
    @State private var opensFirst: FileEntry?

    public init(root: FileRoot = .shared, path: String = "/", lockedToBot: Bool = false, open: FileEntry? = nil) {
        _opensFirst = State(initialValue: open)
        _root = State(initialValue: root)
        _path = State(initialValue: path)
        self.lockedToBot = lockedToBot
    }

    /// Where the search looks.
    private var searchPath: String {
        #if os(iOS)
        searchesAll ? "/" : path
        #else
        path
        #endif
    }

    private func searchEverywhere() {
        #if os(iOS)
        searchesAll = true
        #else
        path = "/"
        #endif
    }

    private func go(to folder: String) {
        #if os(iOS)
        opened = Folder(root: root, path: folder)
        #else
        query = ""
        path = folder
        #endif
    }

    public var body: some View {
        page
        .background(AcornColor.canvas)
        .task(id: folder) { tidy.isSelecting = false; await load() }
        .asksForFiles(tidy, place, lockedToBot: lockedToBot)
        .task(id: SearchKey(root: root, path: searchPath, query: words, text: listing.searchesText)) { await search() }
        .onChange(of: app?.filesSearchToken) { if visit?.isOn ?? true { searchFocused = true } }
        #if os(macOS)
        // "Show in Files" on a file a bot sent: open its folder.
        .onAppear { takeTarget() }
        .onChange(of: app?.filesTarget) { takeTarget() }
        #endif
        .onAppear { if let e = opensFirst { opensFirst = nil; open(e) } }
        .filePreview($previewURL)
        .sheet(item: $reading) { TextFileView(file: $0, target: quoteTarget) }
        .fileImporter(isPresented: $showsImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            do { add(try result.get()) } catch { store.report(error) }
        }
        #if os(macOS)
        .modifier(AsksToReplace(asking: $asking) { u in Task { await send(u) } })
        .navigationTitle("Files")
        #else
        .navigationTitle(path == "/" ? lockedToBot ? String(localized: "\(rootName)’s Files") : String(localized: "Files") : (path as NSString).lastPathComponent)
        .modifier(InlineTitle(isOn: isPushed || lockedToBot))
        .acornSearch($query, prompt: String(localized: "Search files"))
        .onChange(of: words.isEmpty) { _, isEmpty in if isEmpty { searchesAll = false } }
        // At the bottom, as in Files and Mail: at the top it blurred the large title.
        .safeAreaBar(edge: .bottom, spacing: 0) {
            if tidy.isSelecting { FileSelectionBar(tidy: tidy, place: place, shown: shown).transition(.opacity) }
        }
        .animation(Motion.standard, value: tidy.isSelecting)
        .navigationDestination(item: $opened) { FilesView(folder: $0, lockedToBot: lockedToBot) }
        // Adding files is the page's action, in the floating bar as on the
        // other pages; refreshing is a pull on the list.
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Section { FileFolderItems(tidy: tidy, place: place, isEmpty: entries.isEmpty) }
                    Menu { FileKindItems(kind: $kind, listing: $listing) } label: { Label("Filter", systemImage: "line.3.horizontal.decrease") }
                        .accessibilityIdentifier("files.filter")
                    Section { FileOrderItems(listing: $listing) }
                } label: {
                    Label("Sort and Filter", systemImage: kind == nil ? "ellipsis" : "line.3.horizontal.decrease")
                }
                .accessibilityValue(kind?.title ?? String(localized: "All files"))
                .accessibilityIdentifier("files.options")
            }
            if tidy.zipping != nil { ToolbarItem(placement: .topBarTrailing) { FileZipCancel(tidy: tidy) } }
            ToolbarItem(placement: .topBarTrailing) {
                Button { showsImporter = true } label: { Label("Upload Files", systemImage: "plus") }
                    .modifier(AsksToReplace(asking: $asking) { u in Task { await send(u) } })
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
                PageHeader(String(localized: "Files"), String(localized: "What your bots make, and what you give them. Every bot has its own folder; all bots can use Shared."))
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

    #if os(iOS)
    /// One list, straight under the bar: the title follows it, and what
    /// scrolls fades out under the bar. No row for the folder above: the
    /// back button is that.
    @ViewBuilder private var browser: some View {
        if words.isEmpty {
            List {
                if !lockedToBot, !isPushed { rootMenu.listRowBackground(Color.clear).listRowSeparator(.hidden) }
                if let upload { uploading(upload).listRowBackground(Color.clear).listRowSeparator(.hidden) }
                if let error, !entries.isEmpty {
                    ErrorMessageView(error) { Task { await load() } }.listRowBackground(Color.clear).listRowSeparator(.hidden)
                }
                let shown = shown
                ForEach(shown) { row($0) }
                if !entries.isEmpty, let kind, !shown.contains(where: { !$0.isDir }) {
                    noneOfKind(String(localized: "No \(kind.title.insideSentence) in this folder."))
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .refreshable { await load() }
            .overlay {
                if entries.isEmpty {
                    if loading { SkeletonRows(count: 6, avatar: true).padding(.top, 48).frame(maxHeight: .infinity, alignment: .top) } else if let error {
                        ErrorMessageView(error) { Task { await load() } }.padding()
                    } else {
                        EmptyStateView(symbol: "folder", title: String(localized: "Nothing here yet"), message: Self.emptyWords)
                    }
                }
            }
        } else {
            results
        }
    }

    private struct InlineTitle: ViewModifier {
        var isOn: Bool
        func body(content: Content) -> some View { if isOn { content.acornInlineTitle() } else { content } }
    }
    #else
    private var browser: some View {
        VStack(spacing: 0) {
            toolbar
            if tidy.isSelecting { FileSelectionBar(tidy: tidy, place: place, shown: shown) } else {
                FileFindBar(query: $query, listing: $listing, kind: $kind, focus: $searchFocused)
            }
            RowDivider(inset: 0)
            if let upload { uploading(upload).padding(.horizontal, 14).padding(.vertical, 8) }
            Group {
                if words.isEmpty {
                    VStack(spacing: 0) { content }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .dropDestination(for: URL.self) { urls, _ in
                            add(urls)
                            return true
                        }
                } else { results }
            }
            .modifier(FileKeys(tidy: tidy, place: place, shown: shown, focus: $listFocused))
        }
    }
    #endif

    private var place: FileTidy.Place {
        .init(root: root, path: path, api: store.api, store: store, app: app, host: undoHost) { await load(); await search() }
    }

    /// The files on the screen, in their order.
    private var shown: [FileEntry] {
        if !words.isEmpty { return listed(found?.hits ?? []).map(\.entry) }
        return listing.sorted(entries.filter { $0.isDir || kind?.contains($0) ?? true })
    }

    private func uploading(_ upload: FileUpload) -> some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.small)
            Text(upload.urls.count == 1 ? "Uploading \(upload.urls[0].lastPathComponent)…" : "Uploading \(min(upload.done + 1, upload.urls.count)) of \(upload.urls.count)…")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
            Spacer(minLength: 0)
        }
    }

    /// Whose files these are.
    private var rootMenu: some View {
                Menu {
                    Button { root = .shared; path = "/"; found = nil } label: { Label("Shared", systemImage: "person.2") }
                    Divider()
                    ForEach(store.bots) { bot in
                        Button { root = .bot(bot.id); path = "/"; found = nil } label: { Text(bot.name) }
                    }
                } label: {
                    HStack(spacing: 6) {
                        rootIcon.accessibilityHidden(true)
                        Text(rootName).font(.acornCallout.weight(.semibold)).accessibilityLabel("Files of \(rootName)")
                        Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).accessibilityHidden(true)
                    }
                    .foregroundStyle(AcornColor.ink)
                    .fingerRoom(vertical: 13)
                    #if os(iOS)
                    // The row says that all of it is this button.
                    .frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                    #endif
                }
                .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
                #if os(macOS)
                .fixedSize()
                #endif
                .fingerRoom(vertical: -13)
    }

    #if os(macOS)
    private var toolbar: some View {
        HStack(spacing: 8) {
            if !lockedToBot { rootMenu }
            if path != "/" {
                // Also the way out of an empty folder, which has no ".." row.
                Button { path = parentPath } label: { Image(systemName: "chevron.left") }
                    .buttonStyle(.acornIcon(size: 24))
                    .help("Back")
                    .accessibilityLabel("Back")
            }
            breadcrumbs
            Spacer()
            Button { showsImporter = true } label: { Image(systemName: "square.and.arrow.up") }
                .buttonStyle(.acornIcon())
                .help("Upload files here")
                .accessibilityLabel("Upload")
            Button { Task { await load() } } label: { Image(systemName: "arrow.clockwise") }
                .buttonStyle(.acornIcon())
                .help("Refresh")
                .accessibilityLabel("Refresh")
            FileFolderMenu(tidy: tidy, place: place, isEmpty: entries.isEmpty)
        }
        .padding(.horizontal, 14).padding(.vertical, 8)
    }
    #endif

    @ViewBuilder private var rootIcon: some View {
        if case .bot(let id) = root, let bot = store.bot(id) {
            BlobView(avatar: bot.avatar, animated: false).frame(width: 18, height: 18)
        } else {
            Image(systemName: "person.2.fill").font(.system(size: 11)).foregroundStyle(AcornColor.accent)
        }
    }

    private var rootName: String {
        if case .bot(let id) = root { return store.bot(id)?.name ?? String(localized: "Bot") }
        return String(localized: "Shared")
    }

    #if os(macOS)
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

    #endif

    #if os(macOS)
    private static let emptyWords = String(localized: "Files your bots make show up here. Drop files to share them with your bots.")
    #else
    private static let emptyWords = String(localized: "Files your bots make show up here. Tap + to share files with your bots.")
    #endif

    #if os(macOS)
    @ViewBuilder private var content: some View {
        if loading && entries.isEmpty {
            SkeletonRows(count: 6, avatar: true)
            Spacer()
        } else if let error, entries.isEmpty {
            ErrorMessageView(error) { Task { await load() } }.padding()
            Spacer()
        } else if entries.isEmpty {
            EmptyStateView(symbol: "folder", title: String(localized: "Nothing here yet"), message: Self.emptyWords)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            if let error { ErrorMessageView(error) { Task { await load() } }.padding() }
            List {
                if path != "/" {
                    Button { path = parentPath } label: {
                        Label("..", systemImage: "arrow.turn.left.up").foregroundStyle(AcornColor.inkSecondary)
                    }
                    .buttonStyle(.plain)
                    .modifier(FolderTarget(path: parentPath, shown: entries, tidy: tidy, place: place, upload: drop))
                }
                let shown = shown
                ForEach(shown) { row($0) }
                if let kind, !shown.contains(where: { !$0.isDir }) {
                    noneOfKind(String(localized: "No \(kind.title.insideSentence) in this folder."))
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
        }
    }
    #endif

    private func row(_ entry: FileEntry, hit: FileHit? = nil) -> some View {
        rowBody(entry, hit)
            .contextMenu {
                if TextFiles.isText(name: entry.name, mime: entry.mimeType ?? "", size: entry.size), !entry.isDir {
                    Button("Open", systemImage: "doc.text") { open(entry) }
                }
                if !entry.isDir { Button("Quick Look", systemImage: "eye") { quickLook(entry) } }
                if hit != nil { Button("Show in Its Folder", systemImage: "folder") { query = ""; go(to: entry.folder) } }
                Button("Copy Path", systemImage: "doc.on.doc") { Clipboard.copy(entry.path) }
                Divider()
                FileTidyItems(tidy: tidy, place: place, entry: entry, shown: shown)
                Divider()
                Button("Delete", systemImage: "trash", role: .destructive) {
                    let list = tidy.targets(entry, in: shown)
                    if list.count > 1 { tidy.deleting = list } else { deleting = entry }
                }
            }
            .swipeActions(allowsFullSwipe: false) {
                // Without the role: the row would go before the user has said yes.
                Button("Delete", systemImage: "trash") { deleting = entry }.tint(AcornColor.rust)
            }
            .confirmationDialog("Delete “\(deleting?.name ?? "")”?", isPresented: $deleting.holds(entry),
                                titleVisibility: .visible, presenting: deleting) { entry in
                Button("Delete", role: .destructive) { Task { await delete(entry) } }
            } message: { entry in
                Text(entry.isDir ? "Everything in this folder is deleted, too. This can't be undone." : "This can't be undone.")
            }
    }

    @ViewBuilder private func rowBody(_ entry: FileEntry, _ hit: FileHit?) -> some View {
        let label = HStack(spacing: 10) {
            if tidy.isSelecting { FileMark(on: tidy.selected.contains(entry.path)) }
            FileRow(entry: entry, downloading: downloading == entry.path, hit: hit, query: words)
        }
        let traits: AccessibilityTraits = tidy.selected.contains(entry.path) ? [.isButton, .isSelected] : .isButton
        #if os(macOS)
        // A button would keep the drag for itself.
        label
            .modifier(RowVeil(inset: -5))
            .onTapGesture { tap(entry, hit) }
            .modifier(FileDrag(entry: entry, shown: shown, tidy: tidy, place: place, upload: drop))
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(traits)
            .accessibilityAction { tap(entry, hit) }
        #else
        ListRowButton(ground: AcornColor.canvas, isOpen: opened?.path == entry.path, insets: EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16)) {
            tap(entry, hit)
        } label: { label }
        .accessibilityAddTraits(traits)
        #endif
    }

    private func tap(_ entry: FileEntry, _ hit: FileHit?) {
        #if os(macOS)
        listFocused = true
        if NSEvent.modifierFlags.contains(.command) { return tidy.toggle(entry) }
        if NSEvent.modifierFlags.contains(.shift) { return tidy.extend(to: entry, in: shown) }
        #endif
        if tidy.isSelecting { tidy.toggle(entry) } else { open(entry, line: hit?.line) }
    }

    private func drop(_ urls: [URL], into folder: String) { add(urls, to: folder) }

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
    private var folderName: String { searchPath == "/" ? rootName : (searchPath as NSString).lastPathComponent }

    /// What was found, in this folder and the folders in it.
    @ViewBuilder private var results: some View {
        if let searchError {
            ErrorMessageView(searchError) { Task { await search() } }.padding()
            Spacer()
        } else if let found {
            let hits = listed(found.hits)
            if hits.isEmpty {
                EmptyStateView(symbol: "magnifyingglass", title: String(localized: "Nothing found"),
                               message: found.hits.isEmpty
                                   ? listing.searchesText ? String(localized: "No file in \(folderName) has “\(foundFor)” in its name or its text.") : String(localized: "No file in \(folderName) has “\(foundFor)” in its name.")
                                   : found.hits.count == 1 ? String(localized: "1 file fits, but none of the kind you chose.") : String(localized: "\(found.hits.count) files fit, but none of the kind you chose.")) {
                    if found.hits.isEmpty, searchPath != "/" { Button("Search All of \(rootName)", action: searchEverywhere).buttonStyle(.acornSecondary(small: true)) }
                    if !found.hits.isEmpty { Button("Show All Files") { kind = nil }.buttonStyle(.acornSecondary(small: true)) }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    HStack(spacing: 8) {
                        Text(hits.count == 1 ? "1 result in \(folderName)" : "\(found.truncated ? "\(hits.count)+" : "\(hits.count)") results in \(folderName)")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        if searching { ProgressView().controlSize(.mini) }
                        Spacer(minLength: 0)
                        if searchPath != "/" {
                            Button("Search All of \(rootName)", action: searchEverywhere).buttonStyle(.acornLink)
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
            let page = try await store.api.searchFiles(root: root, text, contents: listing.searchesText, path: searchPath)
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

    #if os(macOS)
    private var parentPath: String {
        var parts = path.split(separator: "/")
        _ = parts.popLast()
        return "/" + parts.joined(separator: "/")
    }
    #endif

    private func open(_ entry: FileEntry, line: Int? = nil) {
        if entry.isDir { go(to: entry.path); return }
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
            do { previewURL = try await FilePreviewLoader.load(entry: entry, root: root, api: store.api) } catch { store.report(error) }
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
        if let e = t.open { open(e) }
    }
    #endif

    private struct Folder: Hashable {
        var root: FileRoot
        var path: String
    }
    private var folder: Folder { Folder(root: root, path: path) }

    private func load() async {
        let wanted = folder
        // The files of another folder must not stand under this one's name.
        if entriesOf != wanted { entries = []; error = nil }
        loading = true
        do {
            // Like Finder: names that start with a dot (an agent's settings
            // and caches in a bot's folder) are not shown.
            let list = try await store.api.files(root: wanted.root, path: wanted.path).filter { !$0.name.hasPrefix(".") }
            // An answer for the folder before.
            guard wanted == folder else { return }
            entries = list
            entriesOf = wanted
            error = nil
        } catch {
            guard wanted == folder else { return }
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
        loading = false
    }

    /// Uploads to `folder`, or to the one that is open now, also when the user goes on to
    /// another one meanwhile. Asks before it replaces something.
    private func add(_ urls: [URL], to folder: String? = nil) {
        guard !urls.isEmpty else { return }
        guard upload == nil else {
            store.report(AcornError(code: "upload_busy", message: String(localized: "Other files are still being uploaded."), hint: String(localized: "Try again when they are done.")))
            return
        }
        var u = FileUpload(urls: urls, root: root, path: folder ?? path)
        upload = u
        Task {
            do {
                let there = Set(try await store.api.files(root: u.root, path: u.path).map { $0.name.lowercased() })
                u.taken = urls.map(\.lastPathComponent).filter { there.contains($0.lowercased()) }
            } catch {
                upload = nil
                store.report(error)
                return
            }
            if u.taken.isEmpty { await send(u) } else {
                upload = nil
                asking = u
            }
        }
    }

    private func send(_ u: FileUpload) async {
        asking = nil
        upload = u
        var problems: [AcornError] = []
        for url in u.urls {
            do {
                let data = try await FileUpload.read(url)
                try await store.api.putFile(root: u.root, path: u.target(of: url), data: data)
            } catch { problems.append(AcornError.from(error)) }
            upload?.done += 1
        }
        upload = nil
        if let first = problems.first {
            store.report(u.urls.count == 1 ? first : AcornError(code: "upload_failed", message: String(localized: "\(problems.count) of \(u.urls.count) files were not uploaded."),
                                                                hint: [first.message, first.hint].compactMap { $0 }.joined(separator: " ")))
        }
        if folder == Folder(root: u.root, path: u.path) { await load() }
    }

    private func delete(_ entry: FileEntry) async {
        do {
            try await store.api.deleteFile(root: root, path: entry.path)
            entries.removeAll { $0.path == entry.path }
            found?.hits.removeAll { $0.entry.path == entry.path }
        } catch { store.report(error) }
    }
}

/// Asks before an upload that would replace files.
private struct AsksToReplace: ViewModifier {
    @Binding var asking: FileUpload?
    var send: (FileUpload) -> Void

    func body(content: Content) -> some View {
        let asks = Binding(get: { asking != nil }, set: { if !$0 { asking = nil } })
        content.confirmationDialog(asking?.question ?? "", isPresented: asks, titleVisibility: .visible, presenting: asking) { u in
            Button("Replace", role: .destructive) { send(u) }
            if u.urls.count > u.taken.count { Button("Upload Only the Others") { send(u.withoutTaken) } }
        } message: { _ in Text("What is in the folder now is lost when you replace it.") }
    }
}

/// Files on their way to one folder.
struct FileUpload: Hashable {
    var urls: [URL]
    var root: FileRoot
    var path: String
    /// Names the folder has already.
    var taken: [String] = []
    var done = 0

    func target(of url: URL) -> String { (path == "/" ? "" : path) + "/" + url.lastPathComponent }

    var withoutTaken: FileUpload {
        var u = self
        u.urls.removeAll { taken.contains($0.lastPathComponent) }
        u.taken = []
        return u
    }

    var question: String {
        taken.count == 1 ? String(localized: "Replace “\(taken[0])”?") : String(localized: "Replace \(taken.count) files?")
    }

    /// Reads the file beside the main thread: it can be large.
    @concurrent static func read(_ url: URL) async throws -> Data {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        if (try? url.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true {
            throw AcornError(code: "upload_folder", message: String(localized: "“\(url.lastPathComponent)” is a folder."), hint: String(localized: "Put it in a zip file and upload that."))
        }
        do { return try Data(contentsOf: url) } catch {
            throw AcornError(code: "upload_read", message: String(localized: "Couldn't read “\(url.lastPathComponent)”."), hint: error.localizedDescription)
        }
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
