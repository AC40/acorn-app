import SwiftUI
#if os(macOS)
import AppKit
#endif

/// Putting files in order: what is selected, and rename, move, new folder,
/// zip and delete with their questions. One per Files view.
@MainActor @Observable
final class FileTidy {
    /// Where the files are and who hears about what was done.
    struct Place {
        var root: FileRoot
        var path: String
        var api: APIClient
        var store: AcornStore
        /// Nil in a sheet that has only the store: then there is no undo.
        var app: AppModel?
        var host: UUID?
        var reload: @MainActor () async -> Void
    }

    enum Naming: Equatable {
        case rename(FileEntry), folder(in: String)
        var title: String { if case .rename = self { String(localized: "Rename") } else { String(localized: "New Folder") } }
    }

    /// A move that waits for "Replace" or "Keep Both".
    struct Clash: Equatable {
        var moves: [FileMove]
        var to: FileRoot
        var question: String
        var done: String
    }

    var isSelecting = false { didSet { if !isSelecting { selected = []; anchor = nil } } }
    private(set) var selected: Set<String> = []
    private var anchor: String?

    var naming: Naming?
    var name = ""
    var moving: [FileEntry]?
    var clash: Clash?
    var deleting: [FileEntry]?
    /// The zip that is on its way.
    private(set) var zipping: Task<Void, Never>?

    /// The link to the shared folder in a bot's home stays where it is.
    static func isFixed(_ e: FileEntry, in root: FileRoot) -> Bool { root != .shared && e.path == "/shared" }

    // MARK: Selecting

    func toggle(_ e: FileEntry) {
        if selected.remove(e.path) == nil { selected.insert(e.path) }
        anchor = e.path
        #if os(macOS)
        // Without a "Select" first, the last ⌘-click ends it.
        isSelecting = !selected.isEmpty
        #endif
    }

    /// ⇧-click: everything from the last one to this one.
    func extend(to e: FileEntry, in shown: [FileEntry]) {
        guard let a = shown.firstIndex(where: { $0.path == anchor }), let b = shown.firstIndex(where: { $0.path == e.path }) else { return toggle(e) }
        isSelecting = true
        selected.formUnion(shown[min(a, b)...max(a, b)].map(\.path))
    }

    func selectAll(_ shown: [FileEntry]) {
        guard !shown.isEmpty else { return }
        isSelecting = true
        selected = Set(shown.map(\.path))
    }

    /// What an action on this row is about: the selection, if the row is in it.
    func targets(_ e: FileEntry, in shown: [FileEntry]) -> [FileEntry] {
        selected.contains(e.path) ? shown.filter { selected.contains($0.path) } : [e]
    }

    // MARK: Names

    func startRename(_ e: FileEntry) {
        name = e.name
        naming = .rename(e)
    }

    func startFolder(in path: String) {
        name = ""
        naming = .folder(in: path)
    }

    /// The name as it can be used; nil when it cannot.
    static func usable(_ name: String) -> String? {
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty || n == "." || n == ".." || n.contains("/") || n.contains("\\") ? nil : n
    }

    func saveName(_ naming: Naming, _ place: Place) {
        guard let n = Self.usable(name) else {
            place.store.report(AcornError(code: "invalid_input", message: String(localized: "This name does not work."), hint: String(localized: "A name needs a letter and has no slash.")))
            return
        }
        switch naming {
        case .rename(let e):
            guard n != e.name else { return }
            send([FileMove(from: e.path, to: Self.join(e.folder, n))], to: place.root, done: "Renamed to “\(n)”", place)
        case .folder(let path):
            Task {
                do {
                    _ = try await place.api.newFolder(root: place.root, path: Self.join(path, n))
                    Haptics.success()
                } catch { place.store.report(error) }
                await place.reload()
            }
        }
    }

    // MARK: Moving

    static func join(_ folder: String, _ name: String) -> String { (folder == "/" ? "" : folder) + "/" + name }

