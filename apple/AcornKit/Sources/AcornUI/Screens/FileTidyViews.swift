import SwiftUI
import UniformTypeIdentifiers
#if os(macOS)
import AppKit
#endif

/// "New Folder", "Select" and the zip of the folder that is open.
struct FileFolderItems: View {
    var tidy: FileTidy
    var place: FileTidy.Place
    var isEmpty: Bool

    var body: some View {
        Button("New Folder…", systemImage: "folder.badge.plus") { tidy.askFolder(place) }
        Button("Select", systemImage: "checkmark.circle") { tidy.isSelecting = true }.disabled(isEmpty)
        Button("Download as Zip", systemImage: "arrow.down.circle") {
            tidy.zip([place.path], name: place.path == "/" ? place.root.title(place.store) : (place.path as NSString).lastPathComponent, place)
        }
        .disabled(isEmpty || tidy.zipping != nil)
    }
}

/// Turns while a zip is made; a press stops it.
struct FileZipCancel: View {
    var tidy: FileTidy

    var body: some View {
        Button { tidy.zipping?.cancel() } label: { ProgressView().controlSize(.small) }
            .help("Making the zip. Click to cancel")
            .accessibilityLabel("Cancel the zip")
    }
}

#if os(macOS)
struct FileFolderMenu: View {
    var tidy: FileTidy
    var place: FileTidy.Place
    var isEmpty: Bool

    var body: some View {
        if tidy.zipping != nil { FileZipCancel(tidy: tidy).buttonStyle(.acornIcon()) }
        Menu { FileFolderItems(tidy: tidy, place: place, isEmpty: isEmpty) } label: { Image(systemName: "ellipsis") }
            .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize().fingerMenu()
            .help("More for this folder")
            .accessibilityLabel("More for this folder")
            .accessibilityIdentifier("files.more")
    }
}
#endif

/// Stands in the place of the search while files are being selected.
struct FileSelectionBar: View {
    var tidy: FileTidy
    var place: FileTidy.Place
    var shown: [FileEntry]

    var body: some View {
        let list = shown.filter { tidy.selected.contains($0.path) }
        let movable = FileTidy.changeable(list, in: place.root)
        HStack(spacing: 6) {
            Text(list.isEmpty ? "Select files" : "\(list.count) selected")
                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                .contentTransition(.numericText())
            Spacer(minLength: 0)
            icon("folder", "Move to…") { tidy.askMove(movable, place) }.disabled(movable.isEmpty)
            icon("arrow.down.circle", "Download as Zip") { tidy.zip(list.map(\.path), name: FileTidy.zipName(list), place) }
                .disabled(list.isEmpty || tidy.zipping != nil)
            icon("trash", "Delete") { tidy.askDelete(movable, place) }.disabled(movable.isEmpty)
            Button("All") { tidy.selectAll(shown) }.buttonStyle(.acornLink(.acornCallout)).padding(.leading, 6)
                .accessibilityLabel("Select all")
            Button("Done") { tidy.isSelecting = false }.buttonStyle(.acornSecondary(small: true)).padding(.leading, 4)
        }
        .padding(.horizontal, 14).padding(.vertical, 8)
        .frame(minHeight: textScaled(46))
    }

    private func icon(_ symbol: String, _ title: LocalizedStringKey, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: symbol) }
            .buttonStyle(.acornIcon()).help(title).accessibilityLabel(Text(title))
    }
}

/// The items of a file's menu that put it in order.
struct FileTidyItems: View {
    var tidy: FileTidy
    var place: FileTidy.Place
    var entry: FileEntry
    var shown: [FileEntry]

    var body: some View {
        let list = tidy.targets(entry, in: shown)
        let movable = FileTidy.changeable(list, in: place.root)
        if !movable.isEmpty {
            if list.count == 1 { Button("Rename…", systemImage: "pencil") { tidy.askName(entry, place) } }
            Button("Move to…", systemImage: "folder") { tidy.askMove(movable, place) }
        }
        Button("Download as Zip", systemImage: "arrow.down.circle") { tidy.zip(list.map(\.path), name: FileTidy.zipName(list), place) }
            .disabled(tidy.zipping != nil)
        if !tidy.isSelecting { Button("Select", systemImage: "checkmark.circle") { tidy.isSelecting = true; tidy.toggle(entry) } }
    }
}

extension View {
    /// The questions of a `FileTidy`: a name, where to, replace or keep, and
    /// delete, when no row asks that.
    func asksForFiles(_ tidy: FileTidy, lockedToBot: Bool) -> some View {
        modifier(FileQuestions(tidy: tidy, lockedToBot: lockedToBot))
    }
}

private struct FileQuestions: ViewModifier {
    @Bindable var tidy: FileTidy
    var lockedToBot: Bool

