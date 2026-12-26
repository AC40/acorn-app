import Foundation
import Observation

/// What a Files page shows and does: the open folder, a search in it, and
/// files on their way to the server. `FilesView` draws it.
@MainActor @Observable
final class FilesModel {
    struct Folder: Hashable {
        var root: FileRoot
        var path: String
    }

    /// What is known of a folder. The files stay when a refresh fails.
    private struct Contents {
        var folder: Folder
        /// Nil until the first answer.
        var files: [FileEntry]?
        var error: AcornError?
    }

    struct Search: Hashable {
        var folder: Folder
        var words: String
        /// Also in the text of the files, not only in their names.
        var readsText: Bool
    }

    /// The last answer, with the search it belongs to.
    struct Found {
        var search: Search
        var answer: Result<FileSearchPage, AcornError>
    }

    enum Transfer {
        case running(FileUpload)
        /// It would replace files, so it waits for the user.
        case asks(FileUpload)
    }

    var folder: Folder
    private var contents: Contents
    private var found: Found?
    private(set) var transfer: Transfer?
    @ObservationIgnored private var wanted: Search?
    @ObservationIgnored private var sortedFiles = Remembered<Order<FileEntry>, [FileEntry]>()
    @ObservationIgnored private var sortedHits = Remembered<Order<FileHit>, [FileHit]>()

    init(_ folder: Folder) {
        self.folder = folder
        contents = Contents(folder: folder)
    }

    // MARK: The folder

    /// Nil while the open folder loads: the files of another one must not
    /// stand under its name.
    var files: [FileEntry]? { contents.folder == folder ? contents.files : nil }
    var error: AcornError? { contents.folder == folder ? contents.error : nil }
    var isEmpty: Bool { files?.isEmpty ?? true }

    func load(_ api: APIClient) async {
        let wanted = folder
        if contents.folder != wanted || contents.files == nil { contents = Contents(folder: wanted) }
        do {
            // Like Finder: names that start with a dot (an agent's settings
            // and caches in a bot's folder) are not shown.
            let list = try await api.files(root: wanted.root, path: wanted.path).filter { !$0.name.hasPrefix(".") }
            // An answer for the folder before.
            guard wanted == folder else { return }
            contents = Contents(folder: wanted, files: list)
        } catch {
            guard wanted == folder else { return }
            let e = AcornError.from(error)
            if e.code != "cancelled" { contents.error = e }
        }
    }

    /// The files of the folder in their order.
    func shown(_ listing: FileListing, _ kind: FileKind?) -> [FileEntry] {
        sortedFiles.answer(Order(list: files ?? [], listing: listing, kind: kind)) { o in
            o.listing.sorted(o.list.filter { $0.isDir || o.kind?.contains($0) ?? true })
        }
    }

    // MARK: Search

    /// With other words the last answer stays until the new one is there. In
    /// another folder it would be wrong.
    func found(for search: Search) -> Found? { found?.search.folder == search.folder ? found : nil }

    func find(_ search: Search, _ api: APIClient) async {
        wanted = search
        guard !search.words.isEmpty else { found = nil; return }
        let answer: Result<FileSearchPage, AcornError>
        do {
            answer = .success(try await api.searchFiles(root: search.folder.root, search.words, contents: search.readsText, path: search.folder.path))
        } catch { answer = .failure(AcornError.from(error)) }
        // Another search came after this one.
        guard wanted == search, !Task.isCancelled else { return }
        found = Found(search: search, answer: answer)
    }

    /// Found files in the chosen order, those with the words in their name first.
    func shown(_ hits: [FileHit], _ listing: FileListing, _ kind: FileKind?) -> [FileHit] {
        sortedHits.answer(Order(list: hits, listing: listing, kind: kind)) { o in
            let by = Dictionary(o.list.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
            let order = o.listing.sorted(o.list.map(\.entry).filter { o.kind?.contains($0) ?? true }).compactMap { by[$0.path] }
            return order.filter { $0.snippet == nil } + order.filter { $0.snippet != nil }
        }
    }

    // MARK: Uploads

    var uploading: FileUpload? { if case .running(let u) = transfer { u } else { nil } }
    var asking: FileUpload? { if case .asks(let u) = transfer { u } else { nil } }

    /// Uploads to a folder of this place, or to the one that is open now, also
    /// when the user goes on to another one meanwhile. Asks before it replaces something.
    func add(_ urls: [URL], to path: String? = nil, _ store: AcornStore) async {
        guard !urls.isEmpty else { return }
        guard uploading == nil else {
            store.report(AcornError(code: "upload_busy", message: String(localized: "Other files are still being uploaded."), hint: String(localized: "Try again when they are done.")))
            return
        }
        var u = FileUpload(urls: urls, root: folder.root, path: path ?? folder.path)
        transfer = .running(u)
        do {
            let there = Set(try await store.api.files(root: u.root, path: u.path).map { $0.name.lowercased() })
            u.taken = urls.map(\.lastPathComponent).filter { there.contains($0.lowercased()) }
        } catch {
            transfer = nil
            store.report(error)
            return
        }
        if u.taken.isEmpty { await send(u, store) } else { transfer = .asks(u) }
    }

    func dropQuestion() { if asking != nil { transfer = nil } }

    func send(_ upload: FileUpload, _ store: AcornStore) async {
        var u = upload
        transfer = .running(u)
        var problems: [AcornError] = []
        for url in u.urls {
            do {
                let data = try await FileUpload.read(url)
                try await store.api.putFile(root: u.root, path: u.target(of: url), data: data)
            } catch { problems.append(AcornError.from(error)) }
            u.done += 1
            transfer = .running(u)
        }
        transfer = nil
        if let first = problems.first {
            store.report(u.urls.count == 1 ? first : AcornError(code: "upload_failed", message: String(localized: "\(problems.count) of \(u.urls.count) files were not uploaded."),
                                                                hint: [first.message, first.hint].compactMap { $0 }.joined(separator: " ")))
        }
        if folder == Folder(root: u.root, path: u.path) { await load(store.api) }
    }
}

/// What the order of a list depends on.
private struct Order<Element: Equatable>: Equatable {
    var list: [Element]
    var listing: FileListing
    var kind: FileKind?
}

/// The last answer to a question. To sort a long folder takes a while, and the
/// page asks for the same order each time it is drawn, also for a click.
private struct Remembered<Question: Equatable, Answer> {
    private var last: (question: Question, answer: Answer)?

    mutating func answer(_ question: Question, _ make: (Question) -> Answer) -> Answer {
        if let last, last.question == question { return last.answer }
        let answer = make(question)
        last = (question, answer)
        return answer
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

    func target(of url: URL) -> String { FileTidy.join(path, url.lastPathComponent) }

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