    static func words(_ list: [FileEntry]) -> String {
        list.count == 1 ? String(localized: "“\(list[0].name)”") : String(localized: "\(list.count) items")
    }

    /// What can go into the folder: not itself, nor what is there already.
    static func movable(_ list: [FileEntry], from root: FileRoot, to folder: String, in other: FileRoot) -> [FileEntry] {
        list.filter { e in
            guard !isFixed(e, in: root) else { return false }
            guard root == other else { return true }
            return e.folder != folder && e.path != folder && !(e.isDir && folder.hasPrefix(e.path + "/"))
        }
    }

    func move(_ list: [FileEntry], to folder: String, in other: FileRoot? = nil, _ place: Place) {
        let to = other ?? place.root
        let list = Self.movable(list, from: place.root, to: folder, in: to)
        guard !list.isEmpty else { return }
        let into = folder == "/" ? (to == place.root ? String(localized: "the top folder") : to.title(place.store)) : String(localized: "“\((folder as NSString).lastPathComponent)”")
        send(list.map { FileMove(from: $0.path, to: Self.join(folder, $0.name)) }, to: to, done: "Moved \(Self.words(list)) to \(into)", place)
    }

    func answer(_ clash: Clash, _ choice: FileClash, _ place: Place) {
        send(clash.moves, to: clash.to, choice: choice, done: clash.done, place)
    }

    private func send(_ moves: [FileMove], to: FileRoot, choice: FileClash? = nil, done: String, _ place: Place) {
        Task {
            do {
                let moved = try await place.api.moveFiles(root: place.root, moves, to: to == place.root ? nil : to, clash: choice)
                isSelecting = false
                if !moved.isEmpty {
                    Haptics.success()
                    place.app?.offerUndo(done, symbol: "folder", host: place.host) {
                        _ = try await place.api.moveFiles(root: to, moved.reversed().map(\.undone), to: to == place.root ? nil : place.root)
                        await place.reload()
                    }
                }
            } catch let e as AcornError where e.code == "file_exists" && choice == nil {
                clash = Clash(moves: moves, to: to, question: e.message, done: done)
                return
            } catch { place.store.report(error) }
            await place.reload()
        }
    }

    // MARK: Zip and delete

    /// Mac: asks where first, so that a large zip is written only once.
    func zip(_ paths: [String], name: String, _ place: Place) {
        guard zipping == nil else { return }
        #if os(macOS)
        let panel = NSSavePanel()
        panel.nameFieldStringValue = name + ".zip"
        panel.canCreateDirectories = true
        panel.begin { [weak self] answer in
            guard answer == .OK, let file = panel.url else { return }
            self?.zip(paths, to: file, place) {}
        }
        #else
        let file = FilePreviewLoader.tempURL(name: name + ".zip")
        zip(paths, to: file, place) { FileExport.share([file]) }
        #endif
    }

    private func zip(_ paths: [String], to file: URL, _ place: Place, then: @escaping @MainActor () -> Void) {
        zipping = Task {
            do {
                try await place.api.downloadZip(root: place.root, paths: paths, to: file)
                isSelecting = false
                Haptics.success()
                then()
            } catch { if !Task.isCancelled { place.store.report(error) } }
            zipping = nil
        }
    }

    static func zipName(_ list: [FileEntry]) -> String {
        guard list.count == 1, let e = list.first else { return String(localized: "Files") }
        return e.isDir ? e.name : (e.name as NSString).deletingPathExtension
    }

    func delete(_ list: [FileEntry], _ place: Place) {
        Task {
            do {
                for e in list { try await place.api.deleteFile(root: place.root, path: e.path) }
                isSelecting = false
            } catch { place.store.report(error) }
            await place.reload()
        }
    }
}

extension FileRoot {
    @MainActor func title(_ store: AcornStore) -> String {
        if case .bot(let id) = self { store.bot(id)?.name ?? String(localized: "Bot") } else { String(localized: "Shared") }
    }
}
