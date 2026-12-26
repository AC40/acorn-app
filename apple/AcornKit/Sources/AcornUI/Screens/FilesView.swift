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
        try await FileExport.temporaryFile(api.download(serverPath: attachment.url), name: attachment.name)
    }

    static func load(entry: FileEntry, root: FileRoot, api: APIClient) async throws -> URL {
        try await FileExport.temporaryFile(api.fileContent(root: root, path: entry.path), name: entry.name)
    }
}

/// Files of a bot or the shared folder, with Quick Look preview.
public struct FilesView: View {
    @Environment(AcornStore.self) private var store
    /// Optional: Files also shows in sheets that have only the store.
    @Environment(AppModel.self) private var app: AppModel?
    @Environment(\.undoHost) private var undoHost
    @State private var files: FilesModel
    @State private var tidy = FileTidy()
    #if os(macOS)
    @FocusState private var listFocused: Bool
    #endif
    @State private var previewURL: URL?
    /// The text file that is open with line numbers.
    @State private var reading: FileReading?
    @State private var downloading: String?
    @State private var showsImporter = false
    @State private var query = ""
    @State private var kind: FileKind?
    @AppStorage(FileListing.key) private var listing = FileListing()
    @FocusState private var searchFocused: Bool
    var lockedToBot: Bool
    @Environment(\.pageVisit) private var visit
    #if os(iOS)
    /// A folder that was opened from the list: a page of its own, so that a
    /// swipe back goes one folder up.
    private var isPushed = false
    @State private var opened: FilesModel.Folder?
    /// "Search All of …": the search looks in the whole place, not only here.
    @State private var searchesAll = false

    private init(folder: FilesModel.Folder, lockedToBot: Bool) {
        self.init(root: folder.root, path: folder.path, lockedToBot: lockedToBot)
        isPushed = true
    }
    #endif
    /// The file to open first (a search hit).
    @State private var opensFirst: FileEntry?

    public init(root: FileRoot = .shared, path: String = "/", lockedToBot: Bool = false, open: FileEntry? = nil) {
        _opensFirst = State(initialValue: open)
        _files = State(initialValue: FilesModel(.init(root: root, path: path)))
        self.lockedToBot = lockedToBot
    }

    private var root: FileRoot { files.folder.root }
    private var path: String { files.folder.path }

    /// Where the search looks, and for what.
    private var search: FilesModel.Search {
        #if os(iOS)
        let folder = FilesModel.Folder(root: root, path: searchesAll ? "/" : path)
        #else
        let folder = files.folder
        #endif
        return .init(folder: folder, words: words, readsText: listing.searchesText)
    }

    private func searchEverywhere() {
        #if os(iOS)
        searchesAll = true
        #else
        files.folder.path = "/"
        #endif
    }

    private func go(to folder: String) {
        #if os(iOS)
        opened = .init(root: root, path: folder)
        #else
        query = ""
        files.folder.path = folder
        #endif
    }

