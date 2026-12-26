import SwiftUI

/// What the thread view, its rows and the message field share: what is folded
/// open, where to scroll, and the three things below that have an object of
/// their own.
@MainActor
@Observable
final class ThreadFocus {
    let find = FindInThread()
    let draft = DraftContext()
    let previews = ThreadPreviews()
    @ObservationIgnored let opener = LinkOpener()
    /// The thread these belong to.
    @ObservationIgnored weak var thread: ThreadStore?
    /// Moves the thread for keys pressed in the message field.
    @ObservationIgnored weak var scroller: ThreadScroller?
    /// The bots a message can name, by handle. Set only when it changes, so
    /// that the rows are not drawn again each time a bot's status does.
    var handles: [String: String] = [:]

    init() {
        find.show = { [weak self] hit in self?.go(to: hit.itemId, seq: hit.seq) }
    }

    // MARK: Folded messages

    /// Long messages and events (`EventsRow`) the reader opened. Kept here: rows come and go.
    private(set) var unfolded: Set<String> = []
    /// The message "Show Less" was used on last.
    private(set) var refolded: Jump?
    /// Long answers before this place in the thread are folded.
    var foldsBefore = 0

    func unfold(_ itemId: String) {
        if !unfolded.contains(itemId) { unfolded.insert(itemId) }
    }

    /// Closes an event or a group of them: its line stays where it is.
    func close(_ id: String) { unfolded.remove(id) }

    func fold(_ item: Item) {
        unfolded.remove(item.id)
        refolded = Jump(itemId: item.id, seq: item.seq)
    }

    // MARK: Jumps

    /// The message to scroll to and flash; the thread view watches it.
    private(set) var jump: Jump?
    /// The message that glows for a moment after a jump.
    private(set) var flashItemId: String?

    struct Jump: Equatable {
        var itemId: String
        var seq: Int
        var token = UUID()
    }

    func go(to itemId: String, seq: Int) {
        jump = Jump(itemId: itemId, seq: seq)
    }

    func flash(_ itemId: String) async {
        flashItemId = itemId
        try? await Task.sleep(for: .seconds(1.6))
        if flashItemId == itemId { withAnimation(.easeOut(duration: 0.9)) { flashItemId = nil } }
    }

    func closeFind() {
        find.close()
        flashItemId = nil
    }

    // MARK: What a row can do

    /// The user's reaction on or off. Always in the thread on screen: in a
    /// group the row's bot is the member that wrote the message, and that
    /// bot's own chat does not have it.
    func toggleReaction(_ emoji: String, on item: Item) async throws {
        try await thread?.toggleReaction(itemId: item.id, emoji: emoji)
    }

    /// The thread's pictures, from this one; false when it is not among them.
    func showGallery(_ id: String) -> Bool {
        guard let thread, GalleryPicture.all(in: thread.items).contains(where: { $0.id == id }) else { return false }
        previews.galleryStart = id
        return true
    }

    /// Goes to the quoted message, or opens the file at the lines.
    func show(_ q: MessageQuote) {
        if let f = q.file {
            guard let root = FileRoot(queryValue: f.root) else { return }
            previews.openFile = FileReading(root: root, path: f.path, name: f.name, lines: f.fromLine...max(f.fromLine, f.toLine))
        } else if !q.itemId.isEmpty {
            go(to: q.itemId, seq: q.seq)
        }
    }

    // MARK: Selected text

    /// Text selected in a message; a bar with Quote and Copy shows at it.
    private(set) var picked: TextPick?
    /// The bar's frame in the window: a click there keeps the selection.
    @ObservationIgnored var pickBarFrame = CGRect.null

    #if os(macOS)
    @ObservationIgnored private weak var pickView: ProseTextView?

    func pick(_ pick: TextPick, in view: ProseTextView) {
        if pickView !== view {
            let old = pickView
            pickView = view
            old?.clearSelection()
        }
        picked = pick
    }

    func dropPick(of view: ProseTextView) {
        guard pickView === view else { return }
        pickView = nil
        picked = nil
        pickBarFrame = .null
    }

    /// Quotes only the selected text. Several parts can go into one message.
    func quotePick() {
        guard let picked else { return }
        let s = picked.source
        pickView?.clearSelection()
        draft.quote(MessageQuote(ReplyRef(itemId: s.itemId, seq: s.seq, author: s.author, quote: picked.text)))
    }
    #endif
}

/// What opens over the thread.
@MainActor
@Observable
final class ThreadPreviews {
    /// A file named in the thread, shown with Quick Look.
    var file: URL?
    /// A text file with its line numbers.
    var openFile: FileReading?
    /// The picture the gallery opens at.
    var galleryStart: String?
    /// The one HTML result that runs in place.
    var liveResult: UUID?

    /// Shows a file of a bot's folder or the shared one: text with its line
    /// numbers (so that lines can be quoted), others in Quick Look, a folder
    /// on the Files page.
    func open(_ file: FileSource, isDir: Bool, line: Int? = nil, app: AppModel?, store: AcornStore?) {
        guard let root = file.fileRoot, let store else { return }
        if isDir {
            app?.showFiles(in: root, path: file.path)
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
                self.file = url
            } catch { store.report(error) }
        }
    }
}