    func body(content: Content) -> some View {
        content
            .alert(tidy.naming?.what.title ?? "", isPresented: tidy.asks { $0.naming }, presenting: tidy.naming) { q in
                TextField("Name", text: $tidy.name)
                Button("Cancel", role: .cancel) {}
                Button("Save") { Task { await tidy.saveName(q) } }
            }
            .alert(tidy.clash?.what.question ?? "", isPresented: tidy.asks { $0.clash }, presenting: tidy.clash) { q in
                Button("Keep Both") { Task { await tidy.answer(q, .keep) } }
                Button("Replace", role: .destructive) { Task { await tidy.answer(q, .replace) } }
                Button("Cancel", role: .cancel) {}
            } message: { _ in
                Text("Replace deletes what is there now. Keep Both adds a number to the name.")
            }
            .alert(tidy.deleting?.what.title ?? "", isPresented: tidy.asksDelete(at: nil), presenting: tidy.deleting) { q in
                Button("Delete", role: .destructive) { Task { await tidy.delete(q.what.files, q.place) } }
                Button("Cancel", role: .cancel) {}
            } message: { q in Text(q.what.warning) }
            // By its item: while the sheet goes away the question is closed already,
            // and the sheet must not be empty then.
            .sheet(item: Binding(get: { tidy.moving }, set: { if $0 == nil, tidy.moving != nil { tidy.closeQuestion() } })) { q in
                MoveFilesSheet(list: q.what, from: q.place.root, path: q.place.path, lockedToBot: lockedToBot) { folder, root in
                    tidy.closeQuestion()
                    Task { await tidy.move(q.what, to: folder, in: root, q.place) }
                }
                .environment(q.place.store)
            }
    }
}

/// Chooses the folder that files move to.
struct MoveFilesSheet: View {
    var list: [FileEntry]
    var from: FileRoot
    var lockedToBot: Bool
    var move: (String, FileRoot) -> Void
    @Environment(AcornStore.self) private var store
    @State private var root: FileRoot
    @State private var path: String
    @State private var folders: [FileEntry]?
    @State private var error: AcornError?
    @State private var addsFolder = false
    @State private var name = ""

    init(list: [FileEntry], from: FileRoot, path: String, lockedToBot: Bool, move: @escaping (String, FileRoot) -> Void) {
        self.list = list
        self.from = from
        self.lockedToBot = lockedToBot
        self.move = move
        _root = State(initialValue: from)
        _path = State(initialValue: path)
    }

    private var canMove: Bool { !FileTidy.movable(list, from: from, to: path, in: root).isEmpty }

    var body: some View {
        SheetScaffold(String(localized: "Move \(FileTidy.words(list))"), size: CGSize(width: 460, height: 480),
                      confirm: SheetConfirm(String(localized: "Move Here"), disabled: !canMove || error != nil) { move(path, root) }) {
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    if path != "/" {
                        Button { path = path.folderAbove } label: { Image(systemName: "chevron.left") }
                            .buttonStyle(.acornIcon(size: 24)).help("Back").accessibilityLabel("Back")
                    }
                    if path == "/", !lockedToBot {
                        Menu {
                            Button("Shared") { root = .shared }
                            Divider()
                            ForEach(store.bots) { b in Button(b.name) { root = .bot(b.id) } }
                        } label: {
                            HStack(spacing: 6) {
                                place
                                Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkSecondary)
                            }
                        }
                        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                        .accessibilityLabel("Folder of \(root.title(store))")
                    } else { place }
                    Spacer(minLength: 0)
                    Button { name = ""; addsFolder = true } label: { Image(systemName: "folder.badge.plus") }
                        .buttonStyle(.acornIcon()).help("New folder here").accessibilityLabel("New folder here")
                }
                .padding(.horizontal, 16).padding(.vertical, 8)
                RowDivider(inset: 0)
                rows
            }
        }
        .task(id: "\(root.queryValue)|\(path)") { folders = nil; error = nil; await load() }
        .alert("New Folder", isPresented: $addsFolder) {
            TextField("Name", text: $name)
            Button("Cancel", role: .cancel) {}
            Button("Save", action: addFolder)
        }
    }

    private var place: some View {
        Text(path == "/" ? root.title(store) : (path as NSString).lastPathComponent)
            .font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
    }

    @ViewBuilder private var rows: some View {
        if let error {
            ErrorMessageView(error) { Task { await load() } }.padding()
            Spacer(minLength: 0)
        } else if let folders {
            if folders.isEmpty {
                EmptyStateView(symbol: "folder", title: String(localized: "No folders in here"), message: String(localized: "Move the files here, or make a new folder."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(folders) { f in
                            Button { path = f.path } label: { FileRow(entry: f, downloading: false).padding(.horizontal, 16).padding(.vertical, 4) }
                                .buttonStyle(.acornRow)
                        }
                    }
                    .padding(.vertical, 6)
                }
            }
        } else {
            SkeletonRows(count: 4, avatar: true)
            Spacer(minLength: 0)
        }
    }

    private func load() async {
        let here = (root, path)
        do {
            let all = try await store.api.files(root: root, path: path)
            guard here == (root, path) else { return }
            // A folder cannot go into itself.
            let moved = root == from ? Set(list.map(\.path)) : []
            folders = all.filter { $0.isDir && !$0.name.hasPrefix(".") && !moved.contains($0.path) }
            error = nil
        } catch {
            guard here == (root, path), !Task.isCancelled else { return }
            self.error = AcornError.from(error)
        }
    }

    private func addFolder() {
        Task {
            do { path = try await store.api.newFolder(root: root, path: FileTidy.join(path, FileTidy.usable(name))).path } catch { self.error = AcornError.from(error) }
        }
    }
}