    public var body: some View {
        let shown = shown
        page(shown)
        .background(AcornColor.canvas)
        .task(id: files.folder) { tidy.isSelecting = false; await load() }
        .asksForFiles(tidy, lockedToBot: lockedToBot)
        .task(id: search) {
            // While someone types, only the last word is searched.
            if !search.words.isEmpty { try? await Task.sleep(for: .milliseconds(200)) }
            if !Task.isCancelled { await files.find(search, store.api) }
        }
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
        .modifier(AsksToReplace(files: files, store: store))
        .navigationTitle("Files")
        #else
        .navigationTitle(path == "/" ? lockedToBot ? String(localized: "\(root.title(store))’s Files") : String(localized: "Files") : (path as NSString).lastPathComponent)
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
                    Section { FileFolderItems(tidy: tidy, place: place, isEmpty: files.isEmpty) }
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
                    .modifier(AsksToReplace(files: files, store: store))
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
    @ViewBuilder private func page(_ shown: [FileEntry]) -> some View {
        if PageMetrics.showsDisplayTitle && !lockedToBot {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader(String(localized: "Files"), String(localized: "What your bots make, and what you give them. Every bot has its own folder; all bots can use Shared."))
                browser(shown)
                    .background(AcornColor.surface)
                    .acornClipped()
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .top))
        } else {
            browser(shown)
        }
    }

    #if os(iOS)
    /// One list, straight under the bar: the title follows it, and what
    /// scrolls fades out under the bar. No row for the folder above: the
    /// back button is that.
    @ViewBuilder private func browser(_ shown: [FileEntry]) -> some View {
        if words.isEmpty {
            List {
                if !lockedToBot, !isPushed { rootMenu.listRowBackground(Color.clear).listRowSeparator(.hidden) }
                if let upload = files.uploading { uploading(upload).listRowBackground(Color.clear).listRowSeparator(.hidden) }
                if let error = files.error, !files.isEmpty {
                    ErrorMessageView(error) { Task { await load() } }.listRowBackground(Color.clear).listRowSeparator(.hidden)
                }
                ForEach(shown) { row($0, in: shown) }
                if !files.isEmpty, let kind, !shown.contains(where: { !$0.isDir }) {
                    noneOfKind(String(localized: "No \(kind.title.insideSentence) in this folder."))
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .refreshable { await load() }
            .overlay {
                if files.isEmpty {
                    if let error = files.error {
                        ErrorMessageView(error) { Task { await load() } }.padding()
                    } else if files.files == nil {
                        SkeletonRows(count: 6, avatar: true).padding(.top, 48).frame(maxHeight: .infinity, alignment: .top)
                    } else {
                        EmptyStateView(symbol: "folder", title: String(localized: "Nothing here yet"), message: Self.emptyWords)
                    }
                }
            }
        } else {
            results(shown)
        }
    }

    private struct InlineTitle: ViewModifier {
        var isOn: Bool
        func body(content: Content) -> some View { if isOn { content.acornInlineTitle() } else { content } }
    }
    #else
    private func browser(_ shown: [FileEntry]) -> some View {
        VStack(spacing: 0) {
            toolbar
            if tidy.isSelecting { FileSelectionBar(tidy: tidy, place: place, shown: shown) } else {
                FileFindBar(query: $query, listing: $listing, kind: $kind, focus: $searchFocused)
            }
            RowDivider(inset: 0)
            if let upload = files.uploading { uploading(upload).padding(.horizontal, 14).padding(.vertical, 8) }
            Group {
                if words.isEmpty {
                    VStack(spacing: 0) { content(shown) }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .dropDestination(for: URL.self) { urls, _ in
                            add(urls)
                            return true
                        }
                } else { results(shown) }
            }
            .modifier(FileKeys(tidy: tidy, place: place, shown: shown, focus: $listFocused))
        }
    }
    #endif

    private var place: FileTidy.Place {
        .init(root: root, path: path, api: store.api, store: store, app: app, host: undoHost) { await load(); await files.find(search, store.api) }
    }

    /// The files on the screen, in their order.
    private var shown: [FileEntry] {
        words.isEmpty ? files.shown(listing, kind) : hits.map(\.entry)
    }

    /// What the search found, in its order.
    private var hits: [FileHit] {
        guard let page = try? files.found(for: search)?.answer.get() else { return [] }
        return files.shown(page.hits, listing, kind)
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
                    Button { files.folder = .init(root: .shared, path: "/") } label: { Label("Shared", systemImage: "person.2") }
                    Divider()
                    ForEach(store.bots) { bot in
                        Button { files.folder = .init(root: .bot(bot.id), path: "/") } label: { Text(bot.name) }
                    }
                } label: {
                    HStack(spacing: 6) {
                        rootIcon.accessibilityHidden(true)
                        Text(root.title(store)).font(.acornCallout.weight(.semibold)).accessibilityLabel("Files of \(root.title(store))")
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
                Button { files.folder.path = path.folderAbove } label: { Image(systemName: "chevron.left") }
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
            FileFolderMenu(tidy: tidy, place: place, isEmpty: files.isEmpty)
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

    #if os(macOS)
    private var breadcrumbs: some View {
        let parts = path.split(separator: "/").map(String.init)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 3) {
                ForEach(Array(parts.enumerated()), id: \.offset) { i, part in
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    Button(part) { files.folder.path = "/" + parts.prefix(i + 1).joined(separator: "/") }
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
    @ViewBuilder private func content(_ shown: [FileEntry]) -> some View {
        if let error = files.error, files.isEmpty {
            ErrorMessageView(error) { Task { await load() } }.padding()
            Spacer()
        } else if files.files == nil {
            SkeletonRows(count: 6, avatar: true)
            Spacer()
        } else if files.isEmpty {
            EmptyStateView(symbol: "folder", title: String(localized: "Nothing here yet"), message: Self.emptyWords)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            if let error = files.error { ErrorMessageView(error) { Task { await load() } }.padding() }
            List {
                if path != "/" {
                    Button { files.folder.path = path.folderAbove } label: {
                        Label("..", systemImage: "arrow.turn.left.up").foregroundStyle(AcornColor.inkSecondary)
                    }
                    .buttonStyle(.plain)
                    .modifier(FolderTarget(path: path.folderAbove, shown: files.files ?? [], tidy: tidy, place: place, upload: { add($0, to: $1) }))
                }
                ForEach(shown) { row($0, in: shown) }
                if let kind, !shown.contains(where: { !$0.isDir }) {
                    noneOfKind(String(localized: "No \(kind.title.insideSentence) in this folder."))
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
        }
    }
    #endif

    private func row(_ entry: FileEntry, in shown: [FileEntry], hit: FileHit? = nil) -> some View {
        rowBody(entry, shown, hit)
            .contextMenu {
                if TextFiles.isText(name: entry.name, mime: entry.mimeType ?? "", size: entry.size), !entry.isDir {
                    Button("Open", systemImage: "doc.text") { open(entry) }
                }
                if !entry.isDir { Button("Quick Look", systemImage: "eye") { quickLook(entry) } }
                if hit != nil { Button("Show in Its Folder", systemImage: "folder") { query = ""; go(to: entry.folder) } }
                Button("Copy Path", systemImage: "doc.on.doc") { Clipboard.copy(entry.path) }
                Divider()
                FileTidyItems(tidy: tidy, place: place, entry: entry, shown: shown)
                let list = FileTidy.changeable(tidy.targets(entry, in: shown), in: root)
                if !list.isEmpty {
                    Divider()
                    Button("Delete", systemImage: "trash", role: .destructive) { tidy.askDelete(list, at: entry, place) }
                }
            }
            .swipeActions(allowsFullSwipe: false) {
                if !FileTidy.isFixed(entry, in: root) {
                    // Without the role: the row would go before the user has said yes.
                    Button("Delete", systemImage: "trash") { tidy.askDelete([entry], at: entry, place) }.tint(AcornColor.rust)
                }
            }
            .confirmationDialog(tidy.deleting?.what.title ?? "", isPresented: tidy.asksDelete(at: entry), titleVisibility: .visible, presenting: tidy.deleting) { q in
                Button("Delete", role: .destructive) { Task { await tidy.delete(q.what.files, q.place) } }
            } message: { q in Text(q.what.warning) }
    }

    @ViewBuilder private func rowBody(_ entry: FileEntry, _ shown: [FileEntry], _ hit: FileHit?) -> some View {
        let label = HStack(spacing: 10) {
            if tidy.isSelecting { SelectionMark(on: tidy.selected.contains(entry.path)) }
            FileRow(entry: entry, downloading: downloading == entry.path, hit: hit, query: words)
        }
        let traits: AccessibilityTraits = tidy.selected.contains(entry.path) ? [.isButton, .isSelected] : .isButton
        #if os(macOS)
        // A button would keep the drag for itself.
        label
            .modifier(RowVeil(inset: -5))
            .onTapGesture { tap(entry, shown, hit) }
            .modifier(FileDrag(entry: entry, shown: shown, tidy: tidy, place: place, upload: { add($0, to: $1) }))
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(traits)
            .accessibilityAction { tap(entry, shown, hit) }
        #else
        ListRowButton(ground: AcornColor.canvas, isOpen: opened?.path == entry.path, insets: EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16)) {
            tap(entry, shown, hit)
        } label: { label }
        .accessibilityAddTraits(traits)
        #endif
    }

    private func tap(_ entry: FileEntry, _ shown: [FileEntry], _ hit: FileHit?) {
        #if os(macOS)
        listFocused = true
        if NSEvent.modifierFlags.contains(.command) { return tidy.toggle(entry) }
        if NSEvent.modifierFlags.contains(.shift) { return tidy.extend(to: entry, in: shown) }
        #endif
        if tidy.isSelecting { tidy.toggle(entry) } else { open(entry, line: hit?.line) }
    }

    private func add(_ urls: [URL], to folder: String? = nil) { Task { await files.add(urls, to: folder, store) } }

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

    private var words: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var folderName: String { search.folder.path == "/" ? root.title(store) : (search.folder.path as NSString).lastPathComponent }

    /// What was found, in this folder and the folders in it.
    @ViewBuilder private func results(_ shown: [FileEntry]) -> some View {
        if let last = files.found(for: search) {
            switch last.answer {
            case .failure(let error):
                ErrorMessageView(error) { Task { await files.find(search, store.api) } }.padding()
                Spacer()
            case .success(let page):
                results(shown, page, isOld: last.search != search, words: last.search.words)
            }
        } else {
            SkeletonRows(count: 4, avatar: true)
            Spacer()
        }
    }

    /// `isOld`: the answer to other words, while the new one is on its way.
    @ViewBuilder private func results(_ shown: [FileEntry], _ found: FileSearchPage, isOld: Bool, words: String) -> some View {
        let hits = hits
        if hits.isEmpty {
            EmptyStateView(symbol: "magnifyingglass", title: String(localized: "Nothing found"),
                           message: found.hits.isEmpty
                               ? listing.searchesText ? String(localized: "No file in \(folderName) has “\(words)” in its name or its text.") : String(localized: "No file in \(folderName) has “\(words)” in its name.")
                               : found.hits.count == 1 ? String(localized: "1 file fits, but none of the kind you chose.") : String(localized: "\(found.hits.count) files fit, but none of the kind you chose.")) {
                if found.hits.isEmpty, search.folder.path != "/" { Button("Search All of \(root.title(store))", action: searchEverywhere).buttonStyle(.acornSecondary(small: true)) }
                if !found.hits.isEmpty { Button("Show All Files") { kind = nil }.buttonStyle(.acornSecondary(small: true)) }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            List {
                HStack(spacing: 8) {
                    Text(hits.count == 1 ? "1 result in \(folderName)" : "\(found.truncated ? "\(hits.count)+" : "\(hits.count)") results in \(folderName)")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    if isOld { ProgressView().controlSize(.mini) }
                    Spacer(minLength: 0)
                    if search.folder.path != "/" {
                        Button("Search All of \(root.title(store))", action: searchEverywhere).buttonStyle(.acornLink)
                    }
                }
                #if os(iOS)
                .listRowBackground(Color.clear)
                #endif
                ForEach(hits) { row($0.entry, in: shown, hit: $0) }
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
    }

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
        files.folder = .init(root: t.root, path: t.path)
        query = ""
        if let e = t.open { open(e) }
    }
    #endif

    private func load() async { await files.load(store.api) }
}

/// Asks before an upload that would replace files.
private struct AsksToReplace: ViewModifier {
    var files: FilesModel
    var store: AcornStore

    func body(content: Content) -> some View {
        let asks = Binding(get: { files.asking != nil }, set: { if !$0 { files.dropQuestion() } })
        content.confirmationDialog(files.asking?.question ?? "", isPresented: asks, titleVisibility: .visible, presenting: files.asking) { u in
            Button("Replace", role: .destructive) { Task { await files.send(u, store) } }
            if u.urls.count > u.taken.count { Button("Upload Only the Others") { Task { await files.send(u.withoutTaken, store) } } }
        } message: { _ in Text("What is in the folder now is lost when you replace it.") }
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
