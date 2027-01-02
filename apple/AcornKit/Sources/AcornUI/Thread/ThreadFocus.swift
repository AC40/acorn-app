import SwiftUI
#if os(macOS)
import AppKit
#endif

@MainActor
@Observable
final class ThreadFocus {
    let find = FindInThread()
    let draft = DraftContext()
    let previews = ThreadPreviews()
    @ObservationIgnored let opener = LinkOpener()
    @ObservationIgnored weak var thread: ThreadStore?
    @ObservationIgnored weak var scroller: ThreadScroller?
    var handles: [String: String] = [:]

    init() {
        find.show = { [weak self] hit in self?.go(to: hit.itemId, seq: hit.seq) }
    }

    private(set) var unfolded: Set<String> = []
    private(set) var refolded: Jump?

    func unfold(_ itemId: String) {
        if !unfolded.contains(itemId) { unfolded.insert(itemId) }
    }

    static func wholeText(_ itemId: String) -> String { "text-" + itemId }
    func showsWholeText(of item: Item) -> Bool { unfolded.contains(Self.wholeText(item.id)) }

    func showWholeText(of item: Item) {
        scroller?.keepsPlaceWhileTextGrows()
        unfold(Self.wholeText(item.id))
    }

    func close(_ id: String) { unfolded.remove(id) }

    func fold(_ item: Item) {
        unfolded.remove(Self.wholeText(item.id))
        refolded = Jump(itemId: item.id, seq: item.seq)
    }

    private(set) var jump: Jump?
    private(set) var markedItemId: String?

    struct Jump: Equatable {
        var itemId: String
        var seq: Int
        var token = UUID()
    }

    func go(to itemId: String, seq: Int) {
        jump = Jump(itemId: itemId, seq: seq)
    }

    func markUntilNextClick(_ itemId: String) {
        markedItemId = itemId
        #if os(macOS)
        guard nextClick == nil else { return }
        nextClick = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown]) { [weak self] event in
            MainActor.assumeIsolated { self?.clicked() }
            return event
        }
        #endif
    }

    func clicked() {
        #if os(macOS)
        if let nextClick { NSEvent.removeMonitor(nextClick) }
        nextClick = nil
        #endif
        if markedItemId != nil { markedItemId = nil }
    }

    #if os(macOS)
    @ObservationIgnored private var nextClick: Any?
    isolated deinit { if let nextClick { NSEvent.removeMonitor(nextClick) } }
    #endif

    func closeFind() {
        find.close()
        clicked()
    }

    func toggleReaction(_ emoji: String, on item: Item) async throws {
        try await thread?.toggleReaction(itemId: item.id, emoji: emoji)
    }

    func showGallery(_ id: String) -> Bool {
        guard let thread, GalleryPicture.all(in: thread.items).contains(where: { $0.id == id }) else { return false }
        previews.galleryStart = id
        return true
    }

    func show(_ q: MessageQuote) {
        if let f = q.file {
            guard let root = FileRoot(queryValue: f.root) else { return }
            previews.openFile = FileReading(root: root, path: f.path, name: f.name, lines: f.fromLine...max(f.fromLine, f.toLine))
        } else if !q.itemId.isEmpty {
            go(to: q.itemId, seq: q.seq)
        }
    }

    private(set) var picked: TextPick?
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

    func quotePick() {
        guard let picked else { return }
        let s = picked.source
        pickView?.clearSelection()
        draft.quote(MessageQuote(ReplyRef(itemId: s.itemId, seq: s.seq, author: s.author, quote: picked.text)))
    }
    #endif
}

@MainActor
@Observable
final class ThreadPreviews {
    var file: URL?
    var openFile: FileReading?
    var galleryStart: String?
    var liveResult: UUID?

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
                let url = FilePreviewLoader.urlDeletedAtNextLaunch(name: name)
                try data.write(to: url)
                self.file = url
            } catch { store.report(error) }
        }
    }
}

extension ThreadFocus? {
    func now(_ item: Item) -> Item? {
        guard let thread = self?.thread else { return item }
        return thread.item(item.id) ?? item.clientId.flatMap { id in thread.items.first { $0.clientId == id } }
    }

    func latest(_ item: Item) -> Item { now(item) ?? item }

    func reply(to item: Item) {
        guard let found = now(item) ?? (self?.thread?.threadId == item.threadId ? item : nil) else { return }
        self?.draft.reply(to: found)
    }
}