// MARK: - Mac: dragging and keys

#if os(macOS)
/// Rows on their way to another folder, with the place they are from: every
/// bot has files with the same names. As text, for a message field, they are
/// their paths.
struct DraggedFiles: Codable, Transferable {
    var root: String
    var paths: [String]

    static var transferRepresentation: some TransferRepresentation {
        CodableRepresentation(contentType: UTType(exportedAs: "app.acorn.files"))
        ProxyRepresentation(exporting: \.text)
    }

    var text: String { paths.joined(separator: "\n") }

    /// Those that this list shows, when they are from the same place.
    func rows(in shown: [FileEntry], of place: FileRoot) -> [FileEntry] {
        guard root == place.queryValue else { return [] }
        let paths = Set(paths)
        return shown.filter { paths.contains($0.path) }
    }
}

/// What can be dropped on a folder: files from the Mac, or files of this list.
enum FileDrop: Transferable {
    case file(URL), rows(DraggedFiles)

    static var transferRepresentation: some TransferRepresentation {
        ProxyRepresentation(importing: { (d: DraggedFiles) in FileDrop.rows(d) })
        ProxyRepresentation(importing: { (u: URL) in FileDrop.file(u) })
    }
}

/// Lets a row be dragged, and a folder take what is dropped on it.
struct FileDrag: ViewModifier {
    var entry: FileEntry
    var shown: [FileEntry]
    var tidy: FileTidy
    var place: FileTidy.Place
    var upload: ([URL], String) -> Void

    func body(content: Content) -> some View {
        let list = tidy.targets(entry, in: shown)
        content
            .draggable(DraggedFiles(root: place.root.queryValue, paths: list.map(\.path))) {
                Label(list.count == 1 ? entry.name : String(localized: "\(list.count) items"), systemImage: "doc.on.doc")
                    .font(.acornCallout).lineLimit(1).padding(.horizontal, 10).padding(.vertical, 6)
                    .acornSurface(AcornColor.raised, radius: Radius.m)
            }
            .modifier(FolderTarget(path: entry.isDir ? entry.path : nil, shown: shown, tidy: tidy, place: place, upload: upload))
    }
}

/// A folder that takes files; nil: it takes nothing.
struct FolderTarget: ViewModifier {
    var path: String?
    var shown: [FileEntry]
    var tidy: FileTidy
    var place: FileTidy.Place
    var upload: ([URL], String) -> Void
    @State private var isTarget = false

    func body(content: Content) -> some View {
        if let path {
            content
                .background(isTarget ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                .dropDestination(for: FileDrop.self) { items, _ in drop(items, path) } isTargeted: { isTarget = $0 }
        } else { content }
    }

    private func drop(_ items: [FileDrop], _ path: String) -> Bool {
        let files = items.compactMap { if case .file(let u) = $0 { u } else { nil } }
        if !files.isEmpty { upload(files, path); return true }
        let list = items.flatMap { (item: FileDrop) -> [FileEntry] in if case .rows(let d) = item { d.rows(in: shown, of: place.root) } else { [] } }
        guard !FileTidy.movable(list, from: place.root, to: path, in: place.root).isEmpty else { return false }
        Task { await tidy.move(list, to: path, place) }
        return true
    }
}

/// Finder's keys while the list has the keyboard: ⌘A, ↩ to rename, ⌘⌫, esc.
struct FileKeys: ViewModifier {
    var tidy: FileTidy
    var place: FileTidy.Place
    var shown: [FileEntry]
    var focus: FocusState<Bool>.Binding

    func body(content: Content) -> some View {
        content
            .focusable().focused(focus).focusEffectDisabled()
            .onCommand(#selector(NSResponder.selectAll(_:))) { tidy.selectAll(shown) }
            .onKeyPress(phases: .down) { press in
                let list = FileTidy.changeable(shown.filter { tidy.selected.contains($0.path) }, in: place.root)
                switch press.key {
                case .escape where tidy.isSelecting: tidy.isSelecting = false
                case .return where list.count == 1 && press.modifiers.isEmpty: tidy.askName(list[0], place)
                case .delete where !list.isEmpty && press.modifiers == .command: tidy.askDelete(list, place)
                default: return .ignored
                }
                return .handled
            }
            .background {
                Button("New Folder…") { tidy.askFolder(place) }.keyboardShortcut("n", modifiers: [.command, .control])
                    .opacity(0).accessibilityHidden(true)
            }
    }
}
#endif
